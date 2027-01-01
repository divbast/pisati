// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package relay_test

import (
	"bytes"
	"encoding/base64"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/mailkit"
	"github.com/pisati-platform/pisati/internal/relay"
	"github.com/pisati-platform/pisati/internal/relay/relaytest"
)

// The account the test relays sign in, and the host the relay is
// greeted as. The password has a letter outside English, so that a leak
// of it in any encoding is easy to find.
const (
	testUsername = "pisati"
	testSeed     = "relay-passwörd-for-the-tests"
	testHelo     = "blog.example"
)

// address parses s, failing the test when it is no address.
func address(t *testing.T, s string) mailkit.Address {
	t.Helper()
	a, err := mailkit.ParseAddress(s)
	if err != nil {
		t.Fatalf("ParseAddress(%q): %v", s, err)
	}
	return a
}

// secret returns s as a Secret.
func secret(t *testing.T, s string) config.Secret {
	t.Helper()
	sec, err := config.NewSecret([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return sec
}

// startRelay starts a relay that signs in the test account, with c's
// other settings.
func startRelay(t *testing.T, c relaytest.Config) *relaytest.Server {
	t.Helper()
	c.Username = testUsername
	if c.Secret == "" {
		c.Secret = testSeed
	}
	return relaytest.Start(t, c)
}

// options returns the Options that reach s as sec, trusting roots.
func options(t *testing.T, s *relaytest.Server, sec config.Security, roots relaytest.CA) relay.Options {
	t.Helper()
	return relay.Options{
		Host: s.Host, Port: s.Port, Security: sec, Username: testUsername, Password: secret(t, testSeed),
		Roots: roots.Pool, Helo: testHelo,
	}
}

// newRelay returns New(o), failing the test on an error.
func newRelay(t *testing.T, o relay.Options) *relay.Relay {
	t.Helper()
	r, err := relay.New(o)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return r
}

// testList is the list a test message's headers name.
var testList = mail.List{ID: "b0bab1e5", Host: "blog.example", UnsubscribeURL: "https://blog.example/_/unsubscribe/tok-en_1"}

// testDate is the date of every test message.
var testDate = time.Date(2026, 12, 10, 9, 30, 0, 0, time.UTC)

// message returns a test message from a blog titled title to to: a post's
// newsletter sent as a test, with the list headers, a text part and an
// HTML part, or no HTML part when html is "".
func message(t *testing.T, title string, to mailkit.Address, html string) relay.Message {
	t.Helper()
	e, err := mail.BlogEnvelope(mail.Sender{Name: title, Address: address(t, "noreply@blog.example")},
		mailkit.Address{}, to, mail.KindTest, testList)
	if err != nil {
		t.Fatalf("BlogEnvelope: %v", err)
	}
	return relay.Message{
		Envelope:  e,
		Subject:   "[Test] A post about cafés",
		Date:      testDate,
		MessageID: mailkit.MessageID([16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}, "blog.example"),
		Flowed: mailkit.EncodeFlowed("A first paragraph that is long enough to be broken across more than one line "+
			"when it is laid out at seventy-two characters.\n\n"+
			"https://blog.example/a-very-long-link-that-has-no-space-in-it-and-is-longer-than-seventy-eight-characters\n", mailkit.FlowedWidth),
		HTML: html,
	}
}

// passwordSeen reports whether b holds the test password, raw or in the
// base64 that PLAIN and LOGIN send it in.
func passwordSeen(b []byte) bool {
	for _, p := range []string{
		testSeed,
		base64.StdEncoding.EncodeToString([]byte(testSeed)),
		base64.StdEncoding.EncodeToString([]byte("\x00" + testUsername + "\x00" + testSeed)),
	} {
		if bytes.Contains(b, []byte(p)) {
			return true
		}
	}
	return false
}
