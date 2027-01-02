// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mailkit

import (
	"encoding/base32"
	"net/url"
	"strings"
	"unicode/utf8"
)

// OneClickPost is the value of the List-Unsubscribe-Post header, and the
// form a mail client posts to unsubscribe in one click (RFC 8058).
const OneClickPost = "List-Unsubscribe=One-Click"

// The key and value of OneClickPost, as a form decoder gives them.
const (
	oneClickKey   = "List-Unsubscribe"
	oneClickValue = "One-Click"
)

// maxEncodedWord is the longest an RFC 2047 encoded word may be, in
// bytes (RFC 2047 section 2).
const maxEncodedWord = 75

// ListID gives the value of a List-Id header (RFC 2919): name as the
// phrase, then id.list.host in angle brackets, as in
// "My Blog" <abc.list.blog.example>. An empty name gives the angle
// brackets alone.
//
// A name of printable ASCII is written as a quoted string, with " and \
// escaped. Any other name, and one that holds =?, which starts an encoded
// word, is written as RFC 2047 encoded words in UTF-8 with the Q encoding,
// each at most 75 bytes, using only the characters RFC 2047 section 5
// allows in a phrase, so the value never holds a line break or a character
// that would end the phrase early. The angle brackets are never encoded, so
// the value must be written to the message as it is.
//
// The value is never folded: the encoded words, and the angle brackets,
// are separated by single spaces, and a long value is one line. The
// caller folds it, replacing a space with a CRLF and a space, to keep the
// header's lines short (RFC 5322 section 2.2.3).
//
// id and host are written as they are: each must be a dot-atom, such as
// a public ID and a host name in ASCII, with no port.
func ListID(name, id, host string) string {
	listID := "<" + id + ".list." + host + ">"
	if name == "" {
		return listID
	}
	return phrase(name) + " " + listID
}

// phrase writes name as a quoted string when it is printable ASCII, and
// as encoded words when it is not, or when it holds =?: a mail client may
// decode what looks encoded in a quoted string too.
func phrase(name string) string {
	printable := !strings.Contains(name, "=?")
	for i := range len(name) {
		if name[i] < ' ' || name[i] > '~' {
			printable = false
			break
		}
	}
	if printable {
		var b strings.Builder
		b.WriteByte('"')
		for i := range len(name) {
			if name[i] == '"' || name[i] == '\\' {
				b.WriteByte('\\')
			}
			b.WriteByte(name[i])
		}
		b.WriteByte('"')
		return b.String()
	}
	return EncodeWords(name)
}

// EncodeWords writes s as RFC 2047 Q-encoded words in UTF-8, separated
// by spaces, never splitting a character between two words. A byte is
// written as itself only when it is a letter, a digit or one of ! * + -
// /, which RFC 2047 section 5 allows in a phrase; a space is written _,
// and every other byte =XX.
func EncodeWords(s string) string {
	const (
		open   = "=?utf-8?q?"
		closer = "?="
		hex    = "0123456789ABCDEF"
		room   = maxEncodedWord - len(open) - len(closer)
	)
	var out, word strings.Builder
	flush := func() {
		if out.Len() > 0 {
			out.WriteByte(' ')
		}
		out.WriteString(open)
		out.WriteString(word.String())
		out.WriteString(closer)
		word.Reset()
	}
	var enc []byte
	for len(s) > 0 {
		_, size := utf8.DecodeRuneInString(s)
		enc = enc[:0]
		for _, c := range []byte(s[:size]) {
			switch {
			case c == ' ':
				enc = append(enc, '_')
			case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9',
				c == '!', c == '*', c == '+', c == '-', c == '/':
				enc = append(enc, c)
			default:
				enc = append(enc, '=', hex[c>>4], hex[c&0x0f])
			}
		}
		if word.Len()+len(enc) > room {
			flush()
		}
		word.Write(enc)
		s = s[size:]
	}
	flush()
	return out.String()
}

// ListUnsubscribe gives the value of a List-Unsubscribe header (RFC
// 2369) for one URL, link: the URL in angle brackets. link must be
// written as url.URL.String writes it, with no space and no angle
// bracket.
func ListUnsubscribe(link string) string {
	return "<" + link + ">"
}

// IsOneClick reports whether a posted form asks to unsubscribe in one
// click (RFC 8058 section 3.1): whether its key List-Unsubscribe has
// exactly one value, and that value is One-Click, matched exactly once
// one trailing CRLF or LF is trimmed. The trim lets a client end an
// urlencoded body with a line break, which a form decoder leaves in the
// value. values is the form as decoded from either
// application/x-www-form-urlencoded or multipart/form-data; other keys
// do not matter.
func IsOneClick(values url.Values) bool {
	got := values[oneClickKey]
	if len(got) != 1 {
		return false
	}
	v, ok := strings.CutSuffix(got[0], "\r\n")
	if !ok {
		v = strings.TrimSuffix(v, "\n")
	}
	return v == oneClickValue
}

// MessageID gives the value of a Message-ID header: random written in
// base32 (RFC 4648, upper case, without padding) as the left part and
// host as the right, in angle brackets, as in <AAISEM…@blog.example>.
// random must come from a source of random bytes, such as crypto/rand,
// so that no two messages share an ID, and host must be a host name in
// ASCII with no port.
func MessageID(random [16]byte, host string) string {
	return "<" + base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(random[:]) + "@" + host + ">"
}
