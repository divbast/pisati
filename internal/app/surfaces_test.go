// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bufio"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// ruleLine is one line of the read rule's hand-written table,
// internal/core/access/testdata/readrule.txt, whose header says what
// each field means.
type ruleLine struct {
	membersOnly, visibility, writer, standing, lock, asker, read string
	feeds, listed, sitemap                                       bool
}

// readRuleTable returns the lines of the read rule's table.
func readRuleTable(t *testing.T) []ruleLine {
	t.Helper()
	f, err := os.Open("../core/access/testdata/readrule.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := f.Close(); err != nil {
			t.Error(err)
		}
	}()
	var lines []ruleLine
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		fields := strings.Fields(text)
		if len(fields) != 10 && len(fields) != 11 {
			t.Fatalf("the read rule's line %q has %d fields", text, len(fields))
		}
		yes := func(s string) bool {
			if s != "yes" && s != "no" {
				t.Fatalf("the read rule's line %q holds %q where yes or no goes", text, s)
			}
			return s == "yes"
		}
		lines = append(lines, ruleLine{
			membersOnly: fields[0], visibility: fields[1], writer: fields[2], standing: fields[3], lock: fields[4],
			asker: fields[5], read: fields[6], feeds: yes(fields[7]), listed: yes(fields[8]), sitemap: yes(fields[9]),
		})
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if len(lines) != 288 {
		t.Fatalf("the read rule's table has %d lines, want one for each of the 288 cases", len(lines))
	}
	return lines
}

// surfaceBlog is a blog of the surfaces test: its writer, its
// visibility, writer state and standing as the table spells them, its
// unlock token for a password blog, and one post in each state and a
// published page, each with a word of its own.
type surfaceBlog struct {
	bw                           blogWriter
	visibility, writer, standing string
	unlock                       auth.Token
	posts                        []surfacePost
}

// surfacePost is a post of the surfaces test: its ID, slug, state,
// whether it is a page, its title and the word of its own its text
// holds.
type surfacePost struct {
	id          account.PublicID
	slug        post.Slug
	state       string
	page        bool
	title, word string
}

// String names p in a message: its state, and whether it is a post or a
// page.
func (p surfacePost) String() string {
	if p.page {
		return p.state + " page"
	}
	return p.state + " post"
}

// readKind returns the error kind (errorKind) a page answers when the
// read rule answers read, as the table spells it, for a post of state.
func readKind(read, state string, b surfaceBlog) string {
	switch {
	case read == "missing":
		return "not found"
	case read == "sign-in":
		return "sign in"
	case read == "password":
		return "locked " + b.bw.blog.Name.String()
	case state != "published":
		return "not found"
	}
	return ""
}

// allowedOf returns the Allowed the table's read spells as
// allowed/<cache>/<robots>.
func allowedOf(t *testing.T, read string) access.Allowed {
	t.Helper()
	var a access.Allowed
	switch {
	case strings.HasPrefix(read, "allowed/shared/"):
		a.Cache = access.CacheShared
	case strings.HasPrefix(read, "allowed/private/"):
		a.Cache = access.CachePrivate
	default:
		t.Fatalf("the table's read %q is not an allowed one", read)
	}
	if strings.HasSuffix(read, "/index") {
		a.Robots = access.RobotsIndex
	}
	return a
}

// surfaceWorld makes, in a discovery world with the reader on, a blog for
// each of the visibilities, writer states and standings keep allows, each
// with a published post, a draft, a scheduled post and a published page,
// and a member who owns none of them.
func surfaceWorld(t *testing.T, keep func(visibility, writer, standing string) bool) (*discoveryWorld,
	[]surfaceBlog, blogWriter,
) {
	t.Helper()
	w := newDiscoveryWorld(t)
	w.readerOn(t)
	var blogs []surfaceBlog
	for i, vis := range []string{"public", "unlisted", "password", "private"} {
		for j, writer := range []string{"active", "off"} {
			for k, standing := range []string{"normal", "hidden", "suspended"} {
				if !keep(vis, writer, standing) {
					continue
				}
				blogs = append(blogs, w.surfaceBlog(t, fmt.Sprintf("b%c%c%c", 'a'+i, 'a'+j, 'a'+k), vis, writer,
					standing))
			}
		}
	}
	member := w.blogOf(t, "mel", "blog")
	for _, b := range blogs {
		if b.writer == "off" {
			exec(t, w.s, `UPDATE users SET state = 'disabled' WHERE id = ?`, b.bw.acct.ID)
		}
		exec(t, w.s, `UPDATE blogs SET standing = ? WHERE id = ?`, b.standing, b.bw.blog.ID)
	}
	return w, blogs, member
}

// surfaceBlog makes the blog name of a surfaces test, of visibility vis,
// with its posts, to be given the writer state writer and the standing
// standing once every blog is made.
func (w *discoveryWorld) surfaceBlog(t *testing.T, name, vis, writer, standing string) surfaceBlog {
	t.Helper()
	b := surfaceBlog{bw: w.blogOf(t, name, "blog"), visibility: vis, writer: writer, standing: standing}
	for _, state := range []string{"published", "draft", "scheduled", "page"} {
		p := surfacePost{state: state, title: name + " " + state, word: "zq" + name + state}
		e := titled(p.title, "A note: "+p.word)
		switch state {
		case "page":
			p.state, p.page = "published", true
			e.Kind, e.Menu = post.KindPage, "1"
			p.id = w.create(t, b.bw, e, app.HowPublish)
		case "published":
			p.id = w.create(t, b.bw, e, app.HowPublish)
		case "draft":
			p.id = w.create(t, b.bw, e, app.HowSave)
		case "scheduled":
			e.Date = formDate("2099-01-01T10:00")
			p.id = w.create(t, b.bw, e, app.HowPublish)
		}
		p.slug = w.slugOf(t, p.id)
		b.posts = append(b.posts, p)
	}
	w.settle(t, b.bw, func(f *app.SettingsForm) {
		if vis == "password" {
			*f = withPhrase(*f, blogPhrase)
		}
		f.Visibility = vis
	})
	if vis == "password" {
		u, ok := w.try(t, b.bw.blog.Name).(*app.Unlocked)
		if !ok {
			t.Fatalf("the unlock of %s failed", name)
		}
		b.unlock = u.Token
	}
	return b
}

// surfacesAgree checks, for every line of the read rule's table that
// keep allows, that each surface shows each post of the line's blog
// exactly when the table says it may: its page, the blog's feed, its
// search, the reader, the reader's feed, site-wide search and the
// sitemap, which lists the blog's home too. The feeds and the reader
// never show a page.
func surfacesAgree(t *testing.T, keep func(ruleLine) bool) {
	t.Helper()
	table := readRuleTable(t)
	want := 0
	for _, l := range table {
		if keep(l) {
			want++
		}
	}
	w, blogs, member := surfaceWorld(t, func(vis, writer, standing string) bool {
		return slices.ContainsFunc(table, func(l ruleLine) bool {
			return keep(l) && l.visibility == vis && l.writer == writer && l.standing == standing
		})
	})
	checked := 0
	for _, mo := range []site.Switch{site.Off, site.On} {
		w.membersOnly(t, mo)
		moWord := map[site.Switch]string{site.Off: "off", site.On: "on"}[mo]
		for _, line := range table {
			if line.membersOnly != moWord || !keep(line) {
				continue
			}
			for _, b := range blogs {
				if b.visibility != line.visibility || b.writer != line.writer || b.standing != line.standing {
					continue
				}
				a := app.Asking{Who: access.Stranger{}}
				switch line.asker {
				case "member":
					a.Who = asMember(member).Who
				case "owner":
					a.Who = asMember(b.bw).Who
				}
				if line.lock == "unlocked" {
					a.Unlock = b.unlock
				}
				on := fmt.Sprintf("members-only %s, %s %s blog, writer %s, %s, %s %s", line.membersOnly,
					line.visibility, b.bw.blog.Name, line.writer, line.standing, line.lock, line.asker)
				w.checkSurfaces(t, on, line, b, a)
				checked++
			}
		}
	}
	if want == 0 || checked != want {
		t.Fatalf("%d lines of the read rule's table were checked, want the %d the test keeps", checked, want)
	}
}

// checkSurfaces checks each surface for a asking of b's posts, as line
// of the table says, naming the case on.
func (w *discoveryWorld) checkSurfaces(t *testing.T, on string, line ruleLine, b surfaceBlog, a app.Asking) {
	t.Helper()
	ctx, first := t.Context(), address.PageNumber{}
	stranger := a.Who == access.Asker(access.Stranger{})
	siteSignIn := line.membersOnly == "on" && stranger
	w.checkPostSurfaces(t, on, line, b, a)
	// The blog's feed asks no one: it shows the blog's published posts
	// whenever the blog has feeds.
	doc, err := w.feeds.Blog(ctx, b.bw.blog.Name, address.TagKey{}, address.FeedAtom)
	if line.feeds != (err == nil) || (err != nil && !isNotFound(err)) {
		t.Errorf("%s: the blog's feed = %v, want one %t", on, err, line.feeds)
	}
	w.checkFeedHolds(t, on+": the blog's feed", doc, b, line.feeds)
	// The reader.
	rp, err := w.reader.Page(ctx, a.Who, address.TagKey{}, first)
	if want := map[bool]string{true: "sign in", false: ""}[siteSignIn]; errorKind(err) != want {
		t.Errorf("%s: the reader = %v, want %q", on, err, want)
	}
	for _, p := range b.posts {
		got := slices.ContainsFunc(rp.Entries, func(e app.ReaderEntry) bool {
			return e.Blog == b.bw.blog.Name && e.Slug == p.slug
		})
		if want := line.listed && p.state == "published" && !p.page && !siteSignIn; got != want {
			t.Errorf("%s: the reader shows the %s %t, want %t", on, p, got, want)
		}
	}
	// The reader's feed, which no members-only site has.
	doc, err = w.feeds.Reader(ctx, address.FeedAtom)
	if want := line.membersOnly == "off"; want != (err == nil) || (err != nil && !isNotFound(err)) {
		t.Errorf("%s: the reader's feed = %v, want one %t", on, err, want)
	}
	w.checkFeedHolds(t, on+": the reader's feed", doc, b, line.listed && line.membersOnly == "off")
	// The sitemap, which no members-only site has.
	sm, err := w.sitemaps.Part(ctx, address.SitemapPart{})
	if want := line.membersOnly == "off"; want != (err == nil) || (err != nil && !isNotFound(err)) {
		t.Errorf("%s: the sitemap = %v, want one %t", on, err, want)
	}
	home := httpsBase + "/" + b.bw.blog.Name.String() + "/"
	if got := strings.Contains(string(sm.Body), "<loc>"+home+"</loc>"); got != line.sitemap {
		t.Errorf("%s: the sitemap lists the blog's home %t, want %t", on, got, line.sitemap)
	}
	for _, p := range b.posts {
		loc := home + p.slug.String()
		if got, want := strings.Contains(string(sm.Body), "<loc>"+loc+"</loc>"),
			line.sitemap && p.state == "published"; got != want {
			t.Errorf("%s: the sitemap lists the %s %t, want %t", on, p, got, want)
		}
	}
}

// checkPostSurfaces checks, for a asking, each of b's posts' page, and
// the blog's search and site-wide search for it, as line of the table
// says, naming the case on.
func (w *discoveryWorld) checkPostSurfaces(t *testing.T, on string, line ruleLine, b surfaceBlog, a app.Asking) {
	t.Helper()
	ctx, first := t.Context(), address.PageNumber{}
	stranger := a.Who == access.Asker(access.Stranger{})
	siteSignIn := line.membersOnly == "on" && stranger
	for _, p := range b.posts {
		published := p.state == "published"
		// Its page.
		page, err := w.reading.Post(ctx, a, b.bw.blog.Name, p.slug)
		if want := readKind(line.read, p.state, b); errorKind(err) != want {
			t.Errorf("%s: the %s's page = %v, want %q", on, p, err, want)
		} else if err == nil && page.Allowed != allowedOf(t, line.read) {
			t.Errorf("%s: the page is %+v, want %s", on, page.Allowed, line.read)
		}
		// The blog's search.
		res, err := w.search.InBlog(ctx, a, b.bw.blog.Name, query(t, p.word), first)
		if want := readKind(line.read, "published", b); errorKind(err) != want {
			t.Errorf("%s: the blog's search for the %s = %v, want %q", on, p, err, want)
		}
		if got, want := hitsHold(res.Hits, p.id), err == nil && published; got != want {
			t.Errorf("%s: the blog's search shows the %s %t, want %t", on, p, got, want)
		}
		// Site-wide search.
		res, err = w.search.Site(ctx, a.Who, query(t, p.word), first)
		if want := map[bool]string{true: "sign in", false: ""}[siteSignIn]; errorKind(err) != want {
			t.Errorf("%s: site-wide search = %v, want %q", on, err, want)
		}
		if got, want := hitsHold(res.Hits, p.id), line.listed && published && !siteSignIn; got != want {
			t.Errorf("%s: site-wide search shows the %s %t, want %t", on, p, got, want)
		}
	}
}

// checkFeedHolds checks that doc, empty for none, holds b's published
// post exactly when want says, and never its draft, its scheduled post
// or its page.
func (w *discoveryWorld) checkFeedHolds(t *testing.T, what string, doc app.FeedDoc, b surfaceBlog, want bool) {
	t.Helper()
	for _, p := range b.posts {
		got := strings.Contains(string(doc.Body), "<id>"+entryID(p.id)+"</id>")
		if w := want && p.state == "published" && !p.page; got != w {
			t.Errorf("%s shows the %s %t, want %t", what, p, got, w)
		}
	}
}

// hitsHold reports whether hits hold the post id.
func hitsHold(hits []app.Hit, id account.PublicID) bool {
	return slices.ContainsFunc(hits, func(h app.Hit) bool { return h.Post == id })
}

// TestEverySurfaceAgreesWithTheReadRule: for every line of the read
// rule's hand-written table (members-only, visibility, writer state,
// standing, lock and asker) and every post state, each reading surface
// shows a post, found by a word of its own, exactly when the table says.
func TestEverySurfaceAgreesWithTheReadRule(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	surfacesAgree(t, func(ruleLine) bool { return true })
}

// TestSurfacesAgreeWithTheReadRuleForAPublicBlog is the fast case of
// TestEverySurfaceAgreesWithTheReadRule: a public blog of an active
// writer in each standing, for each asker, and a stranger on a
// members-only site, who is asked to sign in.
func TestSurfacesAgreeWithTheReadRuleForAPublicBlog(t *testing.T) {
	t.Parallel()
	surfacesAgree(t, func(l ruleLine) bool {
		return l.visibility == "public" && l.writer == "active" && l.lock == "locked" &&
			(l.membersOnly == "off" || l.asker == "stranger")
	})
}

// surfacesOf reports, by surface, whether a stranger finds the post id,
// whose slug is slug and whose text holds word and the tag k, through
// the blog named by bw: its page, its tag page, the blog's archive, the
// blog's feed, the reader's feed, the reader, the blog's search,
// site-wide search and the sitemap.
func (w *discoveryWorld) surfacesOf(t *testing.T, bw blogWriter, id account.PublicID, slug post.Slug, word string,
	k address.TagKey,
) map[string]bool {
	t.Helper()
	ctx, first, a, b := t.Context(), address.PageNumber{}, stranger(), bw.blog.Name
	out := map[string]bool{}
	page, err := w.reading.Post(ctx, a, b, slug)
	out["page"] = err == nil && page.Post.ID == id
	tag, err := w.reading.Tag(ctx, a, b, k, first)
	out["tag"] = err == nil && slices.ContainsFunc(tag.Posts, func(p app.PublicPost) bool { return p.ID == id })
	arch, err := w.reading.Archive(ctx, a, b, first)
	for _, y := range arch.Years {
		out["archive"] = out["archive"] || (err == nil && slices.ContainsFunc(y.Items, func(i app.ArchiveItem) bool {
			return i.Slug == slug
		}))
	}
	holds := func(doc app.FeedDoc, err error) bool {
		return err == nil && strings.Contains(string(doc.Body), "<id>"+entryID(id)+"</id>")
	}
	out["blog feed"] = holds(w.feeds.Blog(ctx, b, address.TagKey{}, address.FeedAtom))
	out["reader feed"] = holds(w.feeds.Reader(ctx, address.FeedAtom))
	rp, err := w.reader.Page(ctx, a.Who, address.TagKey{}, first)
	out["reader"] = err == nil && slices.ContainsFunc(rp.Entries, func(e app.ReaderEntry) bool {
		return e.Slug == slug
	})
	res, err := w.search.InBlog(ctx, a, b, query(t, word), first)
	out["blog search"] = err == nil && hitsHold(res.Hits, id)
	res, err = w.search.Site(ctx, a.Who, query(t, word), first)
	out["site search"] = err == nil && hitsHold(res.Hits, id)
	sm, err := w.sitemaps.Part(ctx, address.SitemapPart{})
	out["sitemap"] = err == nil && strings.Contains(string(sm.Body), "/"+slug.String()+"</loc>")
	return out
}

// everySurface is each surface surfacesOf reports on.
var everySurface = []string{
	"page", "tag", "archive", "blog feed", "reader feed", "reader", "blog search", "site search", "sitemap",
}

// leavesNoSurface publishes a post in a blog of its own, checks that a
// stranger finds it on every surface, makes change, and checks that it
// is then on none.
func leavesNoSurface(t *testing.T, w *discoveryWorld, name string,
	change func(bw blogWriter, id account.PublicID, e app.Edit),
) {
	t.Helper()
	bw := w.blogOf(t, name, "blog")
	word := "zq" + name
	e := titled(name+"'s post", "A note: "+word+" #shore")
	id, slug := w.publish(t, bw, e)
	k := tagKey(t, "shore")
	for _, s := range everySurface {
		if !w.surfacesOf(t, bw, id, slug, word, k)[s] {
			t.Errorf("%s: published, the post is not on its %s", name, s)
		}
	}
	change(bw, id, e)
	for s, on := range w.surfacesOf(t, bw, id, slug, word, k) {
		if on {
			t.Errorf("%s: the post is still on its %s", name, s)
		}
	}
}

// TestUnpublishLeavesNoSurface: a published post is on its page, its tag
// page, its blog's archive, both feeds, the reader, both searches and the
// sitemap; after it is unpublished, moved to a private blog, after its
// blog turns private, and after its writer is turned off, it is on none.
func TestUnpublishLeavesNoSurface(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newDiscoveryWorld(t)
	w.readerOn(t)
	leavesNoSurface(t, w, "ann", func(bw blogWriter, id account.PublicID, e app.Edit) {
		w.saved(t, bw, id, 1, e, app.HowUnpublish)
	})
	leavesNoSurface(t, w, "ben", func(bw blogWriter, id account.PublicID, e app.Edit) {
		hidden := w.secondBlog(t, bw, "benshidden", "UTC")
		f := validForm()
		f.Visibility = "private"
		if err := w.blogs.SaveSettings(t.Context(), w.sess(t, bw), hidden.PublicID, f); err != nil {
			t.Fatalf("SaveSettings: %v", err)
		}
		w.saved(t, bw, id, 1, e2(e, hidden.PublicID), app.HowPublish)
	})
	leavesNoSurface(t, w, "cat", func(bw blogWriter, _ account.PublicID, _ app.Edit) {
		w.settle(t, bw, func(f *app.SettingsForm) { f.Visibility = "private" })
	})
	leavesNoSurface(t, w, "dan", func(bw blogWriter, _ account.PublicID, _ app.Edit) {
		exec(t, w.s, `UPDATE users SET state = 'disabled' WHERE id = ?`, bw.acct.ID)
	})
}

// TestUnpublishLeavesNoSurfaceFast is the fast case of
// TestUnpublishLeavesNoSurface: an unpublished post.
func TestUnpublishLeavesNoSurfaceFast(t *testing.T) {
	t.Parallel()
	w := newDiscoveryWorld(t)
	w.readerOn(t)
	leavesNoSurface(t, w, "ann", func(bw blogWriter, id account.PublicID, e app.Edit) {
		w.saved(t, bw, id, 1, e, app.HowUnpublish)
	})
}
