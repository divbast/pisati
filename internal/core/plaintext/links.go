// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package plaintext

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// links numbers the addresses a document links to, from 1 in the order
// they first come: one number for each address.
type links struct {
	numbers map[string]int
	order   []string
}

// number returns the number of the address ref, resolved against page
// when page is not nil, in brackets, giving the address the next number
// when it has none yet. A link inside the page, to a fragment alone, and
// a ref that is no URL, have no number.
func (l *links) number(ref string, page *url.URL) (string, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" || strings.HasPrefix(ref, "#") {
		return "", false
	}
	u, err := url.Parse(ref)
	if err != nil {
		return "", false
	}
	if page != nil {
		u = page.ResolveReference(u)
	}
	addr := escape(u.String())
	n, ok := l.numbers[addr]
	if !ok {
		if l.numbers == nil {
			l.numbers = map[string]int{}
		}
		l.order = append(l.order, addr)
		n = len(l.order)
		l.numbers[addr] = n
	}
	return "[" + strconv.Itoa(n) + "]", true
}

// lines returns the list of addresses that ends the text: each on a line
// of its own, after its number.
func (l *links) lines() []string {
	lines := make([]string, len(l.order))
	for i, addr := range l.order {
		lines[i] = "[" + strconv.Itoa(i+1) + "] " + addr
	}
	return lines
}

// escape returns addr with each control character, space and format
// character in it percent-encoded, so that an address is one word that
// never moves the terminal's cursor or reorders its line. url.URL writes its query as it was given.
func escape(addr string) string {
	if strings.IndexFunc(addr, needsEscape) < 0 {
		return addr
	}
	var b strings.Builder
	for _, r := range addr {
		if !needsEscape(r) {
			b.WriteRune(r)
			continue
		}
		for _, c := range []byte(string(r)) {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// needsEscape reports whether r is a control character, a space or a
// format character: an address needs no direction control, and one
// would reorder the line that shows it.
func needsEscape(r rune) bool {
	return unicode.IsControl(r) || unicode.IsSpace(r) || unicode.Is(unicode.Cf, r)
}
