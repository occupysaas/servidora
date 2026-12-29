// Command servidora runs the Servidora server and manages its accounts.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	netmail "net/mail"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/approvals"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/gidora"
	"github.com/occupysaas/servidora/internal/inbound"
	"github.com/occupysaas/servidora/internal/mail"
	"github.com/occupysaas/servidora/internal/portal"
	"github.com/occupysaas/servidora/internal/server"
	"github.com/occupysaas/servidora/internal/sla"
	"github.com/occupysaas/servidora/internal/sophidora"
	"github.com/occupysaas/servidora/internal/store"
	"github.com/occupysaas/servidora/internal/tables"
	"github.com/occupysaas/servidora/web"
	"golang.org/x/term"
)

// version is set by the Dockerfile.
var version = "dev"

const usage = `Usage:
  servidora                                      run the server
  servidora add-user -email ADDRESS -name NAME [-admin] [-no-password]
                                                 add an account; asks for the password.
                                                 -no-password is for single sign-on only
  servidora set-password -email ADDRESS          replace a password, sign the person out everywhere
                                                 and delete their API tokens
  servidora test-email -to ADDRESS               send a message, to check the settings for email
  servidora ingest-email                         read one raw email from stdin and process it
  servidora version                              print the version
  servidora help                                 print this text

Settings, from the environment:
  SERVIDORA_DATABASE_URL        the PostgreSQL database, version 18 or later
  SERVIDORA_ADDR                the address to listen on, 127.0.0.1:8080 by default
  SERVIDORA_URL                 the site's public address, needed behind a proxy, for HTTPS, email or
                                OpenID Connect
  SERVIDORA_PROXIES             networks of your proxies, such as 172.18.0.0/16. Their X-Forwarded-For
                                header says where a request comes from, which limits sign-in attempts
  SERVIDORA_OIDC_ISSUER         provider URL, paired with SERVIDORA_OIDC_CLIENT_ID
  SERVIDORA_OIDC_CLIENT_ID      registered client ID
  SERVIDORA_OIDC_CLIENT_SECRET  leave empty for a public client
  SERVIDORA_OIDC_NAME           the provider's name, for the button
  SERVIDORA_OIDC_SIGN_OUT       true to go on to the provider after signing out, to sign out there too
  SERVIDORA_SMTP_ADDR           mail server, such as smtp.example.com:587, for sending email
  SERVIDORA_SMTP_FROM           sender, such as Servidora <servidora@example.com>
  SERVIDORA_SMTP_USERNAME       leave empty if the server needs no sign-in
  SERVIDORA_SMTP_PASSWORD       paired with SERVIDORA_SMTP_USERNAME
  SERVIDORA_SMTP_TLS            off for a server on a private network without TLS
  SERVIDORA_SMTP_OAUTH_TOKEN_URL      token endpoint for sign-in with OAuth, such as https://login.example.com/oauth/token
  SERVIDORA_SMTP_OAUTH_CLIENT_ID      client ID at the token endpoint, with the secret below
  SERVIDORA_SMTP_OAUTH_CLIENT_SECRET  client secret at the token endpoint
  SERVIDORA_SMTP_OAUTH_SCOPES         scopes to ask for, separated by spaces
  SERVIDORA_SMTP_OAUTH_REFRESH_TOKEN  refresh token, when one was got elsewhere; without it the client
                                      credentials grant is used
  SERVIDORA_SOPHIDORA_URL             Sophidora wiki address, such as https://wiki.example.com
  SERVIDORA_SOPHIDORA_TOKEN           API token for Sophidora, paired with SERVIDORA_SOPHIDORA_URL
  SERVIDORA_SOPHIDORA_EMAIL           optional account email for Basic auth instead of a Bearer token
  SERVIDORA_SOPHIDORA_SPACE           optional default Sophidora space key or ID for new articles
  SERVIDORA_GIDORA_NETWORKS           extra networks that Servidora may reach when connecting to Gidora,
                                      such as 10.0.0.0/8,fd00:1::/64
  SERVIDORA_PORTAL_NAME               optional portal display name, up to 80 characters
  SERVIDORA_PORTAL_LOGO               optional same-origin path to a logo image, starting with /
  SERVIDORA_PORTAL_COLOR              optional 6-digit hex brand colour, such as #d7141a
  SERVIDORA_KNOWLEDGE_URL             optional http:// or https:// link to external help articles
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	switch args := os.Args[1:]; {
	case len(args) == 0:
		err = run(ctx, func(string) {})
	case args[0] == "add-user":
		err = addUser(ctx, args[1:], os.Stdin, os.Stdout)
	case args[0] == "set-password":
		err = setPassword(ctx, args[1:], os.Stdin, os.Stdout)
	case args[0] == "test-email":
		err = testEmail(ctx, args[1:], os.Stdout)
	case args[0] == "ingest-email":
		err = ingestEmail(ctx, args[1:], os.Stdin, os.Stdout)
	case args[0] == "version":
		fmt.Println(version)
	case args[0] == "help":
		fmt.Print(usage)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		slog.Error("servidora stopped", "error", err)
		os.Exit(1)
	}
}

func openStore(ctx context.Context) (*pgxpool.Pool, error) {
	address := os.Getenv("SERVIDORA_DATABASE_URL")
	if address == "" {
		return nil, errors.New("set SERVIDORA_DATABASE_URL to a PostgreSQL database, such as postgres://user:password@localhost:5432/servidora")
	}
	return store.Open(ctx, address)
}

// siteURL checks SERVIDORA_URL.
func siteURL() (string, error) {
	text := strings.TrimSuffix(os.Getenv("SERVIDORA_URL"), "/")
	if text == "" {
		return "", nil
	}
	u, err := url.Parse(text)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || text != u.Scheme+"://"+u.Host {
		return "", errors.New("SERVIDORA_URL must look like https://servidora.example.com, without a path")
	}
	return text, nil
}

// unencrypted says whether passwords leave the computer without HTTPS.
func unencrypted(site string) bool {
	u, err := url.Parse(site)
	if err != nil || u.Scheme != "http" {
		return false
	}
	ip, err := netip.ParseAddr(u.Hostname())
	return u.Hostname() != "localhost" && (err != nil || !ip.IsLoopback())
}

// proxies reads SERVIDORA_PROXIES.
func proxies() ([]netip.Prefix, error) {
	var all []netip.Prefix
	for _, text := range strings.FieldsFunc(os.Getenv("SERVIDORA_PROXIES"), func(r rune) bool { return r == ',' || r == ' ' }) {
		p, err := netip.ParsePrefix(text)
		if err != nil {
			return nil, errors.New("SERVIDORA_PROXIES must list networks, such as 172.18.0.0/16,fd00:1::/64")
		}
		all = append(all, p.Masked())
	}
	return all, nil
}

func provider() (auth.OIDCConfig, error) {
	c := auth.OIDCConfig{
		Issuer:       os.Getenv("SERVIDORA_OIDC_ISSUER"),
		ClientID:     os.Getenv("SERVIDORA_OIDC_CLIENT_ID"),
		ClientSecret: os.Getenv("SERVIDORA_OIDC_CLIENT_SECRET"),
		Name:         os.Getenv("SERVIDORA_OIDC_NAME"),
	}
	switch os.Getenv("SERVIDORA_OIDC_SIGN_OUT") {
	case "", "false":
	case "true":
		c.SignOut = true
	default:
		return c, errors.New("SERVIDORA_OIDC_SIGN_OUT must be true or false")
	}
	return c, nil
}

func sender(site string) (*mail.Sender, error) {
	return mail.New(mail.Config{
		Addr:     os.Getenv("SERVIDORA_SMTP_ADDR"),
		From:     os.Getenv("SERVIDORA_SMTP_FROM"),
		Username: os.Getenv("SERVIDORA_SMTP_USERNAME"),
		Password: os.Getenv("SERVIDORA_SMTP_PASSWORD"),
		TLS:      os.Getenv("SERVIDORA_SMTP_TLS"),
		OAuth: mail.OAuth{
			TokenURL:     os.Getenv("SERVIDORA_SMTP_OAUTH_TOKEN_URL"),
			ClientID:     os.Getenv("SERVIDORA_SMTP_OAUTH_CLIENT_ID"),
			ClientSecret: os.Getenv("SERVIDORA_SMTP_OAUTH_CLIENT_SECRET"),
			Scopes:       strings.Fields(os.Getenv("SERVIDORA_SMTP_OAUTH_SCOPES")),
			RefreshToken: os.Getenv("SERVIDORA_SMTP_OAUTH_REFRESH_TOKEN"),
		},
	}, site)
}

func knowledge() (sophidora.Config, error) {
	return (sophidora.Config{
		URL:          os.Getenv("SERVIDORA_SOPHIDORA_URL"),
		Token:        os.Getenv("SERVIDORA_SOPHIDORA_TOKEN"),
		Email:        os.Getenv("SERVIDORA_SOPHIDORA_EMAIL"),
		DefaultSpace: os.Getenv("SERVIDORA_SOPHIDORA_SPACE"),
	}).Validate()
}

func portalBranding() (portal.Branding, error) {
	return portal.Branding{
		Name:         os.Getenv("SERVIDORA_PORTAL_NAME"),
		Logo:         os.Getenv("SERVIDORA_PORTAL_LOGO"),
		Color:        os.Getenv("SERVIDORA_PORTAL_COLOR"),
		KnowledgeURL: os.Getenv("SERVIDORA_KNOWLEDGE_URL"),
	}.Validate()
}

// run serves until ctx is cancelled, then lets open requests finish. It calls
// ready with the site's address once requests are accepted.
func run(ctx context.Context, ready func(address string)) error {
	site, err := siteURL()
	if err != nil {
		return err
	}
	if unencrypted(site) {
		slog.Warn("SERVIDORA_URL has no HTTPS, so others on the way can read passwords")
	}
	emails, err := sender(site)
	if err != nil {
		return err
	}
	oidc, err := provider()
	if err != nil {
		return err
	}
	networks, err := proxies()
	if err != nil {
		return err
	}
	wiki, err := knowledge()
	if err != nil {
		return err
	}
	gidoraNetworks, err := gidora.ReadNetworks(os.Getenv("SERVIDORA_GIDORA_NETWORKS"))
	if err != nil {
		return fmt.Errorf("SERVIDORA_GIDORA_NETWORKS: %w", err)
	}
	branding, err := portalBranding()
	if err != nil {
		return err
	}
	addr := os.Getenv("SERVIDORA_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	defer func() { _ = ln.Close() }()
	db, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	config := server.Config{App: web.Dist(), DB: db, URL: site, OIDC: oidc, Proxies: networks, GidoraNetworks: gidoraNetworks, Email: emails != nil, Sophidora: wiki, Portal: branding}
	if emails != nil {
		config.SMTPFrom, config.SMTPServer = emails.Address(), emails.Server()
	}
	handler, err := server.New(config)
	if err != nil {
		return err
	}
	// Builds indexes that a change to the tables couldn't. The site works without them.
	working, stop := context.WithCancel(ctx)
	var work sync.WaitGroup
	defer func() { stop(); work.Wait() }() // before the database closes
	work.Go(func() {
		every := time.NewTicker(time.Minute)
		defer every.Stop()
		for {
			if err := (&tables.Service{DB: db}).AddIndexes(working); err != nil && working.Err() == nil {
				slog.Error("add indexes", "error", err)
			}
			select {
			case <-working.Done():
				return
			case <-every.C:
			}
		}
	})
	work.Go(func() { server.Work(working, config) })
	if emails != nil {
		work.Go(func() { approvals.Deliver(working, db, emails, site) })
		work.Go(func() { inbound.Deliver(working, db, emails, site) })
	}
	work.Go(func() { (&sla.Service{DB: db, Tables: &tables.Service{DB: db}}).Run(working) })
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	address := "http://" + ln.Addr().String()
	slog.Info("servidora is ready", "address", address, "version", version)
	ready(address)

	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	select {
	case err := <-failed:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil {
		return fmt.Errorf("shut down: %w", err)
	}
	return nil
}

// parse refuses words that no flag takes, such as a password by mistake.
func parse(flags *flag.FlagSet, args []string) error {
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("%s takes only the options that `servidora help` shows", flags.Name())
	}
	return nil
}

// addUser adds an account. Until there are pages for it, this is also how the
// first administrator is made.
func addUser(ctx context.Context, args []string, in *os.File, out io.Writer) error {
	var u auth.User
	flags := flag.NewFlagSet("add-user", flag.ContinueOnError)
	flags.StringVar(&u.Email, "email", "", "email address, used to sign in")
	flags.StringVar(&u.Name, "name", "", "name that other people see")
	flags.BoolVar(&u.Administrator, "admin", false, "may see and change everything")
	none := flags.Bool("no-password", false, "only for single sign-on")
	if err := parse(flags, args); err != nil {
		return err
	}
	password := ""
	if !*none {
		var err error
		if password, err = readPassword(in, out); err != nil {
			return fmt.Errorf("read the password: %w", err)
		}
		if password == "" {
			return errors.New("the password is empty: use -no-password for someone who only uses single sign-on")
		}
	}
	db, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	id, err := auth.AddUser(ctx, db, u, password)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Added %s with ID %s\n", u.Email, id)
	return err
}

func setPassword(ctx context.Context, args []string, in *os.File, out io.Writer) error {
	flags := flag.NewFlagSet("set-password", flag.ContinueOnError)
	email := flags.String("email", "", "email address of the account")
	if err := parse(flags, args); err != nil {
		return err
	}
	password, err := readPassword(in, out)
	if err != nil {
		return fmt.Errorf("read the password: %w", err)
	}
	db, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := auth.SetPassword(ctx, db, *email, password); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, "The password was changed. The person is signed out everywhere, and their API tokens no longer work.")
	return err
}

func testEmail(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("test-email", flag.ContinueOnError)
	to := flags.String("to", "", "address to send to")
	if err := parse(flags, args); err != nil {
		return err
	}
	if a, err := netmail.ParseAddress(*to); err != nil || a.Address != *to {
		return errors.New("-to must be an email address")
	}
	site, err := siteURL()
	if err != nil {
		return err
	}
	s, err := sender(site)
	if err != nil {
		return err
	}
	if s == nil {
		return errors.New("set SERVIDORA_SMTP_ADDR and SERVIDORA_SMTP_FROM to send email")
	}
	if err := s.Send(ctx, mail.Message{To: *to, Text: mail.Phrase{Key: "email.test"}, Link: site, Button: mail.Phrase{Key: "email.open"}}); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, "The mail server took the message.")
	return err
}

func ingestEmail(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	flags := flag.NewFlagSet("ingest-email", flag.ContinueOnError)
	if err := parse(flags, args); err != nil {
		return err
	}
	site, err := siteURL()
	if err != nil {
		return err
	}
	emails, err := sender(site)
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(in, inbound.MaxRawEmailBytes+1))
	if err != nil {
		return fmt.Errorf("read email: %w", err)
	}
	if len(raw) > inbound.MaxRawEmailBytes {
		return errors.New("email message exceeds maximum allowed size")
	}
	db, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	config := server.Config{DB: db, URL: site, Email: emails != nil}
	if emails != nil {
		config.SMTPFrom, config.SMTPServer = emails.Address(), emails.Server()
	}
	res, err := server.Ingest(ctx, config, raw)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "%s %s\n", res.Action, strings.TrimSpace(res.Number+" "+res.Reason))
	return err
}

// readPassword asks at a terminal without showing the password. Otherwise it
// reads one line.
func readPassword(in *os.File, out io.Writer) (string, error) {
	return readSecret(in, out, "Password (at least 12 characters): ")
}

func readSecret(in *os.File, out io.Writer, prompt string) (string, error) {
	if fd := int(in.Fd()); term.IsTerminal(fd) {
		_, _ = fmt.Fprint(out, prompt)
		password, err := term.ReadPassword(fd)
		_, _ = fmt.Fprintln(out)
		return string(password), err
	}
	line, err := bufio.NewReader(in).ReadString('\n')
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return strings.TrimRight(line, "\r\n"), err
}
