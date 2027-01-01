// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"crypto/rand"
	"slices"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
)

// TestExportHoldsFederationAndNoKey: a blog on the fediverse has, in its
// blog.json, its handle, the handles of its followers in the order they
// followed, and those of the accounts it blocked, each as user@host in the
// folded form; and each of its posts, in its front matter, how many liked
// and boosted the post's current object, not an earlier one. A blog that
// is not on the fediverse has no handle, and a blog with nobody around it
// empty lists. Nothing else federation stores is in the zip: neither
// half of any key, no address or inbox of an account, and no activity's
// address.
func TestExportHoldsFederationAndNoKey(t *testing.T) {
	t.Parallel()
	w := newShareWorld(t)
	w.perAccount(t, "2")
	alice := w.writer(t, "alice", account.RoleUser)
	quiet, err := w.blogs.Make(t.Context(), w.sess(t, alice), "quiet")
	if err != nil {
		t.Fatalf("Make: %v", err)
	}
	exec(t, w.s, `UPDATE blogs SET visibility = 'public' WHERE user_id = ?`, alice.acct.ID)
	exec(t, w.s, `UPDATE site_settings SET federation = 1`)
	published := w.create(t, alice, titled("Out now", "A post"), app.HowPublish)
	draft := w.create(t, alice, titled("Draft", "Not yet"), app.HowSave)
	postID := w.row(t, published).id
	exec(t, w.s, `UPDATE posts SET object_number = 2 WHERE id = ?`, postID)

	// Two accounts like and boost the current object, one of them an
	// earlier one; one liked an earlier object alone.
	bob := remoteActor(t, w.s, "social.example", "Bob")
	carol := remoteActor(t, w.s, "far.example", "carol")
	dave := remoteActor(t, w.s, "other.example", "dave")
	for _, a := range []int64{bob, carol} {
		for _, kind := range []string{"like", "boost"} {
			exec(t, w.s, `INSERT INTO reactions (post_id, number, kind, actor_id, activity_iri, created_at) VALUES (?, 2, ?, ?, ?, 1)`,
				postID, kind, a, "https://activities.example/"+kind+"/"+rand.Text())
		}
	}
	exec(t, w.s, `INSERT INTO reactions (post_id, number, kind, actor_id, activity_iri, created_at) VALUES (?, 1, 'like', ?, ?, 1)`,
		postID, dave, "https://activities.example/old/"+rand.Text())
	follow(t, w.s, int64(alice.blog.ID), bob)
	follow(t, w.s, int64(alice.blog.ID), carol)
	follow(t, w.s, int64(quiet.ID), dave)
	exec(t, w.s, `INSERT INTO blog_blocks (public_id, blog_id, actor_iri, handle, created_at) VALUES (?, ?, ?, ?, 1)`,
		newPublicID(t).String(), alice.blog.ID, "https://evil.example/users/Mallory", "@Mallory@evil.example")

	// Both halves of the blog's key, as a sealed key and its PEM are kept.
	const publicPEM = "-----BEGIN PUBLIC KEY-----\nMFwwDQYJKoZIhvcNAQEBBQADSwAwSAJBAKj34GkxFhD90vcNLYLInFEX6Ppy1tPf\n-----END PUBLIC KEY-----\n"
	sealed := []byte("sealed-" + rand.Text())
	exec(t, w.s, `INSERT INTO local_actors (public_id, blog_id, made_at) VALUES (?, ?, 1) ON CONFLICT DO NOTHING`,
		alice.blog.PublicID.String(), alice.blog.ID)
	exec(t, w.s, `UPDATE local_actors SET public_key = ?, private_key = ? WHERE blog_id = ?`, publicPEM, sealed, alice.blog.ID)

	e, err := w.accounts.Export(t.Context(), w.sess(t, alice))
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	u := unzip(t, e)
	b := u.blogOfZip(t, "blogs/alice/blog.json")
	if b.Handle != "alice@blog.example" {
		t.Errorf("alice's fediverse_handle = %q, want alice@blog.example", b.Handle)
	}
	if want := []string{"bob@social.example", "carol@far.example"}; !slices.Equal(b.Followers, want) {
		t.Errorf("alice's followers = %q, want %q", b.Followers, want)
	}
	if want := []string{"mallory@evil.example"}; !slices.Equal(b.Blocked, want) {
		t.Errorf("alice's blocked = %q, want %q", b.Blocked, want)
	}
	q := u.blogOfZip(t, "blogs/quiet/blog.json")
	if q.Handle != "quiet@blog.example" || !slices.Equal(q.Followers, []string{"dave@other.example"}) || q.Blocked == nil || len(q.Blocked) != 0 {
		t.Errorf("quiet's blog.json holds %+v, want its handle, dave, and an empty blocked list", q)
	}
	f := readPostFile(t, u, "blogs/alice/posts/"+w.row(t, published).slug+".md")
	if f.values["likes"] != float64(2) || f.values["boosts"] != float64(2) {
		t.Errorf("the published post's likes and boosts = %v and %v, want 2 and 2", f.values["likes"], f.values["boosts"])
	}
	d := readPostFile(t, u, "blogs/alice/posts/"+w.row(t, draft).slug+".md")
	if d.values["likes"] != float64(0) || d.values["boosts"] != float64(0) {
		t.Errorf("the draft's likes and boosts = %v and %v, want 0 and 0", d.values["likes"], d.values["boosts"])
	}

	for _, needle := range [][]byte{
		[]byte(publicPEM), []byte("PUBLIC KEY"), []byte("PRIVATE KEY"), []byte("MFwwDQYJKoZIhvcNAQEBBQADSwAwSAJBAKj34Gkx"), sealed,
		[]byte("https://social.example"), []byte("https://far.example"), []byte("https://evil.example"),
		[]byte("https://activities.example"), []byte("https://remote.example"), []byte("/inbox"), []byte("#main-key"),
	} {
		if bytes.Contains(u.raw, needle) {
			t.Errorf("the export holds %q", needle)
		}
	}
	for name, content := range u.files {
		if strings.Contains(string(content), "-----BEGIN") {
			t.Errorf("%s holds a PEM block", name)
		}
	}
}

// TestExportOfABlogOffTheFediverse: a blog that federation's rule keeps off
// the fediverse has no handle in its export, and still lists the followers
// and blocks it holds, so that nothing the writer's blog stores is left out.
func TestExportOfABlogOffTheFediverse(t *testing.T) {
	t.Parallel()
	w := newShareWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	bob := remoteActor(t, w.s, "social.example", "bob")
	follow(t, w.s, int64(alice.blog.ID), bob)
	e, err := w.accounts.Export(t.Context(), w.sess(t, alice))
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	b := unzip(t, e).blogOfZip(t, "blogs/alice/blog.json")
	if b.Handle != "" || !slices.Equal(b.Followers, []string{"bob@social.example"}) || b.Blocked == nil {
		t.Errorf("alice's blog.json holds %+v, want no handle, bob, and an empty blocked list", b)
	}
}
