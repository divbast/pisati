// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package secretfile reads a secret from a file the operator names: a
// file by its path, or a systemd credential in $CREDENTIALS_DIRECTORY.
// Every secret Pisati reads so, the main key, the setup token and the
// OIDC provider's client secret among them, goes through it, so that each
// is held to the same rules: a regular file, which neither its group nor
// others can change, read only up to a bound, never waited on as a named
// pipe would be, and never read once the caller's context has ended. Its
// group may read it, as a Kubernetes secret mounted with fsGroup and mode
// 0440 needs; whether others may read it too is said, for the caller to
// warn of.
//
// The package words no refusal itself: each is a Problem, which the
// caller's Rules.Refuse words as an error of its own, naming the file as
// the caller names it.
package secretfile

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// Problem is why a secret's file is not read: *Stopped, *Unreadable,
// *NotRegular, *OthersMayChange or *TooLarge. Each is a pointer type, so
// a value of the struct alone is no Problem.
//
//sumtype:decl
type Problem interface {
	problem()
}

// Stopped is the caller's context ended before the file was opened: Err
// is the context's error.
type Stopped struct {
	Err error
}

// Unreadable is a file the operating system did not let Pisati look at,
// open or read: Err is its error, an *fs.PathError where it gave one.
type Unreadable struct {
	Err error
}

// NotRegular is a file that is not a regular file, such as a directory or
// a named pipe.
type NotRegular struct{}

// OthersMayChange is a file whose mode, Mode, lets its group or others
// write it.
type OthersMayChange struct {
	Mode fs.FileMode
}

// TooLarge is a file that holds more than Rules.Max bytes.
type TooLarge struct {
	Max int64
}

func (*Stopped) problem()         {}
func (*Unreadable) problem()      {}
func (*NotRegular) problem()      {}
func (*OthersMayChange) problem() {}
func (*TooLarge) problem()        {}

// Each variant is a Problem as a pointer, and only as one.
var (
	_ Problem = (*Stopped)(nil)
	_ Problem = (*Unreadable)(nil)
	_ Problem = (*NotRegular)(nil)
	_ Problem = (*OthersMayChange)(nil)
	_ Problem = (*TooLarge)(nil)
)

// Rules are how a secret's file is read: Max, the most bytes it may hold,
// above 0; Check, when not nil, a check of the file's own information
// beside the package's, as a key file's exact size, whose error is
// returned as it is, run wherever the package checks it; and Refuse,
// required, which words each Problem as the caller's error.
type Rules struct {
	Max    int64
	Check  func(fs.FileInfo) error
	Refuse func(Problem) error
}

// Contents is what a secret's file held, Bytes, which the caller clears
// once it has used them, and whether others, beyond the file's owner and
// group, may read it.
type Contents struct {
	Bytes      []byte
	OthersRead bool
}

// errNoRules is a call with no Refuse, or a Max that is not above 0.
var errNoRules = errors.New("secretfile was given no Refuse, or a Max that is not above 0, which is a bug in Pisati")

// FromFile reads the secret in the file at path, as the package says. It
// checks ctx before it opens the file, which it opens non-blocking, so
// that a named pipe in the file's place is refused, as no regular file,
// rather than waited on for a writer. It follows symbolic links.
func FromFile(ctx context.Context, path string, r Rules) (Contents, error) {
	if r.Refuse == nil || r.Max <= 0 {
		return Contents{}, errNoRules
	}
	if err := ctx.Err(); err != nil {
		return Contents{}, r.Refuse(&Stopped{Err: err})
	}
	f, err := os.OpenFile(filepath.Clean(path), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return Contents{}, r.Refuse(&Unreadable{Err: err})
	}
	c, err := read(f, r)
	if err := errors.Join(err, f.Close()); err != nil {
		clear(c.Bytes)
		return Contents{}, err
	}
	return c, nil
}

// FromCredential reads the secret in the credential name, a file in
// creds, as the package says. It checks ctx before it looks at the file,
// and again before it opens it. fs.FS opens nothing non-blocking, so the
// file is looked at before it is opened, and a named pipe there refused
// rather than waited on; the file opened is looked at again, as what it
// reads. A nil creds is a bug, and an error.
func FromCredential(ctx context.Context, creds fs.FS, name string, r Rules) (Contents, error) {
	if r.Refuse == nil || r.Max <= 0 {
		return Contents{}, errNoRules
	}
	if creds == nil {
		return Contents{}, errors.New("secretfile.FromCredential was given no credentials directory, which is a bug in " +
			"Pisati")
	}
	if err := ctx.Err(); err != nil {
		return Contents{}, r.Refuse(&Stopped{Err: err})
	}
	fi, err := fs.Stat(creds, name)
	if err != nil {
		return Contents{}, r.Refuse(&Unreadable{Err: err})
	}
	if err := usable(fi, r); err != nil {
		return Contents{}, err
	}
	if err := ctx.Err(); err != nil {
		return Contents{}, r.Refuse(&Stopped{Err: err})
	}
	f, err := creds.Open(name)
	if err != nil {
		return Contents{}, r.Refuse(&Unreadable{Err: err})
	}
	c, err := read(f, r)
	if err := errors.Join(err, f.Close()); err != nil {
		clear(c.Bytes)
		return Contents{}, err
	}
	return c, nil
}

// read reads f, a secret's file opened, once its own information passes
// usable, up to r.Max bytes.
func read(f fs.File, r Rules) (Contents, error) {
	fi, err := f.Stat()
	if err != nil {
		return Contents{}, r.Refuse(&Unreadable{Err: err})
	}
	if err := usable(fi, r); err != nil {
		return Contents{}, err
	}
	// One byte more than it may hold, so that a file larger, or grown
	// since it was looked at, is refused rather than cut short.
	b, err := io.ReadAll(io.LimitReader(f, r.Max+1))
	if err != nil {
		clear(b)
		return Contents{}, r.Refuse(&Unreadable{Err: err})
	}
	if int64(len(b)) > r.Max {
		clear(b)
		return Contents{}, r.Refuse(&TooLarge{Max: r.Max})
	}
	return Contents{Bytes: b, OthersRead: fi.Mode().Perm()&0o004 != 0}, nil
}

// usable returns the refusal of fi unless it is a regular file that
// neither its group nor others can write, and passes r.Check.
func usable(fi fs.FileInfo, r Rules) error {
	switch mode := fi.Mode(); {
	case !mode.IsRegular():
		return r.Refuse(&NotRegular{})
	case mode.Perm()&0o022 != 0:
		return r.Refuse(&OthersMayChange{Mode: mode.Perm()})
	}
	if r.Check != nil {
		return r.Check(fi)
	}
	return nil
}
