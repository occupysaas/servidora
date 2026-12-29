// Package sophidora links Servidora incidents with Sophidora wiki articles.
package sophidora

import (
	"errors"
	"net/mail"
	"net/netip"
	"net/url"
	"strings"
)

// Config holds the optional connection settings for a Sophidora instance.
// When URL is empty, Servidora runs without Sophidora integration.
type Config struct {
	// URL is the Sophidora base address without a path or trailing slash,
	// such as https://wiki.example.com.
	URL string
	// Token is a Sophidora API token. Required whenever URL is set.
	Token string
	// Email is optional. When set, Servidora authenticates with HTTP Basic
	// Auth (email and token); otherwise it sends a Bearer token.
	Email string
	// DefaultSpace is an optional Sophidora space key or ID used by default
	// when creating articles or prioritizing suggestions.
	DefaultSpace string
}

// Configured reports whether a Sophidora instance is configured.
func (c Config) Configured() bool {
	return strings.TrimSpace(c.URL) != ""
}

// Validate checks and normalizes c. Incomplete or unsafe settings return an
// error that names the setting to fix without revealing any secret.
func (c Config) Validate() (Config, error) {
	out := Config{
		URL:          strings.TrimSuffix(strings.TrimSpace(c.URL), "/"),
		Token:        strings.TrimSpace(c.Token),
		Email:        strings.TrimSpace(c.Email),
		DefaultSpace: strings.TrimSpace(c.DefaultSpace),
	}
	if out.URL == "" {
		if out.Token != "" || out.Email != "" || out.DefaultSpace != "" {
			return Config{}, errors.New("set SERVIDORA_SOPHIDORA_URL when other SERVIDORA_SOPHIDORA settings are used")
		}
		return Config{}, nil
	}
	u, err := url.Parse(out.URL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || out.URL != u.Scheme+"://"+u.Host {
		return Config{}, errors.New("SERVIDORA_SOPHIDORA_URL must look like https://wiki.example.com, without a path")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopbackHost(u.Hostname())) {
		return Config{}, errors.New("SERVIDORA_SOPHIDORA_URL must use https, except on localhost")
	}
	if out.Token == "" {
		return Config{}, errors.New("set SERVIDORA_SOPHIDORA_TOKEN when SERVIDORA_SOPHIDORA_URL is set")
	}
	if strings.ContainsAny(out.Token, "\r\n") {
		return Config{}, errors.New("SERVIDORA_SOPHIDORA_TOKEN must not contain line breaks")
	}
	if out.Email != "" {
		a, err := mail.ParseAddress(out.Email)
		if err != nil || a.Address != out.Email {
			return Config{}, errors.New("SERVIDORA_SOPHIDORA_EMAIL must be an email address")
		}
	}
	return out, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Unmap().IsLoopback()
}
