// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package interop_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// mastodonExpect is how Mastodon shows what Pisati sends.
var mastodonExpect = expect{
	// An article is its title, its summary and a link to its page: not
	// its full text.
	article: func(s status, p post) error {
		for _, want := range []string{articleTitle, articleStart, p.url()} {
			if !strings.Contains(s.Content, want) {
				return fmt.Errorf("the article's content lacks %q: %q", want, s.Content)
			}
		}
		if strings.Contains(s.Content, articleLast) {
			return fmt.Errorf("the article's content holds its full text, %q: %q", articleLast, s.Content)
		}
		return nil
	},
	// A Reject of a follow it made ends the follow.
	rejectEndsFollow: true,
	// Mastodon signs a delivery by draft-cavage first, and, answered
	// 401, sends it again signed by RFC 9421.
	captures: func(inbox []record) []fixture {
		cavage, ok := firstWith(inbox, func(r record) bool { return !r.rfc9421() && r.Status == http.StatusUnauthorized })
		if !ok {
			return nil
		}
		rfc, ok := firstWith(inbox, func(r record) bool { return r.rfc9421() && r.Status == http.StatusAccepted })
		if !ok {
			return nil
		}
		return []fixture{
			{"mastodon-cavage.txt", "Mastodon 5.0.0's first delivery of a Follow, signed by draft-cavage-12.", cavage},
			{"mastodon-rfc9421.txt", "Mastodon 5.0.0's second delivery of the same Follow, signed by RFC 9421.", rfc},
		}
	},
	// Mastodon, with AUTHORIZED_FETCH on, serves no actor to a request
	// with no signature, so its console writes the account's actor.
	keyDocument: func(t *testing.T, x *world, _ string) []byte {
		t.Helper()
		name, _, _ := strings.Cut(x.r.handle, "@")
		const script = `account = Account.find_local!(ARGV[0])
puts "ACTOR=" + ActiveModelSerializers::SerializableResource.new(account,
  serializer: ActivityPub::ActorSerializer, adapter: ActivityPub::Adapter).to_json`
		out, err := x.lab.Exec(t.Context(), "mastodon-web", "bin/rails", "runner", script, name)
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(out) {
			if doc, ok := strings.CutPrefix(strings.TrimSpace(line), "ACTOR="); ok {
				return []byte(doc)
			}
		}
		t.Fatalf("Mastodon's console wrote no actor: %s", out)
		return nil
	},
}
