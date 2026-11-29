// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package account

// ReservedNames returns the reserved usernames, in the order the package
// searches them, so that a test can hold them to the approved list.
func ReservedNames() []string {
	names := reservedNames()
	return names[:]
}
