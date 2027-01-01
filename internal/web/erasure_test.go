// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

// The machinery of TestDeleteErasesAtOnce, which reads the schema itself:
// every table, each one's foreign keys, the tables an account's rows are
// in by their cascades, and the rows an account holds in each; and the
// fixture that gives an account a row in every such table.

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3/driver"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
)

// siteTables are the tables that hold no row of any one account, by their
// names, each with why: a deletion leaves them as they are, but for the
// two that take what it leaves behind.
var siteTables = map[string]string{
	"username_tombstones": "the deleted accounts' usernames: the deletion adds one",
	"ended_sessions":      "the ID hashes of ended sessions: the deletion's sessions add theirs, by trigger",
	"site_settings":       "the site's settings",
	"name_failures":       "the throttle's counts of every name typed, real or not, under a keyed hash",
	"name_failure_count":  "how many names the throttle counts",
	"throttle_key":        "the key the throttle keeps names under",
	"password_pepper":     "the pepper every password is hashed under",
	"security_log_key":    "the key every security log is chained under",
	"keyset":              "the data keys",
	"goose_db_version":    "the schema's versions",
	"embed_hosts":         "the hosts every safe-set post may embed from",
	"search_state":        "the versions the search indexes were made with",
	"federation_domains":  "the servers the operator blocks or allows",
	"remote_actors":       "the accounts of other servers the site has heard of, which no account owns: a deletion takes those only its rows named",
	"remote_hosts":        "what is known of the servers the site sends to",
	"local_actors":        "the accounts that sign: a deleted blog's that has signed keeps its row, with the blog gone, for its address",
	"mail_key":            "the key mail's lookups and unsubscribe links are made under",
	"mail_windows":        "the windows that limit mail to one address, account or name, each under a keyed hash",
	"admin_messages":      "the text of the site's admin messages to every account",
	"admin_history":       "the record of the changes the site's admins made, which outlives the accounts and blogs it names",
	"site_pages":          "the site's About and Privacy pages",
}

// isIndexTable reports whether name is a full-text index over
// search_docs, or one of the tables FTS5 keeps it in. Their rows are the
// documents' words, which the triggers on search_docs keep in step with
// it: they hold no foreign key, and FTS5's own check compares them with
// search_docs.
func isIndexTable(name string) bool {
	for _, index := range []string{"search_words", "search_trigram"} {
		if rest, ok := strings.CutPrefix(name, index); ok && (rest == "" || slices.Contains(
			[]string{"_data", "_idx", "_docsize", "_config"}, rest)) {
			return true
		}
	}
	return false
}

// isRiverTable reports whether name is one of River's own job tables,
// which hold jobs, none of them an account's.
func isRiverTable(name string) bool {
	return strings.HasPrefix(name, "river_")
}

// fk is a foreign key of a table: its column, the table and column it
// names, and what deleting the row it names does.
type fk struct {
	from, table, to, onDelete string
}

// row is one row of a table, its values by column.
type row map[string]any

// key returns r as one string, so that rows compare.
func (r row) key() string {
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(r)) {
		fmt.Fprintf(&b, "%s=%#v;", k, r[k])
	}
	return b.String()
}

// schemaTables returns every table of the database, but SQLite's own, and
// each one's foreign keys.
func (p *pisati) schemaTables() map[string][]fk {
	p.t.Helper()
	ctx := p.t.Context()
	rows, err := p.store.DB().QueryContext(ctx,
		`SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite\_%' ESCAPE '\'`)
	if err != nil {
		p.t.Fatal(err)
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			p.t.Fatal(err)
		}
		names = append(names, n)
	}
	if err := firstErr(rows.Err(), rows.Close()); err != nil {
		p.t.Fatal(err)
	}
	out := map[string][]fk{}
	for _, n := range names {
		keys, err := p.store.DB().QueryContext(ctx,
			`SELECT "from", "table", coalesce("to", ''), on_delete FROM pragma_foreign_key_list(?)`, n)
		if err != nil {
			p.t.Fatal(err)
		}
		out[n] = []fk{}
		for keys.Next() {
			var k fk
			if err := keys.Scan(&k.from, &k.table, &k.to, &k.onDelete); err != nil {
				p.t.Fatal(err)
			}
			if k.to == "" {
				k.to = "id"
			}
			out[n] = append(out[n], k)
		}
		if err := firstErr(keys.Err(), keys.Close()); err != nil {
			p.t.Fatal(err)
		}
	}
	return out
}

// firstErr returns the first of errs that is not nil.
func firstErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// tableRows returns every row of table.
func (p *pisati) tableRows(table string) []row {
	p.t.Helper()
	rows, err := p.store.DB().QueryContext(p.t.Context(), `SELECT * FROM "`+table+`"`)
	if err != nil {
		p.t.Fatal(err)
	}
	cols, err := rows.Columns()
	if err != nil {
		p.t.Fatal(err)
	}
	var out []row
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			p.t.Fatal(err)
		}
		r := row{}
		for i, c := range cols {
			r[c] = vals[i]
		}
		out = append(out, r)
	}
	if err := firstErr(rows.Err(), rows.Close()); err != nil {
		p.t.Fatal(err)
	}
	return out
}

// holds gives a a row in every table that keeps an account's rows: a
// password, an app and its recovery codes, a passkey, a link to the
// provider, an invite of its own, a one-time link, a flow, a browser it
// signed in from, a notice, two sessions, one of which dismissed the
// notice, its security log, and a blog with its CSS and a post, which
// has a revision, a working render, a slug, a tag and a share link, and
// the name of a blog it deleted; and, for its blog, an actor with a
// follower, a block, a like, a mention and an activity of its post waiting
// for an inbox, from a remote account. It returns the cookie of a session.
func (p *pisati) holds(a account.Account) *http.Cookie {
	p.t.Helper()
	p.password(a, "a passphrase of some length")
	p.totp(a)
	p.recoveryCodes(a)
	p.passkey(a)
	p.signIn(a, auth.MethodPasskey, auth.Agent{Browser: auth.BrowserChrome, System: auth.SystemLinux})
	c := p.signIn(a, auth.MethodPasskey, firefoxOnMac)
	now := time.Now().UnixMilli()
	later := now + time.Hour.Milliseconds()
	public := func() string {
		var b [16]byte
		if _, err := rand.Read(b[:]); err != nil {
			p.t.Fatal(err)
		}
		id, err := account.NewPublicID(b)
		if err != nil {
			p.t.Fatal(err)
		}
		return id.String()
	}
	hash := func(what string) []byte {
		h := sha256.Sum256([]byte(what + a.PublicID.String()))
		return h[:]
	}
	p.exec(`INSERT INTO oidc_identities (user_id, issuer, subject, created_at) VALUES (?, 'https://id.example', ?, ?)`,
		a.ID, "subject-"+a.PublicID.String(), now)
	p.exec(`INSERT INTO invites (public_id, token_hash, maker_id, made_by, max_uses, expires_at, created_at)
		VALUES (?, ?, ?, 'user', 5, ?, ?)`, public(), hash("invite"), a.ID, later, now)
	p.exec(`INSERT INTO one_time_links (token_hash, user_id, purpose, created_at, expires_at)
		VALUES (?, ?, 'password', ?, ?)`, hash("link"), a.ID, now, later)
	p.exec(`INSERT INTO flows (id_hash, kind, user_id, payload, agent_browser, agent_system, created_at, expires_at)
		VALUES (?, 'totp-setup', ?, x'00', 'firefox', 'macos', ?, ?)`, hash("flow"), a.ID, now, later)
	p.exec(`INSERT INTO device_cookies (token_hash, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)`,
		hash("device"), a.ID, now, later)
	notice := public()
	p.exec(`INSERT INTO notices (public_id, user_id, kind, created_at, expires_at)
		VALUES (?, ?, 'method-changed', ?, ?)`, notice, a.ID, now, later)
	p.exec(`INSERT INTO notice_dismissals (notice_id, session_id)
		SELECT n.id, s.id FROM notices AS n, sessions AS s WHERE n.public_id = ? AND s.user_id = ? LIMIT 1`, notice, a.ID)
	blog, post := public(), public()
	p.exec(`INSERT INTO blogs (public_id, user_id, name, title, visibility, renderer_version, renderer_fingerprint,
		rendered_role, render_stamp, created_at) VALUES (?, ?, ?, 'A blog', 'unlisted', 1, '', 'user', '', ?)`, blog, a.ID, "b"+blog[:12], now)
	p.exec(`INSERT INTO blog_css (blog_id, source, rewritten, hash, remote_fonts, rewritten_role, updated_at)
		SELECT id, 'p { color: red }', '', ?, 0, 'user', ? FROM blogs WHERE public_id = ?`,
		hex.EncodeToString(hash("css")), now, blog)
	p.exec(`INSERT INTO posts (public_id, blog_id, kind, state, slug, body, lang, dir, created_at, updated_at)
		SELECT ?, id, 'post', 'draft', 'a-post', 'The text of a post.', 'en', 'auto', ?, ? FROM blogs WHERE public_id = ?`,
		post, now, now, blog)
	render := `'<p>The text of a post.</p>', 'The text of a post.', 'The text of a post.', '["Go"]', 0, 0, 0, 0, 0, 1, 'user'`
	p.exec(`INSERT INTO revisions (post_id, number, role, title, body, font, lang, dir, saved_at, html, summary,
		display_title, tags, needs_maths, needs_code, needs_styles, signature_hidden, maths_failed, renderer_version,
		rendered_role, render_stamp, renderer_fingerprint)
		SELECT id, 1, 'saved', '', body, 'serif', 'en', 'auto', ?, `+render+`, 'stamp', '' FROM posts WHERE public_id = ?`,
		now, post)
	p.exec(`INSERT INTO working_renders (post_id, version, stamp, html, summary, display_title, tags, needs_maths,
		needs_code, needs_styles, signature_hidden, maths_failed, renderer_version, rendered_role)
		SELECT id, 1, 'stamp', `+render+` FROM posts WHERE public_id = ?`, post)
	p.exec(`INSERT INTO post_slugs (blog_id, slug, post_id, current, made_at)
		SELECT blog_id, slug, id, 1, ? FROM posts WHERE public_id = ?`, now, post)
	p.exec(`INSERT INTO post_tags (post_id, blog_id, tag_key, written)
		SELECT id, blog_id, 'go', 'Go' FROM posts WHERE public_id = ?`, post)
	p.exec(`INSERT INTO share_links (post_id, token_hash, created_at, expires_at)
		SELECT id, ?, ?, ? FROM posts WHERE public_id = ?`, hash("share"), now, later, post)
	p.exec(`INSERT INTO blog_unlocks (token_hash, blog_id, created_at, expires_at)
		SELECT ?, id, ?, ? FROM blogs WHERE public_id = ?`, hash("unlock"), now, later, blog)
	for _, audience := range []string{"public", "writer"} {
		p.exec(`INSERT INTO search_docs (post_id, blog_id, audience, title, tags, body)
			SELECT id, blog_id, ?, 'A post', 'Go', ? FROM posts WHERE public_id = ?`,
			audience, "The text of a post by "+a.PublicID.String(), post)
	}
	remote := hex.EncodeToString(hash("remote"))
	p.exec(`INSERT INTO remote_actors (iri, host, host_key, handle, inbox, key_id, public_key, fetched_at, used_at)
		VALUES (?, 'far.example', 'example.far.', ?, ?, ?, 'pem', ?, ?)`, "https://far.example/users/"+remote, "r"+remote[:12]+"@far.example",
		"https://far.example/users/"+remote+"/inbox", "https://far.example/users/"+remote+"#main-key", now, now)
	p.exec(`INSERT INTO local_actors (public_id, blog_id, made_at) SELECT public_id, id, ? FROM blogs WHERE public_id = ?`, now, blog)
	p.exec(`INSERT INTO followers (public_id, blog_id, actor_id, follow_iri, created_at)
		SELECT ?, b.id, a.id, 'https://far.example/follow/' || ?, ? FROM blogs AS b, remote_actors AS a
		WHERE b.public_id = ? AND a.iri = ?`, public(), remote, now, blog, "https://far.example/users/"+remote)
	p.exec(`INSERT INTO blog_blocks (public_id, blog_id, actor_iri, handle, created_at)
		SELECT ?, id, 'https://blocked.example/users/x', 'x@blocked.example', ? FROM blogs WHERE public_id = ?`, public(), now, blog)
	p.exec(`INSERT INTO reactions (post_id, number, kind, actor_id, activity_iri, created_at)
		SELECT p.id, 0, 'like', a.id, 'https://far.example/like/' || ?, ? FROM posts AS p, remote_actors AS a
		WHERE p.public_id = ? AND a.iri = ?`, remote, now, post, "https://far.example/users/"+remote)
	p.exec(`INSERT INTO post_mentions (post_id, written, actor_id, link, resolved_at)
		SELECT p.id, '@r@far.example', a.id, a.iri, ? FROM posts AS p, remote_actors AS a WHERE p.public_id = ? AND a.iri = ?`,
		now, post, "https://far.example/users/"+remote)
	p.exec(`INSERT INTO outbox (actor_id, kind, post_id, number, created_at)
		SELECT l.id, 'create', p.id, 0, ? FROM posts AS p, local_actors AS l WHERE p.public_id = ? AND l.public_id = ?`, now, post, blog)
	p.exec(`INSERT INTO outbox_inboxes (outbox_id, inbox, host)
		SELECT o.id, 'https://far.example/inbox', 'far.example' FROM outbox AS o, posts AS p WHERE o.post_id = p.id AND p.public_id = ?`, post)
	p.exec(`INSERT INTO account_addresses (user_id, address, lookup, confirmed_at) VALUES (?, x'01', ?, ?)`,
		a.ID, hash("address"), now)
	p.exec(`INSERT INTO address_changes (public_id, user_id, kind, new_address, new_lookup, old_address, confirm_token,
		created_at, confirm_by, report_by) VALUES (?, ?, 'change', x'02', ?, x'01', ?, ?, ?, ?)`,
		public(), a.ID, hash("new address"), hash("confirm"), now, later, later)
	p.exec(`INSERT INTO reset_tokens (user_id, token, made_at, expires_at) VALUES (?, ?, ?, ?)`, a.ID, hash("reset"), now, later)
	p.exec(`INSERT INTO subscribers (public_id, blog_id, address, lookup, created_at, confirmed_at, nonce)
		SELECT ?, id, x'03', ?, ?, ?, zeroblob(16) FROM blogs WHERE public_id = ?`, public(), hash("subscriber"), now, now, blog)
	p.exec(`INSERT INTO blog_reply_to (blog_id, address, confirmed_at) SELECT id, x'04', ? FROM blogs WHERE public_id = ?`, now, blog)
	p.exec(`INSERT INTO mailings (public_id, kind, post_id, blog_id, due_at, cutoff_at)
		SELECT ?, 'newsletter', id, blog_id, ?, ? FROM posts WHERE public_id = ?`, public(), now, later, post)
	p.exec(`INSERT INTO mailing_recipients (mailing_id, chunk, subscriber_id)
		SELECT m.id, 0, s.id FROM mailings AS m, subscribers AS s, posts AS p
		WHERE m.post_id = p.id AND s.blog_id = p.blog_id AND p.public_id = ?`, post)
	p.exec(`INSERT INTO mail_outbox (kind, user_id, created_at, cutoff_at, next_at) VALUES ('new-browser', ?, ?, ?, ?)`,
		a.ID, now, later, later)
	report := public()
	p.exec(`INSERT INTO fed_reports (public_id, blog_id, host, comment, made_at)
		SELECT ?, id, 'far.example', 'A report.', ? FROM blogs WHERE public_id = ?`, report, now, blog)
	p.exec(`INSERT INTO fed_report_posts (report_id, post_id)
		SELECT r.id, p.id FROM fed_reports AS r, posts AS p WHERE r.public_id = ? AND p.public_id = ?`, report, post)
	p.exec(`INSERT INTO api_tokens (public_id, user_id, name, digest, may_read, may_create, may_update, may_delete,
		all_blogs, created_at, expires_at) VALUES (?, ?, 'a token', ?, 1, 0, 0, 0, 0, ?, ?)`,
		public(), a.ID, hash("token"), now, later)
	p.exec(`INSERT INTO api_token_blogs (token_id, blog_id) SELECT t.id, b.id FROM api_tokens AS t, blogs AS b
		WHERE t.user_id = ? AND b.public_id = ?`, a.ID, blog)
	p.exec(`INSERT INTO app_codes (digest,user_id,blog_id,client_id,client_name,redirect_uri,challenge,
        may_read,may_create,may_update,may_delete,may_draft,profile,created_at,expires_at)
        SELECT ?, ?, id, 'client', 'name', 'uri', 'challenge', 0,0,0,0,0,1,?,? FROM blogs WHERE public_id = ?`,
		hash("app code"), a.ID, now, later, blog)
	deleted := "d" + blog[:12]
	p.exec(`INSERT INTO username_tombstones (username) VALUES (?)`, deleted)
	p.exec(`INSERT INTO blog_tombstones (user_id, name) VALUES (?, ?)`, a.ID, deleted)
	return c
}

// heldTables returns each table of tables an account's rows are in: users,
// and each table whose ON DELETE CASCADE keys lead to one of them.
func heldTables(tables map[string][]fk) map[string]bool {
	held := map[string]bool{"users": true}
	for changed := true; changed; {
		changed = false
		for name, keys := range tables {
			for _, k := range keys {
				if k.onDelete == "CASCADE" && held[k.table] && !held[name] {
					held[name], changed = true, true
				}
			}
		}
	}
	return held
}

// accountRows returns, for each table held names, the keys of the rows of
// before that the account user holds: its users row, and each row whose
// cascading key names a row it holds, however far down.
func accountRows(tables map[string][]fk, before map[string][]row, held map[string]bool, user auth.UserID,
) map[string]map[string]bool {
	theirs := map[string]map[string]bool{"users": {}}
	for _, r := range before["users"] {
		if r["id"] == int64(user) {
			theirs["users"][r.key()] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for name, keys := range tables {
			if name == "users" || !held[name] {
				continue
			}
			if theirs[name] == nil {
				theirs[name] = map[string]bool{}
			}
			for _, k := range keys {
				if k.onDelete != "CASCADE" || !held[k.table] {
					continue
				}
				parents := columnOf(before, theirs, k.table, k.to)
				for _, r := range before[name] {
					if r[k.from] != nil && slices.ContainsFunc(parents, func(v any) bool { return v == r[k.from] }) &&
						!theirs[name][r.key()] {
						theirs[name][r.key()], changed = true, true
					}
				}
			}
		}
	}
	return theirs
}

// columnOf returns the values of column col of the rows of table, in
// before, whose keys theirs holds.
func columnOf(before map[string][]row, theirs map[string]map[string]bool, table, col string) []any {
	var out []any
	for _, r := range before[table] {
		if theirs[table][r.key()] {
			out = append(out, r[col])
		}
	}
	return out
}

// The words of the post TestDeletedPostLeavesNoIndexBytes erases, each
// found nowhere else in the database: a Latin one, written with a capital
// in the title, a Persian one, three Han characters and a Cyrillic one,
// whose letters take two bytes each, so that every run of three of them is
// six bytes, which random bytes hold by chance only negligibly often.
const (
	erasedLatin    = "Zyqjoxvukwaj"
	erasedPersian  = "ژرفانشیب"
	erasedHan      = "鑻龘靐"
	erasedCyrillic = "Щъжчцйфяы"
)

// erasedNeedles are the byte strings none of which may be left once the
// post is deleted: each word as written, the Latin and Cyrillic ones in
// lower case, as both indexes hold them, every run of three letters of the
// Cyrillic one, as the trigram index holds it, and each pair of Han
// characters. Each Han character alone is three bytes, which random bytes
// hold by chance too often for a scan of the whole file: erasedSingles are
// checked in the indexes' own tables instead.
func erasedNeedles() [][]byte {
	lower := []rune(strings.ToLower(erasedCyrillic))
	needles := [][]byte{
		[]byte(erasedLatin), []byte(strings.ToLower(erasedLatin)), []byte(erasedPersian), []byte(erasedHan),
		[]byte(erasedCyrillic), []byte(string(lower)),
		[]byte("鑻龘"), []byte("龘靐"),
	}
	for i := range len(lower) - 2 {
		needles = append(needles, []byte(string(lower[i:i+3])))
	}
	return needles
}

// erasedSingles are the Han characters of erasedHan, each alone.
var erasedSingles = []string{"鑻", "龘", "靐"}

// indexPagesHolding returns how many rows of the tables the two full-text
// indexes keep their segments and keys in, in db, hold the bytes of s.
// (Their _docsize tables hold only each document's size.)
func indexPagesHolding(t *testing.T, db *sql.DB, s string) int {
	t.Helper()
	total := 0
	for _, table := range []string{"search_words_data", "search_words_idx", "search_trigram_data", "search_trigram_idx"} {
		column := "block"
		if strings.HasSuffix(table, "_idx") {
			column = "term"
		}
		var n int
		if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM `+table+` WHERE instr(`+column+`, ?)`,
			[]byte(s)).Scan(&n); err != nil {
			t.Fatal(err)
		}
		total += n
	}
	return total
}

// diskBytes returns the site's database file and its write-ahead log, as
// one run of bytes.
func (p *pisati) diskBytes() []byte {
	p.t.Helper()
	path := p.store.Path()
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		p.t.Fatal(err)
	}
	defer func() {
		if err := root.Close(); err != nil {
			p.t.Error(err)
		}
	}()
	var all []byte
	for _, name := range []string{filepath.Base(path), filepath.Base(path) + "-wal"} {
		b, err := root.ReadFile(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			p.t.Fatal(err)
		}
		all = append(all, b...)
	}
	return all
}

// backup returns a backup of the site's database, made now: its bytes, and
// the database opened read-only.
func (p *pisati) backup() ([]byte, *sql.DB) {
	p.t.Helper()
	dir := p.t.TempDir()
	if err := p.store.Backup(p.t.Context(), filepath.Join(dir, "backup.db")); err != nil {
		p.t.Fatalf("Backup: %v", err)
	}
	db, err := driver.Open("file:"+filepath.ToSlash(filepath.Join(dir, "backup.db"))+"?mode=ro", nil)
	if err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(func() {
		if err := db.Close(); err != nil {
			p.t.Error(err)
		}
	})
	root, err := os.OpenRoot(dir)
	if err != nil {
		p.t.Fatal(err)
	}
	defer func() {
		if err := root.Close(); err != nil {
			p.t.Error(err)
		}
	}()
	b, err := root.ReadFile("backup.db")
	if err != nil {
		p.t.Fatal(err)
	}
	return b, db
}

// TestDeletedPostLeavesNoIndexBytes: a published post's three words, found
// by a search of its blog and by its writer's, are left in neither the
// database file, its write-ahead log nor a backup made afterwards, once the
// post is deleted on its page, once its blog is, and once its account is:
// neither full-text index keeps what the deletion removed from it.
func TestDeletedPostLeavesNoIndexBytes(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		// erase deletes what holds the post, through the page that does.
		erase func(p *pisati, bw blogWriter, id account.PublicID)
	}{
		{"its post", func(p *pisati, bw blogWriter, id account.PublicID) {
			target := "/posts/" + id.String() + "/delete"
			if w := p.post(target, url.Values{"blog": {bw.blog.PublicID.String()}}, bw.cookie); w.Code != http.StatusOK {
				t.Fatalf("deleting the post = %d, want 200", w.Code)
			}
		}},
		{"its blog", func(p *pisati, bw blogWriter, _ account.PublicID) {
			if w := p.deleteBlog(bw.blog.PublicID, bw.blog.Name.String(), bw.cookie); w.Code != http.StatusOK {
				t.Fatalf("deleting the blog = %d, want 200", w.Code)
			}
		}},
		{"its account", func(p *pisati, bw blogWriter, _ account.PublicID) {
			if w := p.deleteForm(bw.cookie, bw.acct.Username.String()); w.Code != http.StatusOK {
				t.Fatalf("deleting the account = %d, want 200", w.Code)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := newPisati(t, options{})
			uma := p.writer("uma", account.RoleUser)
			p.allowBlogs("2")
			// The account's own blog cannot be deleted by itself: the post
			// is in another.
			bw := uma
			bw.blog = p.makeBlog(uma, "notes")
			p.setBlog(bw, "Notes", nil)
			needles := erasedNeedles()
			id := p.publish(bw, "words", app.Edit{
				Title: erasedLatin, Text: erasedPersian + " " + erasedHan + " " + erasedCyrillic, Date: formDate("2026-01-02T10:00"),
			})
			p.indexed(id)

			// Both indexes are read: by a search of the blog, whole words
			// and a part of one, and by its writer's.
			found := func(path, q string) {
				t.Helper()
				_, doc := p.page(searchFor(path, q), http.StatusOK, bw.cookie)
				if len(resultsOf(t, doc)) != 1 {
					t.Fatalf("the search %s for %q finds %d results, want the post", path, q, len(resultsOf(t, doc)))
				}
			}
			for _, q := range []string{erasedLatin, erasedPersian, erasedHan, erasedCyrillic, string([]rune(erasedCyrillic)[2:6])} {
				found("/notes/search", q)
			}
			found("/blogs/search", erasedLatin)
			p.exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
			// Every needle is in the file before the deletion, so that each
			// absence after it is the deletion's.
			disk := p.diskBytes()
			for _, n := range needles {
				if !bytes.Contains(disk, n) {
					t.Errorf("the database file does not hold %q before the post is deleted, so the test proves nothing", n)
				}
			}

			for _, c := range erasedSingles {
				if indexPagesHolding(t, p.store.DB(), c) == 0 {
					t.Errorf("the indexes' tables do not hold %q before the post is deleted, so the test proves nothing", c)
				}
			}

			tc.erase(p, bw, id)
			p.exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
			backup, backupDB := p.backup()
			for where, b := range map[string][]byte{"the database file": p.diskBytes(), "a backup": backup} {
				for _, n := range needles {
					if bytes.Contains(b, n) {
						t.Errorf("%s holds %q once %s is deleted", where, n, tc.name)
					}
				}
			}
			for where, db := range map[string]*sql.DB{"the database": p.store.DB(), "a backup": backupDB} {
				for _, c := range erasedSingles {
					if n := indexPagesHolding(t, db, c); n != 0 {
						t.Errorf("%s holds %q in %d rows of its indexes' tables once %s is deleted", where, c, n, tc.name)
					}
				}
			}
			if n := p.count(`SELECT count(*) FROM search_docs`); n != 0 {
				t.Errorf("%d search documents are left, want none", n)
			}
		})
	}
}
