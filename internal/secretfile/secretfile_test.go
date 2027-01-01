// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package secretfile_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/secretfile"
)

// refusal is the error rules' Refuse gives: the Problem it was given.
type refusal struct {
	p secretfile.Problem
}

func (r *refusal) Error() string { return fmt.Sprintf("refused: %T", r.p) }

// rules returns Rules of limit bytes whose Refuse returns a *refusal.
func rules(limit int64) secretfile.Rules {
	return secretfile.Rules{Max: limit, Refuse: func(p secretfile.Problem) error { return &refusal{p: p} }}
}

// refusedAs returns the Problem err is the refusal of, and true, when it
// is a P.
func refusedAs[P secretfile.Problem](err error) (P, bool) {
	r, ok := errors.AsType[*refusal](err)
	if !ok {
		var none P
		return none, false
	}
	p, ok := r.p.(P)
	return p, ok
}

// refusalText returns the Problem err is the refusal of as fmt prints
// it, or "" when err is no refusal.
func refusalText(err error) string {
	if r, ok := errors.AsType[*refusal](err); ok {
		return fmt.Sprint(r.p)
	}
	return ""
}

// write writes data to the file name in dir, with mode, and returns its
// path.
func write(t *testing.T, dir, name, data string, mode fs.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

// reader reads the file name in dir, by its path or as a credential.
type reader struct {
	name string
	read func(ctx context.Context, dir, name string, r secretfile.Rules) (secretfile.Contents, error)
}

func readers() []reader {
	return []reader{
		{"FromFile", func(ctx context.Context, dir, name string, r secretfile.Rules) (secretfile.Contents, error) {
			return secretfile.FromFile(ctx, filepath.Join(dir, name), r)
		}},
		{"FromCredential", func(ctx context.Context, dir, name string, r secretfile.Rules) (secretfile.Contents, error) {
			return secretfile.FromCredential(ctx, os.DirFS(dir), name, r)
		}},
	}
}

func TestReads(t *testing.T) {
	t.Parallel()

	for _, rd := range readers() {
		t.Run(rd.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			for _, tt := range []struct {
				mode   fs.FileMode
				others bool
			}{{0o400, false}, {0o440, false}, {0o600, false}, {0o444, true}, {0o644, true}} {
				name := fmt.Sprintf("secret-%04o", tt.mode)
				write(t, dir, name, "s3cret\n", tt.mode)
				c, err := rd.read(t.Context(), dir, name, rules(64))
				if err != nil || string(c.Bytes) != "s3cret\n" || c.OthersRead != tt.others {
					t.Errorf("mode %04o: %q, others %v, %v; want the file whole, others %v", tt.mode, c.Bytes, c.OthersRead, err,
						tt.others)
				}
			}
			write(t, dir, "exact", "12345678", 0o400)
			if c, err := rd.read(t.Context(), dir, "exact", rules(8)); err != nil || len(c.Bytes) != 8 {
				t.Errorf("a file of exactly Max bytes: %q, %v; want it whole", c.Bytes, err)
			}
		})
	}
}

func TestRefuses(t *testing.T) {
	t.Parallel()

	for _, rd := range readers() {
		t.Run(rd.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			write(t, dir, "group-writable", "x", 0o660)
			write(t, dir, "others-writable", "x", 0o602)
			write(t, dir, "large", "123456789", 0o400)
			if err := os.Mkdir(filepath.Join(dir, "directory"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
				t.Fatal(err)
			}
			for _, tt := range []struct {
				name string
				want secretfile.Problem
			}{
				{"group-writable", &secretfile.OthersMayChange{Mode: 0o660}},
				{"others-writable", &secretfile.OthersMayChange{Mode: 0o602}},
				{"large", &secretfile.TooLarge{Max: 8}},
				{"directory", &secretfile.NotRegular{}},
				// Never waited on for a writer: the test would hang.
				{"pipe", &secretfile.NotRegular{}},
			} {
				c, err := rd.read(t.Context(), dir, tt.name, rules(8))
				if got := refusalText(err); got != fmt.Sprint(tt.want) || c.Bytes != nil {
					t.Errorf("%s: %q, %v (%s); want the refusal %#v and nothing read", tt.name, c.Bytes, err, got, tt.want)
				}
			}
			_, err := rd.read(t.Context(), dir, "missing", rules(8))
			if u, ok := refusedAs[*secretfile.Unreadable](err); !ok || !errors.Is(u.Err, fs.ErrNotExist) {
				t.Errorf("a missing file: %v, want *Unreadable wrapping fs.ErrNotExist", err)
			}
		})
	}
}

func TestCheck(t *testing.T) {
	t.Parallel()

	errSize := errors.New("the wrong size")
	for _, rd := range readers() {
		t.Run(rd.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			write(t, dir, "secret", "abc", 0o400)
			r := rules(8)
			sizes := 0
			r.Check = func(fi fs.FileInfo) error {
				sizes++
				if fi.Size() != 4 {
					return errSize
				}
				return nil
			}
			if c, err := rd.read(t.Context(), dir, "secret", r); !errors.Is(err, errSize) || c.Bytes != nil {
				t.Errorf("Check refusing: %q, %v; want Check's error and nothing read", c.Bytes, err)
			}
			if sizes == 0 {
				t.Error("Check was never called")
			}
		})
	}
}

func TestStopped(t *testing.T) {
	t.Parallel()

	for _, rd := range readers() {
		t.Run(rd.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			write(t, dir, "secret", "abc", 0o400)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			_, err := rd.read(ctx, dir, "secret", rules(8))
			if s, ok := refusedAs[*secretfile.Stopped](err); !ok || !errors.Is(s.Err, context.Canceled) {
				t.Errorf("an ended context: %v, want *Stopped wrapping context.Canceled", err)
			}
		})
	}
}

// stoppingFS is a credentials directory whose Stat ends the context, as
// a stop that comes while the credential is looked at, and that counts
// each Open.
type stoppingFS struct {
	fs.FS
	stop  context.CancelFunc
	opens int
}

func (s *stoppingFS) Stat(name string) (fs.FileInfo, error) {
	s.stop()
	return fs.Stat(s.FS, name)
}

func (s *stoppingFS) Open(name string) (fs.File, error) {
	s.opens++
	return s.FS.Open(name)
}

func TestCredentialChecksContextBeforeOpen(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	write(t, dir, "secret", "abc", 0o400)
	ctx, cancel := context.WithCancel(t.Context())
	creds := &stoppingFS{FS: os.DirFS(dir), stop: cancel}
	_, err := secretfile.FromCredential(ctx, creds, "secret", rules(8))
	if _, ok := refusedAs[*secretfile.Stopped](err); !ok || creds.opens != 0 {
		t.Errorf("a stop while the credential is looked at: %v, %d opens; want *Stopped and none", err, creds.opens)
	}
}

func TestBadRules(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := write(t, dir, "secret", "abc", 0o400)
	for _, r := range []secretfile.Rules{{Max: 8}, rules(0), rules(-1)} {
		if _, err := secretfile.FromFile(t.Context(), path, r); err == nil || refusalText(err) != "" {
			t.Errorf("FromFile with %+v: %v, want an error that is no refusal", r, err)
		}
		if _, err := secretfile.FromCredential(t.Context(), os.DirFS(dir), "secret", r); err == nil || refusalText(err) != "" {
			t.Errorf("FromCredential with %+v: %v, want an error that is no refusal", r, err)
		}
	}
	if _, err := secretfile.FromCredential(t.Context(), nil, "secret", rules(8)); err == nil || refusalText(err) != "" {
		t.Errorf("FromCredential with no directory: %v, want an error that is no refusal", err)
	}
}

// TestPipeNotWaitedOn bounds the read of a named pipe in time: an open
// that waited for a writer would never return.
func TestPipeNotWaitedOn(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := secretfile.FromFile(t.Context(), path, rules(8))
		done <- err
	}()
	select {
	case err := <-done:
		if _, ok := refusedAs[*secretfile.NotRegular](err); !ok {
			t.Errorf("a named pipe: %v, want *NotRegular", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("FromFile waited on a named pipe")
	}
}
