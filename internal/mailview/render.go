// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mailview

import (
	"context"
	"strings"

	"github.com/a-h/templ"
	"github.com/vanng822/go-premailer/premailer"
)

// render writes an HTML message, p's layout around content, then has
// go-premailer inline its stylesheet into each element it styles; what
// premailer cannot inline, the dark block, it leaves in the head.
// Writing to a string does no I/O, so the context is one of its own.
func render(p page, content templ.Component) (string, error) {
	var b strings.Builder
	if err := layout(p).Render(templ.WithChildren(context.Background(), content), &b); err != nil {
		return "", err
	}
	pm, err := premailer.NewPremailerFromString(b.String(), premailer.NewOptions(premailer.WithCssToAttributes(false)))
	if err != nil {
		return "", err
	}
	return pm.Transform()
}
