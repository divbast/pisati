// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/activitypub/nodeinfo"
	"github.com/pisati-platform/pisati/internal/activitypub/webfinger"
	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// fedDocsKey is the one key every actor of these tests has: made once,
// since a key of a real size takes long to make.
var fedDocsKey = sync.OnceValues(func() (*rsa.PrivateKey, error) { return rsa.GenerateKey(rand.Reader, 2048) })

// fedDocsWorld is a reading world whose site federates, with the
// documents it serves.
type fedDocsWorld struct {
	*readingWorld
	fed  *app.Federation
	docs *app.FedDocs
}

const fedDocsVersion = "1.2.3"

func newFedDocsWorld(t *testing.T) *fedDocsWorld {
	t.Helper()
	w := &fedDocsWorld{readingWorld: newReadingWorld(t)}
	var err error
	w.fed, err = app.NewFederation(app.FederationDeps{
		Store: w.s, Keyring: w.keys, Clock: w.now, Rand: rand.Reader, Log: slog.New(slog.DiscardHandler),
		Base: baseURL(t, httpsBase), NewKey: fedDocsKey,
	})
	if err != nil {
		t.Fatalf("NewFederation: %v", err)
	}
	w.docs = w.newDocs(t, site.ModeMulti)
	return w
}

// newDocs returns the documents of the world's site, in mode m.
func (w *fedDocsWorld) newDocs(t *testing.T, m site.Mode) *app.FedDocs {
	t.Helper()
	d, err := app.NewFedDocs(app.FedDocsDeps{
		Store: w.s, Federation: w.fed, Reading: w.reading, Base: baseURL(t, httpsBase), Mode: m, Clock: w.now,
		Version: fedDocsVersion, ReadTheRest: testReadTheRest,
	})
	if err != nil {
		t.Fatalf("NewFedDocs: %v", err)
	}
	return d
}

// on turns federation on.
func (w *fedDocsWorld) on(t *testing.T) {
	t.Helper()
	if _, err := w.fed.Change(t.Context(), func(s *federation.Settings) error {
		s.Federation = site.On
		return nil
	}); err != nil {
		t.Fatalf("turn federation on: %v", err)
	}
}

// membersOnly sets the site's members-only switch to s.
func (w *fedDocsWorld) membersOnly(t *testing.T, s site.Switch) {
	t.Helper()
	// The site refuses the switch while federation is on, so the row is
	// written as a site that turned federation on first and this off later.
	exec(t, w.s, `UPDATE site_settings SET members_only = ?`, int64(s))
}

// numbered gives the post id the object number n, as if it had become
// public n times.
func (w *fedDocsWorld) numbered(t *testing.T, id account.PublicID, n int64) {
	t.Helper()
	exec(t, w.s, `UPDATE posts SET object_number = ?, object_published_at = first_public_at WHERE public_id = ?`, n, id.String())
}

// published makes bw's post and gives it object number 1.
func (w *fedDocsWorld) published(t *testing.T, bw blogWriter, e app.Edit) account.PublicID {
	t.Helper()
	id, _ := w.publish(t, bw, e)
	w.numbered(t, id, 1)
	return id
}

// ref is the object address of the post id of bw's blog, number n.
func ref(t *testing.T, bw blogWriter, id account.PublicID, n int64) federation.ObjectRef {
	t.Helper()
	num, ok := federation.ParseObjectNumber(n)
	if !ok {
		t.Fatalf("ParseObjectNumber(%d) is none", n)
	}
	return federation.ObjectRef{Blog: bw.blog.PublicID, Post: id, Number: num}
}

// fedDoc decodes the document b into its members.
func fedDoc(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, b)
	}
	return m
}

// member returns the member of m at the path keys, "" for none.
func fedMember(m map[string]any, keys ...string) string {
	var cur any = m
	for _, k := range keys {
		next, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = next[k]
	}
	if s, ok := cur.(string); ok {
		return s
	}
	return ""
}

// fedList returns the list member k of m, nil for none.
func fedList(m map[string]any, k string) []any {
	l, ok := m[k].([]any)
	if !ok {
		return nil
	}
	return l
}

// fedNode returns the object member k of m, nil for none.
func fedNode(m map[string]any, k string) map[string]any {
	n, ok := m[k].(map[string]any)
	if !ok {
		return nil
	}
	return n
}

func must[T any](t *testing.T) func(T, error) T {
	t.Helper()
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

// TestBlogActorServed: a federating blog's actor has the shape of the
// golden actor, with this site's addresses, the blog's own title,
// description and verification link, and the public half of its key
// alone.
func TestBlogActorServed(t *testing.T) {
	t.Parallel()
	w := newFedDocsWorld(t)
	w.on(t)
	ann := w.blogOf(t, "ann", "blog")
	w.settle(t, ann, func(f *app.SettingsForm) {
		f.Title, f.Description, f.Verification = "Ann's notes", "Short *notes* on <script>x</script>Go", "https://example.org/about"
	})
	doc := fedDoc(t, must[[]byte](t)(w.docs.BlogActor(t.Context(), ann.blog.PublicID)))
	golden, err := os.ReadFile("../core/apdoc/testdata/golden/blog-actor.json.golden")
	if err != nil {
		t.Fatal(err)
	}
	want := fedDoc(t, golden)
	for k := range want {
		if _, ok := doc[k]; !ok {
			t.Errorf("the actor has no %q, which the golden actor has", k)
		}
	}
	for k := range doc {
		if _, ok := want[k]; !ok {
			t.Errorf("the actor has %q, which the golden actor has not", k)
		}
	}
	id := httpsBase + "/users/" + ann.blog.PublicID.String()
	pk, err := w.fed.BlogPublicKey(t.Context(), ann.blog.ID)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"id": id, "type": "Person", "preferredUsername": "ann", "webfinger": "ann@blog.example", "name": "Ann's notes",
		"url": httpsBase + "/ann/", "inbox": id + "/inbox", "outbox": id + "/outbox", "followers": id + "/followers",
		"following": id + "/following",
	} {
		if got := fedMember(doc, path); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
	if got := fedMember(doc, "endpoints", "sharedInbox"); got != httpsBase+"/inbox" {
		t.Errorf("sharedInbox = %q", got)
	}
	if got := fedMember(doc, "publicKey", "id"); got != id+"#main-key" {
		t.Errorf("the key's id = %q", got)
	}
	if got := fedMember(doc, "publicKey", "publicKeyPem"); got != pk.PEM || pk.PEM == "" {
		t.Errorf("the key's PEM = %q, want %q", got, pk.PEM)
	}
	if s := fedMember(doc, "summary"); !strings.Contains(s, "<em>notes</em>") || strings.Contains(s, "script") {
		t.Errorf("the summary = %q, want the description made fit for other servers", s)
	}
	fields := fedList(doc, "attachment")
	if len(fields) != 1 || !strings.Contains(fmt.Sprint(fields[0]), `rel="me"`) {
		t.Errorf("the verification field = %v", fields)
	}
	body := must[[]byte](t)(w.docs.BlogActor(t.Context(), ann.blog.PublicID))
	if strings.Contains(string(body), "PRIVATE") {
		t.Errorf("the actor holds a private key: %s", body)
	}
}

// TestSiteActorServed: the site's actor is an Application at /actor,
// served while federation is on and as a missing page while it is off.
func TestSiteActorServed(t *testing.T) {
	t.Parallel()
	w := newFedDocsWorld(t)
	_, err := w.docs.SiteActor(t.Context())
	wantNotFound(t, "SiteActor with federation off", err)
	w.on(t)
	doc := fedDoc(t, must[[]byte](t)(w.docs.SiteActor(t.Context())))
	if fedMember(doc, "id") != httpsBase+"/actor" || fedMember(doc, "type") != "Application" ||
		fedMember(doc, "preferredUsername") != "blog.example" || fedMember(doc, "publicKey", "id") != httpsBase+"/actor#main-key" {
		t.Errorf("the site's actor is %v", doc)
	}
}

// TestHiddenAnswersAsMissingInTheApp: a blog that is unlisted, private
// or behind a password, one whose writer is off, any blog of a
// members-only site, any blog while federation is off, and one that was
// never there get the same *NotFoundError from every document and every page
// address of a blog.
func TestHiddenAnswersAsMissingInTheApp(t *testing.T) {
	t.Parallel()
	type hide func(t *testing.T, w *fedDocsWorld, bw blogWriter)
	visibility := func(v string) hide {
		return func(t *testing.T, w *fedDocsWorld, bw blogWriter) {
			t.Helper()
			w.settle(t, bw, func(f *app.SettingsForm) {
				*f = withPhrase(*f, "a long blog password")
				f.Visibility = v
			})
		}
	}
	for name, hidden := range map[string]hide{
		"unlisted": visibility("unlisted"), "private": visibility("private"), "password": visibility("password"),
		"disabled writer": func(t *testing.T, w *fedDocsWorld, bw blogWriter) {
			t.Helper()
			exec(t, w.s, `UPDATE users SET state = 'disabled' WHERE id = ?`, int64(bw.acct.ID))
		},
		"members-only": func(t *testing.T, w *fedDocsWorld, _ blogWriter) { t.Helper(); w.membersOnly(t, site.On) },
		"federation off": func(t *testing.T, w *fedDocsWorld, _ blogWriter) {
			t.Helper()
			if _, err := w.fed.Change(t.Context(), func(s *federation.Settings) error {
				s.Federation = site.Off
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		},
		"never there": nil,
	} {
		t.Run(name, func(t *testing.T) {
			w := newFedDocsWorld(t)
			w.on(t)
			ann := w.blogOf(t, "ann", "blog")
			id := w.published(t, ann, titled("Hello", "Hello."))
			target := ann
			if hidden == nil {
				target.blog.PublicID = newPublicID(t)
			} else {
				hidden(t, w, ann)
			}
			ctx := t.Context()
			handle, err := webfinger.ParseResource("acct:ann@blog.example")
			if hidden == nil {
				handle, err = webfinger.ParseResource("acct:nobody@blog.example")
			}
			if err != nil {
				t.Fatal(err)
			}
			calls := map[string]func() error{
				"actor":     func() error { _, err := w.docs.BlogActor(ctx, target.blog.PublicID); return err },
				"outbox":    func() error { _, err := w.docs.Outbox(ctx, target.blog.PublicID); return err },
				"followers": func() error { _, err := w.docs.Followers(ctx, target.blog.PublicID); return err },
				"following": func() error { _, err := w.docs.Following(ctx, target.blog.PublicID); return err },
				"object": func() error {
					_, err := w.docs.Object(ctx, ref(t, ann, id, 1))
					if hidden == nil {
						_, err = w.docs.Object(ctx, federation.ObjectRef{Blog: target.blog.PublicID, Post: id, Number: ref(t, ann, id, 1).Number})
					}
					return err
				},
				"webfinger": func() error { _, err := w.docs.WebFinger(ctx, handle); return err },
				"blog page": func() error { _, _, err := w.docs.BlogPage(ctx, target.blog.PublicID); return err },
			}
			for what, call := range calls {
				err := call()
				if what == "blog page" {
					if err != nil {
						t.Errorf("%s: %v, want no error and no page", what, err)
					}
					continue
				}
				if _, ok := errors.AsType[*app.NotFoundError](err); !ok {
					t.Errorf("%s: %v, want *app.NotFoundError", what, err)
					continue
				}
				if want := (&app.NotFoundError{}); !reflect.DeepEqual(err, error(want)) {
					t.Errorf("%s: %#v, want the plain *app.NotFoundError", what, err)
				}
			}
			if page, ok, err := w.docs.BlogPage(ctx, target.blog.PublicID); err != nil || ok || page != "" {
				t.Errorf("BlogPage = %q, %v, %v, want none", page, ok, err)
			}
			if page, ok, err := w.docs.PostPage(ctx, ref(t, ann, id, 1)); err != nil || ok || page != "" {
				if hidden != nil {
					t.Errorf("PostPage = %q, %v, %v, want none", page, ok, err)
				}
			}
		})
	}
}

// TestDepartedIsGone: an actor that departed is *GoneError from its actor and
// its collections, while federation is on; with federation off it is
// missing like any address.
func TestDepartedIsGone(t *testing.T) {
	t.Parallel()
	w := newFedDocsWorld(t)
	gone := newPublicID(t)
	exec(t, w.s, `INSERT INTO local_actors (public_id, made_at, departed_at) VALUES (?, 1, 2)`, gone.String())
	ctx := t.Context()
	if _, err := w.docs.BlogActor(ctx, gone); !isNotFound(err) {
		t.Errorf("with federation off: %v, want *app.NotFoundError", err)
	}
	w.on(t)
	for what, call := range map[string]func() error{
		"actor":     func() error { _, err := w.docs.BlogActor(ctx, gone); return err },
		"outbox":    func() error { _, err := w.docs.Outbox(ctx, gone); return err },
		"followers": func() error { _, err := w.docs.Followers(ctx, gone); return err },
		"following": func() error { _, err := w.docs.Following(ctx, gone); return err },
	} {
		err := call()
		if _, ok := errors.AsType[*app.GoneError](err); !ok {
			t.Errorf("%s: %v, want *app.GoneError", what, err)
		}
		if _, ok := errors.AsType[app.Error](err); ok {
			t.Errorf("%s: %v is an app.Error, which web.WriteError would answer", what, err)
		}
	}
}

// TestObjectNeedsTheCurrentNumber: a post's object is served at its
// current number alone; an older or later number, another blog's address,
// a draft, and a page are missing.
func TestObjectNeedsTheCurrentNumber(t *testing.T) {
	t.Parallel()
	w := newFedDocsWorld(t)
	w.on(t)
	ann, ben := w.blogOf(t, "ann", "blog"), w.blogOf(t, "ben", "blog")
	id := w.published(t, ann, titled("Hello", "Hello."))
	w.numbered(t, id, 2)
	ctx := t.Context()
	doc := fedDoc(t, must[[]byte](t)(w.docs.Object(ctx, ref(t, ann, id, 2))))
	if want := fmt.Sprintf("%s/users/%s/posts/%s/2", httpsBase, ann.blog.PublicID, id); fedMember(doc, "id") != want {
		t.Errorf("id = %q, want %q", fedMember(doc, "id"), want)
	}
	if fedMember(doc, "type") != "Article" || fedMember(doc, "name") != "Hello" {
		t.Errorf("the object is %v", doc)
	}
	for what, r := range map[string]federation.ObjectRef{
		"the number before": ref(t, ann, id, 1), "the number after": ref(t, ann, id, 3),
		"another blog": {Blog: ben.blog.PublicID, Post: id, Number: ref(t, ann, id, 2).Number},
	} {
		if _, err := w.docs.Object(ctx, r); !isNotFound(err) {
			t.Errorf("%s: %v, want *app.NotFoundError", what, err)
		}
	}
	draft := w.create(t, ann, titled("Draft", "Not yet."), app.HowSave)
	w.numbered(t, draft, 1)
	if _, err := w.docs.Object(ctx, ref(t, ann, draft, 1)); !isNotFound(err) {
		t.Errorf("a draft: %v, want *app.NotFoundError", err)
	}
	pg := w.create(t, ann, app.Edit{Date: post.NoDate{}, Title: "About", Text: "About me.", Lang: "en", Kind: post.KindPage, Menu: "1"}, app.HowPublish)
	w.numbered(t, pg, 1)
	if _, err := w.docs.Object(ctx, ref(t, ann, pg, 1)); !isNotFound(err) {
		t.Errorf("a page: %v, want *app.NotFoundError", err)
	}
}

// TestObjectFollowsFeedContent: a post's content is its feed's: whole
// with the blog's signature, or up to its mark with a link to the rest;
// its maths is TeX in code; and an untitled post is a Note.
func TestObjectFollowsFeedContent(t *testing.T) {
	t.Parallel()
	w := newFedDocsWorld(t)
	w.on(t)
	ann := w.blogOf(t, "ann", "blog")
	w.settle(t, ann, func(f *app.SettingsForm) { f.Signature, f.Maths = "With **love**", render.MathsOn })
	marked := w.published(t, ann, titled("Marked", "Before the mark, $x^2$.\n\n<!--more-->\n\nAfter the mark."))
	ctx := t.Context()
	whole := fedDoc(t, must[[]byte](t)(w.docs.Object(ctx, ref(t, ann, marked, 1))))
	c := fedMember(whole, "content")
	for _, want := range []string{"After the mark.", "<strong>love</strong>", "<code>x^2</code>"} {
		if !strings.Contains(c, want) {
			t.Errorf("whole post: content %q lacks %q", c, want)
		}
	}
	if strings.Contains(c, "<math") {
		t.Errorf("whole post: content %q holds MathML", c)
	}
	w.settle(t, ann, func(f *app.SettingsForm) { f.Signature, f.Maths, f.Feed = "With **love**", render.MathsOn, "excerpt" })
	slug := w.slugOf(t, marked)
	excerpt := fedDoc(t, must[[]byte](t)(w.docs.Object(ctx, ref(t, ann, marked, 1))))
	c = fedMember(excerpt, "content")
	link := fmt.Sprintf(`<a href="%s/ann/%s">%s</a>`, httpsBase, slug, testReadTheRest)
	if !strings.Contains(c, "Before the mark") || strings.Contains(c, "After the mark.") || !strings.Contains(c, link) ||
		strings.Contains(c, "love") {
		t.Errorf("excerpt: content %q, want up to the mark and %s, with no signature", c, link)
	}
	note := w.published(t, ann, app.Edit{Date: post.NoDate{}, Text: "A short thought.", Lang: "en"})
	n := fedDoc(t, must[[]byte](t)(w.docs.Object(ctx, ref(t, ann, note, 1))))
	if fedMember(n, "type") != "Note" || fedMember(n, "name") != "" {
		t.Errorf("an untitled post is %v, want a Note", n)
	}
}

// TestNonASCIIAddressesAreEncoded: a post with a tag in another script
// is still served, its tag's address in ASCII with the name percent
// encoded.
func TestNonASCIIAddressesAreEncoded(t *testing.T) {
	t.Parallel()
	w := newFedDocsWorld(t)
	w.on(t)
	ann := w.blogOf(t, "ann", "blog")
	id := w.published(t, ann, titled("Café", "A #café and a #東京 tour."))
	doc := fedDoc(t, must[[]byte](t)(w.docs.Object(t.Context(), ref(t, ann, id, 1))))
	tags := fedList(doc, "tag")
	var hrefs []string
	for _, tag := range tags {
		hrefs = append(hrefs, fedMember(fedNode(map[string]any{"t": tag}, "t"), "href"))
	}
	if len(hrefs) != 2 {
		t.Fatalf("the tags are %v, want two", tags)
	}
	for _, h := range hrefs {
		for _, r := range h {
			if r > 127 {
				t.Errorf("the tag address %q is not ASCII", h)
			}
		}
		if !strings.HasPrefix(h, httpsBase+"/ann/tag/") || !strings.Contains(h, "%") {
			t.Errorf("the tag address %q is not the blog's, percent encoded", h)
		}
	}
}

// TestCollectionsGiveCounts: the followers collection counts the blog's
// followers, the outbox its published posts but not its pages, and the
// following collection is 0; none lists an item.
func TestCollectionsGiveCounts(t *testing.T) {
	t.Parallel()
	w := newFedDocsWorld(t)
	w.on(t)
	ann := w.blogOf(t, "ann", "blog")
	w.published(t, ann, titled("One", "1"))
	w.published(t, ann, titled("Two", "2"))
	w.create(t, ann, app.Edit{Date: post.NoDate{}, Title: "About", Text: "x", Lang: "en", Kind: post.KindPage, Menu: "1"}, app.HowPublish)
	w.create(t, ann, titled("Draft", "d"), app.HowSave)
	follow(t, w.s, int64(ann.blog.ID), remoteActor(t, w.s, "remote.example", "bob"))
	ctx := t.Context()
	base := httpsBase + "/users/" + ann.blog.PublicID.String()
	for what, c := range map[string]struct {
		get  func() ([]byte, error)
		path string
		n    float64
	}{
		"outbox":    {func() ([]byte, error) { return w.docs.Outbox(ctx, ann.blog.PublicID) }, "/outbox", 2},
		"followers": {func() ([]byte, error) { return w.docs.Followers(ctx, ann.blog.PublicID) }, "/followers", 1},
		"following": {func() ([]byte, error) { return w.docs.Following(ctx, ann.blog.PublicID) }, "/following", 0},
	} {
		b, err := c.get()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		doc := fedDoc(t, b)
		if fedMember(doc, "id") != base+c.path || fedMember(doc, "type") != "OrderedCollection" || doc["totalItems"] != c.n {
			t.Errorf("%s = %v, want %s with %v items", what, doc, base+c.path, c.n)
		}
		for _, k := range []string{"items", "orderedItems", "first"} {
			if _, ok := doc[k]; ok {
				t.Errorf("%s lists its items in %q", what, k)
			}
		}
	}
}

// TestWebFingerResources: a blog is found by its acct: address, its
// page, and its actor; the site by acct:host@host and its actor; single
// mode's root names its blog; hidden, missing and other-host resources
// are missing.
func TestWebFingerResources(t *testing.T) {
	t.Parallel()
	w := newFedDocsWorld(t)
	w.on(t)
	ann := w.blogOf(t, "ann", "blog")
	hidden := w.blogOf(t, "hid", "blog")
	w.settle(t, hidden, func(f *app.SettingsForm) { f.Visibility = "unlisted" })
	actor := httpsBase + "/users/" + ann.blog.PublicID.String()
	find := func(d *app.FedDocs, s string) (webfinger.JRD, error) {
		r, err := webfinger.ParseResource(s)
		if err != nil {
			t.Fatalf("ParseResource(%q): %v", s, err)
		}
		b, err := d.WebFinger(t.Context(), r)
		if err != nil {
			return webfinger.JRD{}, err
		}
		jrd, err := webfinger.Decode(b)
		if err != nil {
			t.Fatalf("not a JRD: %v\n%s", err, b)
		}
		return jrd, nil
	}
	for _, s := range []string{"acct:ann@blog.example", "acct:ANN@Blog.Example", httpsBase + "/ann/", actor} {
		jrd, err := find(w.docs, s)
		if err != nil {
			t.Errorf("%s: %v", s, err)
			continue
		}
		if self, ok := jrd.Self(); jrd.Subject != "acct:ann@blog.example" || !ok || self != actor {
			t.Errorf("%s: subject %q, self %q, want acct:ann@blog.example and %s", s, jrd.Subject, self, actor)
		}
		var profile string
		for _, l := range jrd.Links {
			if l.Rel == webfinger.RelProfile {
				profile = l.Href
			}
		}
		if profile != httpsBase+"/ann/" || !slices.Contains(jrd.Aliases, actor) || !slices.Contains(jrd.Aliases, profile) {
			t.Errorf("%s: profile %q, aliases %v", s, profile, jrd.Aliases)
		}
	}
	for _, s := range []string{"acct:blog.example@blog.example", httpsBase + "/actor"} {
		jrd, err := find(w.docs, s)
		if err != nil {
			t.Errorf("%s: %v", s, err)
			continue
		}
		if self, ok := jrd.Self(); jrd.Subject != "acct:blog.example@blog.example" || !ok || self != httpsBase+"/actor" {
			t.Errorf("%s: subject %q, self %q", s, jrd.Subject, self)
		}
	}
	for _, s := range []string{
		"acct:hid@blog.example", httpsBase + "/hid/", "acct:nobody@blog.example", "acct:ann@other.example",
		"https://other.example/ann/", httpsBase + "/ann/?a=1", httpsBase + "/ann/tag/x", httpsBase + "/users/nothing",
		"acct:ann.b@blog.example",
	} {
		if _, err := find(w.docs, s); !isNotFound(err) {
			t.Errorf("%s: %v, want *app.NotFoundError", s, err)
		}
	}
	// A site in single mode has its blog at its root.
	solo := newFedDocsWorld(t)
	solo.on(t)
	only := solo.writer(t, "solo", account.RoleOwner)
	solo.settle(t, only, func(*app.SettingsForm) {})
	single := solo.newDocs(t, site.ModeSingle)
	jrd, err := find(single, httpsBase+"/")
	if err != nil {
		t.Fatalf("single mode's root: %v", err)
	}
	if jrd.Subject != "acct:solo@blog.example" {
		t.Errorf("single mode's root names %q", jrd.Subject)
	}
	var profile string
	for _, l := range jrd.Links {
		if l.Rel == webfinger.RelProfile {
			profile = l.Href
		}
	}
	if profile != httpsBase+"/" || only.blog.Name.String() != "solo" {
		t.Errorf("single mode's profile page is %q, want the root", profile)
	}
}

// TestWebFingerReportsASiteWithNoAddress: at a site whose actors have no
// addresses, a lookup is missing while federation is off, and the
// server's fault while it is on.
func TestWebFingerReportsASiteWithNoAddress(t *testing.T) {
	t.Parallel()
	w := newFedDocsWorld(t)
	fed := must[*app.Federation](t)(app.NewFederation(app.FederationDeps{
		Store: w.s, Keyring: w.keys, Clock: w.now, Rand: rand.Reader, Log: slog.New(slog.DiscardHandler),
		Base: baseURL(t, localBase), NewKey: fedDocsKey,
	}))
	docs := must[*app.FedDocs](t)(app.NewFedDocs(app.FedDocsDeps{
		Store: w.s, Federation: fed, Reading: w.reading, Base: baseURL(t, localBase), Mode: site.ModeMulti, Clock: w.now,
		Version: fedDocsVersion, ReadTheRest: testReadTheRest,
	}))
	r := must[webfinger.Resource](t)(webfinger.ParseResource("acct:ann@blog.example"))
	if _, err := docs.WebFinger(t.Context(), r); !isNotFound(err) {
		t.Errorf("with federation off: %v, want *app.NotFoundError", err)
	}
	w.on(t) // through the world's own Federation, which has an address
	if _, err := docs.WebFinger(t.Context(), r); !errors.Is(err, federation.ErrOrigin) {
		t.Errorf("with federation on: %v, want ErrOrigin", err)
	}
}

// usage reads the counts of a NodeInfo document.
func usage(t *testing.T, b []byte) (users, month, half, posts float64) {
	t.Helper()
	doc := fedDoc(t, b)
	u := fedNode(doc, "usage")
	us := fedNode(u, "users")
	num := func(m map[string]any, k string) float64 {
		n, ok := m[k].(float64)
		if !ok {
			t.Errorf("%s is %v, not a number", k, m[k])
		}
		return n
	}
	return num(us, "total"), num(us, "activeMonth"), num(us, "activeHalfyear"), num(u, "localPosts")
}

// TestNodeInfoUsageSwitch: NodeInfo names the software and the protocol;
// its counts are 0 while nodeinfo-usage is off, and with it on are the
// active accounts and public posts, a suspended blog's left out; it is
// worked out once in 30 minutes.
func TestNodeInfoUsageSwitch(t *testing.T) {
	t.Parallel()
	w := newFedDocsWorld(t)
	w.on(t)
	ann := w.blogOf(t, "ann", "blog")
	w.blogOf(t, "ben", "blog")
	w.published(t, ann, titled("One", "1"))
	w.published(t, ann, titled("Two", "2"))
	ctx := t.Context()
	first := must[[]byte](t)(w.docs.NodeInfo(ctx))
	doc := fedDoc(t, first)
	if fedMember(doc, "version") != "2.1" || fedMember(doc, "software", "name") != "pisati" ||
		fedMember(doc, "software", "version") != fedDocsVersion {
		t.Errorf("the document is %s", first)
	}
	if protocols := fedList(doc, "protocols"); len(protocols) != 1 || protocols[0] != "activitypub" {
		t.Errorf("protocols = %v", protocols)
	}
	if u, m, h, p := usage(t, first); u+m+h+p != 0 {
		t.Errorf("with usage off the counts are %v %v %v %v, want 0", u, m, h, p)
	}
	if _, err := w.fed.Change(ctx, func(s *federation.Settings) error { s.Usage = site.On; return nil }); err != nil {
		t.Fatal(err)
	}
	counted := must[[]byte](t)(w.docs.NodeInfo(ctx))
	if u, m, h, p := usage(t, counted); u != 2 || p != 2 || m < 1 || m > u || h < m {
		t.Errorf("with usage on the counts are %v %v %v %v, want 2 accounts, 1 active, 2 posts", u, m, h, p)
	}
	w.published(t, ann, titled("Three", "3"))
	if got := must[[]byte](t)(w.docs.NodeInfo(ctx)); string(got) != string(counted) {
		t.Errorf("a second ask within 30 minutes worked it out again")
	}
	w.clock.set(w.now().Add(app.NodeInfoCache - time.Second))
	if got := must[[]byte](t)(w.docs.NodeInfo(ctx)); string(got) != string(counted) {
		t.Errorf("an ask a second before 30 minutes worked it out again")
	}
	w.clock.set(w.now().Add(time.Second))
	if _, _, _, p := usage(t, must[[]byte](t)(w.docs.NodeInfo(ctx))); p != 3 {
		t.Errorf("after 30 minutes the posts are %v, want 3", p)
	}
	exec(t, w.s, `UPDATE blogs SET standing = 'suspended' WHERE id = ?`, int64(ann.blog.ID))
	w.clock.set(w.now().Add(app.NodeInfoCache))
	if _, m, h, p := usage(t, must[[]byte](t)(w.docs.NodeInfo(ctx))); m+h+p != 0 {
		t.Errorf("with the one blog that posted suspended, the active accounts and posts are %v %v %v, want 0", m, h, p)
	}
	disc := must[[]byte](t)(w.docs.NodeInfoDiscovery(ctx))
	if !strings.Contains(string(disc), nodeinfo.Schema21) || !strings.Contains(string(disc), httpsBase+"/nodeinfo/2.1") {
		t.Errorf("the discovery document is %s", disc)
	}
}

// TestNodeInfoOffWithFederation: with federation off, NodeInfo and its
// discovery are missing.
func TestNodeInfoOffWithFederation(t *testing.T) {
	t.Parallel()
	w := newFedDocsWorld(t)
	if _, err := w.docs.NodeInfo(t.Context()); !isNotFound(err) {
		t.Errorf("NodeInfo: %v, want *app.NotFoundError", err)
	}
	if _, err := w.docs.NodeInfoDiscovery(t.Context()); !isNotFound(err) {
		t.Errorf("NodeInfoDiscovery: %v, want *app.NotFoundError", err)
	}
}

// TestBlogAndPostPages: the page a document sends a browser to is the
// blog's, or the post's, as the site's readers see them.
func TestBlogAndPostPages(t *testing.T) {
	t.Parallel()
	w := newFedDocsWorld(t)
	w.on(t)
	ann := w.blogOf(t, "ann", "blog")
	id := w.published(t, ann, titled("Hello", "Hello."))
	ctx := t.Context()
	if p, ok, err := w.docs.BlogPage(ctx, ann.blog.PublicID); err != nil || !ok || p != httpsBase+"/ann/" {
		t.Errorf("BlogPage = %q, %v, %v", p, ok, err)
	}
	want := fmt.Sprintf("%s/ann/%s", httpsBase, w.slugOf(t, id))
	if p, ok, err := w.docs.PostPage(ctx, ref(t, ann, id, 1)); err != nil || !ok || p != want {
		t.Errorf("PostPage = %q, %v, %v, want %q", p, ok, err, want)
	}
	if p, ok, err := w.docs.PostPage(ctx, ref(t, ann, id, 2)); err != nil || ok || p != "" {
		t.Errorf("PostPage of another number = %q, %v, %v, want none", p, ok, err)
	}
}

// outboxRow returns a row of the outbox as the fan-out reads it.
func outboxRow(actor int64, kind app.OutboxKind) storedb.Outbox {
	return storedb.Outbox{ID: 1, ActorID: actor, Kind: string(kind)}
}

// fedAnswer is what an activity that answers a remote one should hold:
// its type and actor; the type, id, actor and object of the activity it
// embeds; and who it is addressed to alone, which is that one's actor.
type fedAnswer struct {
	typ, actor                          string
	objType, objID, objActor, objObject string
	toWhom                              string
}

// wantFedAnswer fails t unless the activity b, named what, holds want.
func wantFedAnswer(t *testing.T, b map[string]any, what string, want fedAnswer) {
	t.Helper()
	if fedMember(b, "type") != want.typ || fedMember(b, "actor") != want.actor ||
		fedMember(b, "object", "type") != want.objType || fedMember(b, "object", "id") != want.objID ||
		fedMember(b, "object", "actor") != want.objActor || fedMember(b, "object", "object") != want.objObject {
		t.Errorf("%s = %v", what, b)
	}
	if to := fedList(b, "to"); len(to) != 1 || to[0] != want.objActor {
		t.Errorf("%s is addressed to %v, want the %s alone", what, to, want.toWhom)
	}
}

// TestBodyOfEachKind: the fan-out builds each kind of activity from its
// outbox row alone: a create and an update from the post, a delete from
// the object's address even when the post is gone or has moved to
// another blog, an accept and a reject embedding the follow, a quote's
// reject embedding the quote request, and an actor's update and deletion
// from its row, which may have departed.
func TestBodyOfEachKind(t *testing.T) {
	t.Parallel()
	w := newFedDocsWorld(t)
	w.on(t)
	ann, ben := w.blogOf(t, "ann", "blog"), w.blogOf(t, "ben", "blog")
	ctx := t.Context()
	key := must[app.ActorPublicKey](t)(w.fed.BlogPublicKey(ctx, ann.blog.ID))
	at := time.Date(2026, 12, 8, 1, 2, 3, 0, time.UTC)
	actor := httpsBase + "/users/" + ann.blog.PublicID.String()
	id := w.published(t, ann, titled("Hello", "Hello."))
	var postID int64
	if err := w.s.DB().QueryRowContext(ctx, `SELECT id FROM posts WHERE public_id = ?`, id.String()).Scan(&postID); err != nil {
		t.Fatal(err)
	}
	object := fmt.Sprintf("%s/posts/%s/1", actor, id)
	withPost := func(kind app.OutboxKind) storedb.Outbox {
		r := outboxRow(key.ID, kind)
		r.PostID, r.Number = sql.NullInt64{Int64: postID, Valid: true}, sql.NullInt64{Int64: 1, Valid: true}
		return r
	}
	body := func(r storedb.Outbox) map[string]any {
		t.Helper()
		return fedDoc(t, must[[]byte](t)(w.docs.Body(ctx, r, at)))
	}
	create := body(withPost(app.OutboxCreate))
	if fedMember(create, "type") != "Create" || fedMember(create, "id") != object+"#create" || fedMember(create, "actor") != actor ||
		fedMember(create, "object", "id") != object {
		t.Errorf("Create = %v", create)
	}
	update := body(withPost(app.OutboxUpdate))
	if fedMember(update, "type") != "Update" || !strings.HasPrefix(fedMember(update, "id"), object+"#update-") ||
		fedMember(update, "object", "updated") == "" {
		t.Errorf("Update = %v", update)
	}
	// A post that is not public any more has nothing to send, and one
	// whose number moved on is not the object the row names.
	moved := withPost(app.OutboxCreate)
	moved.Number.Int64 = 2
	if _, err := w.docs.Body(ctx, moved, at); !errors.Is(err, app.ErrNothingToSend) {
		t.Errorf("Body of an old number: %v, want ErrNothingToSend", err)
	}
	exec(t, w.s, `UPDATE posts SET state = 'draft' WHERE id = ?`, postID)
	if _, err := w.docs.Body(ctx, withPost(app.OutboxUpdate), at); !errors.Is(err, app.ErrNothingToSend) {
		t.Errorf("Body of a draft: %v, want ErrNothingToSend", err)
	}
	// A delete names the object alone: the post is gone, and the object
	// may be the first blog's after the post moved to another.
	exec(t, w.s, `DELETE FROM posts WHERE id = ?`, postID)
	del := outboxRow(key.ID, app.OutboxDelete)
	del.ObjectIri = sql.NullString{String: object, Valid: true}
	d := body(del)
	if fedMember(d, "type") != "Delete" || fedMember(d, "id") != object+"#delete" || fedMember(d, "actor") != actor ||
		fedMember(d, "object", "type") != "Tombstone" || fedMember(d, "object", "id") != object {
		t.Errorf("Delete = %v", d)
	}
	other := fmt.Sprintf("%s/users/%s/posts/%s/1", httpsBase, ben.blog.PublicID, id)
	del.ObjectIri.String = other
	if _, err := w.docs.Body(ctx, del, at); err == nil {
		t.Errorf("Body of a Delete by %s of an object of another blog: no error", actor)
	}
	// An accept and a reject embed the follow they answer.
	for kind, typ := range map[app.OutboxKind]string{app.OutboxAccept: "Accept", app.OutboxReject: "Reject"} {
		r := outboxRow(key.ID, kind)
		r.FollowIri = sql.NullString{String: "https://remote.example/follows/1", Valid: true}
		r.FollowerIri = sql.NullString{String: "https://remote.example/users/bob", Valid: true}
		wantFedAnswer(t, body(r), typ, fedAnswer{
			typ: typ, actor: actor, objType: "Follow", objID: "https://remote.example/follows/1",
			objActor: "https://remote.example/users/bob", objObject: actor, toWhom: "follower",
		})
	}
	// A quote's reject embeds the request, with the object it asked to
	// quote, never a follow.
	qr := outboxRow(key.ID, app.OutboxQuoteReject)
	qr.FollowIri = sql.NullString{String: "https://remote.example/quotes/1", Valid: true}
	qr.FollowerIri = sql.NullString{String: "https://remote.example/users/bob", Valid: true}
	qr.ObjectIri = sql.NullString{String: object, Valid: true}
	wantFedAnswer(t, body(qr), "a quote's Reject", fedAnswer{
		typ: "Reject", actor: actor, objType: "QuoteRequest", objID: "https://remote.example/quotes/1",
		objActor: "https://remote.example/users/bob", objObject: object, toWhom: "requester",
	})
	qr.ObjectIri = sql.NullString{}
	if _, err := w.docs.Body(ctx, qr, at); err == nil {
		t.Errorf("Body of a quote's reject naming no object: no error")
	}
	au := body(outboxRow(key.ID, app.OutboxActorUpdate))
	if fedMember(au, "type") != "Update" || fedMember(au, "object", "id") != actor || fedMember(au, "object", "type") != "Person" ||
		!strings.HasPrefix(fedMember(au, "id"), actor+"#update-") {
		t.Errorf("actor Update = %v", au)
	}
	// A departed actor's row has no blog: its deletion is built from the
	// row alone, and its update has nothing to send.
	exec(t, w.s, `UPDATE local_actors SET blog_id = NULL, departed_at = 5 WHERE id = ?`, key.ID)
	ad := body(outboxRow(key.ID, app.OutboxActorDelete))
	if fedMember(ad, "type") != "Delete" || fedMember(ad, "id") != actor+"#delete" || fedMember(ad, "actor") != actor {
		t.Errorf("actor Delete = %v", ad)
	}
	if _, err := w.docs.Body(ctx, outboxRow(key.ID, app.OutboxActorUpdate), at); !errors.Is(err, app.ErrNothingToSend) {
		t.Errorf("actor Update of a departed actor: %v, want ErrNothingToSend", err)
	}
	if _, err := w.docs.Body(ctx, outboxRow(key.ID, "bogus"), at); err == nil {
		t.Errorf("Body of a kind that is none: no error")
	}
}

// TestDocumentsParse: what the app serves, the library's decoder reads.
func TestDocumentsParse(t *testing.T) {
	t.Parallel()
	w := newFedDocsWorld(t)
	w.on(t)
	ann := w.blogOf(t, "ann", "blog")
	id := w.published(t, ann, titled("Hello", "Hello #tea."))
	ctx := t.Context()
	for what, b := range map[string][]byte{
		"actor":  must[[]byte](t)(w.docs.BlogActor(ctx, ann.blog.PublicID)),
		"object": must[[]byte](t)(w.docs.Object(ctx, ref(t, ann, id, 1))),
		"site":   must[[]byte](t)(w.docs.SiteActor(ctx)),
	} {
		if _, err := activitypub.Decode(b, activitypub.DefaultLimits()); err != nil {
			t.Errorf("%s: %v\n%s", what, err, b)
		}
	}
}

// TestSingleModeRootIsTheOwnersBlog: in single mode the root names the
// site owner's first blog, as the page router does, even when another
// account's blog was made before it.
func TestSingleModeRootIsTheOwnersBlog(t *testing.T) {
	t.Parallel()
	w := newFedDocsWorld(t)
	w.on(t)
	early := w.writer(t, "early", account.RoleUser)
	w.settle(t, early, func(*app.SettingsForm) {})
	boss := w.writer(t, "boss", account.RoleOwner)
	w.settle(t, boss, func(*app.SettingsForm) {})
	single := w.newDocs(t, site.ModeSingle)
	r, err := webfinger.ParseResource(httpsBase + "/")
	if err != nil {
		t.Fatal(err)
	}
	jrd, err := webfinger.Decode(must[[]byte](t)(single.WebFinger(t.Context(), r)))
	if err != nil {
		t.Fatal(err)
	}
	if jrd.Subject != "acct:boss@blog.example" {
		t.Errorf("the root names %q, want the owner's blog, boss", jrd.Subject)
	}
}

// TestHiddenLocalMentionsAreLeftOut: a post names a mentioned blog of
// this site only while that blog is on the fediverse; once it is
// unlisted, private, behind a password or disabled, the object has no mention of it and no copy to it.
func TestHiddenLocalMentionsAreLeftOut(t *testing.T) {
	t.Parallel()
	type hide func(t *testing.T, w *fedDocsWorld, bw blogWriter)
	visibility := func(v string) hide {
		return func(t *testing.T, w *fedDocsWorld, bw blogWriter) {
			t.Helper()
			w.settle(t, bw, func(f *app.SettingsForm) {
				*f = withPhrase(*f, "a long blog password")
				f.Visibility = v
			})
		}
	}
	for name, hidden := range map[string]hide{
		"public (control)": func(*testing.T, *fedDocsWorld, blogWriter) {},
		"unlisted":         visibility("unlisted"), "private": visibility("private"), "password": visibility("password"),
		"disabled writer": func(t *testing.T, w *fedDocsWorld, bw blogWriter) {
			t.Helper()
			exec(t, w.s, `UPDATE users SET state = 'disabled' WHERE id = ?`, int64(bw.acct.ID))
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newFedDocsWorld(t)
			w.on(t)
			ann, ben := w.blogOf(t, "ann", "blog"), w.blogOf(t, "ben", "blog")
			id := w.published(t, ann, titled("Hello", "Hello @ben@blog.example."))
			exec(t, w.s, `INSERT INTO post_mentions (post_id, written, blog_id, link, resolved_at)
				SELECT p.id, '@ben@blog.example', ?, 'https://blog.example/ben/', 1 FROM posts AS p WHERE p.public_id = ?`,
				int64(ben.blog.ID), id.String())
			hidden(t, w, ben)
			doc := fedDoc(t, must[[]byte](t)(w.docs.Object(t.Context(), ref(t, ann, id, 1))))
			benActor := httpsBase + "/users/" + ben.blog.PublicID.String()
			named := strings.Contains(fmt.Sprint(doc["tag"]), benActor) || slices.Contains(fedList(doc, "cc"), any(benActor))
			if want := name == "public (control)"; named != want {
				t.Errorf("the object names the mentioned blog = %v, want %v: %v", named, want, doc)
			}
		})
	}
}

// TestNodeInfoUsageOffTakesEffectAtOnce: turning nodeinfo-usage off
// stops the counts at once, though the document was kept less than 30
// minutes ago.
func TestNodeInfoUsageOffTakesEffectAtOnce(t *testing.T) {
	t.Parallel()
	w := newFedDocsWorld(t)
	w.on(t)
	ann := w.blogOf(t, "ann", "blog")
	w.published(t, ann, titled("One", "1"))
	ctx := t.Context()
	set := func(v site.Switch) {
		t.Helper()
		if _, err := w.fed.Change(ctx, func(s *federation.Settings) error { s.Usage = v; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	set(site.On)
	if u, _, _, p := usage(t, must[[]byte](t)(w.docs.NodeInfo(ctx))); u != 1 || p != 1 {
		t.Fatalf("with usage on the counts are %v accounts, %v posts, want 1 and 1", u, p)
	}
	set(site.Off)
	if u, m, h, p := usage(t, must[[]byte](t)(w.docs.NodeInfo(ctx))); u+m+h+p != 0 {
		t.Errorf("right after usage went off the counts are %v %v %v %v, want 0", u, m, h, p)
	}
}
