// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mailkit

import "strings"

// Class is what a sender does with an SMTP reply. The zero Class is
// ClassUnknown.
type Class int

// The classes of a reply.
const (
	// ClassUnknown is a reply whose code is not 2xx, 4xx or 5xx: one
	// outside 200–599, or a 3xx, which asks for more and is never a
	// final answer.
	ClassUnknown Class = iota
	// ClassAccepted is a reply that accepts what was sent.
	ClassAccepted
	// ClassTemporary is a refusal that may pass if the sender tries
	// again later.
	ClassTemporary
	// ClassPermanent is a refusal that will not pass if sent again
	// unchanged.
	ClassPermanent
)

// String names the class in one word.
func (c Class) String() string {
	switch c {
	case ClassAccepted:
		return "accepted"
	case ClassTemporary:
		return "temporary"
	case ClassPermanent:
		return "permanent"
	case ClassUnknown:
		return "unknown"
	default:
		return "unknown"
	}
}

// Reply is an SMTP server's answer: its three-digit code and, when the
// text began with one, its enhanced status code (RFC 3463), such as
// "5.1.1". The zero Reply has class ClassUnknown.
type Reply struct {
	// Code is the reply's basic code, such as 550.
	Code int
	// Enhanced is the enhanced status code as the server wrote it, or
	// empty when the text did not begin with one.
	Enhanced string
}

// ParseReply reads a reply from its code and text, as an SMTP client
// gives them. It keeps code as it is, and takes an enhanced status code
// from the start of text: a class of 2, 4 or 5, then a subject and a
// detail of one to three digits each, all separated by dots and followed
// by white space or the end of the text.
func ParseReply(code int, text string) Reply {
	r := Reply{Code: code}
	end := strings.IndexAny(text, " \t\r\n")
	if end < 0 {
		end = len(text)
	}
	if _, _, ok := parseEnhanced(text[:end]); ok {
		r.Enhanced = text[:end]
	}
	return r
}

// parseEnhanced splits an enhanced status code into its class digit and
// its subject and detail as numbers, so that "5.02.002" and "5.2.2"
// compare equal.
func parseEnhanced(s string) (byte, [2]int, bool) {
	parts := strings.Split(s, ".")
	if len(parts) != 3 || len(parts[0]) != 1 || !strings.ContainsAny(parts[0], "245") {
		return 0, [2]int{}, false
	}
	var nums [2]int
	for i, p := range parts[1:] {
		if p == "" || len(p) > 3 {
			return 0, [2]int{}, false
		}
		for _, d := range []byte(p) {
			if d < '0' || d > '9' {
				return 0, [2]int{}, false
			}
			nums[i] = nums[i]*10 + int(d-'0')
		}
	}
	return parts[0][0], nums, true
}

// Class says what a sender does with the reply. A code outside 200–599
// is ClassUnknown. Otherwise the enhanced status code's class decides
// when there is one, and the basic code's first digit when there is not:
// 2 is ClassAccepted, 4 ClassTemporary, 5 ClassPermanent, and 3
// ClassUnknown. A permanent reply with code 552, or with the enhanced
// code 5.2.2 (mailbox full), is ClassTemporary instead, as RFC 5321
// section 4.5.3.1.10 tells clients to treat 552.
func (r Reply) Class() Class {
	if r.Code < 200 || r.Code > 599 {
		return ClassUnknown
	}
	digit := byte('0' + r.Code/100)
	class, nums, ok := parseEnhanced(r.Enhanced)
	if ok {
		digit = class
	}
	switch digit {
	case '2':
		return ClassAccepted
	case '4':
		return ClassTemporary
	case '5':
		if r.Code == 552 || (ok && nums == [2]int{2, 2}) {
			return ClassTemporary
		}
		return ClassPermanent
	default:
		return ClassUnknown
	}
}
