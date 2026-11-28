// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/explain"
	"github.com/divbast/pisati/internal/secretfile"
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
	// setupTokenModes is what to do about a file others may change, or
	// read.
	setupTokenModes = "Give it mode 0400, or 0440 to let its group read it, and make the user or the group that runs " +
		"Pisati its owner"
)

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
		return auth.SetupToken{}, fmt.Errorf("the setup token was to be generated, as only the main key ever is, which " +
			"is a bug in Pisati")
	case config.FromFile:
		// A token pasted in place of its file's path would be shown.
		if _, err := auth.ParseSetupToken([]byte(strings.TrimSpace(s.Path))); err == nil {
			return auth.SetupToken{}, explain.New(nil, "%s reads as a setup token, not as the path of a file. Set it to the full "+
				"path of the file that holds the setup token. Pisati does not show the value, because it may be the "+
				"token itself", setupTokenSetting)
		}
		where = "the setup token file " + s.Path + ", which " + setupTokenSetting + " names"
		in = "the file that " + setupTokenSetting + " names"
		text, shared, err = readSetupTokenFile(ctx, s.Path, where)
		if err == nil && shared {
			log.WarnContext(ctx, "setup token file readable by others", "path", s.Path, "fix", setupTokenModes)
		}
	case config.FromCredential:
		where = "the credential " + s.Name
		in = where
		text, shared, err = readSetupTokenCredential(ctx, creds, s.Name, where)
		if err == nil && shared {
			log.WarnContext(ctx, "setup token file readable by others", "credential", s.Name, "fix", setupTokenModes)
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
	// Each refusal ends with the command that makes a token, as the approved
	// one does, and report adds no full stop after it.
	tok, err := auth.ParseSetupToken(text)
	switch {
	case errors.Is(err, auth.ErrSetupTokenShort):
		return auth.SetupToken{}, &asWritten{err: explain.New(err, "the setup token in %s is too short. %s", in,
			setupTokenHow)}
	case errors.Is(err, auth.ErrSetupTokenZero):
		return auth.SetupToken{}, &asWritten{err: explain.New(err, "the setup token in %s holds only zero bytes, which "+
			"are not random. %s", in, setupTokenHow)}
	case errors.Is(err, auth.ErrSetupTokenForm):
		return auth.SetupToken{}, &asWritten{err: explain.New(err, "the setup token in %s is not written in base64, on "+
			"one line. Pisati does not show what it holds. %s", in, setupTokenHow)}
	case err != nil:
		return auth.SetupToken{}, err
	}
	return tok, nil
}

// readSetupTokenFile reads the setup token's file at path, as
// loadSetupToken says, and reports whether others can read it. where names
// it in an error.
func readSetupTokenFile(ctx context.Context, path, where string) ([]byte, bool, error) {
	c, err := secretfile.FromFile(ctx, path, setupTokenRules(where))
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
	c, err := secretfile.FromCredential(ctx, creds, name, setupTokenRules(where))
	return c.Bytes, c.OthersRead, err
}

// setupTokenRules returns the rules a setup token's file is read by,
// where naming it in each refusal: a regular file that neither its group
// nor others can change, of at most setupTokenFileMax bytes.
func setupTokenRules(where string) secretfile.Rules {
	return secretfile.Rules{
		Max: setupTokenFileMax,
		Refuse: func(p secretfile.Problem) error {
			switch p := p.(type) {
			case *secretfile.Stopped:
				return p.Err
			case *secretfile.Unreadable:
				return setupTokenUnread(p.Err, where)
			case *secretfile.NotRegular:
				return explain.New(nil, "Pisati cannot use %s, because it is not a regular file. Give the path of the "+
					"regular file that holds the setup token", where)
			case *secretfile.OthersMayChange:
				return explain.New(nil, "Pisati cannot use %s, because its mode, %04o, lets users other than its owner "+
					"change it. %s", where, p.Mode, setupTokenModes)
			case *secretfile.TooLarge:
				return explain.New(nil, "Pisati cannot use %s, because it holds more than %s, which is far more than "+
					"a setup token needs. Check that it is the right file. Pisati does not show what it holds", where,
					explain.Bytes(setupTokenFileMax))
			}
			return fmt.Errorf("secretfile gave a problem of the type %T, which serve does not know, which is a bug in "+
				"Pisati", p)
		},
	}
}

// setupTokenUnread is the error for where, a setup token's file, that err
// says Pisati cannot open or read.
func setupTokenUnread(err error, where string) error {
	reason := err
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		reason = pe.Err
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return explain.New(reason, "Pisati cannot read %s, because there is no such file. Check that it names the file that "+
			"holds the setup token, or remove the setting once the site is set up", where)
	case errors.Is(err, fs.ErrPermission):
		return explain.New(reason, "Pisati cannot read %s, because the operating system does not let the user that runs "+
			"Pisati read it. That user needs permission to read the file, and to enter every directory above it", where)
	}
	return explain.New(reason, "Pisati cannot read %s: %s. Check that it names the file that holds the setup token, and "+
		"that the user that runs Pisati can read it", where, reason)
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
