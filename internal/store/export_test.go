// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package store

import "context"

// Hold is hold, for a test that holds the lock as Migrate and Restore do.
func (l Lock) Hold(ctx context.Context) (unhold func(), err error) {
	_, unhold, err = l.hold(ctx)
	return unhold, err
}
