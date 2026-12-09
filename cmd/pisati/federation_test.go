// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"crypto/rand"
	"strings"
	"testing"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/testtier"
)

// httpsSite returns a migrated site served from an https name, as
// federation needs.
func httpsSite(t *testing.T) *site {
	t.Helper()
	s := newSite(t)
	s.env["PISATI_SERVER_BASE_URL"] = "https://blog.example"
	s.migrate(t)
	return s
}

// addBlog stores a blog of the account named after it, with visibility
// visibility, and returns its row.
func addBlog(t *testing.T, s *site, owner account.Account, visibility string) int64 {
	t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	public, err := account.NewPublicID(b)
	if err != nil {
		t.Fatal(err)
	}
	var id int64
	withStore(t, s.state, func(db *store.Store) {
		if err := db.DB().QueryRowContext(t.Context(), `INSERT INTO blogs (public_id, user_id, name, title, description,
			visibility, maths, signature, renderer_version, renderer_fingerprint, rendered_role, render_stamp, created_at)
			VALUES (?, ?, ?, ?, '', ?, 0, '', 0, '', 'user', 'old', 1) RETURNING id`, public.String(), int64(owner.ID),
			owner.Username.String(), owner.Username.String(), visibility).Scan(&id); err != nil {
			t.Fatalf("store the blog: %v", err)
		}
	})
	return id
}

// listed is the record a pisati federation command logs for a domain.
func listed(level, msg, domain string, extra ...string) logged {
	fields := map[string]string{"domain": domain}
	for i := 0; i+1 < len(extra); i += 2 {
		fields[extra[i]] = extra[i+1]
	}
	return logged{level: level, msg: msg, fields: fields}
}

// addFollower stores an account of the server host, whose host key is
// hostKey, that follows the blog.
func addFollower(t *testing.T, s *site, blog int64, host, hostKey string) {
	t.Helper()
	iri := "https://" + host + "/users/u"
	execIn(t, s.state, `INSERT INTO remote_actors (iri, host, host_key, handle, inbox, key_id, public_key, fetched_at, used_at)
		VALUES (?, ?, ?, '@u', ?, ?, 'key', 1, 1)`, iri, host, hostKey, iri+"/inbox", iri+"#key")
	execIn(t, s.state, `INSERT INTO followers (public_id, blog_id, actor_id, follow_iri, created_at)
		VALUES ('f-'||?, ?, (SELECT id FROM remote_actors WHERE iri = ?), 'https://remote.example/follow', 1)`, host, blog, iri)
}

// TestFederationCommands: each pisati federation command says its approved
// line, logs the change, and exits 0; a domain that is none, and a full
// list, are refused with the approved lines and exit 1; list shows both
// lists in full.
func TestFederationCommands(t *testing.T) {
	testtier.Slow(t)
	s := httpsSite(t)
	wantSaid(t, s.run(t, "federation", "list"), "blocked: 0\nallowed: 0\n")

	alice := makeAccount(t, s, "alice", account.RoleOwner, account.StateActive)
	blog := addBlog(t, s, alice, "unlisted")
	addFollower(t, s, blog, "x.other.example", "example.other.x.")
	addFollower(t, s, blog, "keep.example", "example.keep.")

	wantSaidLogging(t, s.run(t, "federation", "block", "other.example"),
		"other.example is blocked, with every server under it. Its 1 follower(s), and its likes and boosts, were removed.\n",
		listed("INFO", "a server was blocked with pisati federation block", "other.example", "followers", "1"))
	wantSaidLogging(t, s.run(t, "federation", "block", "Bad.Example"),
		"bad.example is blocked, with every server under it. Its 0 follower(s), and its likes and boosts, were removed.\n",
		listed("INFO", "a server was blocked with pisati federation block", "bad.example", "followers", "0"))
	if n := query(t, s.state, `SELECT count(*) FROM followers`); n != 1 {
		t.Errorf("%d follows left, want the one of keep.example", n)
	}
	addFollower(t, s, blog, "a.two.example", "example.two.a.")
	addFollower(t, s, blog, "b.two.example", "example.two.b.")
	wantSaidLogging(t, s.run(t, "federation", "block", "two.example"),
		"two.example is blocked, with every server under it. Its 2 follower(s), and its likes and boosts, were removed.\n",
		listed("INFO", "a server was blocked with pisati federation block", "two.example", "followers", "2"))
	wantSaidLogging(t, s.run(t, "federation", "unblock", "two.example"), "two.example is no longer blocked.\n",
		listed("WARN", "a server was unblocked with pisati federation unblock", "two.example", "changed", "true"))
	wantSaidLogging(t, s.run(t, "federation", "allow", "friend.example"),
		"friend.example is on the allow-list. It is used while federation-mode is allow-list.\n",
		listed("WARN", "a server was allowed with pisati federation allow", "friend.example", "changed", "true"))
	wantSaidLogging(t, s.run(t, "federation", "allow", "friend.example"),
		"friend.example is on the allow-list. It is used while federation-mode is allow-list.\n",
		listed("WARN", "a server was allowed with pisati federation allow", "friend.example", "changed", "false"))
	wantSaid(t, s.run(t, "federation", "list"),
		"blocked: 2\n  bad.example\n  other.example\nallowed: 1\n  friend.example\n")

	wantSaidLogging(t, s.run(t, "federation", "unblock", "other.example"), "other.example is no longer blocked.\n",
		listed("WARN", "a server was unblocked with pisati federation unblock", "other.example", "changed", "true"))
	wantSaidLogging(t, s.run(t, "federation", "disallow", "friend.example"), "friend.example is off the allow-list.\n",
		listed("INFO", "a server was taken off the allow-list with pisati federation disallow", "friend.example", "changed", "true"))
	wantSaid(t, s.run(t, "federation", "list"), "blocked: 1\n  bad.example\nallowed: 0\n")

	// A domain that is none: the line says what to type, for every command.
	const refusal = "pisati: Type a domain such as example.social: no scheme, port, path or spaces."
	for _, command := range []string{"block", "unblock", "allow", "disallow"} {
		for _, bad := range []string{"https://x.example", "x.example:8080", "x.example/path", "nodots", "a b.example", ""} {
			wantRefused(t, s.run(t, "federation", command, bad), refusal)
		}
	}
	if r := s.run(t, "federation", "block"); r.code != 2 {
		t.Errorf("pisati federation block with no domain exited %d, want 2", r.code)
	}

	// Full lists refuse a new domain, and take a listed one again.
	execIn(t, s.state, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 9999)
		INSERT INTO federation_domains (domain, list, added_at) SELECT 'd' || i || '.example', 'allow', 1 FROM n`)
	wantRefused(t, s.run(t, "federation", "block", "new.example"),
		"pisati: The two lists hold 10,000 domains together. Remove one first.")
	wantRefused(t, s.run(t, "federation", "allow", "new.example"),
		"pisati: The two lists hold 10,000 domains together. Remove one first.")
	wantSaidLogging(t, s.run(t, "federation", "unblock", "bad.example"), "bad.example is no longer blocked.\n",
		listed("WARN", "a server was unblocked with pisati federation unblock", "bad.example", "changed", "true"))
	wantSaidLogging(t, s.run(t, "federation", "allow", "new.example"),
		"new.example is on the allow-list. It is used while federation-mode is allow-list.\n",
		listed("WARN", "a server was allowed with pisati federation allow", "new.example", "changed", "true"))
}

// TestFederationStatusAndKeys: status shows the settings, the counts and
// the failing servers; rotate-key says the approved lines for the site and
// for a blog, and refuses a name that is no blog and a blog that is not on
// the fediverse, changing no key.
func TestFederationStatusAndKeys(t *testing.T) {
	testtier.Slow(t)
	s := httpsSite(t)
	s.servedOnce(t)
	const none = "blogs on the fediverse: 0\nfollowers: 0\nfollower servers: 0\nblocked domains: 0\n" +
		"allowed domains: 0\nservers failing: 0\n"
	wantSaid(t, s.run(t, "federation", "status"), starterFederation+none)

	alice := makeAccount(t, s, "alice", account.RoleOwner, account.StateActive)
	blog := addBlog(t, s, alice, "public")
	addFollower(t, s, blog, "keep.example", "example.keep.")
	execIn(t, s.state, `INSERT INTO remote_hosts (host, failing_since, failing_days, last_failed_day) VALUES ('dead.example', 1, 1, 0)`)
	// The blog is public, but federation is off: none is on the fediverse.
	r := s.mustRun(t, "federation", "status")
	if !strings.HasPrefix(r.stdout, starterFederation+"blogs on the fediverse: 0\nfollowers: 1\nfollower servers: 1\n"+
		"blocked domains: 0\nallowed domains: 0\nservers failing: 1\n  dead.example, for ") ||
		!strings.HasSuffix(r.stdout, " days\n") {
		t.Errorf("status = %q, want the counts and dead.example failing for days", r.stdout)
	}

	// While federation is off the blog is not on the fediverse.
	wantRefused(t, s.run(t, "federation", "rotate-key", "alice"),
		"pisati: No key was changed: alice is not a blog that is on the fediverse.")
	wantRefused(t, s.run(t, "federation", "rotate-key", "nobody"),
		"pisati: No key was changed: nobody is not a blog that is on the fediverse.")
	wantRefused(t, s.run(t, "federation", "rotate-key", "Not A Name"),
		"pisati: No key was changed: Not A Name is not a blog that is on the fediverse.")
	if n := query(t, s.state, `SELECT count(*) FROM local_actors`); n != 0 {
		t.Errorf("refused rotations made %d actor rows", n)
	}

	s.mustRun(t, "settings", "set", "federation", "on")
	if r := s.mustRun(t, "federation", "status"); !strings.Contains(r.stdout, "federation: on\n") ||
		!strings.Contains(r.stdout, "blogs on the fediverse: 1\n") {
		t.Errorf("status with federation on = %q, want the blog counted", r.stdout)
	}
	r = s.mustRun(t, "federation", "rotate-key", "alice")
	if r.stdout != "The blog alice has a new key. Its followers' servers are being told.\n" {
		t.Errorf("rotate-key alice said %q", r.stdout)
	}
	if recs := s.recordsOf(t, r); len(recs) != 2 || recs[0]["msg"] != "a fediverse key was made" ||
		recs[1]["msg"] != "a fediverse key was replaced with pisati federation rotate-key" {
		t.Errorf("rotate-key alice logged %v, want the key made, then the command's record", recs)
	}
	for _, rec := range s.recordsOf(t, r) {
		if strings.Contains(r.stderr, "PUBLIC KEY") || strings.Contains(r.stderr, "alice") || rec["actor"] == "" {
			t.Errorf("a record holds a key or a name, or no actor: %v", rec)
		}
	}
	// Its follower's server is told: the actor's Update waits in the
	// outbox, its fan-out queued, which only a command that registers the
	// workers that send can queue.
	if n := query(t, s.state, `SELECT count(*) FROM outbox WHERE kind = 'actor-update'`); n != 1 {
		t.Errorf("%d actor updates in the outbox after rotate-key, want 1", n)
	}
	first := query(t, s.state, `SELECT length(public_key) FROM local_actors WHERE blog_id = ?`, blog)
	if first == 0 {
		t.Errorf("the blog has no key after rotate-key")
	}
	site := map[string]string{"actor": "site"}
	wantSaidLogging(t, s.run(t, "federation", "rotate-key", "site"),
		"The site's key is new. Servers fetch it again when they next check a signature.\n",
		logged{level: "INFO", msg: "a fediverse key was made", fields: site},
		logged{level: "INFO", msg: "a fediverse key was replaced with pisati federation rotate-key", fields: site},
	)
	if n := query(t, s.state, `SELECT count(*) FROM local_actors`); n != 2 {
		t.Errorf("%d actor rows, want the blog's and the site's", n)
	}
}

// TestSettingsShowsFederation: settings show writes the three federation
// settings; settings set changes them, logs each, refuses federation for
// the site's address and for members-only with the approved lines, and
// refuses members-only while federation is on.
func TestSettingsShowsFederation(t *testing.T) {
	testtier.Slow(t)
	// A site at http on localhost cannot turn federation on.
	local := newSite(t)
	local.migrate(t)
	wantSaid(t, local.run(t, "settings", "show"), starterShow)
	const address = "pisati: Federation stays off: the site's address (server.base_url, PISATI_SERVER_BASE_URL) must be " +
		"https, with a host name and no port. Other servers find blogs as name@host."
	wantRefused(t, local.run(t, "settings", "set", "federation", "on"), address)
	wantSaid(t, local.run(t, "settings", "show"), starterShow)

	s := httpsSite(t)
	wantSaidLogging(t, s.run(t, "settings", "set", "federation", "on"),
		"Federation is on. Public blogs can be followed from other servers. Posts already published are not sent; new ones are.\n",
		settingSet("WARN", "federation", "off", "on"))
	wantSaidLogging(t, s.run(t, "settings", "set", "federation-mode", "allow-list"),
		"The setting federation-mode is now allow-list.\n", settingSet("INFO", "federation-mode", "open", "allow-list"))
	wantSaidLogging(t, s.run(t, "settings", "set", "nodeinfo-usage", "on"), "The setting nodeinfo-usage is now on.\n",
		settingSet("WARN", "nodeinfo-usage", "off", "on"))
	wantSaid(t, s.run(t, "settings", "show"), strings.Replace(starterShow, starterFederation,
		"federation: on\nfederation-mode: allow-list\nnodeinfo-usage: on\n", 1))
	wantRefused(t, s.run(t, "settings", "set", "federation-mode", "closed"),
		`pisati: "closed" is not a value of federation-mode. Give open or allow-list.`)
	wantRefused(t, s.run(t, "settings", "set", "federation", "maybe"),
		`pisati: "maybe" is not a value of federation. Give on or off.`)

	wantRefused(t, s.run(t, "settings", "set", "members-only", "on"),
		`pisati: Members-only stays off while federation is on. Run "pisati settings set federation off" first.`)
	wantSaidLogging(t, s.run(t, "settings", "set", "federation", "off"), "The setting federation is now off.\n",
		settingSet("INFO", "federation", "on", "off"))
	s.mustRun(t, "settings", "set", "members-only", "on")
	wantRefused(t, s.run(t, "settings", "set", "federation", "on"),
		`pisati: Federation stays off while the site is for members only. Run "pisati settings set members-only off" first.`)
}

// TestRotateKeyOnASiteThatCannotFederate: at an http address, no key is
// changed, and the operator is told why, as for federation on, not given
// the internal error; a blog is told it is not on the fediverse.
func TestRotateKeyOnASiteThatCannotFederate(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.migrate(t)
	s.servedOnce(t)
	alice := makeAccount(t, s, "alice", account.RoleOwner, account.StateActive)
	addBlog(t, s, alice, "public")
	wantRefused(t, s.run(t, "federation", "rotate-key", "site"),
		"pisati: No key was changed: the site's address (server.base_url, PISATI_SERVER_BASE_URL) must be https, with a "+
			"host name and no port. Other servers find blogs as name@host.")
	wantRefused(t, s.run(t, "federation", "rotate-key", "alice"),
		"pisati: No key was changed: alice is not a blog that is on the fediverse.")
	if n := query(t, s.state, `SELECT count(*) FROM local_actors`); n != 0 {
		t.Errorf("refused rotations made %d actor rows", n)
	}
}
