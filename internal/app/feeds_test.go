// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"encoding/xml"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/feed"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// atomDoc is what the tests read of an Atom feed.
type atomDoc struct {
	ID      string      `xml:"id"`
	Title   string      `xml:"title"`
	Links   []atomRef   `xml:"link"`
	Entries []atomEntry `xml:"entry"`
}

// atomRef is a link of an Atom feed or entry.
type atomRef struct {
	Rel  string `xml:"rel,attr"`
	Href string `xml:"href,attr"`
}

// atomEntry is what the tests read of an Atom entry.
type atomEntry struct {
	ID        string  `xml:"id"`
	Title     string  `xml:"title"`
	Link      atomRef `xml:"link"`
	Published string  `xml:"published"`
	Updated   string  `xml:"updated"`
	Content   string  `xml:"content"`
	Author    struct {
		Name  string `xml:"name"`
		URI   string `xml:"uri"`
		Email string `xml:"email"`
	} `xml:"author"`
	Source struct {
		ID    string  `xml:"id"`
		Title string  `xml:"title"`
		Link  atomRef `xml:"link"`
	} `xml:"source"`
}

// link returns the href of d's link of rel.
func (d atomDoc) link(rel string) string {
	for _, l := range d.Links {
		if l.Rel == rel {
			return l.Href
		}
	}
	return ""
}

// atomOf decodes doc, which must be an Atom feed.
func atomOf(t *testing.T, doc app.FeedDoc) atomDoc {
	t.Helper()
	if doc.Type != feed.ContentTypeAtom {
		t.Fatalf("the feed's type is %q, want Atom's", doc.Type)
	}
	var d atomDoc
	if err := xml.Unmarshal(doc.Body, &d); err != nil {
		t.Fatalf("the feed is not Atom: %v\n%s", err, doc.Body)
	}
	return d
}

// blogFeed is bw's blog's Atom feed, of the tag k (the zero TagKey for
// every post), failing the test on an error.
func (w *discoveryWorld) blogFeed(t *testing.T, bw blogWriter, k address.TagKey) atomDoc {
	t.Helper()
	return w.blogFeedOf(t, bw.blog.Name, k)
}

// blogFeedOf is blogFeed of the blog named b.
func (w *discoveryWorld) blogFeedOf(t *testing.T, b blog.Name, k address.TagKey) atomDoc {
	t.Helper()
	doc, err := w.feeds.Blog(t.Context(), b, k, address.FeedAtom)
	if err != nil {
		t.Fatalf("Feeds.Blog(%s, %v): %v", b, k, err)
	}
	return atomOf(t, doc)
}

// readerFeed is the reader's Atom feed, failing the test on an error.
func (w *discoveryWorld) readerFeed(t *testing.T) atomDoc {
	t.Helper()
	doc, err := w.feeds.Reader(t.Context(), address.FeedAtom)
	if err != nil {
		t.Fatalf("Feeds.Reader: %v", err)
	}
	return atomOf(t, doc)
}

// feedTitles returns the titles of d's entries, in order.
func feedTitles(d atomDoc) []string {
	out := make([]string, len(d.Entries))
	for i, e := range d.Entries {
		out[i] = e.Title
	}
	return out
}

// entryTitled returns d's entry titled title, failing the test when there
// is none.
func entryTitled(t *testing.T, d atomDoc, title string) atomEntry {
	t.Helper()
	for _, e := range d.Entries {
		if e.Title == title {
			return e
		}
	}
	t.Fatalf("the feed has no entry %q: %v", title, feedTitles(d))
	return atomEntry{}
}

// entryID returns the ID a feed gives the post id.
func entryID(id account.PublicID) string { return httpsBase + "/_/id/" + id.String() }

// feedHoldsNewest publishes n posts in a blog, a minute apart, then a
// page, then a post backdated by its writer, and checks that the blog's
// feed holds the FeedEntries of them that went public last, newest first,
// never the page; an entry's published date is the writer's date, else
// its first-public time.
func feedHoldsNewest(t *testing.T, n int) {
	t.Helper()
	w := newDiscoveryWorld(t)
	ann := w.blogOf(t, "ann", "blog")
	at := time.Date(2026, time.March, 1, 12, 0, 0, 0, time.UTC)
	var want []string
	for i := range n {
		w.clock.set(at.Add(time.Duration(i) * time.Minute))
		title := fmt.Sprintf("Post %02d", i)
		w.publish(t, ann, titled(title, "Plovers"))
		want = append(want, title)
	}
	page := titled("A page", "About")
	page.Kind, page.Menu = post.KindPage, "1"
	w.publish(t, ann, page)
	w.clock.set(at.Add(time.Hour))
	w.publish(t, ann, dated("Backdated", "Old news", "2019-01-01T10:00"))
	want = append(want, "Backdated")
	slices.Reverse(want)
	want = want[:min(len(want), app.FeedEntries)]
	d := w.blogFeed(t, ann, address.TagKey{})
	if got := feedTitles(d); !slices.Equal(got, want) {
		t.Fatalf("the feed holds %v, want %v", got, want)
	}
	if got := d.Entries[0].Published; got != "2019-01-01T10:00:00Z" {
		t.Errorf("the backdated post's published date is %s, want the writer's", got)
	}
	if got := d.Entries[1].Published; got != at.Add(time.Duration(n-1)*time.Minute).Format(time.RFC3339) {
		t.Errorf("an undated post's published date is %s, want its first-public time", got)
	}
}

// TestFeedHoldsTwentyNewestByFirstPublic: a blog's feed holds its twenty
// posts that went public last, newest first, never its pages, a post
// backdated by its writer first as it went public last.
func TestFeedHoldsTwentyNewestByFirstPublic(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	feedHoldsNewest(t, app.FeedEntries+1)
}

// TestFeedHoldsNewestByFirstPublic is the fast case of
// TestFeedHoldsTwentyNewestByFirstPublic, with fewer posts than a feed
// holds.
func TestFeedHoldsNewestByFirstPublic(t *testing.T) {
	t.Parallel()
	feedHoldsNewest(t, 2)
}

// TestFeedFollowsTheBlogsChoice: a blog that sends whole posts sends each
// with the blog's signature; one that sends excerpts sends a post up to
// its mark with a link to the rest, and a post with no mark whole.
func TestFeedFollowsTheBlogsChoice(t *testing.T) {
	t.Parallel()
	w := newDiscoveryWorld(t)
	ann := w.blogOf(t, "ann", "blog")
	w.settle(t, ann, func(f *app.SettingsForm) { f.Signature = "With **love**" })
	_, marked := w.publish(t, ann, titled("Marked", "Before the mark.\n\n<!--more-->\n\nAfter the mark."))
	w.publish(t, ann, titled("Whole", "No mark here."))
	full := w.blogFeed(t, ann, address.TagKey{})
	for _, title := range []string{"Marked", "Whole"} {
		c := entryTitled(t, full, title).Content
		if !strings.Contains(c, "<strong>love</strong>") {
			t.Errorf("whole posts: %s has no signature: %s", title, c)
		}
	}
	if c := entryTitled(t, full, "Marked").Content; !strings.Contains(c, "After the mark.") ||
		strings.Contains(c, testReadTheRest) {
		t.Errorf("whole posts: Marked is %s, want all of it", c)
	}
	w.settle(t, ann, func(f *app.SettingsForm) { f.Signature, f.Feed = "With **love**", "excerpt" })
	excerpts := w.blogFeed(t, ann, address.TagKey{})
	c := entryTitled(t, excerpts, "Marked").Content
	link := fmt.Sprintf(`<a href="%s/ann/%s">%s</a>`, httpsBase, marked, testReadTheRest)
	if !strings.Contains(c, "Before the mark.") || strings.Contains(c, "After the mark.") || !strings.Contains(c, link) {
		t.Errorf("excerpts: Marked is %s, want up to the mark and %s", c, link)
	}
	if c := entryTitled(t, excerpts, "Whole").Content; !strings.Contains(c, "No mark here.") {
		t.Errorf("excerpts: Whole is %s, want it whole", c)
	}
}

// TestReaderFeedFollowsEachBlog: in the reader's feed each entry follows
// its own blog's choice, whole or excerpt, and names its blog as its
// source: the blog's title, its home and its feed's ID.
func TestReaderFeedFollowsEachBlog(t *testing.T) {
	t.Parallel()
	w := newDiscoveryWorld(t)
	w.readerOn(t)
	ann := w.blogOf(t, "ann", "blog")
	ben := w.blogOf(t, "ben", "blog")
	w.settle(t, ben, func(f *app.SettingsForm) { f.Title, f.Feed = "Ben's notes", "excerpt" })
	w.publish(t, ann, titled("Ann's", "Before.\n\n<!--more-->\n\nAfter."))
	w.publish(t, ben, titled("Ben's", "Before.\n\n<!--more-->\n\nAfter."))
	d := w.readerFeed(t)
	if d.Title != testReaderTitle("Pisati") || d.ID != httpsBase+"/_/id/reader" ||
		d.link("self") != httpsBase+"/read/feed/atom" || d.link("alternate") != httpsBase+"/read" {
		t.Errorf("the reader's feed is %q, %s, self %s, home %s", d.Title, d.ID, d.link("self"), d.link("alternate"))
	}
	if c := entryTitled(t, d, "Ann's").Content; !strings.Contains(c, "After.") {
		t.Errorf("ann sends whole posts, but the reader's feed has %s", c)
	}
	if c := entryTitled(t, d, "Ben's").Content; strings.Contains(c, "After.") || !strings.Contains(c, testReadTheRest) {
		t.Errorf("ben sends excerpts, but the reader's feed has %s", c)
	}
	src := entryTitled(t, d, "Ben's").Source
	if src.Title != "Ben's notes" || src.ID != httpsBase+"/_/id/"+ben.blog.PublicID.String() ||
		src.Link.Href != httpsBase+"/ben/" {
		t.Errorf("Ben's entry names its source as %+v", src)
	}
}

// TestReaderFeedOrdersByFirstPublic: the reader's feed lists its
// entries across blogs in the order its walk found them, the one that
// went public last first, so a post backdated by its writer sits where
// it first went public, not at its date.
func TestReaderFeedOrdersByFirstPublic(t *testing.T) {
	t.Parallel()
	w := newDiscoveryWorld(t)
	w.readerOn(t)
	ann := w.blogOf(t, "ann", "blog")
	ben := w.blogOf(t, "ben", "blog")
	at := time.Date(2026, time.March, 1, 12, 0, 0, 0, time.UTC)
	w.clock.set(at)
	w.publish(t, ann, titled("First", "One"))
	w.clock.set(at.Add(time.Hour))
	w.publish(t, ben, dated("Backdated", "Two", "2019-01-01T10:00"))
	w.clock.set(at.Add(2 * time.Hour))
	w.publish(t, ann, titled("Newest", "Three"))
	if got, want := feedTitles(w.readerFeed(t)), []string{"Newest", "Backdated", "First"}; !slices.Equal(got, want) {
		t.Fatalf("the reader's feed holds %v, want %v", got, want)
	}
}

// TestFeedLinksAreAbsolute: a feed's own address, its home, each entry's
// link and every link inside its content are absolute addresses.
func TestFeedLinksAreAbsolute(t *testing.T) {
	t.Parallel()
	w := newDiscoveryWorld(t)
	w.readerOn(t)
	ann := w.blogOf(t, "ann", "blog")
	_, slug := w.publish(t, ann, titled("Links", "See [the other](other) and #plovers."))
	feeds := map[string]atomDoc{"ann's": w.blogFeed(t, ann, address.TagKey{}), "the reader's": w.readerFeed(t)}
	for what, d := range feeds {
		if what == "ann's" &&
			(d.link("self") != httpsBase+"/ann/feed/atom" || d.link("alternate") != httpsBase+"/ann/") {
			t.Errorf("%s feed: self %s, home %s", what, d.link("self"), d.link("alternate"))
		}
		e := entryTitled(t, d, "Links")
		if e.Link.Href != httpsBase+"/ann/"+slug.String() {
			t.Errorf("%s feed: the entry's link is %s", what, e.Link.Href)
		}
		if strings.Contains(e.Content, `href="/`) || !strings.Contains(e.Content, `href="`+httpsBase+`/ann/other"`) ||
			!strings.Contains(e.Content, `href="`+httpsBase+`/ann/tag/plovers"`) {
			t.Errorf("%s feed: the content's links are not absolute: %s", what, e.Content)
		}
	}
}

// TestFeedNamesTheWriterByUsernameAndNoEmail: an entry's author is its
// writer's username, with the blog's home, in a blog named otherwise
// too; no feed holds an e-mail address.
func TestFeedNamesTheWriterByUsernameAndNoEmail(t *testing.T) {
	t.Parallel()
	w := newDiscoveryWorld(t)
	w.readerOn(t)
	ann := w.blogOf(t, "ann", "blog")
	second := w.secondBlog(t, ann, "annsnotes", "UTC")
	e := titled("Elsewhere", "Mail me")
	e.Blog = second.PublicID
	w.create(t, ann, e, app.HowPublish)
	feeds := map[string]atomDoc{
		"annsnotes": w.blogFeedOf(t, second.Name, address.TagKey{}), "the reader's": w.readerFeed(t),
	}
	for what, d := range feeds {
		got := entryTitled(t, d, "Elsewhere").Author
		if got.Name != "ann" || got.URI != httpsBase+"/annsnotes/" || got.Email != "" {
			t.Errorf("%s feed names the writer %+v, want ann of %s/annsnotes/ with no e-mail", what, got, httpsBase)
		}
	}
	for _, f := range []address.FeedFormat{address.FeedAtom, address.FeedRSS} {
		doc, err := w.feeds.Blog(t.Context(), second.Name, address.TagKey{}, f)
		if err != nil {
			t.Fatal(err)
		}
		body := string(doc.Body)
		// RSS's author element and managingEditor each hold an e-mail
		// address; Atom's author holds none.
		if strings.Contains(body, "@") || strings.Contains(body, "email") || strings.Contains(body, "managingEditor") ||
			(f == address.FeedRSS && strings.Contains(body, "<author>")) {
			t.Errorf("the %v feed holds an e-mail address's place: %s", f, body)
		}
	}
}

// TestFeedIDsSurviveARenameAndAMove: a feed's ID is made from its blog's
// public ID and an entry's from its post's, so neither changes when the
// post's slug does, or when it moves to another blog, though its link
// does.
func TestFeedIDsSurviveARenameAndAMove(t *testing.T) {
	t.Parallel()
	w := newDiscoveryWorld(t)
	ann := w.blogOf(t, "ann", "blog")
	id, _ := w.publish(t, ann, titled("Moving", "Plovers"))
	d := w.blogFeed(t, ann, address.TagKey{})
	if d.ID != httpsBase+"/_/id/"+ann.blog.PublicID.String() || d.Entries[0].ID != entryID(id) {
		t.Fatalf("the feed is %s, its entry %s; want both by public ID", d.ID, d.Entries[0].ID)
	}
	renamed := titled("Moving", "Plovers")
	renamed.Slug = "elsewhere"
	w.saved(t, ann, id, 1, renamed, app.HowPublish)
	d = w.blogFeed(t, ann, address.TagKey{})
	if d.Entries[0].ID != entryID(id) || d.Entries[0].Link.Href != httpsBase+"/ann/elsewhere" {
		t.Errorf("renamed, the entry is %s at %s", d.Entries[0].ID, d.Entries[0].Link.Href)
	}
	second := w.secondBlog(t, ann, "annsnotes", "UTC")
	w.saved(t, ann, id, 2, e2(renamed, second.PublicID), app.HowPublish)
	moved := w.blogFeedOf(t, second.Name, address.TagKey{})
	if len(moved.Entries) != 1 || moved.Entries[0].ID != entryID(id) ||
		!strings.HasPrefix(moved.Entries[0].Link.Href, httpsBase+"/annsnotes/") {
		t.Errorf("moved, the entries are %+v, want the post by its own ID", moved.Entries)
	}
	if d := w.blogFeed(t, ann, address.TagKey{}); len(d.Entries) != 0 {
		t.Errorf("the blog it left still lists %v", feedTitles(d))
	}
}

// TestFeedHasMathML: a post's maths reaches its feed as MathML, as
// stored.
func TestFeedHasMathML(t *testing.T) {
	t.Parallel()
	w := newDiscoveryWorld(t)
	ann := w.blogOf(t, "ann", "blog")
	w.settle(t, ann, func(f *app.SettingsForm) { f.Maths = render.MathsOn })
	w.publish(t, ann, titled("Area", "The area is $x^2$."))
	if c := w.blogFeed(t, ann, address.TagKey{}).Entries[0].Content; !strings.Contains(c, "<math") {
		t.Errorf("the content holds no MathML: %s", c)
	}
}

// TestNoFeedForPasswordPrivateOrMembersOnly: a password or a private
// blog, and one whose writer is off, has no feed: each is *NotFoundError, as
// a missing blog's is; on a members-only site no blog has one, nor the
// reader. An unlisted blog's feed is hidden from search engines, and a
// public one's indexed.
func TestNoFeedForPasswordPrivateOrMembersOnly(t *testing.T) {
	t.Parallel()
	w := newDiscoveryWorld(t)
	w.readerOn(t)
	ctx := t.Context()
	blogs := map[string]blogWriter{}
	for name, vis := range map[string]string{
		"ann": "public", "ben": "unlisted", "cat": "private", "dan": "password", "eve": "public",
	} {
		bw := w.blogOf(t, name, "blog")
		w.publish(t, bw, titled(name+"'s post", "Terns #terns"))
		w.settle(t, bw, func(f *app.SettingsForm) {
			if vis == "password" {
				*f = withPhrase(*f, "a long blog password")
			}
			f.Visibility = vis
		})
		blogs[name] = bw
	}
	exec(t, w.s, `UPDATE users SET state = 'disabled' WHERE id = ?`, blogs["eve"].acct.ID)
	missing, err := blog.ParseName("zzmissing")
	if err != nil {
		t.Fatal(err)
	}
	none := map[string]blog.Name{"a missing blog": missing}
	for _, name := range []string{"cat", "dan", "eve"} {
		none[name] = blogs[name].blog.Name
	}
	for what, b := range none {
		for _, k := range []address.TagKey{{}, tagKey(t, "terns")} {
			if _, err := w.feeds.Blog(ctx, b, k, address.FeedAtom); !isNotFound(err) {
				t.Errorf("%s's feed of %v: %v, want *app.NotFoundError", what, k, err)
			}
		}
	}
	for name, want := range map[string]access.Robots{"ann": access.RobotsIndex, "ben": access.RobotsHide} {
		doc, err := w.feeds.Blog(ctx, blogs[name].blog.Name, address.TagKey{}, address.FeedRSS)
		if err != nil || doc.Robots != want || doc.Type != feed.ContentTypeRSS {
			t.Errorf("%s's feed: %v, robots %v, type %q; want robots %v, RSS", name, err, doc.Robots, doc.Type, want)
		}
	}
	w.membersOnly(t, site.On)
	for _, name := range []string{"ann", "ben"} {
		if _, err := w.feeds.Blog(ctx, blogs[name].blog.Name, address.TagKey{}, address.FeedAtom); !isNotFound(err) {
			t.Errorf("members-only, %s's feed: %v, want *app.NotFoundError", name, err)
		}
	}
	if _, err := w.feeds.Reader(ctx, address.FeedAtom); !isNotFound(err) {
		t.Errorf("members-only, the reader's feed: %v, want *app.NotFoundError", err)
	}
}

// TestTagFeed: a tag's feed holds a blog's published posts with that tag
// alone, titled with the blog's title and the tag as a post writes it,
// with an ID of its own; a tag no published post has is *NotFoundError; the
// reader's feed is *NotFoundError while the reader is off.
func TestTagFeed(t *testing.T) {
	t.Parallel()
	w := newDiscoveryWorld(t)
	ann := w.blogOf(t, "ann", "blog")
	w.publish(t, ann, titled("Tagged", "On the shore #Plovers"))
	w.publish(t, ann, titled("Untagged", "On the shore"))
	w.create(t, ann, titled("Draft", "Soon #later"), app.HowSave)
	d := w.blogFeed(t, ann, tagKey(t, "plovers"))
	if got := feedTitles(d); !slices.Equal(got, []string{"Tagged"}) {
		t.Errorf("the tag's feed holds %v", got)
	}
	if d.Title != "Notes: #Plovers" || d.ID != httpsBase+"/_/id/"+ann.blog.PublicID.String()+"/tag/plovers" ||
		d.link("self") != httpsBase+"/ann/tag/plovers/feed/atom" || d.link("alternate") != httpsBase+"/ann/tag/plovers" {
		t.Errorf("the tag's feed is %q, %s, self %s, home %s", d.Title, d.ID, d.link("self"), d.link("alternate"))
	}
	for _, k := range []string{"later", "nothing"} {
		if _, err := w.feeds.Blog(t.Context(), ann.blog.Name, tagKey(t, k), address.FeedAtom); !isNotFound(err) {
			t.Errorf("the tag %s: %v, want *app.NotFoundError", k, err)
		}
	}
	if _, err := w.feeds.Reader(t.Context(), address.FeedRSS); !isNotFound(err) {
		t.Errorf("the reader off, its feed: %v, want *app.NotFoundError", err)
	}
}

// TestNewFeedsRefusesMissing: NewFeeds names each missing part.
func TestNewFeedsRefusesMissing(t *testing.T) {
	t.Parallel()
	_, err := app.NewFeeds(app.FeedsDeps{Mode: site.Mode(9)})
	for _, part := range []string{"Reading", "mode", "base URL", "read the rest", "reader's feed"} {
		if err == nil || !strings.Contains(err.Error(), part) {
			t.Errorf("NewFeeds of nothing: %v, want it to name %s", err, part)
		}
	}
}
