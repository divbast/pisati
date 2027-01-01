// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"errors"
	"fmt"
	"io/fs"

	"github.com/pisati-platform/pisati/internal/explain"
	"github.com/pisati-platform/pisati/internal/secretfile"
)

// secretModes is what to do about a secret's file that others may change,
// or read.
const secretModes = "Give it mode 0400, or 0440 to let its group read it, and make the user or the group that runs " +
	"Pisati its owner"

// namedSecret is a secret serve reads from a file, as each refusal of the
// file names it: noun, what the file holds, as in "setup token"; max, the
// most of it serve reads; and missing, what to do when there is no such
// file.
type namedSecret struct {
	noun    string
	max     int64
	missing string
}

// rules returns the rules the secret's file is read by, where naming it
// in each refusal: a regular file that neither its group nor others can
// change, of at most s.max bytes.
func (s namedSecret) rules(where string) secretfile.Rules {
	return secretfile.Rules{
		Max: s.max,
		Refuse: func(p secretfile.Problem) error {
			switch p := p.(type) {
			case *secretfile.Stopped:
				return p.Err
			case *secretfile.Unreadable:
				return s.unread(p.Err, where)
			case *secretfile.NotRegular:
				return explain.New(nil, "Pisati cannot use %s, because it is not a regular file. Give the path of the "+
					"regular file that holds the %s", where, s.noun)
			case *secretfile.OthersMayChange:
				return explain.New(nil, "Pisati cannot use %s, because its mode, %04o, lets users other than its owner "+
					"change it. %s", where, p.Mode, secretModes)
			case *secretfile.TooLarge:
				return explain.New(nil, "Pisati cannot use %s, because it holds more than %s, which is far more than "+
					"a %s needs. Check that it is the right file. Pisati does not show what it holds", where,
					explain.Bytes(s.max), s.noun)
			}
			return fmt.Errorf("secretfile gave a problem of the type %T, which serve does not know, which is a bug in "+
				"Pisati", p)
		},
	}
}

// unread is the error for where, the secret's file, that err says Pisati
// cannot open or read.
func (s namedSecret) unread(err error, where string) error {
	reason := err
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		reason = pe.Err
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return explain.New(reason, "Pisati cannot read %s, because there is no such file. %s", where, s.missing)
	case errors.Is(err, fs.ErrPermission):
		return explain.New(reason, "Pisati cannot read %s, because the operating system does not let the user that runs "+
			"Pisati read it. That user needs permission to read the file, and to enter every directory above it", where)
	}
	return explain.New(reason, "Pisati cannot read %s: %s. Check that it names the file that holds the %s, and that "+
		"the user that runs Pisati can read it", where, reason, s.noun)
}
