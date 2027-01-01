// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"strings"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/explain"
	"github.com/pisati-platform/pisati/internal/secretfile"
)

// setupTokenFileMax bounds what serve reads of a setup token's file: far
// more than a token needs, as 32 bytes are 44 characters of base64.
const setupTokenFileMax = 1 << 10

// What serve says of a setup token's file.
const (
	// setupTokenSetting names the setting that names the file.
	setupTokenSetting = "setup.token_file (PISATI_SETUP_TOKEN_FILE)"
	// setupTokenHow says what a setup token holds, and how to make one.
	setupTokenHow = "It must hold at least 32 random bytes, written in base64. Make one with: openssl rand -base64 32"
)

// setupTokenSecret is the setup token, as a refusal of its file names it.
func setupTokenSecret() namedSecret {
	return namedSecret{
		noun: "setup token", max: setupTokenFileMax,
		missing: "Check that it names the file that holds the setup token, or remove the setting once the site is set up",
	}
}

// loadSetupToken returns the setup token src says where to read, from the
// file it names or the credential in creds, or the zero SetupToken for
// config.NoSecret, as the operator gave none. The file must
// be a regular file that neither its group nor others can change, of at
// most setupTokenFileMax bytes, holding a token auth.ParseSetupToken
// takes; one that others can read is used, and log warns of it. Each
// refusal names the file, or the setting that names it when its path may
// be the token itself, and what to do; none shows what the file holds.
func loadSetupToken(ctx context.Context, src config.SecretSource, creds fs.FS, log *slog.Logger) (auth.SetupToken, error) {
	// where names the file in a refusal to read it, and in the text it
	// holds, in one of what that text is.
	var (
		text      []byte
		where, in string
		shared    bool
		err       error
	)
	switch s := src.(type) {
	case config.NoSecret:
		return auth.SetupToken{}, nil
	case config.Generated:
		return auth.SetupToken{}, errors.New("the setup token was to be generated, as only the main key ever is, which " +
			"is a bug in Pisati")
	case config.FromFile:
		// A token pasted in place of its file's path would be shown. A
		// path that exists is a path, whatever it reads as.
		_, statErr := os.Lstat(s.Path)
		if _, err := auth.ParseSetupToken([]byte(strings.TrimSpace(s.Path))); err == nil && errors.Is(statErr, fs.ErrNotExist) {
			return auth.SetupToken{}, explain.New(nil, "%s reads as a setup token, not as the path of a file. Set it to the full "+
				"path of the file that holds the setup token. Pisati does not show the value, because it may be the "+
				"token itself", setupTokenSetting)
		}
		where = "the setup token file " + s.Path + ", which " + setupTokenSetting + " names"
		in = "the file that " + setupTokenSetting + " names"
		text, shared, err = readSetupTokenFile(ctx, s.Path, where)
		if err == nil && shared {
			log.WarnContext(ctx, "setup token file readable by others", "path", s.Path, "fix", secretModes)
		}
	case config.FromCredential:
		where = "the credential " + s.Name
		in = where
		text, shared, err = readSetupTokenCredential(ctx, creds, s.Name, where)
		if err == nil && shared {
			log.WarnContext(ctx, "setup token file readable by others", "credential", s.Name, "fix", secretModes)
		}
	default:
		// config.Load returns no other source: a bug.
		return auth.SetupToken{}, fmt.Errorf("the setup token comes from a source that Pisati does not know, %T, which is a "+
			"bug in Pisati", src)
	}
	defer clear(text)
	if err != nil {
		return auth.SetupToken{}, err
	}
	tok, err := auth.ParseSetupToken(text)
	if err != nil {
		return auth.SetupToken{}, setupTokenRefusal(err, in)
	}
	return tok, nil
}

// setupTokenRefusal returns the refusal of the setup token in in, which
// auth.ParseSetupToken refused with err, a non-nil error. Each refusal
// ends with the command that makes a token, as the approved one does, and
// report adds no full stop after it.
func setupTokenRefusal(err error, in string) error {
	switch {
	case errors.Is(err, auth.ErrSetupTokenShort):
		return &asWrittenError{err: explain.New(err, "the setup token in %s is too short. %s", in, setupTokenHow)}
	case errors.Is(err, auth.ErrSetupTokenZero):
		return &asWrittenError{err: explain.New(err, "the setup token in %s holds only zero bytes, which "+
			"are not random. %s", in, setupTokenHow)}
	case errors.Is(err, auth.ErrSetupTokenCarriageReturn):
		return &asWrittenError{err: explain.New(err, "the setup token in %s ends its line with a carriage "+
			"return, as some editors on Windows write it. Save the file with a line feed alone at the end, or none. %s",
			in, setupTokenHow)}
	case errors.Is(err, auth.ErrSetupTokenForm):
		return &asWrittenError{err: explain.New(err, "the setup token in %s is not written in base64, on "+
			"one line. Pisati does not show what it holds. %s", in, setupTokenHow)}
	}
	return err
}

// readSetupTokenFile reads the setup token's file at path, as
// loadSetupToken says, and reports whether others can read it. where names
// it in an error.
func readSetupTokenFile(ctx context.Context, path, where string) ([]byte, bool, error) {
	c, err := secretfile.FromFile(ctx, path, setupTokenSecret().rules(where))
	return c.Bytes, c.OthersRead, err
}

// readSetupTokenCredential reads the credential name in creds, as
// loadSetupToken says, and reports whether others can read it. where
// names it in an error.
func readSetupTokenCredential(ctx context.Context, creds fs.FS, name, where string) ([]byte, bool, error) {
	if creds == nil {
		return nil, false, fmt.Errorf("the setup token was to come from the credential %s, but there is no credentials "+
			"directory, which is a bug in Pisati", name)
	}
	c, err := secretfile.FromCredential(ctx, creds, name, setupTokenSecret().rules(where))
	return c.Bytes, c.OthersRead, err
}

// setupLine logs, as serve starts, what the operator should know of the
// setup page, given no setup token: that the site is not set up, and how
// to set it up, while it has no owner set up: with a token, or an owner
// made with the command line, when it has no owner; with a new link for
// its owner, when it has one not set up, since neither a token nor another
// owner would help. Given a token, that the token is no longer needed,
// once the site is set up. src is where the token came from.
func setupLine(ctx context.Context, setup *app.Setup, src config.SecretSource, log *slog.Logger) error {
	st, err := setup.State(ctx)
	if err != nil {
		return err
	}
	switch {
	case setup.HasToken() && st == app.SiteSetUp:
		if c, ok := src.(config.FromCredential); ok {
			log.InfoContext(ctx, "setup token no longer needed", "credential", c.Name)
		} else {
			log.InfoContext(ctx, "setup token no longer needed", "setting", setupTokenSetting)
		}
	case setup.HasToken():
	case st == app.SiteNoOwner:
		log.WarnContext(ctx, "site not set up", "fix",
			"set setup.token_file (PISATI_SETUP_TOKEN_FILE), or run pisati user create <name> --role owner")
	case st == app.SiteOwnerNotSetUp:
		log.WarnContext(ctx, "site not set up", "fix", "the site has an owner that has not set up how it signs in. "+
			"Run pisati user list to find the owner, then pisati user reset <name> --methods, which prints a new link "+
			"that sets it up")
	case st == app.SiteSetUp:
	default:
		return fmt.Errorf("app.Setup.State gave %d, which serve does not know, which is a bug in Pisati", st)
	}
	return nil
}
