// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"unicode"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/explain"
	"github.com/pisati-platform/pisati/internal/secretfile"
)

const (
	// smtpPasswordFileMax bounds what serve reads of the mail relay's
	// password file: far more than any relay's password.
	smtpPasswordFileMax = 1 << 10
	// relayRootsMax bounds what serve reads of smtp.ca_file: a large
	// bundle of PEM certificates.
	relayRootsMax = 1 << 20
	// smtpPasswordSetting names the setting that names the password's file.
	smtpPasswordSetting = "smtp.password_file (PISATI_SMTP_PASSWORD_FILE)"
	// smtpCASetting names the setting that names the relay's CA file.
	smtpCASetting = "smtp.ca_file (PISATI_SMTP_CA_FILE)"
)

// smtpPassword is the mail relay's password, as a refusal of its file
// names it.
func smtpPassword() namedSecret {
	return namedSecret{
		noun: "password", max: smtpPasswordFileMax,
		missing: "Check that it names the file that holds the mail relay's password",
	}
}

// loadSMTPPassword returns the mail relay's password from where src says it
// is, the file it names or the credential in creds, or the zero Secret for
// config.NoSecret, as a site with mail off has. The file is read as
// secretfile reads one, of at most smtpPasswordFileMax bytes, and holds the
// password on one line, one line break after it or none: text in UTF-8
// with no control character. One that others can read is used, and log
// warns of it. Each refusal names the file and what to do; none shows what
// it holds.
func loadSMTPPassword(ctx context.Context, src config.SecretSource, creds fs.FS, log *slog.Logger) (config.Secret, error) {
	var (
		c     secretfile.Contents
		where string
		err   error
		named []any
	)
	switch s := src.(type) {
	case config.NoSecret:
		return config.Secret{}, nil
	case config.FromFile:
		where = "the password file " + s.Path + ", which " + smtpPasswordSetting + " names"
		named = []any{"path", s.Path}
		c, err = secretfile.FromFile(ctx, s.Path, smtpPassword().rules(where))
	case config.FromCredential:
		if creds == nil {
			return config.Secret{}, fmt.Errorf("the mail relay's password was to come from the credential %s, but there "+
				"is no credentials directory, which is a bug in Pisati", s.Name)
		}
		where = "the credential " + s.Name
		named = []any{"credential", s.Name}
		c, err = secretfile.FromCredential(ctx, creds, s.Name, smtpPassword().rules(where))
	case config.Generated:
		return config.Secret{}, errors.New("the mail relay's password was to be generated, as only the main key ever is, " +
			"which is a bug in Pisati")
	default:
		return config.Secret{}, fmt.Errorf("the mail relay's password comes from a source that Pisati does not know, %T, "+
			"which is a bug in Pisati", src)
	}
	defer clear(c.Bytes)
	if err != nil {
		return config.Secret{}, err
	}
	text, _ := bytes.CutSuffix(c.Bytes, []byte("\n"))
	text, _ = bytes.CutSuffix(text, []byte("\r"))
	if len(text) == 0 {
		return config.Secret{}, explain.New(nil, "Pisati cannot use %s, because it is empty. Put the mail relay's password in it",
			where)
	}
	if !utf8.Valid(text) || bytes.ContainsFunc(text, unicode.IsControl) {
		return config.Secret{}, explain.New(nil, "Pisati cannot use %s, because it holds a character that a password never "+
			"holds, such as a tab or a second line, or text that is not UTF-8. Put the password alone in it, on one line. "+
			"Pisati does not show what it holds", where)
	}
	if c.OthersRead {
		log.WarnContext(ctx, "mail relay password file readable by others", append(named, "fix", secretModes)...)
	}
	return config.NewSecret(text)
}

// relayRoots is the relay's CA file, as a refusal of it names it.
func relayRoots() namedSecret {
	return namedSecret{
		noun: "set of certificates", max: relayRootsMax,
		missing: "Check that it names the file of PEM certificates that the mail relay's certificate chains to",
	}
}

// loadRelayRoots returns the certificates a relay's certificate may chain
// to: the system's, and those of the PEM file at path, which is read as
// secretfile reads one, of at most relayRootsMax bytes, and holds at least
// one certificate. With path "", it returns the system's alone. Each refusal
// names the file and what to do. So does the error of a system whose
// certificates cannot be read, or that has none when path is "": every
// relay's would be refused, and nothing would say why.
func loadRelayRoots(ctx context.Context, path string) (*x509.CertPool, error) {
	pool, err := x509.SystemCertPool()
	if err != nil || path == "" {
		return pool, checkSystemRoots(pool, err)
	}
	where := "the CA file " + path + ", which " + smtpCASetting + " names"
	c, err := secretfile.FromFile(ctx, path, relayRoots().rules(where))
	if err != nil {
		return nil, err
	}
	if !pool.AppendCertsFromPEM(c.Bytes) {
		return nil, explain.New(nil, "Pisati cannot use %s, because it holds no certificate in PEM form. Put the "+
			"certificates the mail relay's certificate chains to in it, each from -----BEGIN CERTIFICATE----- to "+
			"-----END CERTIFICATE-----", where)
	}
	return pool, nil
}

// checkSystemRoots returns nil when pool, the system's certificates as
// x509.SystemCertPool returned it with err, holds any; or an error that
// says what to do. Go returns no error for files that do not exist.
func checkSystemRoots(pool *x509.CertPool, err error) error {
	if err == nil {
		if !pool.Equal(x509.NewCertPool()) {
			return nil
		}
		err = errors.New("none was found")
	}
	return explain.New(err, "Pisati cannot read the system's certificates, which it uses to check the mail relay's "+
		"certificate: %s. Check that the file SSL_CERT_FILE names, or the directory SSL_CERT_DIR names, exists and that "+
		"Pisati can read it. If you don't need these variables, remove them", reason(err))
}
