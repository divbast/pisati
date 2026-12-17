// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"errors"
	"fmt"
)

// depNeed is a field a constructor's Deps must hold: the field's name, what
// it must hold, and whether it is absent.
type depNeed struct {
	field  string
	what   string
	absent bool
}

// missingDeps returns an error naming each of needs that is absent, as a
// bug in the caller of the constructor ctor, whose Deps type is deps; nil
// when none is.
func missingDeps(ctor, deps string, needs ...depNeed) error {
	var errs []error
	for _, n := range needs {
		if n.absent {
			errs = append(errs, fmt.Errorf("%s was given no %s.%s: %s, %s", ctor, deps, n.field, n.what, bug))
		}
	}
	return errors.Join(errs...)
}
