// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/explain"
	"github.com/pisati-platform/pisati/internal/secretfile"
)

// clientSecretFileMax bounds what serve reads of the OIDC client secret's
// file: far more than any provider's secret.
const clientSecretFileMax = 1 << 10

// What serve says of the client secret's file.
const (
	// clientSecretSetting names the setting that names the file.
	clientSecretSetting = "oidc.client_secret_file (PISATI_OIDC_CLIENT_SECRET_FILE)"
)

// clientSecret is the OIDC client secret, as a refusal of its file names
// it.
func clientSecret() namedSecret {
	return namedSecret{
		noun: "client secret", max: clientSecretFileMax,
		missing: "Check that it names the file that holds the client secret the provider gave Pisati",
	}
}

// loadClientSecret returns the OIDC provider's client secret from where
// src says it is, the file it names or the credential in creds, or the
// zero Secret for config.NoSecret, as a site with no provider has. The
// file is read as secretfile reads one, of at most clientSecretFileMax
// bytes, and holds the secret on one line, one line break after it or
// none: printable ASCII, as RFC 6749 writes a client secret. One that
// others can read is used, and log warns of it. Each refusal names the
// file and what to do; none shows what it holds.
func loadClientSecret(ctx context.Context, src config.SecretSource, creds fs.FS, log *slog.Logger) (config.Secret, error) {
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
		where = "the client secret file " + s.Path + ", which " + clientSecretSetting + " names"
		named = []any{"path", s.Path}
		c, err = secretfile.FromFile(ctx, s.Path, clientSecret().rules(where))
	case config.FromCredential:
		if creds == nil {
			return config.Secret{}, fmt.Errorf("the client secret was to come from the credential %s, but there is no "+
				"credentials directory, which is a bug in Pisati", s.Name)
		}
		where = "the credential " + s.Name
		named = []any{"credential", s.Name}
		c, err = secretfile.FromCredential(ctx, creds, s.Name, clientSecret().rules(where))
	case config.Generated:
		return config.Secret{}, errors.New("the client secret was to be generated, as only the main key ever is, which " +
			"is a bug in Pisati")
	default:
		return config.Secret{}, fmt.Errorf("the client secret comes from a source that Pisati does not know, %T, which "+
			"is a bug in Pisati", src)
	}
	defer clear(c.Bytes)
	if err != nil {
		return config.Secret{}, err
	}
	text, _ := bytes.CutSuffix(c.Bytes, []byte("\n"))
	text, _ = bytes.CutSuffix(text, []byte("\r"))
	if len(text) == 0 {
		return config.Secret{}, explain.New(nil, "Pisati cannot use %s, because it is empty. Put the client secret the "+
			"provider gave Pisati in it", where)
	}
	if bytes.ContainsFunc(text, func(r rune) bool { return r < 0x20 || r > 0x7e }) {
		return config.Secret{}, explain.New(nil, "Pisati cannot use %s, because it holds a character that a client "+
			"secret never holds, such as a tab or a second line. Put the client secret alone in it, on one line. "+
			"Pisati does not show what it holds", where)
	}
	if c.OthersRead {
		log.WarnContext(ctx, "OIDC client secret file readable by others", append(named, "fix", secretModes)...)
	}
	return config.NewSecret(text)
}
