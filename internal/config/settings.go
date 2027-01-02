// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package config

import (
	"log/slog"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/explain"
	"github.com/pisati-platform/pisati/internal/mailkit"
)

// layer is what one source gives, still as text: each file decodes
// strictly into one, and the environment is read into another. A nil
// field is a setting the source leaves alone. Only the settings table
// reaches these fields, and a test holds their tags to its keys.
type layer struct {
	Server    serverLayer    `toml:"server"`
	Storage   storageLayer   `toml:"storage"`
	Log       logLayer       `toml:"log"`
	Telemetry telemetryLayer `toml:"telemetry"`
	Keys      keysLayer      `toml:"keys"`
	Setup     setupLayer     `toml:"setup"`
	OIDC      oidcLayer      `toml:"oidc"`
	SMTP      smtpLayer      `toml:"smtp"`
	Gopher    gopherLayer    `toml:"gopher"`
	Auth      authLayer      `toml:"auth"`
	Site      siteLayer      `toml:"site"`
	Dev       devLayer       `toml:"dev"`
}

type serverLayer struct {
	BaseURL        *string   `toml:"base_url"`
	Listen         *string   `toml:"listen"`
	InternalListen *string   `toml:"internal_listen"`
	TrustedProxies *[]string `toml:"trusted_proxies"`
	HSTS           *string   `toml:"hsts"`
}

type storageLayer struct {
	StateDir *string `toml:"state_dir"`
}

type logLayer struct {
	Level  *string `toml:"level"`
	Format *string `toml:"format"`
}

type telemetryLayer struct {
	OTLPEndpoint *string `toml:"otlp_endpoint"`
	Pprof        *string `toml:"pprof"`
}

type keysLayer struct {
	MainKey     *string `toml:"main_key"`
	MainKeyFile *string `toml:"main_key_file"`
}

type setupLayer struct {
	Token     *string `toml:"token"`
	TokenFile *string `toml:"token_file"`
}

type oidcLayer struct {
	Issuer           *string   `toml:"issuer"`
	ClientID         *string   `toml:"client_id"`
	ClientSecret     *string   `toml:"client_secret"`
	ClientSecretFile *string   `toml:"client_secret_file"`
	Scopes           *[]string `toml:"scopes"`
	Name             *string   `toml:"name"`
	MFAAMR           *[]string `toml:"mfa_amr"`
	MFAACR           *[]string `toml:"mfa_acr"`
}

type smtpLayer struct {
	Host         *string `toml:"host"`
	Port         *string `toml:"port"`
	Security     *string `toml:"security"`
	Username     *string `toml:"username"`
	Password     *string `toml:"password"`
	PasswordFile *string `toml:"password_file"`
	Sender       *string `toml:"sender"`
	Rate         *string `toml:"rate"`
	CAFile       *string `toml:"ca_file"`
}

type gopherLayer struct {
	Listen  *string `toml:"listen"`
	Host    *string `toml:"host"`
	Port    *string `toml:"port"`
	Contact *string `toml:"contact"`
}

type authLayer struct {
	PasswordSignIn *string `toml:"password_sign_in"`
}

type siteLayer struct {
	Mode *string `toml:"mode"`
}

type devLayer struct {
	ViteURL      *string `toml:"vite_url"`
	ViteCertFile *string `toml:"vite_cert_file"`
	ViteKeyFile  *string `toml:"vite_key_file"`
}

// setting is one row of the settings table.
type setting struct {
	// key is the TOML key, section.name. The variable is envName(key).
	key string
	// value is what the setting takes, as what follows "Set it to" in a
	// message that says it is missing.
	value string
	// absent is what build does when no source gives the setting, and
	// def the default, spelt as a source would give it, that it applies
	// when absent is applyDefault. A refused setting has neither.
	absent whenAbsent
	def    string
	kind   kind
}

// env returns the variable that sets s.
func (s setting) env() string {
	return envName(s.key)
}

// label names s in an error, by its TOML key and its variable.
func (s setting) label() string {
	return s.key + " (" + s.env() + ")"
}

// whenAbsent is what build does with a setting no source gives.
type whenAbsent uint8

const (
	// applyDefault applies the setting's default.
	applyDefault whenAbsent = iota
	// reportMissing reports the setting missing, as it has no default.
	// A source giving it empty counts as not giving it.
	reportMissing
	// leaveToRules leaves the setting's field to a rule Load applies
	// after the table.
	leaveToRules
)

// kind is what a setting's value is, and where it goes.
//
//sumtype:decl
type kind interface {
	isKind()
}

// text is a setting whose value is one string: field reaches it in a
// layer, and apply checks it and stores it in a Config.
type text struct {
	field func(*layer) **string
	apply func(*Config, string) error
}

// list is a setting whose value is a list of strings: an array in TOML,
// and comma-separated in a variable. apply returns one error for each
// item it refuses.
type list struct {
	field func(*layer) **[]string
	apply func(*Config, []string) []error
}

// refused is a setting known only to be refused: a secret given in
// place, where the setting instead should name the file that holds it.
// Its value is never read.
type refused struct {
	field   func(*layer) **string
	instead string
	// said is what the refusal says, when it is not the usual: it never
	// shows the value.
	said string
}

func (text) isKind()    {}
func (list) isKind()    {}
func (refused) isKind() {}

// settings is the settings table: every setting Pisati knows, in the
// order of the layer's fields. Decoding files, reading the environment,
// UnknownEnv and build all go by it. dev.vite_url comes after
// server.base_url, as its rule reads the base URL build has stored.
func settings() []setting {
	hsts := oneOf(HSTSScope.String, HSTSHostOnly, HSTSIncludeSubdomains, HSTSPreload)
	hsts.fix = "Set server.hsts to include-subdomains (the default), host-only or preload. include-subdomains " +
		"also covers every name under the site's host; use host-only only if one of those names serves plain http"
	levels := oneOf(levelName, slog.LevelDebug, slog.LevelInfo, slog.LevelWarn, slog.LevelError)
	formats := oneOf(LogFormat.String, LogJSON, LogText)
	switches := oneOf(Switch.String, Off, On)
	securities := oneOf(Security.String, SecurityTLS, SecurityStartTLS)
	passwords := oneOf(PasswordSignIn.String, PasswordSignInOn, PasswordSignInOff, PasswordSignInOffPasskeysOnly)
	fullPath := `a full path, which starts with "/"`
	return []setting{
		{
			key:    "server.base_url",
			value:  "the address the blog is served at: " + strings.TrimPrefix(baseURLFix, "Set it to "),
			absent: reportMissing,
			kind: text{
				field: func(l *layer) **string { return &l.Server.BaseURL },
				apply: into(ParseBaseURL, func(c *Config) *BaseURL { return &c.Server.BaseURL }),
			},
		},
		{
			key:   "server.listen",
			value: strings.TrimPrefix(listenFix, "Set it to "),
			def:   ":8080",
			kind: text{
				field: func(l *layer) **string { return &l.Server.Listen },
				apply: into(ParseListenAddr, func(c *Config) *ListenAddr { return &c.Server.Listen }),
			},
		},
		{
			key:   "server.internal_listen",
			value: strings.TrimPrefix(listenFix, "Set it to "),
			def:   "127.0.0.1:8081",
			kind: text{
				field: func(l *layer) **string { return &l.Server.InternalListen },
				apply: into(ParseListenAddr, func(c *Config) *ListenAddr { return &c.Server.InternalListen }),
			},
		},
		{
			key: "server.trusted_proxies",
			value: "IP addresses, such as 192.0.2.1, and ranges in CIDR form, such as 192.0.2.0/24: a list in " +
				"square brackets in a file, or separated by commas in the variable",
			def: "",
			kind: list{
				field: func(l *layer) **[]string { return &l.Server.TrustedProxies },
				apply: applyTrustedProxies,
			},
		},
		{
			key:   "server.hsts",
			value: "one of " + hsts.spelling(),
			def:   HSTSIncludeSubdomains.String(),
			kind: text{
				field: func(l *layer) **string { return &l.Server.HSTS },
				apply: into(hsts.parse, func(c *Config) *HSTSScope { return &c.Server.HSTS }),
			},
		},
		{
			key:   "storage.state_dir",
			value: fullPath,
			def:   defaultStateDir,
			kind: text{
				field: func(l *layer) **string { return &l.Storage.StateDir },
				apply: into(ParseStateDir, func(c *Config) *StateDir { return &c.Storage.StateDir }),
			},
		},
		{
			key:   "log.level",
			value: "one of " + levels.spelling(),
			def:   levelName(slog.LevelInfo),
			kind: text{
				field: func(l *layer) **string { return &l.Log.Level },
				apply: into(levels.parse, func(c *Config) *slog.Level { return &c.Log.Level }),
			},
		},
		{
			key:   "log.format",
			value: "one of " + formats.spelling(),
			def:   LogJSON.String(),
			kind: text{
				field: func(l *layer) **string { return &l.Log.Format },
				apply: into(formats.parse, func(c *Config) *LogFormat { return &c.Log.Format }),
			},
		},
		{
			key: "telemetry.otlp_endpoint",
			value: "the URL of an OpenTelemetry collector, which starts with https:// or http://; or nothing, to send " +
				"no traces",
			def: "",
			kind: text{
				field: func(l *layer) **string { return &l.Telemetry.OTLPEndpoint },
				apply: into(ParseOptionalURL, func(c *Config) *OptionalURL { return &c.Telemetry.OTLPEndpoint }),
			},
		},
		{
			key:   "telemetry.pprof",
			value: "one of " + switches.spelling(),
			def:   Off.String(),
			kind: text{
				field: func(l *layer) **string { return &l.Telemetry.Pprof },
				apply: into(switches.parse, func(c *Config) *Switch { return &c.Telemetry.Pprof }),
			},
		},
		{
			key: "keys.main_key",
			value: "nothing: Pisati never takes the main key itself as a setting. Set keys.main_key_file to the " +
				"full path of the file that holds it",
			kind: refused{
				field:   func(l *layer) **string { return &l.Keys.MainKey },
				instead: "keys.main_key_file",
			},
		},
		{
			// With none, Load looks for the credential, then falls back
			// to Generated.
			key:    "keys.main_key_file",
			value:  "the full path of the file that holds the main key",
			absent: leaveToRules,
			kind: text{
				field: func(l *layer) **string { return &l.Keys.MainKeyFile },
				apply: into(fileSource, func(c *Config) *SecretSource { return &c.Keys.MainKey }),
			},
		},
		{
			key: "setup.token",
			value: "nothing: Pisati never takes the setup token itself as a setting. Set setup.token_file to the " +
				"full path of the file that holds it",
			kind: refused{
				field:   func(l *layer) **string { return &l.Setup.Token },
				instead: "setup.token_file",
			},
		},
		{
			// With none, Load looks for the credential, and finds none
			// without it.
			key:    "setup.token_file",
			value:  "the full path of the file that holds the setup token",
			absent: leaveToRules,
			kind: text{
				field: func(l *layer) **string { return &l.Setup.TokenFile },
				apply: into(fileSource, func(c *Config) *SecretSource { return &c.Setup.Token }),
			},
		},
		{
			key: "oidc.issuer",
			value: "the OpenID Connect provider's issuer URL, exactly as its discovery document writes it: an https " +
				"URL, or an http URL on localhost, 127.0.0.1 or [::1]; or nothing, for no provider",
			def: "",
			kind: text{
				field: func(l *layer) **string { return &l.OIDC.Issuer },
				apply: into(ParseOptionalIssuer, func(c *Config) *OptionalIssuer { return &c.OIDC.Issuer }),
			},
		},
		{
			// Required with an issuer, which Load checks.
			key:    "oidc.client_id",
			value:  "the client ID the provider gave Pisati",
			absent: leaveToRules,
			kind: text{
				field: func(l *layer) **string { return &l.OIDC.ClientID },
				apply: into(parseClientID, func(c *Config) *string { return &c.OIDC.ClientID }),
			},
		},
		{
			key: "oidc.client_secret",
			value: "nothing: Pisati never takes the client secret itself as a setting. Set oidc.client_secret_file " +
				"to the full path of the file that holds it",
			kind: refused{
				field:   func(l *layer) **string { return &l.OIDC.ClientSecret },
				instead: "oidc.client_secret_file",
			},
		},
		{
			// With none, Load looks for the credential; with neither, an
			// issuer has none, which Load refuses.
			key:    "oidc.client_secret_file",
			value:  "the full path of the file that holds the client secret the provider gave Pisati",
			absent: leaveToRules,
			kind: text{
				field: func(l *layer) **string { return &l.OIDC.ClientSecretFile },
				apply: into(fileSource, func(c *Config) *SecretSource { return &c.OIDC.ClientSecret }),
			},
		},
		{
			key: "oidc.scopes",
			value: "the scopes Pisati asks the provider for, such as openid and profile: a list in square brackets " +
				"in a file, or separated by commas in the variable",
			def: "openid,profile",
			kind: list{
				field: func(l *layer) **[]string { return &l.OIDC.Scopes },
				apply: applyTokens("a scope", func(c *Config) *[]string { return &c.OIDC.Scopes }),
			},
		},
		{
			// Required with an issuer, which Load checks.
			key:    "oidc.name",
			value:  "the provider's name, as the site's visitors know it, of 1 to 40 characters",
			absent: leaveToRules,
			kind: text{
				field: func(l *layer) **string { return &l.OIDC.Name },
				apply: into(parseProviderName, func(c *Config) *string { return &c.OIDC.Name }),
			},
		},
		{
			key: "oidc.mfa_amr",
			value: "the amr values that say the provider asked for a second factor, such as mfa: a list in square " +
				"brackets in a file, or separated by commas in the variable; none by default",
			def: "",
			kind: list{
				field: func(l *layer) **[]string { return &l.OIDC.MFAAMR },
				apply: applyTokens("an amr value", func(c *Config) *[]string { return &c.OIDC.MFAAMR }),
			},
		},
		{
			key: "oidc.mfa_acr",
			value: "the acr values that say the provider asked for a second factor: a list in square brackets in a " +
				"file, or separated by commas in the variable; none by default",
			def: "",
			kind: list{
				field: func(l *layer) **[]string { return &l.OIDC.MFAACR },
				apply: applyTokens("an acr value", func(c *Config) *[]string { return &c.OIDC.MFAACR }),
			},
		},
		{
			key: "smtp.host",
			value: "the mail relay's host name or IP address, with no scheme and no port; or nothing, for no mail, which " +
				"is the default",
			def: "",
			kind: text{
				field: func(l *layer) **string { return &l.SMTP.Host },
				apply: into(ParseSMTPHost, func(c *Config) *SMTPHost { return &c.SMTP.Host }),
			},
		},
		{
			// With none, Load gives the default of smtp.security.
			key:    "smtp.port",
			value:  "a port from 1 to 65535; 465 for tls and 587 for starttls by default",
			absent: leaveToRules,
			kind: text{
				field: func(l *layer) **string { return &l.SMTP.Port },
				apply: into(parseSMTPPort, func(c *Config) *int { return &c.SMTP.Port }),
			},
		},
		{
			key:   "smtp.security",
			value: "one of " + securities.spelling() + ": tls is implicit TLS, and starttls requires STARTTLS",
			def:   SecurityTLS.String(),
			kind: text{
				field: func(l *layer) **string { return &l.SMTP.Security },
				apply: into(securities.parse, func(c *Config) *Security { return &c.SMTP.Security }),
			},
		},
		{
			// Required with a host, which Load checks.
			key:    "smtp.username",
			value:  "the user name the relay asks for, of 1 to 256 characters of printable ASCII",
			absent: leaveToRules,
			kind: text{
				field: func(l *layer) **string { return &l.SMTP.Username },
				apply: into(parseSMTPUsername, func(c *Config) *string { return &c.SMTP.Username }),
			},
		},
		{
			key: "smtp.password",
			value: "nothing: Pisati never takes the relay's password itself as a setting. Set smtp.password_file to the " +
				"full path of the file that holds it",
			kind: refused{
				field:   func(l *layer) **string { return &l.SMTP.Password },
				instead: "smtp.password_file",
				said: "smtp.password is never taken as a setting, so it can't leak through a file or the environment. Put " +
					"the password in a file of its own, readable only by the user that runs Pisati, and set " +
					"smtp.password_file to its full path.",
			},
		},
		{
			// With none, Load looks for the credential; with neither, a host
			// has none, which Load refuses.
			key:    "smtp.password_file",
			value:  "the full path of the file that holds the relay's password",
			absent: leaveToRules,
			kind: text{
				field: func(l *layer) **string { return &l.SMTP.PasswordFile },
				apply: into(fileSource, func(c *Config) *SecretSource { return &c.SMTP.Password }),
			},
		},
		{
			// Required with a host, which Load checks.
			key:    "smtp.sender",
			value:  "the address the site's mail comes from, whose part before the @ has no letters outside English",
			absent: leaveToRules,
			kind: text{
				field: func(l *layer) **string { return &l.SMTP.Sender },
				apply: into(parseSMTPSender, func(c *Config) *mailkit.Address { return &c.SMTP.Sender }),
			},
		},
		{
			key:   "smtp.rate",
			value: "the most messages Pisati sends a minute, from 1 to 6000",
			def:   strconv.Itoa(DefaultSMTPRate),
			kind: text{
				field: func(l *layer) **string { return &l.SMTP.Rate },
				apply: into(parseSMTPRate, func(c *Config) *int { return &c.SMTP.Rate }),
			},
		},
		{
			key:    "smtp.ca_file",
			value:  "the full path of a file of PEM certificates that the relay's certificate may chain to, besides the system's",
			absent: leaveToRules,
			kind: text{
				field: func(l *layer) **string { return &l.SMTP.CAFile },
				apply: into(filePath, func(c *Config) *string { return &c.SMTP.CAFile }),
			},
		},
		{
			// The four turn Gopher on together, which Load checks.
			key:    "gopher.listen",
			value:  "The address and port Pisati listens on for Gopher, such as :7070. Set all four gopher settings to turn Gopher on.",
			absent: leaveToRules,
			kind: text{
				field: func(l *layer) **string { return &l.Gopher.Listen },
				apply: into(ParseListenAddr, func(c *Config) *ListenAddr { return &c.Gopher.Listen }),
			},
		},
		{
			key:    "gopher.host",
			value:  "The host name Gopher readers connect to, such as example.org.",
			absent: leaveToRules,
			kind: text{
				field: func(l *layer) **string { return &l.Gopher.Host },
				apply: into(ParseGopherHost, func(c *Config) *GopherHost { return &c.Gopher.Host }),
			},
		},
		{
			// The variable has a service link's shape, as smtp.port's has.
			key:    "gopher.port",
			value:  "The port Gopher readers connect to. The standard port is 70.",
			absent: leaveToRules,
			kind: text{
				field: func(l *layer) **string { return &l.Gopher.Port },
				apply: into(parseGopherPort, func(c *Config) *int { return &c.Gopher.Port }),
			},
		},
		{
			key:    "gopher.contact",
			value:  "An email address for questions about this server. It is public: Gopher shows it to everyone who asks.",
			absent: leaveToRules,
			kind: text{
				field: func(l *layer) **string { return &l.Gopher.Contact },
				apply: into(parseGopherContact, func(c *Config) *mailkit.Address { return &c.Gopher.Contact }),
			},
		},
		{
			// Off is refused without an OIDC provider, and either off at an
			// IP address, which Load checks.
			key: "auth.password_sign_in",
			value: "one of " + passwords.spelling() + ": off leaves passkeys and the OIDC provider, which it needs, and " +
				"off-passkeys-only leaves passkeys, with or without one. Both need server.base_url at a domain name, " +
				"as browsers allow passkeys only there",
			def: PasswordSignInOn.String(),
			kind: text{
				field: func(l *layer) **string { return &l.Auth.PasswordSignIn },
				apply: into(passwords.parse, func(c *Config) *PasswordSignIn { return &c.Auth.PasswordSignIn }),
			},
		},
		{
			key:   "site.mode",
			value: "one of multi or single",
			def:   site.ModeMulti.String(),
			kind: text{
				field: func(l *layer) **string { return &l.Site.Mode },
				apply: into(parseSiteMode, func(c *Config) *site.Mode { return &c.Site.Mode }),
			},
		},
		{
			key: "dev.vite_url",
			value: "a URL on localhost, 127.0.0.1 or [::1], which starts with https:// or http://, with " +
				"server.base_url on one of them too; or nothing, for no Vite dev server",
			def: "",
			kind: text{
				field: func(l *layer) **string { return &l.Dev.ViteURL },
				apply: applyViteURL,
			},
		},
		{
			// Required when dev.vite_url is https, and used only then.
			key:    "dev.vite_cert_file",
			value:  "the full path of the certificate file that the Vite dev server serves https with",
			absent: leaveToRules,
			kind: text{
				field: func(l *layer) **string { return &l.Dev.ViteCertFile },
				apply: into(filePath, func(c *Config) *string { return &c.Dev.ViteCertFile }),
			},
		},
		{
			key:    "dev.vite_key_file",
			value:  "the full path of the file that holds that certificate's private key",
			absent: leaveToRules,
			kind: text{
				field: func(l *layer) **string { return &l.Dev.ViteKeyFile },
				apply: into(filePath, func(c *Config) *string { return &c.Dev.ViteKeyFile }),
			},
		},
	}
}

// parseSiteMode returns the site mode s spells, or an error wrapping
// ErrInvalid that says what the setting takes. It never repeats s.
func parseSiteMode(s string) (site.Mode, error) {
	m, ok := site.ParseMode(s)
	if !ok {
		return site.ModeMulti, explain.New(ErrInvalid, "%s must be multi or single.", label("site.mode"))
	}
	return m, nil
}

// into returns an apply that parses a value with parse and stores what it
// gives in the field of the Config that field reaches.
func into[T any](parse func(string) (T, error), field func(*Config) *T) func(*Config, string) error {
	return func(c *Config, s string) error {
		v, err := parse(s)
		if err != nil {
			return err
		}
		*field(c) = v
		return nil
	}
}

// applyTrustedProxies stores items, each a bare address or a CIDR prefix
// with no host bits set, as the trusted proxies.
func applyTrustedProxies(c *Config, items []string) []error {
	var errs []error
	c.Server.TrustedProxies = make([]netip.Prefix, 0, len(items))
	for _, item := range items {
		p, err := parsePrefix(item)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		c.Server.TrustedProxies = append(c.Server.TrustedProxies, p)
	}
	return errs
}

// applyViteURL stores s as the Vite dev server's URL. A URL is accepted
// only on localhost, 127.0.0.1 or [::1], with a base URL there too; c
// already holds the base URL, unless it was refused. Its errors never
// repeat either URL, and one that names the base URL names its setting
// too.
func applyViteURL(c *Config, s string) error {
	vite, err := ParseOptionalURL(s)
	if err != nil {
		return err
	}
	u, set := vite.Get()
	if !set || c.Server.BaseURL == (BaseURL{}) {
		c.Dev.ViteURL = vite
		return nil
	}
	const (
		local     = "localhost, 127.0.0.1 or [::1]"
		devOnly   = "The Vite dev server is for development on this machine only"
		passwords = "Pisati does not show the values, because a URL may hold a password"
	)
	viteLabel, baseLabel := label("dev.vite_url"), label("server.base_url")
	switch viteLocal, baseLocal := loopback(u.Hostname()), c.Server.BaseURL.local; {
	case !viteLocal && !baseLocal:
		return explain.New(ErrInvalid, "%s and %s are both set to URLs that are not on %s. %s: set both to URLs on %s, or "+
			"set dev.vite_url to nothing. %s", viteLabel, baseLabel, local, devOnly, local, passwords)
	case !viteLocal:
		return &badValueError{
			hidden: whyURLHidden, why: "is not on " + local,
			fix: devOnly + ": set it to a URL on " + local + ", or to nothing",
		}
	case !baseLocal:
		return explain.New(ErrInvalid, "%s is set, but %s is set to a URL that is not on %s. %s: set dev.vite_url to "+
			"nothing, or set server.base_url to a URL on %s. %s", viteLabel, baseLabel, local, devOnly, local, passwords)
	}
	c.Dev.ViteURL = vite
	return nil
}

// fileSource returns the file s names as a secret's source. Its error
// never repeats s, which may be the secret itself, given by mistake in
// place of its file's path.
func fileSource(s string) (SecretSource, error) {
	p, err := filePath(s)
	if err != nil {
		return nil, err
	}
	return FromFile{Path: p}, nil
}

// filePath returns s, the path of a file that holds a secret or goes with
// one, when it is absolute and clean. Its error never repeats s, which may
// be the secret itself, given by mistake in place of its file's path.
func filePath(s string) (string, error) {
	if why, fix := pathRule(s); why != "" {
		return "", &badValueError{hidden: "it may be a secret, such as a key, given in place of a path", why: why, fix: fix}
	}
	return s, nil
}

// pathRule returns the rule of an absolute, clean path that s breaks, as
// what follows "which", and what to do about it, or "" for both when s
// is one: filepath.Clean would change it otherwise.
func pathRule(s string) (why, fix string) {
	switch {
	case cleanAbsolute(s):
		return "", ""
	case s == "":
		return "is empty", `Set it to a full path, which starts with "/"`
	case !filepath.IsAbs(s):
		return "is not a full path", `Set it to a full path, which starts with "/"`
	case strings.Contains(s, "//"):
		return `has "//" in it`, `Write one "/" there instead`
	case strings.HasSuffix(s, "/"):
		return `ends with "/"`, `Remove the "/" at the end`
	}
	return `has "." or ".." as one of its directory names`,
		`Set it to the full path that it names, written with no "." or ".." in it`
}

// cleanAbsolute reports whether s is an absolute path that filepath.Clean
// leaves as it is.
func cleanAbsolute(s string) bool {
	return filepath.IsAbs(s) && filepath.Clean(s) == s
}
