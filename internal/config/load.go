// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net/netip"
	"path"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/pisati-platform/pisati/internal/explain"
)

const (
	// mainFile and dropInDir are read from Sources.Files.
	mainFile  = "pisati.toml"
	dropInDir = "pisati.toml.d"

	// maxFileSize bounds each configuration file, far above any real one.
	maxFileSize = 1 << 20

	// mainKeyCredential is the credential the main key is read from, and
	// setupTokenCredential the one the setup token is.
	mainKeyCredential    = "pisati-main-key"
	setupTokenCredential = "pisati-setup-token"
	// oidcSecretCredential is the credential the OIDC provider's client
	// secret is read from.
	oidcSecretCredential = "pisati-oidc-client-secret"
	// smtpPasswordCredential is the credential the mail relay's password is
	// read from.
	smtpPasswordCredential = "pisati-smtp-password"

	defaultStateDir = "/var/lib/pisati"
)

// Sources is where Load reads the configuration from. Its zero value
// gives nothing: no files, no variables and no credentials.
type Sources struct {
	// Files is the configuration directory, holding pisati.toml and
	// pisati.toml.d. Nil means there is none.
	Files fs.FS
	// Env looks up one variable. Nil means none is set.
	Env func(string) (string, bool)
	// EnvNames names every variable set, so that Load refuses those that
	// look like Pisati's but name no setting.
	EnvNames []string
	// Credentials is $CREDENTIALS_DIRECTORY, nil when it is not set.
	Credentials fs.FS
}

// Load returns the configuration src gives, or an error joining every
// problem it found, each naming the setting, file or variable at fault.
//
// Each source overrides the ones before it: the built-in defaults, then
// pisati.toml, then each pisati.toml.d/*.toml in name order, then the
// PISATI_<SECTION>_<KEY> variables. Tables merge, and a list replaces the
// one before it. A missing pisati.toml or pisati.toml.d is no error.
// stateDirEnv is $STATE_DIRECTORY, or empty when it is not set: when set,
// it replaces the default state directory.
//
// The error reports every unknown key in each file, every unknown
// PISATI_ variable, as UnknownEnv finds them among EnvNames and their
// values, and every value read that its rule refuses. A key is
// known only when spelt exactly as its setting is, in lower case: [SERVER]
// or BAse_url is an unknown key, named as written with its file, whose
// value is not used, and the setting it would set is not also reported
// missing. Decoding a file stops at its first syntax or type error, so a
// file with one is reported once, at that error, and none of its settings
// are used; no setting is then reported missing, as that file may hold
// it. A refused secret it holds before the error is still reported. A
// file, or pisati.toml.d itself, that is there but cannot be read, as one
// this user has no permission for, one that is not a regular file or one
// that is too large, is also reported once: none of its settings are
// used, and no setting is then reported missing.
//
// A secret is never given in place: keys.main_key, setup.token or
// oidc.client_secret in any source is an error. The main key comes from the file keys.main_key_file
// names, else the credential pisati-main-key when Credentials holds it,
// else it is Generated. The setup token comes from the file
// setup.token_file names, else the credential pisati-setup-token when
// Credentials holds it, else there is none: NoSecret. The OIDC provider's
// client secret comes from the file oidc.client_secret_file names, else
// the credential pisati-oidc-client-secret, else there is none, NoSecret,
// which Load refuses when oidc.issuer is set, as it refuses an issuer
// without oidc.client_id or oidc.name. auth.password_sign_in off is
// refused without oidc.issuer, as only passkeys would be left; the
// operator says that is meant with off-passkeys-only. Either is refused
// while server.base_url's host is an IP address, where no passkey is
// made.
//
// The four gopher settings turn Gopher on together: given some but not
// all, each one missing is reported. None has a default.
//
// An https dev.vite_url needs dev.vite_cert_file and dev.vite_key_file
// both, which are reported missing without it; with an http dev.vite_url,
// or none, Load accepts them and nothing uses them.
//
// Load checks ctx before each file it reads, and stops with ctx's error
// once it is done. On any error, the Config is the zero Config.
func Load(ctx context.Context, src Sources, stateDirEnv string) (Config, error) {
	files, err := readFiles(ctx, src.Files)
	if err != nil {
		return Config{}, err
	}
	merged := files.values
	env := fromEnv(src.Env)
	overlay(&merged, &env, files.from, func(s setting) string { return "the environment variable " + s.env() })

	errs := files.errs
	for _, name := range UnknownEnv(src.EnvNames, src.Env) {
		errs = append(errs, unknownVariable(name))
	}
	cfg, refusedValues, missing := build(merged, files.otherCase, files.from)
	withPortDefault(merged.SMTP, &cfg.SMTP)
	switch {
	case env.Site.Mode != nil:
		cfg.Site.ModeFrom = GivenByEnv
	case files.values.Site.Mode != nil:
		cfg.Site.ModeFrom = GivenInFile
	}
	errs = append(errs, refusedValues...)
	if len(files.unread) == 0 {
		errs = append(errs, missing...)
		errs = append(errs, missingCertificate(merged.Dev, cfg.Dev, files.otherCase)...)
	}

	// systemd's $STATE_DIRECTORY replaces the default, but not a value a
	// source gives.
	if merged.Storage.StateDir == nil && stateDirEnv != "" {
		if dir, err := stateDirectory(stateDirEnv); err != nil {
			errs = append(errs, err)
		} else {
			cfg.Storage.StateDir = dir
		}
	}
	secretErrs, err := credentialSources(ctx, src.Credentials, merged, &cfg)
	if err != nil {
		return Config{}, err
	}
	errs = append(errs, secretErrs...)

	if len(files.unread) == 0 {
		errs = append(errs, crossProblems(merged, cfg, files.otherCase)...)
	}

	if len(errs) > 0 {
		return Config{}, errors.Join(errs...)
	}
	return cfg, nil
}

// crossProblems returns the problems of settings that depend on one
// another: a provider, a relay or Gopher given in part, and a password
// login with no provider or at an IP address. merged is the merged layer
// and cfg what was built from it; a setting a file holds in another
// case, in otherCase, is not reported missing.
func crossProblems(merged layer, cfg Config, otherCase map[string]bool) []error {
	var errs []error
	errs = append(errs, missingProvider(merged.OIDC, cfg.OIDC, otherCase)...)
	errs = append(errs, missingRelay(merged.SMTP, cfg.SMTP, otherCase)...)
	errs = append(errs, missingGopher(merged.Gopher, otherCase)...)
	if err := passwordsWithoutProvider(cfg.Auth, merged.OIDC.Issuer); err != nil {
		errs = append(errs, err)
	}
	if err := passwordsOffAtAnIP(cfg.Auth, cfg.Server.BaseURL); err != nil {
		errs = append(errs, err)
	}
	return errs
}

// credentialSources sets the source of each secret that merged gives no
// file for, from the credentials in creds, and returns what it could not
// read. Its error is ctx's alone, when ctx stopped the reading.
func credentialSources(ctx context.Context, creds fs.FS, merged layer, cfg *Config) ([]error, error) {
	var errs []error
	for _, secret := range []struct {
		file   *string
		source *SecretSource
		name   string
		// none is the source when neither a file nor the credential
		// gives the secret.
		none SecretSource
	}{
		{merged.Keys.MainKeyFile, &cfg.Keys.MainKey, mainKeyCredential, Generated{}},
		{merged.Setup.TokenFile, &cfg.Setup.Token, setupTokenCredential, NoSecret{}},
		{merged.OIDC.ClientSecretFile, &cfg.OIDC.ClientSecret, oidcSecretCredential, NoSecret{}},
		{merged.SMTP.PasswordFile, &cfg.SMTP.Password, smtpPasswordCredential, NoSecret{}},
	} {
		if secret.file != nil {
			continue
		}
		var err error
		*secret.source, err = credentialSource(ctx, creds, secret.name, secret.none)
		if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
			return nil, err
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errs, nil
}

// missingCertificate reports dev.vite_cert_file and dev.vite_key_file
// missing when dev, as built from the merged layer given, has an https
// Vite dev server: Vite serves https only with both. A setting a file
// holds in another case, in otherCase, is not reported missing.
func missingCertificate(given devLayer, dev Dev, otherCase map[string]bool) []error {
	u, ok := dev.ViteURL.Get()
	if !ok || u.Scheme != "https" {
		return nil
	}
	var errs []error
	for _, s := range settings() {
		var v *string
		switch s.key {
		case "dev.vite_cert_file":
			v = given.ViteCertFile
		case "dev.vite_key_file":
			v = given.ViteKeyFile
		default:
			continue
		}
		if v == nil && !otherCase[s.key] {
			errs = append(errs, explain.New(ErrMissing, "%s is not set, but %s is set to an https URL, so the Vite dev server "+
				"needs a certificate and its private key. Set %s to %s", s.label(), label("dev.vite_url"), s.key, s.value))
		}
	}
	return errs
}

// stopped returns ctx's error, said to have stopped Load, or nil while
// ctx is live.
func stopped(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("the configuration was not read to its end, because reading it was stopped: %w", err)
	}
	return nil
}

// unknownVariable is the problem of the variable name, which looks like
// one of Pisati's but names no setting.
func unknownVariable(name string) error {
	for _, s := range settings() {
		if s.env() == strings.ToUpper(name) {
			return explain.New(ErrUnknown, "the environment variable %q is set, but Pisati's variables are written in "+
				"capital letters. Write it as %s", name, s.env())
		}
	}
	return explain.New(ErrUnknown, "the environment variable %q is set, but Pisati has no setting of that name. Check its "+
		"spelling, or remove it", name)
}

// configFiles is what the configuration files gave.
type configFiles struct {
	// values merges the settings of every file read in full.
	values layer
	// from says which file gave each of them.
	from origins
	// errs holds each problem found reading them.
	errs []error
	// unread names each file or directory that could not be read in
	// full, none of whose settings are used.
	unread []string
	// otherCase holds the key of each setting a file holds in another
	// case, as an unknown key, which is reported, and so not reported
	// missing as well.
	otherCase map[string]bool
}

// readFiles reads pisati.toml, then each pisati.toml.d/*.toml in name
// order, from fsys, checking ctx before each read. Its error is ctx's
// alone: every other problem is in the configFiles.
func readFiles(ctx context.Context, fsys fs.FS) (configFiles, error) {
	files := configFiles{from: make(origins)}
	if fsys == nil {
		return files, nil
	}
	if err := stopped(ctx); err != nil {
		return configFiles{}, err
	}
	files.read(fsys, mainFile)

	if err := stopped(ctx); err != nil {
		return configFiles{}, err
	}
	entries, err := fs.ReadDir(fsys, dropInDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		files.errs = append(files.errs, cannotRead(err, "the directory "+dropInDir+" in the configuration directory"))
		files.unread = append(files.unread, dropInDir)
	}
	// fs.ReadDir returns the entries sorted by name.
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".toml") {
			continue
		}
		if err := stopped(ctx); err != nil {
			return configFiles{}, err
		}
		files.read(fsys, path.Join(dropInDir, e.Name()))
	}
	return files, nil
}

// read decodes the file name in fsys strictly and merges its settings
// into the values. A file that does not exist gives none. Unknown keys
// alone spoil nothing: go-toml decodes the rest of the file. But go-toml
// stops at any other failure, and may leave the field it was filling set
// to nothing, so such a file gives none of its settings, though a refused
// secret decoded before the failure is still reported. A file holding a
// key in another case, which go-toml alone would take for its setting, is
// read through readMap instead.
func (f *configFiles) read(fsys fs.FS, name string) {
	data, err := readBounded(fsys, name)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		f.errs = append(f.errs, err)
		f.unread = append(f.unread, name)
		return
	}
	// go-toml matches a key to a field whatever its case, so a file that
	// holds one in another case is read from a map, which keeps keys as
	// written: only those spelt as the settings table spells them count.
	var doc map[string]any
	if toml.Unmarshal(data, &doc) == nil && inOtherCase(doc) {
		f.readMap(name, doc)
		return
	}
	var l layer
	err = toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&l)
	f.errs = append(f.errs, decodeErrors(name, data, err)...)
	if _, unknownOnly := errors.AsType[*toml.StrictMissingError](err); err != nil && !unknownOnly {
		f.errs = append(f.errs, refusals(name, &l)...)
		f.unread = append(f.unread, name)
		return
	}
	f.merge(name, &l)
}

// merge merges l, the settings of the file name, into the values.
func (f *configFiles) merge(name string, l *layer) {
	overlay(&f.values, l, f.from, func(setting) string { return configurationFile(name) })
}

// configurationFile names the file name in an error.
func configurationFile(name string) string {
	return "the configuration file " + strconv.Quote(name)
}

// readMap merges the settings of doc, the file name decoded into a map,
// into the values, as fromMap reads them. A value of the wrong type is
// reported as a decode failure is: the file gives none of its settings.
func (f *configFiles) readMap(name string, doc map[string]any) {
	l, unknown, wrongType, otherCase := fromMap(name, doc)
	f.errs = append(f.errs, unknown...)
	if f.otherCase == nil {
		f.otherCase = make(map[string]bool)
	}
	maps.Copy(f.otherCase, otherCase)
	if len(wrongType) > 0 {
		f.errs = append(f.errs, wrongType...)
		f.errs = append(f.errs, refusals(name, &l)...)
		f.unread = append(f.unread, name)
		return
	}
	f.merge(name, &l)
}

// readBounded reads the regular file name from fsys, refusing one larger
// than maxFileSize. Its errors name the file, and say why it cannot be
// read; one that does not exist is fs.ErrNotExist alone.
func readBounded(fsys fs.FS, name string) (data []byte, err error) {
	f, err := fsys.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	what := configurationFile(name)
	if err != nil {
		return nil, cannotRead(err, what)
	}
	defer func() {
		if cerr := f.Close(); cerr != nil {
			err = errors.Join(err, cannotRead(cerr, what))
		}
	}()
	info, err := f.Stat()
	if err != nil {
		return nil, cannotRead(err, what)
	}
	if !info.Mode().IsRegular() {
		return nil, explain.New(ErrInvalid, "%s is not a regular file, so Pisati cannot read its settings. Replace it "+
			"with a regular file, or remove it", what)
	}
	data, err = io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return nil, cannotRead(err, what)
	}
	if len(data) > maxFileSize {
		return nil, explain.New(ErrInvalid, "%s is larger than %s, which is more than Pisati reads from a "+
			"configuration file. Check that it is the right file", what, explain.Bytes(maxFileSize))
	}
	return data, nil
}

// cannotRead is the problem of what, a file or directory that err says
// cannot be read: it gives the operating system's reason, and, when that
// is a lack of permission, what to do.
func cannotRead(err error, what string) error {
	if errors.Is(err, fs.ErrPermission) {
		return explain.New(err, "Pisati cannot read %s, because the user that runs Pisati does not have permission to. "+
			"Give that user permission to read it", what)
	}
	return explain.New(err, "Pisati cannot read %s: %s. Check that it is a regular file that the user that runs "+
		"Pisati can read", what, pathless(err))
}

// pathless returns the error inside err when err is an *fs.PathError,
// whose path the message around it already names, or err.
func pathless(err error) error {
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		return pe.Err
	}
	return err
}

// notDecoded is why a file that does not decode is refused: fixed text,
// which never quotes the file. It follows the file, and the line, column
// and key, as decodeError gives them.
const notDecoded = "it is not valid TOML there, or a value of the wrong type, such as a number where a value in " +
	"quotes belongs. Pisati does not show what is there, as it may be a secret, and uses none of the file's " +
	"settings until it is fixed"

// decodeError is the problem of the file name, which does not decode as
// TOML: at line row and column col, when both are above 0, and in key,
// a setting, or a table when it has one part, when it has any.
func decodeError(name string, row, col int, key []string) error {
	where := configurationFile(name) + " has an error"
	if row > 0 && col > 0 {
		where += fmt.Sprintf(" at line %d, column %d", row, col)
		if len(key) > 0 {
			where += ","
		}
	}
	switch len(key) {
	case 0:
	case 1:
		where += " in the table " + key[0]
	default:
		where += " in the setting " + strings.Join(key, ".")
	}
	return explain.New(ErrInvalid, "%s: %s", where, notDecoded)
}

// decodeErrors turns what decoding data, the file name, returned into one
// error for each problem. An unknown key's gives the file, line and
// column, and the key. Any other gives the file, and the line and column
// when go-toml can tell them, in fixed text: never go-toml's own message,
// which may quote the file, and so a secret in it. It names the key the
// failure is in, as failedKey reads it, only as far as that key is a
// section or a setting: TOML reads a line with no "=" as a key, so a value
// pasted or wrapped onto a line of its own would be named in full.
func decodeErrors(name string, data []byte, err error) []error {
	if err == nil {
		return nil
	}
	if strict, ok := errors.AsType[*toml.StrictMissingError](err); ok {
		errs := make([]error, 0, len(strict.Errors))
		for i := range strict.Errors {
			row, col := strict.Errors[i].Position()
			key := unknownKey(data, offset(data, row, col), strict.Errors[i].Key())
			errs = append(errs, explain.New(ErrUnknown, "the configuration file %q has the key %q, at line %d, column %d, "+
				"but Pisati has no setting of that name. Check its spelling, or remove it", name, strings.Join(key, "."), row, col))
		}
		return errs
	}
	de, ok := errors.AsType[*toml.DecodeError](err)
	if !ok {
		return []error{decodeError(name, 0, 0, nil)}
	}
	row, col := de.Position()
	return []error{decodeError(name, row, col, knownPrefix(failedKey(data, offset(data, row, col))))}
}

// offset returns the offset in data of line row, column col, as go-toml
// counts them from 1, in bytes; the length of data when data has no such
// place.
func offset(data []byte, row, col int) int {
	start := 0
	for range row - 1 {
		n := bytes.IndexByte(data[start:], '\n')
		if n < 0 {
			return len(data)
		}
		start += n + 1
	}
	return min(start+max(col-1, 0), len(data))
}

// refusals reports each refused setting l holds, found in the file name.
func refusals(name string, l *layer) []error {
	var errs []error
	for _, s := range settings() {
		if k, ok := s.kind.(refused); ok && *k.field(l) != nil {
			errs = append(errs, refusal(configurationFile(name)+" sets "+s.key, k, ""))
		}
	}
	return errs
}

// refusal is the error for the refused setting k, given, as given says,
// ending with source, when given does not name it already. It never
// repeats the value, which is the secret itself.
func refusal(given string, k refused, source string) error {
	if k.said != "" {
		return explain.New(ErrInvalid, "%s", k.said)
	}
	return explain.New(ErrInvalid, "%s, but Pisati does not take this secret as a setting's value. Put it in a file of its "+
		"own, and set %s to that file's full path. Pisati does not show the value, because it is a secret%s", given,
		label(k.instead), source)
}

// build turns the merged layer into a Config, going by the settings
// table: each value given, or each default, goes through its setting's
// apply. It returns the values refused, and apart from them the settings
// missing, which Load reports only when it read every file. A setting a
// file holds in another case, in otherCase, is not reported missing: that
// key is reported unknown. An error about a value says what gave it, as
// from has it.
func build(l layer, otherCase map[string]bool, from origins) (c Config, refusedValues, missing []error) {
	for _, s := range settings() {
		switch k := s.kind.(type) {
		case text:
			r, m := buildText(&c, &l, s, k, otherCase, from)
			refusedValues = append(refusedValues, r...)
			if m != nil {
				missing = append(missing, m)
			}
		case list:
			r, m := buildList(&c, &l, s, k, otherCase, from)
			refusedValues = append(refusedValues, r...)
			if m != nil {
				missing = append(missing, m)
			}
		case refused:
			if *k.field(&l) != nil {
				refusedValues = append(refusedValues, refusal(s.label()+" is set", k, from.said(s)))
			}
		}
	}
	return c, refusedValues, missing
}

// buildText applies the text setting s to c, from l's value, or the
// default, and returns the value refused, or the problem of a setting
// with no default that l does not give. A setting a file holds in another
// case, in otherCase, is not reported missing.
func buildText(c *Config, l *layer, s setting, k text, otherCase map[string]bool, from origins) (refusedValues []error, missing error) {
	v, given := deref(*k.field(l))
	if s.absent == reportMissing && v == "" {
		given = false
	}
	if !given {
		useDefault, missing := absentSetting(s, otherCase)
		if !useDefault {
			return nil, missing
		}
		v = s.def
	}
	if err := k.apply(c, v); err != nil {
		return []error{labelled(s, err, from)}, nil
	}
	return nil, nil
}

// buildList applies the list setting s to c, as buildText does for a
// text setting.
func buildList(c *Config, l *layer, s setting, k list, otherCase map[string]bool, from origins) (refusedValues []error, missing error) {
	p := *k.field(l)
	var items []string
	if p != nil {
		items = *p
	} else {
		useDefault, missing := absentSetting(s, otherCase)
		if !useDefault {
			return nil, missing
		}
		items = splitList(s.def)
	}
	for _, err := range k.apply(c, items) {
		refusedValues = append(refusedValues, labelled(s, err, from))
	}
	return refusedValues, nil
}

// absentSetting says what a setting s that no source gives takes:
// useDefault is true when s takes its default; otherwise missing is the
// problem of s, or nil when s is left to its rules or a file holds it in
// another case, in otherCase.
func absentSetting(s setting, otherCase map[string]bool) (useDefault bool, missing error) {
	switch s.absent {
	case applyDefault:
		return true, nil
	case reportMissing:
		if !otherCase[s.key] {
			return false, notGiven(s)
		}
	case leaveToRules:
	}
	return false, nil
}

// notGiven is the problem of s, which has no default, given by no source.
func notGiven(s setting) error {
	return explain.New(ErrMissing, "%s is not set, or is empty, and it has no default. Set it to %s", s.label(), s.value)
}

// labelled returns err, which s's rule returned for its value, as the
// problem of s: a value refused is said of s, with what gave it, as from
// has it, and any other problem names s itself.
func labelled(s setting, err error, from origins) error {
	if b, ok := errors.AsType[*badValueError](err); ok {
		return explain.New(err, "%s", b.of(s.label())+from.said(s))
	}
	return err
}

// deref returns *p and true, or "" and false when p is nil.
func deref(p *string) (string, bool) {
	if p == nil {
		return "", false
	}
	return *p, true
}

// stateDirectory returns systemd's $STATE_DIRECTORY, s, as the state
// directory: one absolute, clean path.
func stateDirectory(s string) (StateDir, error) {
	if strings.Contains(s, ":") {
		return StateDir{}, explain.New(ErrInvalid, "STATE_DIRECTORY is set to %q, which has \":\" in it. \":\" separates "+
			"two directories there, as systemd writes it for a service with more than one StateDirectory=, and Pisati "+
			"uses one. Set it to one directory, or set %s to the directory Pisati should use", s, label("storage.state_dir"))
	}
	dir, err := ParseStateDir(s)
	if b, ok := errors.AsType[*badValueError](err); ok {
		return StateDir{}, explain.New(err, "%s", b.of("STATE_DIRECTORY"))
	}
	return dir, err
}

// credentialSource returns the credential name as a secret's source when
// creds holds it, else none. It checks ctx before it looks, and returns
// ctx's error, as stopped words it, once ctx has ended.
func credentialSource(ctx context.Context, creds fs.FS, name string, none SecretSource) (SecretSource, error) {
	if err := stopped(ctx); err != nil {
		return nil, err
	}
	if creds == nil {
		return none, nil
	}
	_, err := fs.Stat(creds, name)
	switch {
	case err == nil:
		return FromCredential{Name: name}, nil
	case errors.Is(err, fs.ErrNotExist):
		return none, nil
	case errors.Is(err, fs.ErrPermission):
		return nil, explain.New(err, "Pisati cannot look for the credential %s in the directory that CREDENTIALS_DIRECTORY "+
			"names, because the user that runs Pisati does not have permission to. Give that user permission to read "+
			"that directory", name)
	default:
		return nil, explain.New(err, "Pisati cannot look for the credential %s in the directory that CREDENTIALS_DIRECTORY "+
			"names: %s. Check that CREDENTIALS_DIRECTORY names a directory that the user that runs Pisati can read",
			name, pathless(err))
	}
}

// parsePrefix returns s, a CIDR prefix with no host bits set or a bare
// address, as a prefix: a bare address is a /32 or a /128.
func parsePrefix(s string) (netip.Prefix, error) {
	const (
		notOne = "is not an IP address or a range of IP addresses in CIDR form"
		write  = "Write each item as an IP address, such as 192.0.2.1, or as a range, such as 192.0.2.0/24"
	)
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return netip.Prefix{}, &badValueError{value: s, item: true, why: notOne, fix: write}
		}
		if p != p.Masked() {
			return netip.Prefix{}, &badValueError{
				value: s, item: true,
				why: "is a range written from an address inside it, not from its first address",
				fix: "Write it as " + p.Masked().String(),
			}
		}
		return p, nil
	}
	a, err := netip.ParseAddr(s)
	switch {
	case err != nil:
		return netip.Prefix{}, &badValueError{value: s, item: true, why: notOne, fix: write}
	case a.Zone() != "":
		return netip.Prefix{}, &badValueError{
			value: s, item: true,
			why: "has a zone, such as %eth0, after its address, which Pisati does not take", fix: "Remove the zone",
		}
	}
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// levelName spells l as the configuration does: debug, info, warn or
// error.
func levelName(l slog.Level) string {
	return strings.ToLower(l.String())
}
