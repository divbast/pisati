// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/httpx"
	"github.com/divbast/pisati/internal/logtest"
	"github.com/divbast/pisati/internal/web/msg"
)

// The export's and the deletion's pages.
const (
	exportPath = "/account/export"
	deletePath = "/account/delete"
)

// accountDeleted is the message of the operator's record of an account
// deleted.
const accountDeleted = "account deleted at once, with everything it held. Its username stays reserved, so that " +
	"no other account can take it"

// webExport is account.json as the web tests read it, strictly.
type webExport struct {
	Username string    `json:"username"`
	PublicID string    `json:"public_id"`
	Role     string    `json:"role"`
	State    string    `json:"state"`
	Created  time.Time `json:"created"`
	Passkeys []struct {
		Name     string     `json:"name"`
		Created  time.Time  `json:"created"`
		LastUsed *time.Time `json:"last_used"`
	} `json:"passkeys"`
	Sessions []struct {
		Browser  string    `json:"browser"`
		System   string    `json:"system"`
		Created  time.Time `json:"created"`
		LastSeen time.Time `json:"last_seen"`
		Current  bool      `json:"current"`
	} `json:"sessions"`
	SecurityLog []struct {
		At      time.Time `json:"at"`
		Kind    string    `json:"kind"`
		Method  string    `json:"method"`
		Factor  string    `json:"factor"`
		Detail  string    `json:"detail"`
		Actor   string    `json:"actor"`
		Browser string    `json:"browser"`
		System  string    `json:"system"`
	} `json:"security_log"`
	SecurityLogIntact bool   `json:"security_log_intact"`
	ApplicationNote   string `json:"application_note"`
	Provider          *struct {
		Name   string    `json:"name"`
		Linked time.Time `json:"linked"`
	} `json:"provider"`
	Invites []struct {
		Created time.Time `json:"created"`
		Expires time.Time `json:"expires"`
		Uses    int       `json:"uses"`
		MaxUses int       `json:"max_uses"`
	} `json:"invites"`
}

// download posts the export page's form with c, and returns the answer.
func (p *pisati) download(c *http.Cookie) *httptest.ResponseRecorder {
	p.t.Helper()
	return p.do(request{
		method: http.MethodPost, target: exportPath, cookies: []*http.Cookie{c},
		header: map[string]string{"Referer": origin + exportPath, "User-Agent": firefoxOnMacUA},
	})
}

// zipOf returns each file the zip w answered with holds, by its name, and
// the names in the zip's order.
func zipOf(t *testing.T, w *httptest.ResponseRecorder) ([]string, map[string][]byte) {
	t.Helper()
	b := w.Body.Bytes()
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatalf("the answer is not a zip: %v", err)
	}
	var names []string
	files := map[string][]byte{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		names = append(names, f.Name)
		files[f.Name] = content
	}
	return names, files
}

// decodeExport returns account.json decoded strictly.
func decodeExport(t *testing.T, b []byte) webExport {
	t.Helper()
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	var doc webExport
	if err := d.Decode(&doc); err != nil {
		t.Fatalf("account.json does not decode strictly: %v\n%s", err, b)
	}
	return doc
}

// exports returns how many exported events the security log of a holds.
func (p *pisati) exports(a account.Account) int {
	p.t.Helper()
	var n int
	if err := p.store.DB().QueryRowContext(p.t.Context(),
		`SELECT count(*) FROM security_events WHERE user_id = ? AND kind = 'exported'`, a.ID).Scan(&n); err != nil {
		p.t.Fatal(err)
	}
	return n
}

// linkTo returns the links under n whose href is path.
func linkTo(n *html.Node, path string) []*html.Node {
	return byAttr(n, "a", "href", path)
}

// mainOf returns the page's main element.
func mainOf(t *testing.T, doc *html.Node) *html.Node {
	t.Helper()
	return one(t, all(doc, "main"), "main elements")
}

// TestExportPage: the security page links to the export and the delete
// pages; the export page says what the export holds, and has the form
// that downloads it, a plain one; both pages are isolated, and no cache
// keeps them.
func TestExportPage(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	c := p.signIn(p.account("alice", account.RoleUser), auth.MethodPasskey, firefoxOnMac)
	l := msg.English
	_, doc := p.page("/account", http.StatusOK, c)
	main := mainOf(t, doc)
	if got := text(one(t, linkTo(main, exportPath), "links to the export")); got != msg.ExportLink(l) {
		t.Errorf("the export's link says %q, want %q", got, msg.ExportLink(l))
	}
	if got := text(one(t, linkTo(main, deletePath), "links to the deletion")); got != msg.DeleteLink(l) {
		t.Errorf("the deletion's link says %q, want %q", got, msg.DeleteLink(l))
	}

	w, doc := p.page(exportPath, http.StatusOK, c)
	main = mainOf(t, doc)
	if got := text(one(t, all(main, "h1"), "headings")); got != msg.ExportTitle(l) {
		t.Errorf("heading %q, want %q", got, msg.ExportTitle(l))
	}
	if !strings.Contains(text(main), msg.ExportIntro(l)) {
		t.Errorf("the page does not say %q", msg.ExportIntro(l))
	}
	form := one(t, byAttr(main, "form", "action", exportPath), "forms that download the export")
	if method, _ := attr(form, "method"); method != "post" {
		t.Errorf("the form's method is %q, want post", method)
	}
	if got := text(one(t, all(form, "button"), "buttons")); got != msg.DownloadButton(l) {
		t.Errorf("the button says %q, want %q", got, msg.DownloadButton(l))
	}
	wantCache(t, w, noStore, "the export page")
	if got := w.Header().Get("Cross-Origin-Embedder-Policy"); got != "require-corp" {
		t.Errorf("COEP %q, want require-corp", got)
	}
	wantRedirect(t, p.do(request{target: exportPath}), "/login?next=%2Faccount%2Fexport", "no session")
}

// TestExportZip: the export page's form answers with the zip, as an
// attachment named pisati-<username>-<date>.zip, which no cache keeps:
// for an account with no blog, exactly two files, account.json, which
// decodes strictly into the test's own struct, and README.md, the
// catalogue's, and an empty folder, blogs; none of the
// account's password hash, TOTP key, recovery codes, credential IDs or
// public keys anywhere in its bytes; exported recorded. Once someone has
// changed the database by hand, the log is exported all the same, its
// chain said not to be intact, and the operator's log warns of it.
func TestExportZip(t *testing.T) {
	t.Parallel()

	// A fixed clock, so that the file's date is the test's whenever it runs.
	clock := newTestClock(time.Date(2026, 11, 26, 23, 59, 59, 0, time.UTC))
	issuer, err := config.ParseOptionalIssuer("https://id.example")
	if err != nil {
		t.Fatal(err)
	}
	p := newPisati(t, options{clock: clock.now, linked: config.OIDC{Issuer: issuer, Name: "Example ID"}})
	a := p.account("alice", account.RoleUser)
	p.password(a, "a passphrase of some length")
	key := p.totp(a)
	inviteToken := []byte("the token hash of alice's invite")
	// alice, a user, may make invites while everyone may.
	p.exec(`UPDATE site_settings SET invite_makers = 'everyone'`)
	p.exec(`INSERT INTO invites (public_id, token_hash, maker_id, made_by, max_uses, expires_at, created_at)
		VALUES ('aliceinvite', ?, ?, 'user', 5, ?, ?)`, inviteToken, a.ID, clock.now().Add(time.Hour).UnixMilli(),
		clock.now().UnixMilli())
	p.exec(`INSERT INTO oidc_identities (user_id, issuer, subject, created_at)
		VALUES (?, 'https://id.example', 'alice-subject', 1)`, a.ID)
	codes := p.recoveryCodes(a)
	p.passkey(a)
	var hash, credID, cred []byte
	if err := p.store.DB().QueryRowContext(t.Context(), `SELECT password_hash FROM users WHERE id = ?`, a.ID).
		Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if err := p.store.DB().QueryRowContext(t.Context(), `SELECT credential_id, credential FROM passkeys WHERE user_id = ?`,
		a.ID).Scan(&credID, &cred); err != nil {
		t.Fatal(err)
	}
	c := p.signIn(a, auth.MethodPasskey, firefoxOnMac)
	w := p.download(c)
	if w.Code != http.StatusOK {
		t.Fatalf("POST %s = %d, want 200:\n%s", exportPath, w.Code, w.Body.String())
	}
	if got := w.Header().Get("Content-Type"); got != "application/zip" {
		t.Errorf("Content-Type %q, want application/zip", got)
	}
	const name = "pisati-alice-20261126.zip"
	if got, want := w.Header().Get("Content-Disposition"), `attachment; filename="`+name+`"`; got != want {
		t.Errorf("Content-Disposition %q, want %q", got, want)
	}
	wantCache(t, w, noStore, "the export")
	names, files := zipOf(t, w)
	if !slices.Equal(names, []string{"account.json", "README.md", "blogs/"}) {
		t.Fatalf("the zip holds %q, want account.json, README.md and an empty folder, blogs, alone", names)
	}
	if got := string(files["README.md"]); got != msg.ExportReadme(msg.English)+"\n" {
		t.Errorf("README.md holds %q, want the catalogue's ExportReadme", got)
	}
	doc := decodeExport(t, files["account.json"])
	if doc.Username != "alice" || doc.PublicID != a.PublicID.String() || len(doc.Passkeys) != 1 ||
		len(doc.Sessions) != 1 || !doc.Sessions[0].Current || !doc.SecurityLogIntact || len(doc.Invites) != 1 {
		t.Errorf("account.json holds %+v, want alice's, with her passkey, this session and a log that holds", doc)
	}
	if doc.Provider == nil || doc.Provider.Name != "Example ID" || !doc.Provider.Linked.Equal(time.UnixMilli(1)) {
		t.Errorf("the provider is %+v, want Example ID, linked at 1 ms", doc.Provider)
	}
	if n := len(doc.SecurityLog); n == 0 || doc.SecurityLog[n-1].Kind != "exported" {
		t.Errorf("the log exported is %+v, want the export last", doc.SecurityLog)
	}
	secrets := [][]byte{
		hash, key.Raw(), []byte(key.Base32()), credID, cred, []byte(c.Value), inviteToken, []byte("alice-subject"),
		[]byte("https://id.example"),
	}
	for _, code := range codes {
		d := code.Digest()
		secrets = append(secrets, []byte(code.Reveal()), d[:])
	}
	for i, secret := range secrets {
		if len(secret) == 0 {
			t.Fatalf("secret number %d is empty, which proves nothing", i+1)
		}
		if bytes.Contains(w.Body.Bytes(), secret) {
			t.Errorf("the zip holds secret number %d of %d", i+1, len(secrets))
		}
	}
	if n := p.exports(a); n != 1 {
		t.Errorf("%d exported events, want 1", n)
	}
	for _, r := range p.records() {
		if r["level"] == "WARN" {
			t.Errorf("the export of a chain that holds logged %v", r)
		}
	}

	p.exec(`UPDATE security_events SET at = at + 1 WHERE user_id = ? AND seq = 1`, a.ID)
	w = p.download(c)
	if w.Code != http.StatusOK {
		t.Fatalf("POST %s of a broken chain = %d, want 200", exportPath, w.Code)
	}
	_, files = zipOf(t, w)
	doc = decodeExport(t, files["account.json"])
	if doc.SecurityLogIntact || len(doc.SecurityLog) != 3 {
		t.Errorf("a broken chain's export holds %d events, intact %t; want all 3, not intact", len(doc.SecurityLog),
			doc.SecurityLogIntact)
	}
	warned := 0
	for _, r := range p.records() {
		if r["level"] == "WARN" && strings.HasPrefix(fmt.Sprint(r["msg"]), "security log no longer matches") &&
			r["account"] == a.PublicID.String() && r["entry"] == float64(1) {
			warned++
		}
	}
	if warned != 1 {
		t.Errorf("the operator's log warned %d times of the broken chain, want once:\n%s", warned, p.logs.String())
	}
}

// TestExportNeedsStepUp: a session whose step-up is a window old is sent
// to confirm it is its user, back to the export page, and nothing is
// exported or recorded.
func TestExportNeedsStepUp(t *testing.T) {
	t.Parallel()

	clock := newTestClock(time.Now())
	p := newPisati(t, options{clock: clock.now})
	a := p.account("alice", account.RoleUser)
	c := p.signIn(a, auth.MethodPasskey, firefoxOnMac)
	clock.set(clock.now().Add(auth.StepUpWindow))
	w := p.download(c)
	wantRedirect(t, w, "/account/confirm?next=%2Faccount%2Fexport", "a stale session's export")
	if ct := w.Header().Get("Content-Type"); ct == "application/zip" || w.Header().Get("Content-Disposition") != "" {
		t.Errorf("a stale session got an export: %q", ct)
	}
	if n := p.exports(a); n != 0 {
		t.Errorf("%d exported events, want none", n)
	}
}

// deleteForm posts the delete page's form with typed, from c.
func (p *pisati) deleteForm(c *http.Cookie, typed string) *httptest.ResponseRecorder {
	p.t.Helper()
	return p.do(request{
		method: http.MethodPost, target: deletePath, body: url.Values{"username": {typed}}.Encode(),
		cookies: []*http.Cookie{c}, header: map[string]string{"Referer": origin + deletePath, "User-Agent": firefoxOnMacUA},
	})
}

// users returns how many accounts are named name.
func (p *pisati) users(name string) int {
	p.t.Helper()
	var n int
	if err := p.store.DB().QueryRowContext(p.t.Context(), `SELECT count(*) FROM users WHERE username = ?`, name).
		Scan(&n); err != nil {
		p.t.Fatal(err)
	}
	return n
}

// TestDeletePage: the delete page says what a deletion does, offers the
// export first, then the form that asks for the username; a name that
// is not the account's is refused, the page again saying so, and the
// account kept; the username typed in another case deletes it.
func TestDeletePage(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	a := p.account("alice", account.RoleUser)
	c := p.signIn(a, auth.MethodPasskey, firefoxOnMac)
	l := msg.English
	w, doc := p.page(deletePath, http.StatusOK, c)
	main := mainOf(t, doc)
	if got := text(one(t, all(main, "h1"), "headings")); got != msg.DeleteTitle(l) {
		t.Errorf("heading %q, want %q", got, msg.DeleteTitle(l))
	}
	if !strings.Contains(text(main), msg.DeleteIntro(l)) {
		t.Errorf("the page does not say %q", msg.DeleteIntro(l))
	}
	links := all(main, "a")
	if len(links) == 0 {
		t.Fatal("the page links nowhere, want the export first")
	}
	if href, _ := attr(links[0], "href"); href != exportPath || text(links[0]) != msg.DeleteExportFirst(l) {
		t.Errorf("the first link is %q to %q, want %q to %s", text(links[0]), href, msg.DeleteExportFirst(l), exportPath)
	}
	form := one(t, byAttr(main, "form", "action", deletePath), "forms that delete the account")
	if !precedes(links[0], form) {
		t.Error("the form comes before the export's link, want the export offered first")
	}
	input := one(t, byAttr(form, "input", "name", "username"), "username fields")
	if got, _ := attr(input, "autocomplete"); got != "username" {
		t.Errorf("the field's autocomplete is %q, want username", got)
	}
	id, _ := attr(input, "id")
	if got := text(one(t, byAttr(form, "label", "for", id), "labels of the field")); got != msg.DeleteConfirmLabel(l) {
		t.Errorf("the field's label is %q, want %q", got, msg.DeleteConfirmLabel(l))
	}
	if got := text(one(t, all(form, "button"), "buttons")); got != msg.DeleteButton(l) {
		t.Errorf("the button says %q, want %q", got, msg.DeleteButton(l))
	}
	wantCache(t, w, noStore, "the delete page")
	if got := w.Header().Get("Cross-Origin-Embedder-Policy"); got != "require-corp" {
		t.Errorf("COEP %q, want require-corp", got)
	}

	w = p.deleteForm(c, "bob")
	if w.Code != http.StatusOK {
		t.Fatalf("a wrong name = %d, want 200 and the page again", w.Code)
	}
	if got := text(one(t, byAttr(parse(t, w), "p", "role", "alert"), "alerts")); got != msg.DeleteMismatch(l) {
		t.Errorf("the alert says %q, want %q", got, msg.DeleteMismatch(l))
	}
	if p.users("alice") != 1 || !p.loads(c.Value) {
		t.Fatal("a wrong name deleted the account, or ended its session")
	}

	w = p.deleteForm(c, " Alice ")
	if w.Code != http.StatusOK {
		t.Fatalf("Alice for alice = %d, want 200", w.Code)
	}
	doc = parse(t, w)
	if got := text(one(t, all(doc, "h1"), "headings")); got != msg.DeletedTitle(l) {
		t.Errorf("heading %q, want %q", got, msg.DeletedTitle(l))
	}
	if !strings.Contains(text(mainOf(t, doc)), msg.DeletedBody(l)) {
		t.Errorf("the page does not say %q", msg.DeletedBody(l))
	}
	if len(byAttr(doc, "form", "action", "/logout")) != 0 {
		t.Error("the page after the deletion offers to sign out, as to a session")
	}
	if p.users("alice") != 0 {
		t.Error("Alice for alice kept the account")
	}
}

// TestOwnerCannotDelete: the owner's delete page says why it cannot
// delete its account, and has no form; a POST all the same, of its own
// name or another, is refused, 409, with the same words, and the account
// stays.
func TestOwnerCannotDelete(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	o := p.account("olga", account.RoleOwner)
	c := p.signIn(o, auth.MethodPasskey, firefoxOnMac)
	l := msg.English
	_, doc := p.page(deletePath, http.StatusOK, c)
	main := mainOf(t, doc)
	if !strings.Contains(text(main), msg.DeleteOwner(l)) {
		t.Errorf("the owner's page does not say %q", msg.DeleteOwner(l))
	}
	if len(byAttr(main, "form", "action", deletePath)) != 0 {
		t.Error("the owner's page has the form that deletes the account")
	}
	for _, typed := range []string{"olga", "bob"} {
		w := p.deleteForm(c, typed)
		if w.Code != http.StatusConflict {
			t.Errorf("the owner's POST with %q = %d, want 409", typed, w.Code)
		}
		if !strings.Contains(text(parse(t, w)), msg.DeleteOwner(l)) {
			t.Errorf("the refusal of %q does not say %q", typed, msg.DeleteOwner(l))
		}
	}
	if p.users("olga") != 1 || !p.loads(c.Value) {
		t.Error("the owner's account, or its session, is gone")
	}
}

// TestDeleteNeedsStepUp: a session whose step-up is a window old is sent
// to confirm it is its user, back to the delete page, and nothing is
// deleted.
func TestDeleteNeedsStepUp(t *testing.T) {
	t.Parallel()

	clock := newTestClock(time.Now())
	p := newPisati(t, options{clock: clock.now})
	a := p.account("alice", account.RoleUser)
	c := p.signIn(a, auth.MethodPasskey, firefoxOnMac)
	clock.set(clock.now().Add(auth.StepUpWindow))
	wantRedirect(t, p.deleteForm(c, "alice"), "/account/confirm?next=%2Faccount%2Fdelete", "a stale session's deletion")
	if p.users("alice") != 1 {
		t.Error("a stale session deleted the account")
	}
}

// precedes reports whether a comes before b in the document.
func precedes(a, b *html.Node) bool {
	root := a
	for root.Parent != nil {
		root = root.Parent
	}
	for n := range root.Descendants() {
		switch n {
		case a:
			return true
		case b:
			return false
		}
	}
	return false
}

// TestDeleteErasesAtOnce: a deletion erases every row the account holds,
// in every table the schema has, at once: each table whose foreign keys
// lead to the account by cascades loses the account's rows and nothing
// else, the invites it made among them, and keeps every other's, an
// account its invite made keeping its own with no invite named; each
// table that holds no account's rows, of which the test knows each, and
// fails on a new one, is left as it was, but for one tombstone, the
// username alone, and the ended sessions the triggers add; no row left
// holds the account's username, public ID or user handle. Its old cookie
// is then a session that ended; the answer clears the session cookie and
// the browser's cache and storage; and the one operator's record names
// it by its public ID alone.
func TestDeleteErasesAtOnce(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	alice := p.account("alice", account.RoleUser)
	bob := p.account("bob", account.RoleUser)
	c := p.holds(alice)
	p.holds(bob)
	// bob was made with alice's invite.
	p.exec(`UPDATE users SET invite_id = (SELECT id FROM invites WHERE maker_id = ?) WHERE id = ?`, alice.ID, bob.ID)
	var handle []byte
	if err := p.store.DB().QueryRowContext(t.Context(), `SELECT webauthn_handle FROM users WHERE id = ?`, alice.ID).
		Scan(&handle); err != nil {
		t.Fatal(err)
	}

	tables := p.schemaTables()
	before := map[string][]row{}
	for name := range tables {
		before[name] = p.tableRows(name)
	}
	// held is each table an account's rows are in; theirs, alice's rows
	// in each.
	held := heldTables(tables)
	for name := range tables {
		_, site := siteTables[name]
		switch {
		case held[name] && site:
			t.Errorf("%s is listed as the site's own, but its foreign keys lead to an account", name)
		case !held[name] && !site && !isRiverTable(name) && !isIndexTable(name):
			t.Errorf("the table %s holds no foreign key that leads to an account, and is not listed as the site's own: "+
				"add it to siteTables, saying why no account's row is in it, or give it its foreign key", name)
		}
	}
	theirs := accountRows(tables, before, held, alice.ID)
	// valuesOf returns the values of column col of alice's rows of table.
	valuesOf := func(table, col string) []any { return columnOf(before, theirs, table, col) }
	for name := range held {
		if len(theirs[name]) == 0 {
			t.Errorf("alice holds no row in %s before the deletion, which proves nothing of it: give her one in holds",
				name)
		}
	}
	var aliceHashes [][]byte
	for _, v := range valuesOf("sessions", "id_hash") {
		h, ok := v.([]byte)
		if !ok {
			t.Fatalf("a session's ID hash is %T, want bytes", v)
		}
		aliceHashes = append(aliceHashes, h)
	}

	// alice's documents, found in both indexes before the deletion.
	wantIndexed := func(when string, want int) {
		t.Helper()
		for _, index := range []string{"search_words", "search_trigram"} {
			var n int
			if err := p.store.DB().QueryRowContext(t.Context(), `SELECT count(*) FROM `+index+` WHERE `+index+` MATCH ?`,
				`"`+alice.PublicID.String()+`"`).Scan(&n); err != nil || n != want {
				t.Errorf("%s: %s finds %d of alice's documents (%v), want %d", when, index, n, err, want)
			}
			if _, err := p.store.DB().ExecContext(t.Context(),
				`INSERT INTO `+index+` (`+index+`, rank) VALUES ('integrity-check', 1)`); err != nil {
				t.Errorf("%s: the integrity check of %s: %v", when, index, err)
			}
		}
	}
	wantIndexed("before the deletion", 2)

	w := p.deleteForm(c, "alice")
	if w.Code != http.StatusOK {
		t.Fatalf("the deletion = %d, want 200:\n%s", w.Code, w.Body.String())
	}

	for name, keys := range tables {
		after := p.tableRows(name)
		switch {
		case held[name]:
			var want []string
			for _, r := range before[name] {
				if theirs[name][r.key()] {
					continue
				}
				kept := maps.Clone(r)
				for _, k := range keys {
					if k.onDelete == "SET NULL" && kept[k.from] != nil &&
						slices.ContainsFunc(valuesOf(k.table, k.to), func(v any) bool { return v == kept[k.from] }) {
						kept[k.from] = nil
					}
				}
				want = append(want, kept.key())
			}
			got := make([]string, 0, len(after))
			for _, r := range after {
				got = append(got, r.key())
			}
			slices.Sort(want)
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("%s after the deletion:\n%q\nwant:\n%q", name, got, want)
			}
		case name == "remote_actors":
			// The accounts of other servers that only alice's rows named,
			// a follow, a like, a boost or a mention, go with them; those
			// another row names stay.
			named := func(mine bool) map[any]bool {
				out := map[any]bool{}
				for _, table := range []string{"followers", "reactions", "post_mentions"} {
					for _, r := range before[table] {
						if r["actor_id"] != nil && theirs[table][r.key()] == mine {
							out[r["actor_id"]] = true
						}
					}
				}
				return out
			}
			hers, others := named(true), named(false)
			var want, got []string
			for _, r := range before[name] {
				if !hers[r["id"]] || others[r["id"]] {
					want = append(want, r.key())
				}
			}
			for _, r := range after {
				got = append(got, r.key())
			}
			slices.Sort(want)
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("remote_actors after the deletion:\n%q\nwant those no row of another account names:\n%q", got, want)
			}
		case isIndexTable(name):
			// Checked as a whole below, by FTS5, against search_docs.
		case name == "username_tombstones":
			// alice's username and each of her blogs' names.
			names := []any{"alice"}
			names = append(names, valuesOf("blogs", "name")...)
			if len(after) != len(before[name])+len(names) {
				t.Errorf("the tombstones are %v, want %d more: %v", after, len(names), names)
			}
			for _, n := range names {
				if !slices.ContainsFunc(after, func(r row) bool { return len(r) == 1 && r["username"] == n }) {
					t.Errorf("the tombstones are %v, want %v among them", after, n)
				}
			}
		case name == "site_settings":
			// Only when the site's pages changed moves, as alice's blogs
			// left the reader and the sitemap.
			if len(after) != 1 || len(before[name]) != 1 {
				t.Fatalf("site_settings holds %d rows after and %d before, want 1", len(after), len(before[name]))
			}
			was, now := maps.Clone(before[name][0]), maps.Clone(after[0])
			wasAt, okWas := was["changed_at"].(int64)
			nowAt, okNow := now["changed_at"].(int64)
			if !okWas || !okNow {
				t.Fatalf("site_settings' changed_at is %T before and %T after, want integers", was["changed_at"],
					now["changed_at"])
			}
			if nowAt < wasAt {
				t.Errorf("the deletion moved the site's changed_at back, from %d to %d", wasAt, nowAt)
			}
			delete(was, "changed_at")
			delete(now, "changed_at")
			if was.key() != now.key() {
				t.Errorf("the deletion changed site_settings beyond its changed_at:\n%v\nwant:\n%v", now, was)
			}
		case name == "local_actors":
			// The actor of alice's blog never signed, so it leaves nothing:
			// no address of it was ever handed out with a key.
			blogs := valuesOf("blogs", "id")
			var want []string
			for _, r := range before[name] {
				if slices.ContainsFunc(blogs, func(v any) bool { return v == r["blog_id"] }) {
					if r["public_key"] != nil {
						t.Fatalf("an actor of alice's holds a key, which this case does not cover: %v", r)
					}
					continue
				}
				want = append(want, r.key())
			}
			got := make([]string, 0, len(after))
			for _, r := range after {
				got = append(got, r.key())
			}
			slices.Sort(want)
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("local_actors after the deletion:\n%q\nwant:\n%q", got, want)
			}
		case name == "ended_sessions":
			if len(after) != len(before[name])+len(aliceHashes) {
				t.Errorf("%d ended sessions, want the %d before and alice's %d", len(after), len(before[name]),
					len(aliceHashes))
			}
			for _, h := range aliceHashes {
				if !slices.ContainsFunc(after, func(r row) bool {
					b, ok := r["id_hash"].([]byte)
					return ok && bytes.Equal(b, h)
				}) {
					t.Error("a session of alice's is not among the ended ones")
				}
			}
		default:
			got, want := make([]string, 0), make([]string, 0)
			for _, r := range after {
				got = append(got, r.key())
			}
			for _, r := range before[name] {
				want = append(want, r.key())
			}
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("the deletion changed %s, which holds no account's rows", name)
			}
		}
		if name == "username_tombstones" {
			continue
		}
		for _, r := range after {
			for col, v := range r {
				s, isText := v.(string)
				b, isBytes := v.([]byte)
				if isText && (strings.Contains(s, "alice") || s == alice.PublicID.String()) ||
					isBytes && (bytes.Equal(b, handle) || bytes.Contains(b, []byte(alice.PublicID.String()))) {
					t.Errorf("%s.%s still holds alice's name, public ID or handle", name, col)
				}
			}
		}
	}
	wantIndexed("after the deletion", 0)
	if n := p.users("bob"); n != 1 {
		t.Error("deleting alice took bob")
	}

	if p.loads(c.Value) {
		t.Error("the deleted account's cookie still names a session")
	}
	tok, _ := auth.ParseToken(c.Value)
	if ended, err := p.sessions.Ended(t.Context(), tok); err != nil || !ended {
		t.Errorf("Ended = %t, %v; want the old cookie to be a session that ended", ended, err)
	}
	if got := w.Header().Values("Set-Cookie"); len(got) != 1 ||
		got[0] != "__Host-sid=; Path=/; Max-Age=0; HttpOnly; Secure; SameSite=Lax" {
		t.Errorf("Set-Cookie %q, want the session cookie expired", got)
	}
	if got := w.Header().Values("Clear-Site-Data"); len(got) != 1 || got[0] != `"cache", "storage"` {
		t.Errorf(`Clear-Site-Data %q, want "cache", "storage"`, got)
	}
	wantCache(t, w, noStore, "the deletion")
	deleted := 0
	for _, r := range p.records() {
		if r["msg"] == accountDeleted {
			deleted++
			if r["level"] != "INFO" || r["account"] != alice.PublicID.String() ||
				r["by"] != "the account's own user, on its delete page" {
				t.Errorf("the record of the deletion is %v", r)
			}
		}
	}
	if deleted != 1 {
		t.Errorf("%d records of the deletion, want 1", deleted)
	}
	if v, found, err := logtest.NameIn(p.logs.String(), "alice"); err != nil || found {
		t.Errorf("the operator's log names the deleted account, in %q (%v):\n%s", v, err, p.logs.String())
	}
}

// exportNotSent is the message of the operator's record of an export the
// browser did not get whole.
const exportNotSent = "the account's export could not be finished"

// serveAborted serves r to w through p's handler, and reports whether the
// handler aborted the response, as it does by panicking with
// http.ErrAbortHandler, failing the test on any other panic.
func serveAborted(t *testing.T, p *pisati, w http.ResponseWriter, r *http.Request) (aborted bool) {
	t.Helper()
	defer func() {
		v := recover()
		if v == nil {
			return
		}
		if err, ok := v.(error); !ok || !errors.Is(err, http.ErrAbortHandler) {
			t.Fatalf("the handler panicked with %v, want http.ErrAbortHandler", v)
		}
		aborted = true
	}()
	p.h.ServeHTTP(w, r)
	return false
}

// exportRequest returns the export page's form, posted with c, on ctx.
func exportRequest(ctx context.Context, c *http.Cookie) *http.Request {
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, exportPath, strings.NewReader(""))
	r.Host = host
	for k, v := range map[string]string{
		"Sec-Fetch-Site": "same-origin", "Origin": origin, "Content-Type": "application/x-www-form-urlencoded",
		"Referer": origin + exportPath, "User-Agent": firefoxOnMacUA,
	} {
		r.Header.Set(k, v)
	}
	r.AddCookie(c)
	return r
}

// brokenPipe is a response writer whose connection has closed: its every
// Write fails as a write to a closed connection does, after calling
// gone, when it is set.
type brokenPipe struct {
	header http.Header
	gone   func()
}

func (b *brokenPipe) Header() http.Header { return b.header }

func (*brokenPipe) WriteHeader(int) {}

func (b *brokenPipe) Write([]byte) (int, error) {
	if b.gone != nil {
		b.gone()
	}
	return 0, syscall.EPIPE
}

// TestExportClientGone: a zip that cannot be written whole aborts the
// response, so that the browser sees the download fail, and is logged
// once, as an error, while the request is live; once the request has
// ended, as when the browser went away mid-download, it is no failure of
// the server's, and nothing is logged, whatever error the write gave.
func TestExportClientGone(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		ended  bool
		logged int
	}{
		{"the request still live", false, 1},
		{"the request ended", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPisati(t, options{})
			c := p.signIn(p.account("alice", account.RoleUser), auth.MethodPasskey, firefoxOnMac)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			r := exportRequest(ctx, c)
			w := &brokenPipe{header: http.Header{}}
			if tc.ended {
				w.gone = cancel
			}
			if !serveAborted(t, p, w, r) {
				t.Error("the export not sent whole was not aborted")
			}
			if got := w.header.Get("Content-Type"); got != "application/zip" {
				t.Fatalf("Content-Type %q, want the zip begun", got)
			}
			n := 0
			for _, rec := range p.records() {
				if rec["msg"] == exportNotSent {
					n++
					if rec["level"] != "ERROR" {
						t.Errorf("the record is at %v, want ERROR", rec["level"])
					}
				}
			}
			if n != tc.logged {
				t.Errorf("%d records of the export not sent, want %d:\n%s", n, tc.logged, p.logs.String())
			}
		})
	}
}

// TestExportFailsMidStream: an export whose reading fails once the zip
// has begun to reach the browser, here at a post whose slug was changed
// outside Pisati to one no file may be named, aborts the response, so
// that the browser sees the download fail rather than take an unfinished
// zip for the whole; and the failure is logged once, as an error, naming
// neither the post nor its slug.
func TestExportFailsMidStream(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	a := p.account("alice", account.RoleUser)
	c := p.signIn(a, auth.MethodPasskey, firefoxOnMac)
	now := time.Now().UnixMilli()
	p.exec(`INSERT INTO blogs (public_id, user_id, name, title, visibility, renderer_version, renderer_fingerprint,
		rendered_role, render_stamp, created_at) VALUES ('blogpublicid0001', ?, 'alices', 'A blog', 'unlisted', 1, '', 'user', '', ?)`,
		a.ID, now)
	// The first post is long enough that the zip writes to the browser
	// before the second is read.
	long := strings.Repeat("A line of some length, so that the zip fills its buffer.\n", 200)
	for i, slug := range []string{"first", "../escaped"} {
		p.exec(`INSERT INTO posts (public_id, blog_id, kind, state, slug, body, lang, dir, created_at, updated_at)
			SELECT ?, id, 'post', 'draft', ?, ?, 'en', 'auto', ?, ? FROM blogs WHERE public_id = 'blogpublicid0001'`,
			fmt.Sprintf("postpublicid%04d", i), slug, long, now, now)
	}
	w := httptest.NewRecorder()
	if !serveAborted(t, p, w, exportRequest(t.Context(), c)) {
		t.Error("the export that failed mid-stream was not aborted")
	}
	if w.Body.Len() == 0 {
		t.Fatal("nothing reached the browser before the failure, so the test proves nothing")
	}
	if _, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len())); err == nil {
		t.Error("what reached the browser reads as a whole zip")
	}
	n := 0
	for _, rec := range p.records() {
		if rec["msg"] == exportNotSent {
			n++
			if rec["level"] != "ERROR" {
				t.Errorf("the record is at %v, want ERROR", rec["level"])
			}
		}
	}
	if n != 1 {
		t.Errorf("%d records of the export not finished, want 1:\n%s", n, p.logs.String())
	}
	if strings.Contains(p.logs.String(), "escaped") {
		t.Errorf("the operator's log names the slug:\n%s", p.logs.String())
	}
}

// TestExportAndDeleteRefuseLargeBodies: each form's POST with a body past
// the form limit, sent with no length, is refused, 413, exporting and
// deleting nothing.
func TestExportAndDeleteRefuseLargeBodies(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	a := p.account("alice", account.RoleUser)
	c := p.signIn(a, auth.MethodPasskey, firefoxOnMac)
	body := "username=" + strings.Repeat("a", int(httpx.FormLimit)+1)
	for _, path := range []string{exportPath, deletePath} {
		w := p.do(request{
			method: http.MethodPost, target: path, body: body, length: -1, cookies: []*http.Cookie{c},
			header: map[string]string{"User-Agent": firefoxOnMacUA},
		})
		if w.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("POST %s with a body past the limit = %d, want 413", path, w.Code)
		}
	}
	if p.exports(a) != 0 || p.users("alice") != 1 {
		t.Error("a refused body exported or deleted")
	}
}
