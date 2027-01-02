// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// The files of an export, in the order the zip holds them.
const (
	// exportDocumentName is the account's data, as JSON.
	exportDocumentName = "account.json"
	// exportReadmeName says what the export holds.
	exportReadmeName = "README.md"
)

// exportDate is how an export's file name writes its date: as in
// 20261126.
const exportDate = "20060102"

// exportDocument is account.json, the account's data as its export holds
// it: its username, public ID, role and state, when it was made, the note
// it wrote as it applied, left out when it wrote none, its email address,
// left out when it has none, the names and dates of its passkeys, its
// editor choice, its link to the site's provider, left out when it has
// none, the invites it made that still work, its live sessions, its live
// tokens, the blogs it subscribes to by email, the names of the blogs it
// deleted, and its security log within
// SecurityLogRetention, oldest first.
// SecurityLogIntact is false when the log's chain does not hold, as when
// the database was changed outside Pisati, and while it holds an entry
// that is not proven, as the operator acknowledged such a change: then
// LogProvenFrom is when the first entry after those happened, left out
// when the chain does not hold again. It holds no secret: no hash,
// key, code, token, credential ID or public key, and no provider's
// account ID. Every time is in UTC.
type exportDocument struct {
	Username          string               `json:"username"`
	PublicID          string               `json:"public_id"`
	Role              string               `json:"role"`
	State             string               `json:"state"`
	Editor            string               `json:"editor"`
	Created           time.Time            `json:"created"`
	ApplicationNote   string               `json:"application_note,omitempty"`
	Email             *exportEmail         `json:"email,omitempty"`
	Passkeys          []exportPasskey      `json:"passkeys"`
	Provider          exportProvider       `json:"provider,omitzero"`
	Invites           []exportInvite       `json:"invites"`
	Sessions          []exportSession      `json:"sessions"`
	Tokens            []exportToken        `json:"tokens"`
	Subscriptions     []exportSubscription `json:"subscriptions"`
	DeletedBlogs      []string             `json:"deleted_blogs"`
	SecurityLog       []exportEvent        `json:"security_log"`
	SecurityLogIntact bool                 `json:"security_log_intact"`
	LogProvenFrom     time.Time            `json:"security_log_proven_from,omitzero"`
}

// exportEmail is the account's email address as its export holds it: its
// confirmed address, or, when it has none, the one that waits for its
// confirmation, Confirmed false. It holds no history of the address and no
// token.
type exportEmail struct {
	Address   string `json:"address"`
	Confirmed bool   `json:"confirmed"`
}

// exportProvider is the account's link to the site's OIDC provider: the
// name the site gives the provider, and when the account was linked.
type exportProvider struct {
	Name   string    `json:"name"`
	Linked time.Time `json:"linked"`
}

// exportInvite is one invite the account made that still works: when it
// was made and runs out, and how many accounts it has made and may make.
// Its token is never exported.
type exportInvite struct {
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
	Uses    int       `json:"uses"`
	MaxUses int       `json:"max_uses"`
}

// exportPasskey is one passkey as the export shows it: its name, when it
// was added, and when it last signed in, left out when it never has.
type exportPasskey struct {
	Name     string    `json:"name"`
	Created  time.Time `json:"created"`
	LastUsed time.Time `json:"last_used,omitzero"`
}

// exportSession is one live session as the export shows it: the browser
// and system it signed in from, as the database spells them, when it
// began and was last used, and whether it is the session that asked for
// the export.
type exportSession struct {
	Browser  string    `json:"browser"`
	System   string    `json:"system"`
	Created  time.Time `json:"created"`
	LastSeen time.Time `json:"last_seen"`
	Current  bool      `json:"current"`
}

// exportToken is one live token as the export shows it: the app it was
// made for, left out of a personal one, its name, what it may do, as
// apitoken.Scope spells it, whether it reaches every blog of its account,
// the names of its blogs when it does not, when it was made, when it was
// last used, left out when it never was, and when it ends. Neither the
// token nor its digest is ever exported.
type exportToken struct {
	App      ClientRef `json:"app,omitzero"`
	Name     string    `json:"name"`
	Scopes   []string  `json:"scopes"`
	AllBlogs bool      `json:"all_blogs"`
	Blogs    []string  `json:"blogs"`
	Made     time.Time `json:"made"`
	LastUsed time.Time `json:"last_used,omitzero"`
	Ends     time.Time `json:"ends"`
}

// exportSubscription is one blog the account subscribes to by email: its
// name, its title, and when the subscription began. Its unsubscribe link,
// which is a secret, is never exported.
type exportSubscription struct {
	Blog       string    `json:"blog"`
	Title      string    `json:"title"`
	Subscribed time.Time `json:"subscribed"`
}

// exportEvent is one event of the security log as the export shows it,
// each value as the database spells it: when, what, the method of a
// sign-in, the sign-in method a change added or removed, the detail its
// kind names, who did it, and the browser and system of an event the
// account made, and that it is not proven, for one that is not. A value
// the event has none of is left out.
type exportEvent struct {
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"`
	Method   string    `json:"method,omitempty"`
	Factor   string    `json:"factor,omitempty"`
	Detail   string    `json:"detail,omitempty"`
	Actor    string    `json:"actor"`
	Browser  string    `json:"browser,omitempty"`
	System   string    `json:"system,omitempty"`
	Unproven bool      `json:"unproven,omitempty"`
}

// DataExport is an account's export, as Export began it: account.json,
// gathered and written as JSON, and what WriteZip reads the account's
// blogs from. The zero DataExport holds none: its WriteZip is an error.
type DataExport struct {
	username string
	user     auth.UserID
	doc      []byte
	at       time.Time
	store    *store.Store
	core     *render.Renderer
	// keys opens the addresses the export holds; nil for none.
	keys *crypto.Keyring
	// host is the site's host, which a blog's fediverse handle ends with,
	// "" for none.
	host string
}

// Name returns the name the export's file is offered under:
// pisati-<username>-<YYYYMMDD>.zip, the date the export's, in UTC.
func (e DataExport) Name() string {
	if e.at.IsZero() {
		return ""
	}
	return "pisati-" + e.username + "-" + e.at.UTC().Format(exportDate) + ".zip"
}

// WriteZip writes the export to w as a zip: account.json, the account's
// data; README.md, readme, which says what the export holds, in the
// visitor's language; and the folder blogs, with a folder for each of the
// account's blogs, which holds its blog.json, its style.css when it has
// CSS, its subscribers.csv when it has confirmed subscribers, and its
// posts' and pages' files, in posts and pages. Each file is stored as it
// is, not compressed.
//
// The blogs are read in one read transaction, which blocks no writer.
// Its snapshot of the database begins at its first read, that of the
// account's blogs, once account.json, README.md and the folder of blogs
// are written, and every blog and post the zip holds is read from that
// one snapshot, whatever is written meanwhile. They are read one post at
// a time, each file written to w as it is read, so that an export holds
// one post in memory at a time however many its account has; a blog's
// followers' handles are all in memory with its blog.json. It fails on a write to
// w, a read of the database, or a blog or post that names a path this
// Pisati never writes; once it has written to w, what was written stays
// written, and the zip is left unfinished. An error names account.json or
// README.md, and never a blog's or a post's file, whose names hold the
// writer's words.
func (e DataExport) WriteZip(ctx context.Context, w io.Writer, readme string) error {
	if e.at.IsZero() {
		return errors.New("app.DataExport.WriteZip was called on a DataExport that Export did not make, " + bug)
	}
	z := zip.NewWriter(w)
	put := func(f exportFile) error {
		fw, err := z.CreateHeader(&zip.FileHeader{Name: f.name, Method: zip.Store, Modified: e.at.UTC()})
		if err != nil {
			return fmt.Errorf("the export's %s cannot be added to its zip: %w", f.called(), err)
		}
		if f.write != nil {
			if err := f.write(fw); err != nil {
				return fmt.Errorf("the export's %s cannot be written: %w", f.called(), err)
			}
			return nil
		}
		if _, err := fw.Write(f.content); err != nil {
			return fmt.Errorf("the export's %s cannot be written: %w", f.called(), err)
		}
		return nil
	}
	err := e.store.InReadTx(ctx, func(q *storedb.Queries) error {
		// The folder of blogs is there for an account with no blog too, as
		// the README says it is.
		for _, f := range []exportFile{
			{name: exportDocumentName, content: e.doc, label: exportDocumentName},
			{name: exportReadmeName, content: []byte(readme + "\n"), label: exportReadmeName},
			{name: exportBlogsDir, label: "folder of blogs"},
		} {
			if err := put(f); err != nil {
				return err
			}
		}
		return streamBlogs(ctx, q, e.user, e.core, e.keys, e.host, put)
	})
	if err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return fmt.Errorf("the export's zip cannot be finished: %w", err)
	}
	return nil
}

// Export gathers the data of s's account, for its user to download, and
// records exported in its security log, in one write transaction, so that
// the export and its record are of one moment. s must be a full session
// that stepped up within auth.StepUpWindow, as every sensitive change asks:
// sensitive's errors otherwise, and *UnauthenticatedError for an account gone
// meanwhile. The security log in it is read by allIn: its chain checked
// in the same transaction, the operator's record
// written once the transaction commits when the chain does not hold, and
// the export saying so; an event the chain cannot vouch for and Pisati
// cannot read is left out, and one it vouches for but cannot read is an
// error, which records nothing. The document is written as JSON here;
// WriteZip reads the account's blogs and posts as it writes them.
func (a *Accounts) Export(ctx context.Context, s Session) (DataExport, error) {
	if err := a.Made(); err != nil {
		return DataExport{}, err
	}
	now := a.clock()
	if err := sensitive(s, now); err != nil {
		return DataExport{}, err
	}
	user, _ := s.User()
	var doc exportDocument
	var id auth.UserID
	err := inTx(ctx, a.store, func(q *storedb.Queries, ops *opLog) error {
		acct, ok, err := accountIn(ctx, q, a.ways, user)
		switch {
		case err != nil:
			return err
		case !ok:
			return &UnauthenticatedError{}
		}
		// Recorded first, so that the log the export holds tells of it.
		ev := Event{At: now, Kind: EventExported, Actor: ActorAccount, Agent: s.Agent()}
		if err := a.log.in(q, ops).record(ctx, acct.ID, ev); err != nil {
			return err
		}
		id = acct.ID
		doc, err = a.gather(ctx, q, ops, acct, s.PublicID(), now)
		return err
	})
	if err != nil {
		return DataExport{}, err
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return DataExport{}, fmt.Errorf("the account's data cannot be written as JSON: %w", err)
	}
	return DataExport{
		username: doc.Username, user: id, doc: append(b, '\n'), at: now, store: a.store, core: a.core, keys: a.keys, host: a.host,
	}, nil
}

// gather reads the data of acct for its export, in the transaction q runs
// in, at now, marking the session current as the one that asks; ops gets
// the record of a chain that does not hold.
func (a *Accounts) gather(ctx context.Context, q *storedb.Queries, ops *opLog, acct account.Account,
	current account.PublicID, now time.Time,
) (exportDocument, error) {
	doc := exportDocument{
		Username: acct.Username.String(), PublicID: acct.PublicID.String(), Role: acct.Role.String(),
		State: acct.State.String(), Created: acct.Created.UTC(),
		Passkeys: []exportPasskey{}, Invites: []exportInvite{}, Sessions: []exportSession{}, Tokens: []exportToken{},
		Subscriptions: []exportSubscription{}, DeletedBlogs: []string{}, SecurityLog: []exportEvent{},
	}
	note, err := q.ApplicationNote(ctx, int64(acct.ID))
	if err != nil {
		return exportDocument{}, fmt.Errorf("the account's application note cannot be read from the database: %w", err)
	}
	doc.ApplicationNote = note.String
	editor, err := editorOf(ctx, q, acct.ID)
	if err != nil {
		return exportDocument{}, err
	}
	doc.Editor = editor.String()
	if err := a.gatherProvider(ctx, q, acct.ID, &doc); err != nil {
		return exportDocument{}, err
	}
	switch email, found, err := a.gatherEmail(ctx, q, acct.ID, now); {
	case err != nil:
		return exportDocument{}, err
	case found:
		doc.Email = &email
	}
	if err := gatherInvites(ctx, q, acct, now, &doc); err != nil {
		return exportDocument{}, err
	}
	if err := gatherPasskeys(ctx, q, acct.ID, &doc); err != nil {
		return exportDocument{}, err
	}
	if err := gatherSessions(ctx, q, acct.ID, current, now, &doc); err != nil {
		return exportDocument{}, err
	}
	if err := gatherTokens(ctx, q, acct.ID, now, &doc); err != nil {
		return exportDocument{}, err
	}
	if err := gatherSubscriptions(ctx, q, acct.ID, &doc); err != nil {
		return exportDocument{}, err
	}
	if err := gatherDeletedBlogs(ctx, q, acct.ID, &doc); err != nil {
		return exportDocument{}, err
	}
	if err := a.gatherLog(ctx, q, ops, acct.ID, &doc); err != nil {
		return exportDocument{}, err
	}
	return doc, nil
}

// gatherEmail returns, through q, the email address of the account user for
// its export at now: its confirmed address, or, when it has none, the one
// a change that has not run out waits to confirm; false for none. A key to
// open them with is needed only when there is one.
func (a *Accounts) gatherEmail(ctx context.Context, q *storedb.Queries, user auth.UserID, now time.Time,
) (exportEmail, bool, error) {
	sealed, assoc, confirmed, ok, err := shownAddress(ctx, q, user, now)
	if err != nil || !ok {
		return exportEmail{}, false, err
	}
	address, err := openForExport(a.keys, sealed, assoc)
	if err != nil {
		return exportEmail{}, false, err
	}
	return exportEmail{Address: address, Confirmed: confirmed}, true, nil
}

// openForExport opens sealed, an address sealed for assoc, with keys,
// which an export of an address needs: it is an error, a bug, when nil.
func openForExport(keys *crypto.Keyring, sealed, assoc []byte) (string, error) {
	if keys == nil {
		return "", errors.New("an export holds an address, and app.NewAccounts was given no keyring to open it with, " + bug)
	}
	plain, err := keys.Open(sealed, assoc)
	if err != nil {
		return "", fmt.Errorf("an address in the database cannot be opened: %w", err)
	}
	defer clear(plain)
	return string(plain), nil
}

// gatherInvites adds to doc, through q, the invites of acct open at now.
// An invite works only while its maker may make invites: none of an
// account that may not is open.
func gatherInvites(ctx context.Context, q *storedb.Queries, acct account.Account, now time.Time,
	doc *exportDocument,
) error {
	invites, err := q.OpenInvitesOf(ctx, storedb.OpenInvitesOfParams{
		MakerID: sql.NullInt64{Int64: int64(acct.ID), Valid: true}, Now: now.UnixMilli(), Most: InvitesPerAccount,
	})
	if err != nil {
		return fmt.Errorf("the account's invites cannot be read from the database: %w", err)
	}
	set, err := settingsIn(ctx, q)
	if err != nil {
		return err
	}
	if !account.CanInvite(acct.Role, set) {
		invites = nil
	}
	for _, i := range invites {
		doc.Invites = append(doc.Invites, exportInvite{
			Created: time.UnixMilli(i.CreatedAt).UTC(), Expires: time.UnixMilli(i.ExpiresAt).UTC(), Uses: int(i.Uses),
			MaxUses: int(i.MaxUses),
		})
	}
	return nil
}

// gatherPasskeys adds to doc, through q, the passkeys of the account
// user.
func gatherPasskeys(ctx context.Context, q *storedb.Queries, user auth.UserID, doc *exportDocument) error {
	keys, err := q.ListPasskeys(ctx, int64(user))
	if err != nil {
		return fmt.Errorf("the account's passkeys cannot be read from the database: %w", err)
	}
	for _, k := range keys {
		p := exportPasskey{Name: k.Name, Created: time.UnixMilli(k.CreatedAt).UTC()}
		if k.LastUsedAt.Valid {
			p.LastUsed = time.UnixMilli(k.LastUsedAt.Int64).UTC()
		}
		doc.Passkeys = append(doc.Passkeys, p)
	}
	return nil
}

// gatherSessions adds to doc, through q, the sessions of the account user
// live at now, marking current as the one that asks.
func gatherSessions(ctx context.Context, q *storedb.Queries, user auth.UserID, current account.PublicID,
	now time.Time, doc *exportDocument,
) error {
	sessions, err := q.ListUserSessions(ctx, storedb.ListUserSessionsParams{
		UserID: int64(user), Now: now.UnixMilli(), Most: SessionsPerAccount,
	})
	if err != nil {
		return fmt.Errorf("the account's sessions cannot be read from the database: %w", err)
	}
	for _, r := range sessions {
		browser, berr := auth.ParseBrowser(r.AgentBrowser)
		system, serr := auth.ParseSystem(r.AgentSystem)
		if err := errors.Join(berr, serr); err != nil {
			return fmt.Errorf("a session in the database cannot be read: %w", err)
		}
		doc.Sessions = append(doc.Sessions, exportSession{
			Browser: browser.String(), System: system.String(), Created: time.UnixMilli(r.CreatedAt).UTC(),
			LastSeen: time.UnixMilli(r.LastSeenAt).UTC(), Current: r.PublicID == current.String(),
		})
	}
	return nil
}

// gatherLog adds to doc, through q, the security log of the account user,
// and to ops the record of a chain that does not hold.
func (a *Accounts) gatherLog(ctx context.Context, q *storedb.Queries, ops *opLog, user auth.UserID,
	doc *exportDocument,
) error {
	events, found, err := a.log.allIn(ctx, q, user)
	if err != nil {
		return err
	}
	ops.add(func(ctx context.Context) { a.log.report(ctx, found) })
	doc.SecurityLogIntact, doc.LogProvenFrom = !found.broken, found.provenFrom
	for _, e := range events {
		x := exportEvent{
			At: e.At.UTC(), Kind: e.Kind.String(), Method: e.Method.String(), Factor: e.Factor.String(),
			Detail: e.Detail.String(), Actor: e.Actor.String(), Unproven: e.Unproven,
		}
		if e.Unproven {
			doc.SecurityLogIntact = false
		}
		// The command line has no browser: the log records one for the
		// account's own events alone.
		if e.Actor == ActorAccount {
			x.Browser, x.System = e.Agent.Browser.String(), e.Agent.System.String()
		}
		doc.SecurityLog = append(doc.SecurityLog, x)
	}
	return nil
}

// gatherSubscriptions adds to doc, through q, each blog the account user
// subscribes to.
func gatherSubscriptions(ctx context.Context, q *storedb.Queries, user auth.UserID, doc *exportDocument) error {
	rows, err := q.SubscriptionsOf(ctx, sql.NullInt64{Int64: int64(user), Valid: true})
	if err != nil {
		return fmt.Errorf("the account's subscriptions cannot be read from the database: %w", err)
	}
	for _, r := range rows {
		doc.Subscriptions = append(doc.Subscriptions, exportSubscription{
			Blog: r.Name, Title: r.Title, Subscribed: time.UnixMilli(r.ConfirmedAt.Int64).UTC(),
		})
	}
	return nil
}

// gatherDeletedBlogs adds to doc, through q, the name of each blog the
// account user deleted.
func gatherDeletedBlogs(ctx context.Context, q *storedb.Queries, user auth.UserID, doc *exportDocument) error {
	names, err := q.BlogTombstonesOf(ctx, int64(user))
	if err != nil {
		return fmt.Errorf("the names of the account's deleted blogs cannot be read from the database: %w", err)
	}
	doc.DeletedBlogs = append(doc.DeletedBlogs, names...)
	return nil
}

// gatherTokens adds to doc, through q, the tokens of the account user
// live at now.
func gatherTokens(ctx context.Context, q *storedb.Queries, user auth.UserID, now time.Time, doc *exportDocument) error {
	rows, err := q.TokensOfUser(ctx, int64(user))
	if err != nil {
		return fmt.Errorf("the account's tokens cannot be read from the database: %w", err)
	}
	for _, r := range rows {
		info, err := tokenInfoIn(ctx, q, r, now)
		if err != nil {
			return err
		}
		if info.Standing != apitoken.Live {
			continue
		}
		x := exportToken{
			App:  info.App,
			Name: info.Name.String(), Scopes: []string{}, AllBlogs: info.AllBlogs, Blogs: []string{}, Made: info.Made,
			LastUsed: info.LastUsed, Ends: info.Ends,
		}
		for _, sc := range info.Scopes.List() {
			x.Scopes = append(x.Scopes, sc.String())
		}
		for _, b := range info.Blogs {
			x.Blogs = append(x.Blogs, b.Name.String())
		}
		doc.Tokens = append(doc.Tokens, x)
	}
	return nil
}

// gatherProvider puts in doc the link of the account user to the site's
// provider, through q: none for a site with none, or an account with no
// link to it. A link to an issuer the site no longer offers is no link to
// its provider, and is left out.
func (a *Accounts) gatherProvider(ctx context.Context, q *storedb.Queries, user auth.UserID, doc *exportDocument) error {
	if a.provider == (siteProvider{}) {
		return nil
	}
	at, err := q.ProviderLinkedAt(ctx, storedb.ProviderLinkedAtParams{UserID: int64(user), Issuer: a.provider.issuer})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return fmt.Errorf("the account's link to the provider cannot be read from the database: %w", err)
	}
	doc.Provider = exportProvider{Name: a.provider.name, Linked: time.UnixMilli(at).UTC()}
	return nil
}
