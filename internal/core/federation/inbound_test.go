// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package federation_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/federation"
)

func iri(t *testing.T, s string) activitypub.IRI {
	t.Helper()
	i, err := activitypub.ParseIRI(s)
	if err != nil {
		t.Fatalf("ParseIRI(%q): %v", s, err)
	}
	return i
}

func link(t *testing.T, s string) activitypub.Link {
	t.Helper()
	return activitypub.Link{IRI: iri(t, s)}
}

// sample decodes one of the activitypub package's sample activities, with
// its blog b1 and post p1 spelt as b and p.
func sample(t *testing.T, name string, b, p account.PublicID) activitypub.Activity {
	t.Helper()
	data, err := fs.ReadFile(os.DirFS(filepath.Join("..", "..", "activitypub", "testdata")), name)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.NewReplacer(
		"https://blog.example/users/b1", "https://blog.example/users/"+b.String(),
		"/posts/p1/", "/posts/"+p.String()+"/",
	).Replace(string(data))
	d, err := activitypub.Decode([]byte(text), activitypub.InboxLimits())
	if err != nil {
		t.Fatalf("Decode(%s): %v", name, err)
	}
	a, ok := d.(*activitypub.Activity)
	if !ok {
		t.Fatalf("Decode(%s) = %T, want *activitypub.Activity", name, d)
	}
	return *a
}

// sameIntent compares two intents, Report's lists by their items.
func sameIntent(got, want federation.Intent) bool {
	if g, ok := got.(federation.Report); ok {
		w, ok := want.(federation.Report)
		return ok && slices.Equal(g.Blogs, w.Blogs) && slices.Equal(g.Posts, w.Posts) && g.Comment == w.Comment
	}
	if _, ok := want.(federation.NotOurs); ok {
		_, ok := got.(federation.NotOurs)
		return ok
	}
	return got == want
}

func TestClassifyTable(t *testing.T) {
	t.Parallel()

	site, err := federation.NewAddresses("https://blog.example")
	if err != nil {
		t.Fatal(err)
	}
	b, p := pid(t, 1), pid(t, 50)
	obj := federation.ObjectRef{Blog: b, Post: p, Number: number(t, 1)}
	for _, tc := range []struct {
		file string
		want federation.Intent
	}{
		{"mastodon/announce.json", federation.React{
			Kind: federation.Boost, Object: obj,
			ID: "https://mastodon.example/users/alice/statuses/115000000000000002/activity",
		}},
		{"mastodon/create-note.json", federation.NotOurs{}},
		{"mastodon/delete-self.json", federation.AccountGone{}},
		{"mastodon/flag.json", federation.Report{
			Blogs: []account.PublicID{b}, Posts: []federation.ObjectRef{obj}, Comment: "Report comment",
		}},
		{"mastodon/like.json", federation.React{
			Kind: federation.Like, Object: obj, ID: "https://mastodon.example/users/alice#likes/42",
		}},
		{"mastodon/quote-request.json", federation.QuoteAsked{
			Object: obj, ID: "https://mastodon.example/users/alice/quote_requests/9",
		}},
		{"mastodon/undo-follow.json", federation.Unfollow{
			Blog: b, FollowID: "https://mastodon.example/5d2c6e1a-7f40-4f7e-9d0e-0d1f2c3b4a59",
		}},
		{"mastodon/update-self.json", federation.AccountChanged{}},
		{"gotosocial/follow.json", federation.FollowBlog{
			Blog: b, FollowID: "https://gts.example/users/1happyturtle/follow/01JEXAMPLEFOLLOW0000000000",
		}},
		{"gotosocial/like.json", federation.React{
			Kind: federation.Like, Object: obj,
			ID: "https://gts.example/users/1happyturtle/liked/01JEXAMPLELIKE00000000000000",
		}},
		{"gotosocial/flag.json", federation.Report{
			Blogs: []account.PublicID{b}, Posts: []federation.ObjectRef{obj}, Comment: "Spam links in every post",
		}},
		{"gotosocial/undo.json", federation.Unfollow{
			Blog: b, FollowID: "https://gts.example/users/1happyturtle/follow/01JEXAMPLEFOLLOW0000000000",
		}},
	} {
		got := federation.Classify(sample(t, tc.file, b, p), site)
		if !sameIntent(got, tc.want) {
			t.Errorf("Classify(%s) = %#v, want %#v", tc.file, got, tc.want)
		}
	}
}

// TestClassifyCases covers what the samples do not: each type's other
// shapes, and what is not about this site.
func TestClassifyCases(t *testing.T) {
	t.Parallel()

	site := addrs(t)
	b, p := pid(t, 1), pid(t, 50)
	actor := "https://remote.example/users/r"
	id := "https://remote.example/activities/1"
	blog := site.Actor(b)
	object := site.Object(b, p, number(t, 3))
	obj := federation.ObjectRef{Blog: b, Post: p, Number: number(t, 3)}
	act := func(typ activitypub.ActivityType, o activitypub.Ref) activitypub.Activity {
		return activitypub.Activity{ID: iri(t, id), Type: typ, Actor: iri(t, actor), Object: o}
	}
	inner := func(typ activitypub.ActivityType, innerID, by string, o activitypub.Ref) activitypub.Ref {
		a := &activitypub.Activity{Type: typ, Actor: iri(t, by), Object: o}
		if innerID != "" {
			a.ID = iri(t, innerID)
		}
		return activitypub.Embedded{Doc: a}
	}
	innerID := "https://remote.example/activities/0"
	for _, tc := range []struct {
		name string
		a    activitypub.Activity
		want federation.Intent
	}{
		{"follow of the site's actor", act(activitypub.Follow, link(t, site.SiteActor())), federation.FollowSite{FollowID: id}},
		{"follow of another site's actor", act(activitypub.Follow, link(t, "https://other.example/users/x")), federation.NotOurs{}},
		{"follow of a post", act(activitypub.Follow, link(t, object)), federation.NotOurs{}},
		{"follow with no object", act(activitypub.Follow, nil), federation.NotOurs{}},
		{"undo by ID alone", act(activitypub.Undo, link(t, innerID)), federation.Unfollow{FollowID: innerID}},
		{
			"undo of a like", act(activitypub.Undo, inner(activitypub.Like, innerID, actor, link(t, object))),
			federation.Unreact{Kind: federation.Like, Object: obj, ID: innerID},
		},
		{
			"undo of a boost", act(activitypub.Undo, inner(activitypub.Announce, innerID, actor, link(t, object))),
			federation.Unreact{Kind: federation.Boost, Object: obj, ID: innerID},
		},
		{
			"undo of a like with no ID", act(activitypub.Undo, inner(activitypub.Like, "", actor, link(t, object))),
			federation.Unreact{Kind: federation.Like, Object: obj},
		},
		{"undo of a like of another site's post", act(activitypub.Undo,
			inner(activitypub.Like, innerID, actor, link(t, "https://other.example/p/1"))), federation.NotOurs{}},
		{"undo of a follow of the site's actor", act(activitypub.Undo,
			inner(activitypub.Follow, innerID, actor, link(t, site.SiteActor()))), federation.NotOurs{}},
		{"undo of a block", act(activitypub.Undo, inner(activitypub.Block, innerID, actor, link(t, blog))), federation.NotOurs{}},
		{
			"undo of an actor", act(activitypub.Undo, activitypub.Embedded{Doc: &activitypub.Actor{ID: iri(t, actor)}}),
			federation.NotOurs{},
		},
		{"undo with no object", act(activitypub.Undo, nil), federation.NotOurs{}},
		{"like with no object", act(activitypub.Like, nil), federation.NotOurs{}},
		{
			"like of an embedded post", act(activitypub.Like, activitypub.Embedded{Doc: &activitypub.Object{ID: iri(t, object)}}),
			federation.NotOurs{},
		},
		{"block of a blog", act(activitypub.Block, link(t, blog)), federation.BlockBlog{Blog: b}},
		{"block of another account", act(activitypub.Block, link(t, "https://other.example/users/x")), federation.NotOurs{}},
		{"delete of itself, embedded", act(activitypub.Delete,
			activitypub.Embedded{Doc: &activitypub.Object{ID: iri(t, actor), Type: activitypub.Tombstone}}), federation.AccountGone{}},
		{"update of itself, by link", act(activitypub.Update, link(t, actor)), federation.AccountChanged{}},
		{"update of a tombstone of itself", act(activitypub.Update,
			activitypub.Embedded{Doc: &activitypub.Object{ID: iri(t, actor), Type: activitypub.Tombstone}}), federation.NotOurs{}},
		{"delete of a note with the actor's id", act(activitypub.Delete,
			activitypub.Embedded{Doc: &activitypub.Object{ID: iri(t, actor), Type: activitypub.Note}}), federation.NotOurs{}},
		{"delete of itself, embedded as an actor", act(activitypub.Delete,
			activitypub.Embedded{Doc: &activitypub.Actor{ID: iri(t, actor), Type: activitypub.Person}}), federation.AccountGone{}},
		{"delete of an embedded activity", act(activitypub.Delete,
			activitypub.Embedded{Doc: &activitypub.Activity{ID: iri(t, actor), Type: activitypub.Follow}}), federation.NotOurs{}},
		{"update with no object", act(activitypub.Update, nil), federation.NotOurs{}},
		{
			"quote request of another site's post", act(activitypub.QuoteRequest, link(t, "https://other.example/p/1")),
			federation.NotOurs{},
		},
		{"accept", act(activitypub.Accept, link(t, blog)), federation.NotOurs{}},
		{"a report of posts alone", activitypub.Activity{
			ID: iri(t, id), Type: activitypub.FlagActivity, Actor: iri(t, actor),
			Objects: []activitypub.IRI{iri(t, object), iri(t, site.Object(pid(t, 90), p, number(t, 1))), iri(t, object)},
		}, federation.Report{
			Blogs: []account.PublicID{b, pid(t, 90)},
			Posts: []federation.ObjectRef{obj, {Blog: pid(t, 90), Post: p, Number: number(t, 1)}},
		}},
		{"a report naming nothing of ours", activitypub.Activity{
			ID: iri(t, id), Type: activitypub.FlagActivity, Actor: iri(t, actor),
			Objects: []activitypub.IRI{iri(t, "https://other.example/users/x"), iri(t, site.SiteActor())},
		}, federation.NotOurs{}},
		{"an activity from the site's own origin", activitypub.Activity{
			ID: iri(t, site.SiteActor()+"#x"), Type: activitypub.Like, Actor: iri(t, site.SiteActor()), Object: link(t, object),
		}, federation.NotOurs{}},
	} {
		if got := federation.Classify(tc.a, site); !sameIntent(got, tc.want) {
			t.Errorf("%s: Classify = %#v, want %#v", tc.name, got, tc.want)
		}
	}
}

// TestDecideRefusesCrossOrigin holds that an activity about something its
// actor does not own is never acted on, however favourable the facts.
func TestDecideRefusesCrossOrigin(t *testing.T) {
	t.Parallel()

	site := addrs(t)
	b, p := pid(t, 1), pid(t, 50)
	actor := "https://remote.example/users/r"
	id := "https://remote.example/activities/1"
	object := site.Object(b, p, number(t, 3))
	act := func(typ activitypub.ActivityType, o activitypub.Ref) activitypub.Activity {
		return activitypub.Activity{ID: iri(t, id), Type: typ, Actor: iri(t, actor), Object: o}
	}
	undoFollow := func(innerID, by string) activitypub.Activity {
		return act(activitypub.Undo, activitypub.Embedded{Doc: &activitypub.Activity{
			ID: iri(t, innerID), Type: activitypub.Follow, Actor: iri(t, by), Object: link(t, site.Actor(b)),
		}})
	}
	facts := federation.Facts{BlogFederates: true, Known: true, PostBlog: b, Number: number(t, 3), Followers: 1}
	for _, tc := range []struct {
		name string
		a    activitypub.Activity
	}{
		{"a delete of another account on another origin", act(activitypub.Delete, link(t, "https://other.example/users/x"))},
		{"a delete of another account on the same origin", act(activitypub.Delete, link(t, "https://remote.example/users/x"))},
		{"a delete of an embedded actor that is another", act(activitypub.Delete,
			activitypub.Embedded{Doc: &activitypub.Actor{ID: iri(t, "https://remote.example/users/x")}})},
		{"a delete of a post of ours", act(activitypub.Delete, link(t, object))},
		{"a delete with no object", act(activitypub.Delete, nil)},
		{"an update of a note", act(activitypub.Update, activitypub.Embedded{Doc: &activitypub.Object{
			ID: iri(t, "https://remote.example/notes/1"), Type: activitypub.Note,
		}})},
		{"an update of a note of ours", act(activitypub.Update, activitypub.Embedded{Doc: &activitypub.Object{
			ID: iri(t, object), Type: activitypub.Note,
		}})},
		{"an update of another account", act(activitypub.Update, activitypub.Embedded{Doc: &activitypub.Actor{
			ID: iri(t, "https://remote.example/users/x"), Type: activitypub.Person,
		}})},
		{"an undo whose follow is another actor's", undoFollow("https://remote.example/follows/1", "https://remote.example/users/x")},
		{"an undo whose follow is on another origin", undoFollow("https://other.example/follows/1", "https://other.example/users/r")},
		{"an undo whose follow's ID is on another origin", undoFollow("https://other.example/follows/1", actor)},
		{"an undo by an ID on another origin", act(activitypub.Undo, link(t, "https://other.example/follows/1"))},
		{"an id on another host", activitypub.Activity{
			ID: iri(t, "https://other.example/activities/1"), Type: activitypub.Like, Actor: iri(t, actor), Object: link(t, object),
		}},
		{"no id", activitypub.Activity{Type: activitypub.Like, Actor: iri(t, actor), Object: link(t, object)}},
		{"a like of an object on another site", act(activitypub.Like, link(t, "https://other.example/users/"+b.String()+
			"/posts/"+p.String()+"/3"))},
		{"a like of number 0", act(activitypub.Like, link(t, site.Actor(b)+"/posts/"+p.String()+"/0"))},
		{"a boost of number 0", act(activitypub.Announce, link(t, site.Actor(b)+"/posts/"+p.String()+"/0"))},
	} {
		in := federation.Classify(tc.a, site)
		n, ok := in.(federation.NotOurs)
		if !ok {
			t.Errorf("%s: Classify = %#v, want NotOurs", tc.name, in)
			continue
		}
		if n.Why == "" || strings.Contains(n.Why, "example") {
			t.Errorf("%s: Why = %q, want a fixed reason without the activity's text", tc.name, n.Why)
		}
		if d, ok := federation.Decide(in, facts).(federation.Drop); !ok || d.Why != n.Why {
			t.Errorf("%s: Decide = %#v, want Drop{%q}", tc.name, d, n.Why)
		}
	}
}

func TestDecideTable(t *testing.T) {
	t.Parallel()

	b, p := pid(t, 1), pid(t, 50)
	three := number(t, 3)
	obj := federation.ObjectRef{Blog: b, Post: p, Number: three}
	const follow, like = "https://remote.example/follows/1", "https://remote.example/likes/1"
	open := federation.Facts{BlogFederates: true, Known: true, PostBlog: b, Number: three, Followers: 10}
	hidden := federation.Facts{Known: true, PostBlog: b, Number: three, Followers: 10}
	// elsewhere names the post under b2, a blog that federates, while the
	// post is b's, a blog that does not.
	b2 := pid(t, 90)
	elsewhere := federation.ObjectRef{Blog: b2, Post: p, Number: three}
	with := func(change func(*federation.Facts)) federation.Facts {
		f := open
		change(&f)
		return f
	}
	drop := federation.Drop{}
	for _, tc := range []struct {
		name string
		in   federation.Intent
		f    federation.Facts
		want federation.Decision
	}{
		{"a follow", federation.FollowBlog{Blog: b, FollowID: follow}, open, federation.AddFollower{Blog: b, FollowID: follow}},
		{"a hidden blog's follow", federation.FollowBlog{Blog: b, FollowID: follow}, hidden, drop},
		{
			"a blocked account's follow",
			federation.FollowBlog{Blog: b, FollowID: follow},
			with(func(f *federation.Facts) { f.Blocked = true }),
			federation.RefuseFollower{Blog: b, FollowID: follow},
		},
		{
			"the last follower the cap allows",
			federation.FollowBlog{Blog: b, FollowID: follow},
			with(func(f *federation.Facts) { f.Followers = federation.MaxFollowers - 1 }),
			federation.AddFollower{Blog: b, FollowID: follow},
		},
		{
			"the follower past the cap",
			federation.FollowBlog{Blog: b, FollowID: follow},
			with(func(f *federation.Facts) { f.Followers = federation.MaxFollowers }),
			federation.RefuseFollower{Blog: b, FollowID: follow},
		},
		{
			"a hidden blog's follow from a blocked account",
			federation.FollowBlog{Blog: b, FollowID: follow},
			federation.Facts{Blocked: true},
			drop,
		},
		{"a follow of the site", federation.FollowSite{FollowID: follow}, open, federation.RefuseFollower{FollowID: follow}},
		{
			"a follow of the site, nothing known",
			federation.FollowSite{FollowID: follow},
			federation.Facts{},
			federation.RefuseFollower{FollowID: follow},
		},
		{"an unfollow", federation.Unfollow{Blog: b, FollowID: follow}, open, federation.RemoveFollower{Blog: b, FollowID: follow}},
		{
			"a hidden blog's unfollow",
			federation.Unfollow{Blog: b, FollowID: follow},
			hidden,
			federation.RemoveFollower{Blog: b, FollowID: follow},
		},
		{
			"an unfollow by ID alone",
			federation.Unfollow{FollowID: follow},
			federation.Facts{},
			federation.RemoveFollower{FollowID: follow},
		},
		{"a block", federation.BlockBlog{Blog: b}, open, federation.RemoveFollower{Blog: b}},
		{"a hidden blog's block", federation.BlockBlog{Blog: b}, hidden, federation.RemoveFollower{Blog: b}},
		{
			"a like",
			federation.React{Kind: federation.Like, Object: obj, ID: like},
			open,
			federation.AddReaction{Kind: federation.Like, Object: obj, ID: like},
		},
		{
			"a boost",
			federation.React{Kind: federation.Boost, Object: obj, ID: like},
			open,
			federation.AddReaction{Kind: federation.Boost, Object: obj, ID: like},
		},
		{
			"a like of an old number",
			federation.React{Kind: federation.Like, Object: obj, ID: like},
			with(func(f *federation.Facts) { f.Number = number(t, 4) }), drop,
		},
		{
			"a like of a post that is not public",
			federation.React{Kind: federation.Like, Object: obj, ID: like},
			with(func(f *federation.Facts) { f.Number = federation.ObjectNumber{} }), drop,
		},
		{"a like in a hidden blog", federation.React{Kind: federation.Like, Object: obj, ID: like}, hidden, drop},
		{
			"a like naming a federating blog, of a hidden blog's post",
			federation.React{Kind: federation.Like, Object: elsewhere, ID: like},
			open, drop,
		},
		{
			"a like of a post of no blog the shell found",
			federation.React{Kind: federation.Like, Object: obj, ID: like},
			with(func(f *federation.Facts) { f.PostBlog = account.PublicID{} }), drop,
		},
		{
			"a like from a blocked account",
			federation.React{Kind: federation.Like, Object: obj, ID: like},
			with(func(f *federation.Facts) { f.Blocked = true }), drop,
		},
		{
			"an undone like",
			federation.Unreact{Kind: federation.Like, Object: obj, ID: like},
			open,
			federation.RemoveReaction{Kind: federation.Like, Object: obj, ID: like},
		},
		{
			"an undone boost in a hidden blog, of an old number",
			federation.Unreact{Kind: federation.Boost, Object: obj, ID: like},
			federation.Facts{Number: number(t, 9)},
			federation.RemoveReaction{Kind: federation.Boost, Object: obj, ID: like},
		},
		{"a known account gone", federation.AccountGone{}, open, federation.ForgetAccount{}},
		{"a known account gone, every blog hidden", federation.AccountGone{}, federation.Facts{Known: true}, federation.ForgetAccount{}},
		{"an unknown account gone", federation.AccountGone{}, federation.Facts{BlogFederates: true}, drop},
		{"a known account changed", federation.AccountChanged{}, federation.Facts{Known: true}, federation.RefetchAccount{}},
		{"an unknown account changed", federation.AccountChanged{}, federation.Facts{BlogFederates: true}, drop},
		{
			"a report",
			federation.Report{Blogs: []account.PublicID{b}, Posts: []federation.ObjectRef{obj}, Comment: "c"},
			federation.Facts{},
			federation.StoreReport{Blogs: []account.PublicID{b}, Posts: []federation.ObjectRef{obj}, Comment: "c"},
		},
		{"a quote request", federation.QuoteAsked{Object: obj, ID: like}, open, federation.RefuseQuote{Object: obj, ID: like}},
		{
			"a quote request of an old number",
			federation.QuoteAsked{Object: obj, ID: like},
			with(func(f *federation.Facts) { f.Number = number(t, 4) }),
			federation.RefuseQuote{Object: obj, ID: like},
		},
		{"a hidden blog's quote request", federation.QuoteAsked{Object: obj, ID: like}, hidden, drop},
		{
			"a quote request naming a federating blog, of a hidden blog's post",
			federation.QuoteAsked{Object: elsewhere, ID: like},
			open, drop,
		},
		{"nothing of ours", federation.NotOurs{Why: "x"}, open, federation.Drop{Why: "x"}},
		{"no intent", nil, open, drop},
	} {
		got := federation.Decide(tc.in, tc.f)
		if !sameDecision(got, tc.want) {
			t.Errorf("%s: Decide = %#v, want %#v", tc.name, got, tc.want)
		}
	}
}

// sameDecision compares two decisions: StoreReport's lists by their
// items, and a Drop by its type alone unless want names a reason.
func sameDecision(got, want federation.Decision) bool {
	if w, ok := want.(federation.StoreReport); ok {
		g, ok := got.(federation.StoreReport)
		return ok && slices.Equal(g.Blogs, w.Blogs) && slices.Equal(g.Posts, w.Posts) && g.Comment == w.Comment
	}
	if w, ok := want.(federation.Drop); ok {
		g, ok := got.(federation.Drop)
		return ok && g.Why != "" && (w.Why == "" || g.Why == w.Why)
	}
	return got == want
}

func TestReportKeepsItsOwnList(t *testing.T) {
	t.Parallel()

	b := pid(t, 1)
	blogs := []account.PublicID{b}
	posts := []federation.ObjectRef{{Blog: b, Post: pid(t, 3), Number: number(t, 1)}}
	d, ok := federation.Decide(federation.Report{Blogs: blogs, Posts: posts}, federation.Facts{}).(federation.StoreReport)
	if !ok {
		t.Fatalf("Decide(Report) = %#v", d)
	}
	blogs[0], posts[0].Post = pid(t, 2), pid(t, 4)
	if d.Blogs[0] != b || d.Posts[0].Post != pid(t, 3) {
		t.Error("StoreReport shares the Report's lists")
	}
}

func TestDropsWithoutFetch(t *testing.T) {
	t.Parallel()

	const actor = "https://remote.example/users/r"
	other := "https://remote.example/users/x"
	act := func(typ activitypub.ActivityType, o activitypub.Ref) activitypub.Activity {
		return activitypub.Activity{ID: iri(t, actor+"#a"), Type: typ, Actor: iri(t, actor), Object: o}
	}
	self := activitypub.Embedded{Doc: &activitypub.Actor{ID: iri(t, actor), Type: activitypub.Person}}
	for _, tc := range []struct {
		name  string
		a     activitypub.Activity
		known bool
		want  bool
	}{
		{"an unknown account's delete of itself", act(activitypub.Delete, link(t, actor)), false, true},
		{"an unknown account's update of itself", act(activitypub.Update, self), false, true},
		{"a known account's delete of itself", act(activitypub.Delete, link(t, actor)), true, false},
		{"a known account's update of itself", act(activitypub.Update, self), true, false},
		{"an unknown account's delete of another", act(activitypub.Delete, link(t, other)), false, false},
		{"an unknown account's update of a note", act(activitypub.Update, activitypub.Embedded{
			Doc: &activitypub.Object{ID: iri(t, actor+"/notes/1"), Type: activitypub.Note},
		}), false, false},
		{"an unknown account's follow", act(activitypub.Follow, link(t, "https://example.social/actor")), false, false},
		{"an unknown account's delete with no object", act(activitypub.Delete, nil), false, false},
	} {
		if got := federation.DropsWithoutFetch(tc.a, tc.known); got != tc.want {
			t.Errorf("%s: DropsWithoutFetch = %t, want %t", tc.name, got, tc.want)
		}
	}
}
