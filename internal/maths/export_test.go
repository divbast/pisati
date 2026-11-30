// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package maths

// Restyle runs the output pass alone on mathml, for TestRestyle: it
// parses it, restyles it and writes it again, without the allow-list.
func Restyle(mathml string) (string, error) {
	root, err := parse(mathml)
	if err != nil {
		return "", err
	}
	return restyle(root).String(), nil
}
