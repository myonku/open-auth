// Package config validates the monolith's deployment configuration.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
	"open-auth/internal/config/secret"
)

// Settings is the validated deployment configuration.
type Settings struct {
	Version     int
	Environment string
	HTTP        struct {
		Listen         string
		TrustedProxies []string `toml:"trusted_proxies"`
	}
	OIDC struct {
		Issuer            string
		PlatformClientID  string `toml:"platform_client_id"`
		PlatformAudience  string `toml:"platform_audience"`
		PlatformRedirect  string `toml:"platform_redirect_uri"`
		SigningKeyringRef string `toml:"signing_keyring_ref"`
	}
	Database struct {
		DSNRef   string `toml:"dsn_ref"`
		MaxConns int    `toml:"max_connections"`
	}
	Mongo struct {
		URIRef   string `toml:"uri_ref"`
		Database string
	}
	SMTP struct {
		Endpoint     string
		Sender       string
		ActionOrigin string `toml:"public_action_origin"`
		AuthRef      string `toml:"auth_ref"`
		RequireTLS   bool   `toml:"require_tls"`
	}
	Secrets struct {
		FingerprintKeyringRef string `toml:"fingerprint_keyring_ref"`
		EnvelopeKeyRef        string `toml:"envelope_key_ref"`
	}
}

var (
	mongoDatabase = regexp.MustCompile("^[a-z0-9_-]{1,63}$")
)

// Load validates a configuration and its supported environment overrides.
// Secret references are checked syntactically, without reading their contents.
func Load(path string) (Settings, error) {
	var config Settings
	config.Database.MaxConns = 20
	config.SMTP.RequireTLS = true
	md, err := toml.DecodeFile(path, &config)
	if err != nil {
		// TOML parse errors can expose an excerpt of the original input.
		return Settings{}, errors.New("cannot read or parse TOML configuration")
	}
	if unknown := md.Undecoded(); len(unknown) != 0 {
		return Settings{}, fmt.Errorf("unknown configuration field: %s", unknown[0])
	}
	for key, field := range map[string]*string{
		"OPEN_AUTH_HTTP_LISTEN":                &config.HTTP.Listen,
		"OPEN_AUTH_OIDC_ISSUER":                &config.OIDC.Issuer,
		"OPEN_AUTH_OIDC_PLATFORM_REDIRECT_URI": &config.OIDC.PlatformRedirect,
		"OPEN_AUTH_MONGO_DATABASE":             &config.Mongo.Database,
		"OPEN_AUTH_SMTP_ENDPOINT":              &config.SMTP.Endpoint,
		"OPEN_AUTH_SMTP_PUBLIC_ACTION_ORIGIN":  &config.SMTP.ActionOrigin,
	} {
		if value, exists := os.LookupEnv(key); exists {
			*field = value
		}
	}
	if err := config.validate(); err != nil {
		return Settings{}, err
	}
	return config, nil
}

func (c Settings) validate() error {
	if c.Version != 1 {
		return errors.New("version must be 1")
	}
	if c.Environment != "development" && c.Environment != "test" && c.Environment != "production" {
		return errors.New("environment must be development, test, or production")
	}
	if !validAddress(c.HTTP.Listen) {
		return errors.New("http.listen must be an explicit host and TCP port")
	}
	for _, proxy := range c.HTTP.TrustedProxies {
		if _, err := TrustedProxy(proxy); err != nil {
			return err
		}
	}

	local := c.Environment != "production"
	issuer := publicURL(c.OIDC.Issuer, local)
	if issuer == nil {
		return errors.New("oidc.issuer must be an HTTPS URL (loopback HTTP allowed outside production)")
	}
	redirect := publicURL(c.OIDC.PlatformRedirect, local)
	if redirect == nil || redirect.Scheme != issuer.Scheme || redirect.Host != issuer.Host || redirect.Path == "" || redirect.Path == "/" {
		return errors.New("oidc.platform_redirect_uri must specify a callback path on the issuer origin")
	}
	if strings.TrimSpace(c.OIDC.PlatformClientID) == "" || strings.TrimSpace(c.OIDC.PlatformAudience) == "" {
		return errors.New("oidc.platform_client_id and oidc.platform_audience are required")
	}
	if c.Database.MaxConns < 1 {
		return errors.New("database.max_connections must be positive")
	}
	if !mongoDatabase.MatchString(c.Mongo.Database) || c.Mongo.Database == "admin" || c.Mongo.Database == "local" || c.Mongo.Database == "config" {
		return errors.New("mongo.database must be a non-system database name of 1–63 lowercase ASCII letters, digits, underscores or hyphens")
	}
	action := publicURL(c.SMTP.ActionOrigin, local)
	if action == nil || action.Scheme != issuer.Scheme || action.Host != issuer.Host || action.Path != "" {
		return errors.New("smtp.public_action_origin must match the issuer origin, without a path")
	}
	if !validAddress(c.SMTP.Endpoint) || strings.TrimSpace(c.SMTP.Sender) == "" || strings.ContainsAny(c.SMTP.Sender, "\r\n") {
		return errors.New("smtp.endpoint and smtp.sender are required")
	}
	if !local && !c.SMTP.RequireTLS {
		return errors.New("smtp.require_tls must be enabled in production")
	}
	for _, ref := range []struct{ field, value string }{
		{"database.dsn_ref", c.Database.DSNRef},
		{"mongo.uri_ref", c.Mongo.URIRef},
		{"oidc.signing_keyring_ref", c.OIDC.SigningKeyringRef},
		{"secrets.fingerprint_keyring_ref", c.Secrets.FingerprintKeyringRef},
		{"secrets.envelope_key_ref", c.Secrets.EnvelopeKeyRef},
		{"smtp.auth_ref", c.SMTP.AuthRef},
	} {
		if ref.field == "smtp.auth_ref" && ref.value == "" {
			continue // SMTP relays may authorize senders by transport configuration.
		}
		if !secret.ValidReference(ref.value) {
			return fmt.Errorf("%s must reference an env:NAME or an absolute file path", ref.field)
		}
	}
	return nil
}

func TrustedProxy(value string) (netip.Prefix, error) {
	prefix, err := netip.ParsePrefix(value)
	if err != nil {
		return prefix, errors.New("http.trusted_proxies must contain CIDR addresses")
	}
	if prefix.Addr().Is4In6() && prefix.Bits() >= 96 {
		prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
	}
	if prefix.Bits() == 0 {
		return netip.Prefix{}, errors.New("http.trusted_proxies must specify a restricted network")
	}
	return prefix.Masked(), nil
}

func validAddress(value string) bool {
	host, port, err := net.SplitHostPort(value)
	number, portErr := strconv.Atoi(port)
	return err == nil && host != "" && portErr == nil && number > 0 && number <= 65535
}

const LaunchParameter = "open_auth_launch"

// LaunchURL validates an administrator-configured browser destination.
func LaunchURL(value string, allowLoopback bool) *url.URL {
	if len(value) > 2048 || strings.ContainsAny(value, "\\\t\r\n#") {
		return nil
	}
	u, err := url.Parse(value)
	if err != nil {
		return nil
	}
	params, err := url.ParseQuery(u.RawQuery)
	if err != nil || params.Has(LaunchParameter) {
		return nil
	}
	originAndPath := *u
	originAndPath.RawQuery, originAndPath.ForceQuery = "", false
	if publicURL(originAndPath.String(), allowLoopback) == nil {
		return nil
	}
	return u
}

func publicURL(value string, allowLoopback bool) *url.URL {
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || strings.Contains(value, "#") {
		return nil
	}
	if u.Port() != "" && !validAddress(u.Host) {
		return nil
	}
	if u.Scheme == "https" {
		return u
	}
	ip := net.ParseIP(u.Hostname())
	if allowLoopback && u.Scheme == "http" && (u.Hostname() == "localhost" || (ip != nil && ip.IsLoopback())) {
		return u
	}
	return nil
}
