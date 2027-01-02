// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"archive/zip"
	"bytes"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// exportReadme is the README the tests give an export, as web gives it
// the catalogue's.
const exportReadme = "This export holds two files."

// exportedDoc is account.json as the tests read it, strictly: a field it
// does not name fails the decoding.
type exportedDoc struct {
	Username          string                 `json:"username"`
	PublicID          string                 `json:"public_id"`
	Role              string                 `json:"role"`
	State             string                 `json:"state"`
	Editor            string                 `json:"editor"`
	Created           time.Time              `json:"created"`
	ApplicationNote   string                 `json:"application_note"`
	Passkeys          []exportedPasskey      `json:"passkeys"`
	Provider          *exportedProvider      `json:"provider"`
	Invites           []exportedInvite       `json:"invites"`
	Sessions          []exportedSession      `json:"sessions"`
	Tokens            []exportedToken        `json:"tokens"`
	Subscriptions     []exportedSubscription `json:"subscriptions"`
	DeletedBlogs      []string               `json:"deleted_blogs"`
	SecurityLog       []exportedLogEntry     `json:"security_log"`
	Email             *exportedEmail         `json:"email"`
	SecurityLogIntact bool                   `json:"security_log_intact"`
	LogProvenFrom     time.Time              `json:"security_log_proven_from"`
}

// exportedPasskey is one passkey of exportedDoc; LastUsed is nil when the
// document leaves it out.
type exportedPasskey struct {
	Name     string     `json:"name"`
	Created  time.Time  `json:"created"`
	LastUsed *time.Time `json:"last_used"`
}

// exportedSubscription is one blog the account subscribes to by email.
type exportedSubscription struct {
	Blog       string    `json:"blog"`
	Title      string    `json:"title"`
	Subscribed time.Time `json:"subscribed"`
}

// exportedProvider is the link to the site's provider of exportedDoc.
type exportedProvider struct {
	Name   string    `json:"name"`
	Linked time.Time `json:"linked"`
}

// exportedInvite is one open invite of exportedDoc.
type exportedInvite struct {
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
	Uses    int       `json:"uses"`
	MaxUses int       `json:"max_uses"`
}

// exportedSession is one session of exportedDoc.
type exportedSession struct {
	Browser  string    `json:"browser"`
	System   string    `json:"system"`
	Created  time.Time `json:"created"`
	LastSeen time.Time `json:"last_seen"`
	Current  bool      `json:"current"`
}

// exportedToken is one live token of exportedDoc; LastUsed is nil when
// the document leaves it out.
type exportedToken struct {
	App *struct {
		ClientID string `json:"client_id"`
		Name     string `json:"name"`
	} `json:"app"`
	Name     string     `json:"name"`
	Scopes   []string   `json:"scopes"`
	AllBlogs bool       `json:"all_blogs"`
	Blogs    []string   `json:"blogs"`
	Made     time.Time  `json:"made"`
	LastUsed *time.Time `json:"last_used"`
	Ends     time.Time  `json:"ends"`
}

// exportedLogEntry is one event of exportedDoc's security log.
type exportedLogEntry struct {
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"`
	Method   string    `json:"method"`
	Factor   string    `json:"factor"`
	Detail   string    `json:"detail"`
	Actor    string    `json:"actor"`
	Browser  string    `json:"browser"`
	System   string    `json:"system"`
	Unproven bool      `json:"unproven"`
}

// unzipped is an export as its zip holds it: the zip's own bytes, and
// each file's name and contents, in the zip's order.
type unzipped struct {
	raw   []byte
	names []string
	files map[string][]byte
}

// unzip writes e as a zip with exportReadme, and returns what it holds,
// failing the test unless every file is stored, not compressed.
func unzip(t *testing.T, e app.DataExport) unzipped {
	t.Helper()
	var b bytes.Buffer
	if err := e.WriteZip(t.Context(), &b, exportReadme); err != nil {
		t.Fatalf("WriteZip: %v", err)
	}
	z, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatalf("the export is not a zip: %v", err)
	}
	u := unzipped{raw: b.Bytes(), files: map[string][]byte{}}
	for _, f := range z.File {
		if f.Method != zip.Store {
			t.Errorf("%s is compressed with method %d, want stored", f.Name, f.Method)
		}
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
		u.names = append(u.names, f.Name)
		u.files[f.Name] = content
	}
	return u
}

// document returns account.json of u, decoded strictly into exportedDoc.
func (u unzipped) document(t *testing.T) exportedDoc {
	t.Helper()
	d := json.NewDecoder(bytes.NewReader(u.files["account.json"]))
	d.DisallowUnknownFields()
	var doc exportedDoc
	if err := d.Decode(&doc); err != nil {
		t.Fatalf("account.json does not decode strictly: %v\n%s", err, u.files["account.json"])
	}
	if d.More() {
		t.Fatal("account.json holds more than one document")
	}
	return doc
}

// export exports the data of the session value's account, failing the
// test on an error, and returns it unzipped.
func (w *world) export(t *testing.T, value string) unzipped {
	t.Helper()
	e, err := w.accounts.Export(t.Context(), loaded(t, w.sessions, value, "the exporting session"))
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	return unzip(t, e)
}

// exportsOf returns how many exported events the security log of user
// holds.
func (w *world) exportsOf(t *testing.T, user auth.UserID) int {
	t.Helper()
	return count(t, w.store, `SELECT count(*) FROM security_events WHERE user_id = ? AND kind = 'exported'`, user)
}

// encodings returns b as each encoding the tests look for a secret in.
func encodings(b []byte) [][]byte {
	return [][]byte{
		b,
		[]byte(hex.EncodeToString(b)),
		[]byte(base64.StdEncoding.EncodeToString(b)),
		[]byte(base64.RawStdEncoding.EncodeToString(b)),
		[]byte(base64.RawURLEncoding.EncodeToString(b)),
		[]byte(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)),
	}
}

// TestExportZip: a fresh session's export of an account with no blog is
// a zip of exactly two files, account.json and README.md, and an empty
// folder, blogs, offered as pisati-<username>-<date>.zip;
// account.json decodes strictly into the test's own struct, and holds the
// account, its passkeys' names and dates, its sessions, this one marked,
// and its security log, the export's own event in it, its chain intact;
// no hash, TOTP key, recovery code, credential ID, public key or user
// handle of the account is anywhere in the zip; exported is recorded
// once, from the session's browser; and no chain's warning is written.
func TestExportZip(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.create(t, "alice", account.RoleUser, app.OriginCLI)
	const hash = "$argon2id$v=19$m=65536,t=2,p=1$c2FsdHNhbHRzYWx0$aGFzaGhhc2hoYXNoaGFzaA"
	totp := []byte("twenty bytes of key!")
	exec(t, w.store, `UPDATE users SET password_hash = ?, totp_secret = ? WHERE id = ?`, hash, totp, a.ID)
	codes := [][]byte{[]byte("a recovery code's hash, 32 bytes"), []byte("another code's hash, of 32 bytes")}
	for _, c := range codes {
		exec(t, w.store, `INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, ?)`, a.ID, c)
	}
	creds := [][]byte{[]byte("credential-id-one"), []byte("credential-id-two")}
	publicKey := []byte("a public key's own bytes, COSE-encoded")
	for i, name := range []string{"Laptop", "Phone"} {
		exec(t, w.store, `INSERT INTO passkeys (public_id, user_id, credential_id, credential, name, created_at)
			VALUES (?, ?, ?, ?, ?, ?)`, "pk"+name, a.ID, creds[i], publicKey, name, ms(start.Add(time.Duration(i)*time.Minute)))
	}
	used := start.Add(5 * time.Minute)
	exec(t, w.store, `UPDATE passkeys SET last_used_at = ? WHERE name = 'Phone'`, ms(used))
	var handle []byte
	if err := w.store.DB().QueryRowContext(t.Context(), `SELECT webauthn_handle FROM users WHERE id = ?`, a.ID).
		Scan(&handle); err != nil {
		t.Fatal(err)
	}
	const note = "I write about the birds of my garden."
	exec(t, w.store, `UPDATE users SET application_note = ? WHERE id = ?`, note, a.ID)
	const subject = "alice-at-the-provider"
	linked := start.Add(2 * time.Minute)
	exec(t, w.store, `INSERT INTO oidc_identities (user_id, issuer, subject, created_at) VALUES (?, ?, ?, ?)`, a.ID,
		testIssuer, subject, ms(linked))
	// A link to an issuer the site no longer offers is not its provider's.
	exec(t, w.store, `INSERT INTO oidc_identities (user_id, issuer, subject, created_at)
		VALUES (?, 'https://old.example', 'old-subject', 1)`, a.ID)
	// One invite open, and one withdrawn, one run out of time and one used
	// up, none of which is; alice, a user, may make invites while everyone
	// may.
	exec(t, w.store, `UPDATE site_settings SET invite_makers = 'everyone'`)
	expires := start.Add(7 * 24 * time.Hour)
	tokens := [][]byte{
		[]byte("an open invite's token hash, 32B"), []byte("a withdrawn invite's token hash!"),
		[]byte("an expired invite's token hash.."), []byte("a used-up invite's token hash..."),
	}
	for i, c := range []struct {
		uses, max int
		expires   time.Time
		revoked   any
	}{
		{1, 5, expires, nil}, {0, 5, expires, ms(start)}, {0, 5, start, nil}, {3, 3, expires, nil},
	} {
		exec(t, w.store, `INSERT INTO invites (public_id, token_hash, maker_id, made_by, max_uses, uses, expires_at,
			revoked_at, created_at) VALUES (?, ?, ?, 'user', ?, ?, ?, ?, ?)`, fmt.Sprintf("invite%d", i), tokens[i], a.ID,
			c.max, c.uses, ms(c.expires), c.revoked, ms(start))
	}
	if err := w.log.Record(t.Context(), a.ID, app.Event{
		At: start.Add(30 * time.Second), Kind: app.EventMethodAdded, Factor: auth.FactorPasskey, Actor: app.ActorAccount,
		Agent: firefoxOnMac,
	}); err != nil {
		t.Fatal(err)
	}
	other := renewWith(t, w.sessions, a.ID, auth.MethodPasskey, auth.Agent{Browser: auth.BrowserChrome, System: auth.SystemLinux})
	w.clock.set(start.Add(time.Minute))
	value := renew(t, w.sessions, a.ID).Value

	s := loaded(t, w.sessions, value, "alice's session")
	if err := app.NewWriting(w.store).SetEditor(t.Context(), s, account.EditorRich); err != nil {
		t.Fatal(err)
	}
	e, err := w.accounts.Export(t.Context(), s)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if got := e.Name(); got != "pisati-alice-20261126.zip" {
		t.Errorf("Name = %q, want pisati-alice-20261126.zip", got)
	}
	u := unzip(t, e)
	if !slices.Equal(u.names, []string{"account.json", "README.md", "blogs/"}) {
		t.Fatalf("the zip holds %q, want account.json, README.md and an empty folder, blogs, alone", u.names)
	}
	if got := string(u.files["README.md"]); got != exportReadme+"\n" {
		t.Errorf("README.md holds %q, want the README given, and a newline", got)
	}
	doc := u.document(t)
	if doc.Editor != "rich" {
		t.Errorf("editor = %q, want rich", doc.Editor)
	}
	exportZipCheckDocument(t, doc, a, exportZipWant{used: used, note: note, linked: linked, expires: expires})
	exportZipCheckSessions(t, doc)
	exportZipCheckLog(t, doc)
	if !doc.SecurityLogIntact {
		t.Error("security_log_intact is false for a chain that holds")
	}
	secrets := [][]byte{
		[]byte(hash), []byte("c2FsdHNhbHRzYWx0"), []byte("aGFzaGhhc2hoYXNoaGFzaA"), handle, publicKey,
		hashOf(t, value), hashOf(t, other.Value), []byte(value), []byte(other.Value),
	}
	secrets = append(secrets, encodings(totp)...)
	// The links' subjects and both issuers: the export names the provider
	// by the name the site gives it, never by these.
	links := [][]byte{[]byte(subject), []byte("old-subject"), []byte(testIssuer), []byte("https://old.example")}
	for _, c := range append(append(append(codes, creds...), tokens...), links...) {
		secrets = append(secrets, encodings(c)...)
	}
	exportZipCheckSecrets(t, u.raw, secrets)
	if n := w.exportsOf(t, a.ID); n != 1 {
		t.Errorf("%d exported events, want 1", n)
	}
	if records := chainRecords(t, w.logs); len(records) != 0 {
		t.Errorf("the export of a chain that holds recorded %v", records)
	}

	// An invite its maker may not use, as once the settings say that only
	// admins may make invites, is open no more.
	exec(t, w.store, `UPDATE site_settings SET invite_makers = 'admins'`)
	e, err = w.accounts.Export(t.Context(), loaded(t, w.sessions, value, "alice's session"))
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if again := unzip(t, e).document(t); len(again.Invites) != 0 {
		t.Errorf("the invites, once alice may not make invites, are %+v, want none", again.Invites)
	}
}

// exportZipWant is what TestExportZip's document holds beside the
// account: when the Phone passkey was used, the application note, when
// the provider was linked, and when the open invite expires.
type exportZipWant struct {
	used, linked, expires time.Time
	note                  string
}

// exportZipCheckDocument checks TestExportZip's document: alice's
// account, her passkeys, note, provider and open invite, as want says.
func exportZipCheckDocument(t *testing.T, doc exportedDoc, a account.Account, want exportZipWant) {
	t.Helper()
	used, note, linked, expires := want.used, want.note, want.linked, want.expires
	if doc.Username != "alice" || doc.PublicID != a.PublicID.String() || doc.Role != "user" || doc.State != "active" ||
		!doc.Created.Equal(a.Created) || doc.Created.Location() != time.UTC {
		t.Errorf("the account is %s %s %s %s %v, want alice %s user active %v, in UTC", doc.Username, doc.PublicID,
			doc.Role, doc.State, doc.Created, a.PublicID, a.Created)
	}
	if len(doc.Passkeys) != 2 || doc.Passkeys[0].Name != "Laptop" || doc.Passkeys[0].LastUsed != nil ||
		!doc.Passkeys[0].Created.Equal(start) || doc.Passkeys[1].Name != "Phone" || doc.Passkeys[1].LastUsed == nil ||
		!doc.Passkeys[1].LastUsed.Equal(used) {
		t.Errorf("the passkeys are %+v, want Laptop never used, then Phone, used at %v", doc.Passkeys, used)
	}
	if doc.ApplicationNote != note {
		t.Errorf("application_note is %q, want %q", doc.ApplicationNote, note)
	}
	if doc.Provider == nil || doc.Provider.Name != "Example ID" || !doc.Provider.Linked.Equal(linked) {
		t.Errorf("the provider is %+v, want Example ID, linked at %v", doc.Provider, linked)
	}
	if len(doc.Invites) != 1 || doc.Invites[0].Uses != 1 || doc.Invites[0].MaxUses != 5 ||
		!doc.Invites[0].Expires.Equal(expires) || !doc.Invites[0].Created.Equal(start) {
		t.Errorf("the invites are %+v, want the open one alone: 1 of 5 uses, expiring at %v", doc.Invites, expires)
	}
}

// exportZipCheckSessions checks TestExportZip's sessions: this one, in
// firefox on macos, and the other, in chrome on linux.
func exportZipCheckSessions(t *testing.T, doc exportedDoc) {
	t.Helper()
	if len(doc.Sessions) != 2 {
		t.Fatalf("%d sessions, want 2", len(doc.Sessions))
	}
	for _, s := range doc.Sessions {
		switch {
		case s.Current && (s.Browser != "firefox" || s.System != "macos" || !s.Created.Equal(start.Add(time.Minute))):
			t.Errorf("this session is %+v, want firefox on macos, made a minute in", s)
		case !s.Current && (s.Browser != "chrome" || s.System != "linux" || !s.LastSeen.Equal(start)):
			t.Errorf("the other session is %+v, want chrome on linux, last seen at the start", s)
		}
	}
	if doc.Sessions[0].Current == doc.Sessions[1].Current {
		t.Errorf("the sessions are %+v, want one of them marked as this one", doc.Sessions)
	}
}

// exportZipCheckLog checks TestExportZip's security log: account-created,
// method-added and exported, in that order.
func exportZipCheckLog(t *testing.T, doc exportedDoc) {
	t.Helper()
	want := []exportedLogEntry{
		{At: start, Kind: "account-created", Actor: "operator-cli"},
		{
			At: start.Add(30 * time.Second), Kind: "method-added", Factor: "passkey", Actor: "account", Browser: "firefox",
			System: "macos",
		},
		{At: start.Add(time.Minute), Kind: "exported", Actor: "account", Browser: "firefox", System: "macos"},
	}
	if len(doc.SecurityLog) != len(want) {
		t.Fatalf("the security log is %+v, want %+v", doc.SecurityLog, want)
	}
	for i := range want {
		got := doc.SecurityLog[i]
		if !got.At.Equal(want[i].At) || got.Kind != want[i].Kind || got.Actor != want[i].Actor ||
			got.Browser != want[i].Browser || got.System != want[i].System || got.Factor != want[i].Factor ||
			got.Method != "" || got.Detail != "" {
			t.Errorf("event %d is %+v, want %+v", i+1, got, want[i])
		}
	}
}

// exportZipCheckSecrets checks that raw, the zip's bytes, holds none of
// secrets, each of which must not be empty.
func exportZipCheckSecrets(t *testing.T, raw []byte, secrets [][]byte) {
	t.Helper()
	for i, secret := range secrets {
		if len(secret) == 0 {
			t.Fatalf("secret number %d is empty, which proves nothing", i+1)
		}
		if bytes.Contains(raw, secret) {
			t.Errorf("the zip holds secret number %d of %d", i+1, len(secrets))
		}
	}
}

// TestExportNeedsStepUp: a session whose step-up is a window old, one
// that may only enrol, and no session export nothing and record nothing:
// *StepUpRequiredError, *ForbiddenError and *UnauthenticatedError.
func TestExportNeedsStepUp(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.create(t, "alice", account.RoleUser, app.OriginCLI)
	stale := renew(t, w.sessions, a.ID).Value
	enrolling := renewWith(t, w.sessions, a.ID, auth.MethodEnrolment, firefoxOnMac).Value
	w.clock.set(start.Add(auth.StepUpWindow))
	for name, c := range map[string]struct {
		sess app.Session
		want func(error) bool
	}{
		"a stale session": {loaded(t, w.sessions, stale, "the stale session"), func(err error) bool {
			_, ok := errors.AsType[*app.StepUpRequiredError](err)
			return ok
		}},
		"an enrolling session": {loaded(t, w.sessions, enrolling, "the enrolling session"), func(err error) bool {
			_, ok := errors.AsType[*app.ForbiddenError](err)
			return ok
		}},
		"no session": {app.Session{}, func(err error) bool {
			_, ok := errors.AsType[*app.UnauthenticatedError](err)
			return ok
		}},
	} {
		e, err := w.accounts.Export(t.Context(), c.sess)
		if !c.want(err) {
			t.Errorf("%s: Export = %v", name, err)
		}
		if e.Name() != "" {
			t.Errorf("%s: Export gave the export %s", name, e.Name())
		}
	}
	if n := w.exportsOf(t, a.ID); n != 0 {
		t.Errorf("%d exported events, want none", n)
	}
	var zero app.DataExport
	if err := zero.WriteZip(t.Context(), io.Discard, exportReadme); err == nil {
		t.Error("the zero DataExport wrote a zip")
	}
}

// TestExportOfABrokenChain: when the account's chain does not hold, the
// export holds the whole log all the same, says the chain is not intact,
// records exported, and writes the warning of a broken chain once,
// naming the account and the first entry it cannot vouch for.
func TestExportOfABrokenChain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.fiveEvents(t)
	exec(t, w.store, `UPDATE security_events SET at = at + 1 WHERE user_id = ? AND seq = 3`, a.ID)
	value := renew(t, w.sessions, a.ID).Value
	u := w.export(t, value)
	doc := u.document(t)
	if doc.SecurityLogIntact {
		t.Error("security_log_intact is true for a chain that does not hold")
	}
	if doc.ApplicationNote != "" || doc.Provider != nil || doc.Invites == nil || len(doc.Invites) != 0 {
		t.Errorf("an account with no note, link or invite exports %q, %+v, %+v; want no note, no provider and no "+
			"invites", doc.ApplicationNote, doc.Provider, doc.Invites)
	}
	if !strings.Contains(string(u.files["account.json"]), `"invites": []`) {
		t.Error("an account with no invite exports no empty list of them")
	}
	if len(doc.SecurityLog) != 6 {
		t.Errorf("the export holds %d events, want all 6: the five, and its own", len(doc.SecurityLog))
	}
	want := []chainRecord{{account: a.PublicID.String(), entry: 3}}
	if got := chainRecords(t, w.logs); !slices.Equal(got, want) {
		t.Errorf("the export recorded %v, want %v", got, want)
	}
	if n := w.exportsOf(t, a.ID); n != 5 {
		t.Errorf("%d exported events, want the four before and this one", n)
	}
}

// TestExportLeavesOutAnEventItCannotRead: an event whose kind someone
// changed to one its other columns do not fit breaks the chain, and the
// export leaves that event out, as the security page does, and gives the
// rest; the chain is not intact.
func TestExportLeavesOutAnEventItCannotRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.fiveEvents(t)
	exec(t, w.store, `UPDATE security_events SET kind = 'role-changed' WHERE user_id = ? AND seq = 3`, a.ID)
	doc := w.export(t, renew(t, w.sessions, a.ID).Value).document(t)
	if doc.SecurityLogIntact {
		t.Error("security_log_intact is true for a chain that does not hold")
	}
	if len(doc.SecurityLog) != 5 {
		t.Errorf("the export holds %d events, want the 4 it can read and its own", len(doc.SecurityLog))
	}
	for _, e := range doc.SecurityLog {
		if e.Kind == "role-changed" {
			t.Error("the export holds the event it cannot read")
		}
	}
}

// TestExportOfAnAcknowledgedLog: once the operator acknowledged a changed
// log, the export marks each entry from before as not proven, leaves out
// one it cannot read, and says from when the log is proven again.
func TestExportOfAnAcknowledgedLog(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.fiveEvents(t)
	exec(t, w.store, `UPDATE security_events SET kind = 'role-changed' WHERE user_id = ? AND seq = 3`, a.ID)
	w.clock.set(w.clock.now().Add(time.Hour))
	acknowledged := w.clock.now()
	if !w.acknowledge(t, a) {
		t.Fatal("the changed log was not acknowledged")
	}
	doc := w.export(t, renew(t, w.sessions, a.ID).Value).document(t)
	if doc.SecurityLogIntact {
		t.Error("security_log_intact is true while entries are not proven")
	}
	if !doc.LogProvenFrom.Equal(acknowledged) {
		t.Errorf("security_log_proven_from = %v, want the acknowledgement's time, %v", doc.LogProvenFrom, acknowledged)
	}
	var unproven []bool
	for _, e := range doc.SecurityLog {
		unproven = append(unproven, e.Unproven)
	}
	if want := []bool{true, true, true, true, false, false}; !slices.Equal(unproven, want) {
		t.Errorf("unproven = %v, want %v: the four old entries it can read, the acknowledgement and the export", unproven, want)
	}
}

// TestExportRefusesAnUnreadableEventTheChainVouchesFor: an event the
// chain vouches for, which Pisati signed but cannot read, is an error, as
// Pisati never writes one: no export, and no exported event recorded.
func TestExportRefusesAnUnreadableEventTheChainVouchesFor(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.fiveEvents(t)
	w.appendUnreadable(t, a)
	value := renew(t, w.sessions, a.ID).Value
	before := w.exportsOf(t, a.ID)
	if _, err := w.accounts.Export(t.Context(), loaded(t, w.sessions, value, "ivy's session")); err == nil {
		t.Error("Export gave an export of a log with an event the chain vouches for but Pisati cannot read")
	}
	if n := w.exportsOf(t, a.ID); n != before {
		t.Errorf("%d exported events after the refusal, want the %d before", n, before)
	}
}

// TestExportFailsWhole: an export whose reading fails part way, as when a
// table cannot be read, is an error, and records no exported event: its
// transaction leaves nothing behind.
func TestExportFailsWhole(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	for _, table := range []string{"passkeys", "invites", "oidc_identities", "sessions"} {
		t.Run(table, func(t *testing.T) {
			w := newWorld(t)
			a := w.create(t, "alice", account.RoleUser, app.OriginCLI)
			sess := loaded(t, w.sessions, renew(t, w.sessions, a.ID).Value, "alice's session")
			exec(t, w.store, `ALTER TABLE `+table+` RENAME TO `+table+`_gone`)
			if _, err := w.accounts.Export(t.Context(), sess); err == nil {
				t.Errorf("Export with no %s table gave an export", table)
			}
			if n := w.exportsOf(t, a.ID); n != 0 {
				t.Errorf("%d exported events after the failure, want none", n)
			}
		})
	}
}

// failingWriter is a writer whose every write fails.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("the disk is full") }

// TestWriteZipToAFailedWriter: a zip that cannot be written is an error.
func TestWriteZipToAFailedWriter(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.create(t, "alice", account.RoleUser, app.OriginCLI)
	e, err := w.accounts.Export(t.Context(), loaded(t, w.sessions, renew(t, w.sessions, a.ID).Value, "alice's session"))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.WriteZip(t.Context(), failingWriter{}, exportReadme); err == nil {
		t.Error("WriteZip to a writer that fails gave no error")
	}
}

// TestExportOfAnAccountGoneMeanwhile: a session whose account was deleted
// after the session was loaded exports nothing: *app.UnauthenticatedError.
func TestExportOfAnAccountGoneMeanwhile(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.create(t, "alice", account.RoleUser, app.OriginCLI)
	sess := loaded(t, w.sessions, renew(t, w.sessions, a.ID).Value, "alice's session")
	if err := w.accounts.Delete(t.Context(), &app.DeleteByOperator{Username: a.Username}); err != nil {
		t.Fatal(err)
	}
	e, err := w.accounts.Export(t.Context(), sess)
	if _, ok := errors.AsType[*app.UnauthenticatedError](err); !ok || e.Name() != "" {
		t.Errorf("Export = %q, %v; want no export, *app.UnauthenticatedError", e.Name(), err)
	}
}

// shortWriter is a writer that takes left bytes, and fails every write
// after them.
type shortWriter struct {
	left int
}

func (s *shortWriter) Write(p []byte) (int, error) {
	if len(p) > s.left {
		n := s.left
		s.left = 0
		return n, errors.New("the disk is full")
	}
	s.left -= len(p)
	return len(p), nil
}

// TestWriteZipFailsInEachPart: a zip whose writing fails is an error that
// names the part it failed in: its first file, its second, or its
// directory at the end, which finishing the zip writes. The zip writes
// through a buffer of 4096 bytes, so the export is made larger than that
// in both files, by 120 passkeys with long names and a README of 16 KiB,
// so that each cut falls in the part it is meant for. A writer that takes
// the whole zip takes it with no error.
func TestWriteZipFailsInEachPart(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.create(t, "alice", account.RoleUser, app.OriginCLI)
	for i := range 120 {
		exec(t, w.store, `INSERT INTO passkeys (public_id, user_id, credential_id, credential, name, created_at)
			VALUES (?, ?, ?, x'00', ?, 1)`, fmt.Sprintf("pk%03d", i), a.ID, fmt.Appendf(nil, "cred%03d", i),
			fmt.Sprintf("%03d %s", i, strings.Repeat("a long name for a passkey ", 2)))
	}
	e, err := w.accounts.Export(t.Context(), loaded(t, w.sessions, renew(t, w.sessions, a.ID).Value, "alice's session"))
	if err != nil {
		t.Fatal(err)
	}
	readme := strings.Repeat("A README of some length. ", 16384/25)
	var whole bytes.Buffer
	if err := e.WriteZip(t.Context(), &whole, readme); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(whole.Bytes()), int64(whole.Len()))
	if err != nil {
		t.Fatal(err)
	}
	second, err := z.File[1].DataOffset()
	if err != nil {
		t.Fatal(err)
	}
	if first := z.File[0].UncompressedSize64; first < 3*4096 || len(readme) < 3*4096 {
		t.Fatalf("account.json is %d bytes and the README %d, want each past three buffers", first, len(readme))
	}
	for _, c := range []struct {
		left int
		part string
	}{
		{100, "account.json cannot be written"},
		{int(second) + len(readme)/2, "README.md cannot be written"},
		{whole.Len() - 5, "zip cannot be finished"},
	} {
		err := e.WriteZip(t.Context(), &shortWriter{left: c.left}, readme)
		if err == nil || !strings.Contains(err.Error(), c.part) {
			t.Errorf("WriteZip to a writer that fails after %d of %d bytes = %v, want the error that the export's %s",
				c.left, whole.Len(), err, c.part)
		}
	}
	if err := e.WriteZip(t.Context(), &shortWriter{left: whole.Len()}, readme); err != nil {
		t.Errorf("WriteZip to a writer that takes the whole zip: %v", err)
	}
}

// TestExportListsDeletedBlogs: an account's export names each blog the
// account deleted, whose name Pisati keeps with it, and an account that
// deleted none has an empty list.
func TestExportListsDeletedBlogs(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	w.perAccount(t, "2")
	alice, bob := w.writer(t, "alice", account.RoleUser), w.writer(t, "bob", account.RoleUser)
	notes, err := w.blogs.Make(t.Context(), w.sess(t, alice), "notes")
	if err != nil {
		t.Fatalf("Make: %v", err)
	}
	if err := w.blogs.Delete(t.Context(), w.sess(t, alice), notes.PublicID, "notes"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	deleted := func(value string) []string {
		e, err := w.accounts.Export(t.Context(), loaded(t, w.sessions, value, "the exporting session"))
		if err != nil {
			t.Fatalf("Export: %v", err)
		}
		return unzip(t, e).document(t).DeletedBlogs
	}
	if got := deleted(alice.value); !slices.Equal(got, []string{"notes"}) {
		t.Errorf("alice's deleted_blogs = %q, want notes", got)
	}
	if got := deleted(bob.value); got == nil || len(got) != 0 {
		t.Errorf("bob's deleted_blogs = %#v, want an empty list", got)
	}
}
