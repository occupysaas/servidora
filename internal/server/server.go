// Package server is Servidora's HTTP surface: the health check, the API and the
// web app.
package server

import (
	"context"
	"io/fs"
	"net/http"
	"net/netip"
	"path"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/approvals"
	"github.com/occupysaas/servidora/internal/auth"
	items "github.com/occupysaas/servidora/internal/catalog"
	"github.com/occupysaas/servidora/internal/changes"
	"github.com/occupysaas/servidora/internal/cmdb"
	"github.com/occupysaas/servidora/internal/compat"
	"github.com/occupysaas/servidora/internal/flows"
	"github.com/occupysaas/servidora/internal/gidora"
	"github.com/occupysaas/servidora/internal/history"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/imports"
	"github.com/occupysaas/servidora/internal/inbound"
	"github.com/occupysaas/servidora/internal/journal"
	"github.com/occupysaas/servidora/internal/portal"
	"github.com/occupysaas/servidora/internal/problems"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/reports"
	"github.com/occupysaas/servidora/internal/requests"
	"github.com/occupysaas/servidora/internal/sla"
	"github.com/occupysaas/servidora/internal/sophidora"
	"github.com/occupysaas/servidora/internal/tables"
)

// Config is what the server needs.
type Config struct {
	// Email says whether emails can be sent.
	Email bool
	// SMTPFrom is the address that emails come from, and SMTPServer sends them.
	SMTPFrom, SMTPServer string
	// App holds the built web app, with index.html at its root.
	App fs.FS
	DB  *pgxpool.Pool
	// URL is the site's public address without a final slash. If it's empty,
	// links use the address of each request.
	URL  string
	OIDC auth.OIDCConfig
	// Proxies are the networks of proxies whose X-Forwarded-For is true.
	Proxies []netip.Prefix
	// Sophidora configures optional Sophidora wiki integration.
	Sophidora sophidora.Config
	// SophidoraClient overrides the HTTP client created from Sophidora, for tests.
	SophidoraClient sophidora.API
	// GidoraNetworks are extra private networks allowed for outbound Gidora calls.
	GidoraNetworks gidora.Networks
	// Now overrides the clock for service level target calculations in tests.
	Now func() time.Time
	// Portal holds optional branding and external knowledge link for the
	// self-service portal.
	Portal portal.Branding
}

// New returns the handler for the whole site.
func New(c Config) (http.Handler, error) {
	// Browsers send the session cookie by themselves, so another site must not
	// be able to make them change anything here.
	crossOrigin := http.NewCrossOriginProtection()
	if c.URL != "" {
		if err := crossOrigin.AddTrustedOrigin(c.URL); err != nil {
			return nil, err
		}
	}
	crossOrigin.SetDenyHandler(httpapi.Handle(func(http.ResponseWriter, *http.Request) error {
		return httpapi.Fail(http.StatusForbidden, "Requests from another site are not allowed.")
	}))
	branding, err := c.Portal.Validate()
	if err != nil {
		return nil, err
	}
	c.Portal = branding
	mux, err := routes(c)
	if err != nil {
		return nil, err
	}
	return secureHeaders(inTime(crossOrigin.Handler(mux), grace), strings.HasPrefix(c.URL, "https://")), nil
}

// parts are the services that a change of a record goes through.
type parts struct {
	accounts  *auth.Service
	catalog   *tables.Service
	data      *records.Service
	answers   *approvals.Service
	asked     *requests.Service
	planned   *changes.Service
	tracked   *problems.Service
	targets   *sla.Service
	workflows *flows.Service
	emails    *inbound.Service
}

// connect makes them and tells each what the others need to know.
func connect(c Config) parts {
	accounts := &auth.Service{DB: c.DB, Proxies: c.Proxies, Origin: func(r *http.Request) string {
		if c.URL != "" {
			return c.URL
		}
		return "http://" + r.Host
	}}
	catalog := &tables.Service{DB: c.DB, CheckCondition: records.CheckCondition, CheckValue: records.CheckValue}
	answers := &approvals.Service{Tables: catalog, Auth: accounts, Email: c.Email}
	asked := &requests.Service{Tables: catalog, Auth: accounts, Approvals: answers}
	planned := &changes.Service{Tables: catalog, Auth: accounts, Approvals: answers}
	tracked := &problems.Service{Tables: catalog, Auth: accounts}
	targets := &sla.Service{DB: c.DB, Tables: catalog, Auth: accounts, Now: c.Now}
	workflows := &flows.Service{Tables: catalog, Auth: accounts, Approvals: answers}
	answers.Settled = func(ctx context.Context, tx pgx.Tx, c *tables.Catalog, task string, approved bool, p access.Person) error {
		if err := asked.Settled(ctx, tx, c, task, approved, p); err != nil {
			return err
		}
		return planned.Settled(ctx, tx, c, task, approved, p)
	}
	answers.Describe = func(ctx context.Context, tx pgx.Tx, c *tables.Catalog, task, round string) (approvals.Subject, error) {
		about, err := asked.Describe(ctx, tx, task)
		if err != nil {
			return about, err
		}
		if err := changes.Describe(ctx, tx, c, task, &about); err != nil {
			return about, err
		}
		return about, workflows.Describe(ctx, tx, round, &about)
	}
	data := &records.Service{Tables: catalog, Auth: accounts, Changed: map[string]func(context.Context, pgx.Tx, *tables.Catalog, string, []string, bool, access.Person) error{
		"task": func(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, fields []string, isNew bool, p access.Person) error {
			if err := asked.Changed(ctx, tx, c, id, fields, isNew, p); err != nil {
				return err
			}
			if err := planned.Changed(ctx, tx, c, id, fields, isNew, p); err != nil {
				return err
			}
			return tracked.Changed(ctx, tx, c, id, fields, isNew, p)
		},
		"sysapproval_approver": answers.Changed,
		"task_sla":             targets.TaskSLAChanged,
	}}
	emails := &inbound.Service{DB: c.DB, Tables: catalog, Auth: accounts, Records: data, SiteURL: c.URL, SMTPFrom: c.SMTPFrom, SMTPServer: c.SMTPServer}
	workflows.Records = data
	answers.FlowSettled = workflows.Settled
	catalog.Gone = workflows.Gone
	catalog.After = func(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string, fields []string, isNew bool, who any) error {
		p := who.(access.Person)
		if t.Chain()[0].Name == "task" {
			if err := targets.Evaluate(ctx, tx, c, id, p); err != nil {
				return err
			}
		}
		if err := emails.After(ctx, tx, c, t, id, fields, isNew, p); err != nil {
			return err
		}
		return workflows.AfterChange(ctx, tx, c, t, id, isNew, p)
	}
	return parts{accounts, catalog, data, answers, asked, planned, tracked, targets, workflows, emails}
}

// Work goes on with waiting flows until ctx ends. Several servers can do it.
func Work(ctx context.Context, c Config) {
	connect(c).workflows.Run(ctx)
}

// Ingest takes a message that came by email, like the web address for it.
func Ingest(ctx context.Context, c Config, raw []byte) (inbound.Result, error) {
	return connect(c).emails.Ingest(ctx, raw)
}

func routes(c Config) (*http.ServeMux, error) {
	mux := http.NewServeMux()
	// Also asks the database, so that a proxy sends nobody to a server without one.
	mux.HandleFunc("GET /healthz", httpapi.Handle(func(w http.ResponseWriter, r *http.Request) error {
		if err := c.DB.Ping(r.Context()); err != nil {
			return httpapi.Fail(http.StatusServiceUnavailable, "The database can't be reached.")
		}
		httpapi.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return nil
	}))
	in := connect(c)
	accounts, catalog, data := in.accounts, in.catalog, in.data
	accounts.Routes(mux)
	if err := accounts.OIDCRoutes(mux, c.URL, c.OIDC); err != nil {
		return nil, err
	}
	catalog.Routes(mux, accounts)
	compatible := &compat.Service{DB: c.DB, Tables: catalog, Auth: accounts, Records: data, Requests: in.asked}
	data.Routes(mux, compatible.NowRoutes)
	compatible.ServiceCatalogRoutes(mux)
	data.AppRoutes(mux)
	(&journal.Service{DB: c.DB, Tables: catalog, Auth: accounts}).Routes(mux)
	(&items.Service{Tables: catalog, Auth: accounts}).Routes(mux)
	in.asked.Routes(mux)
	in.answers.Routes(mux)
	in.planned.Routes(mux)
	in.targets.Routes(mux)
	in.workflows.Routes(mux)
	in.tracked.Routes(mux)
	in.emails.Routes(mux)
	(&reports.Service{DB: c.DB, Tables: catalog, Auth: accounts, Now: c.Now}).Routes(mux)
	history.Routes(mux, accounts, c.DB)
	(&cmdb.Service{DB: c.DB, Tables: catalog, Auth: accounts}).Routes(mux)
	(&imports.Service{Tables: catalog, Auth: accounts, Records: data}).Routes(mux)
	wikiClient := c.SophidoraClient
	wikiCfg := c.Sophidora
	if wikiClient == nil && wikiCfg.Configured() {
		var err error
		wikiCfg, err = wikiCfg.Validate()
		if err != nil {
			return nil, err
		}
		wikiClient, err = sophidora.NewClient(wikiCfg)
		if err != nil {
			return nil, err
		}
	}
	(&sophidora.Service{
		DB:           c.DB,
		Tables:       catalog,
		Auth:         accounts,
		Client:       wikiClient,
		BaseURL:      strings.TrimSuffix(strings.TrimSpace(wikiCfg.URL), "/"),
		DefaultSpace: strings.TrimSpace(wikiCfg.DefaultSpace),
		Origin:       accounts.Origin,
	}).Routes(mux)
	(&gidora.Service{DB: c.DB, Tables: catalog, Auth: accounts, URL: c.URL, Networks: c.GidoraNetworks}).Routes(mux)
	(&portal.Service{DB: c.DB, Tables: catalog, Auth: accounts, Records: data, Approvals: in.answers, Branding: c.Portal}).Routes(mux)
	// API paths never fall back to the web app: a program that asks for a
	// missing operation must not get a page with status 200.
	mux.HandleFunc("/api/", httpapi.Handle(func(http.ResponseWriter, *http.Request) error {
		return httpapi.Fail(http.StatusNotFound, "There is nothing at this address.")
	}))
	mux.Handle("/", webApp(c.App))
	return mux, nil
}

// webApp serves the built files. Any other path gets index.html, because the
// web app does its own routing.
func webApp(app fs.FS) http.Handler {
	files := http.FileServerFS(app)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if info, err := fs.Stat(app, name); err == nil && !info.IsDir() && name != "index.html" {
			if strings.HasPrefix(name, "assets/") {
				// Vite puts a content hash in these names.
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			files.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(name, "assets/") {
			http.NotFound(w, r)
			return
		}
		index, err := fs.ReadFile(app, "index.html")
		if err != nil {
			http.Error(w, "The web app has not been built. Run `npm run build` in web/ and build the server again.", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	})
}

// secureHeaders limits what a page can load and who can use it. https is for a
// site with such an address: browsers then never go there without it.
func secureHeaders(next http.Handler, https bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'; object-src 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), geolocation=(), microphone=(), payment=(), usb=()")
		if https {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}
