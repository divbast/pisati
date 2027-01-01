// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"testing"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// TestStaleQueuedAtStart: serve queues, as it starts, the job that draws
// again every render an older renderer made, or one with other libraries
// than this build's, logs it, and runs it; the next start finds nothing
// stale and queues none.
func TestStaleQueuedAtStart(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.mustRun(t, "migrate")
	sal := makeAccount(t, s, "sal", account.RoleUser, account.StateActive)
	blogID, postID := publicID(t, 1), publicID(t, 2)
	execIn(t, s.state, `INSERT INTO blogs (public_id, user_id, name, title, visibility, renderer_version, renderer_fingerprint,
		rendered_role, render_stamp, created_at) VALUES (?, ?, 'sal', 'sal', 'unlisted', ?, '', 'user', '', 1)`, blogID, sal.ID, render.CurrentVersion)
	execIn(t, s.state, `INSERT INTO posts (public_id, blog_id, kind, state, slug, lang, dir, created_at, updated_at)
		VALUES (?, (SELECT id FROM blogs WHERE name = 'sal'), 'post', 'draft', 'p', 'en', 'auto', 1, 1)`, postID)
	execIn(t, s.state, `INSERT INTO revisions (post_id, number, role, title, body, font, lang, dir, saved_at, html,
		summary, display_title, tags, needs_maths, needs_code, needs_styles, signature_hidden, maths_failed,
		renderer_version, renderer_fingerprint, rendered_role, render_stamp)
		VALUES ((SELECT id FROM posts), 1, 'saved', '', 'Some *text*', 'serif', 'en', 'auto', 1, 'old', '', '', '[]', 0,
		0, 0, 0, 0, 0, '', 'user', 'old')`)

	v := s.serve(t)
	within(t, "the stale revision is drawn again", func() bool {
		return query(t, s.state, `SELECT count(*) FROM revisions WHERE renderer_version = ? AND html LIKE '%<em>text</em>%'`,
			render.CurrentVersion) == 1
	})
	if code := v.stop(); code != 0 {
		t.Fatalf("serve exited %d", code)
	}
	found := v.stdout.logged(t, "renders older than this Pisati's renderer were queued to be drawn again")
	// The revision, made by an older renderer, and the blog's texts,
	// stamped with no libraries' fingerprint, so not with this build's.
	if len(found) != 1 || found[0]["level"] != "INFO" || found[0]["stale"] != float64(2) ||
		found[0]["renderer"] != float64(render.CurrentVersion) {
		t.Errorf("serve logged %v, want one record of 2 stale renders under renderer %d", found, render.CurrentVersion)
	}

	again := s.serve(t)
	if code := again.stop(); code != 0 {
		t.Fatalf("serve exited %d", code)
	}
	if found := again.stdout.logged(t, "renders older than this Pisati's renderer were queued to be drawn again"); len(found) != 0 {
		t.Errorf("the second start logged %v, with nothing stale", found)
	}
	if n := query(t, s.state, `SELECT count(*) FROM river_job WHERE kind = 'rerender' AND json_extract(args, '$.scope') =
		'stale'`); n != 1 {
		t.Errorf("%d stale jobs queued, want 1", n)
	}
}

// publicID returns the public ID made of 16 bytes of n, as a string.
func publicID(t *testing.T, n byte) string {
	t.Helper()
	var b [16]byte
	for i := range b {
		b[i] = n
	}
	id, err := account.NewPublicID(b)
	if err != nil {
		t.Fatal(err)
	}
	return id.String()
}

// TestUserRoleQueuesRerender: pisati user role and transfer-owner queue,
// in the change's transaction, the job that draws an account's posts
// again when its trust changes, through the jobs Client the command
// builds; a change that keeps the trust queues none.
func TestUserRoleQueuesRerender(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.mustRun(t, "migrate")
	alice := makeAccount(t, s, "alice", account.RoleOwner, account.StateActive)
	bob := makeAccount(t, s, "bob", account.RoleUser, account.StateActive)
	s.servedOnce(t)
	jobsOf := func(id any) int {
		return query(t, s.state, `SELECT count(*) FROM river_job WHERE kind = 'rerender' AND json_extract(args, '$.scope') =
			'user' AND json_extract(args, '$.id') = ?`, id)
	}

	wantSaidLogging(t, s.run(t, "user", "role", "bob", "trusted"), "The account bob now has the role trusted.\n")
	if n := jobsOf(bob.ID); n != 1 {
		t.Errorf("%d jobs for bob after user to trusted, want 1", n)
	}
	wantSaidLogging(t, s.run(t, "user", "role", "bob", "admin"), "The account bob now has the role admin.\n")
	if n := query(t, s.state, `SELECT count(*) FROM river_job WHERE kind = 'rerender'`); n != 1 {
		t.Errorf("%d jobs after trusted to admin, the same trust, want 1", n)
	}

	carol := makeAccount(t, s, "carol", account.RoleUser, account.StateActive)
	execIn(t, s.state, `UPDATE users SET enrolled_at = 1 WHERE id = ?`, carol.ID)
	s.mustRun(t, "user", "transfer-owner", "carol")
	if n := jobsOf(carol.ID); n != 1 {
		t.Errorf("%d jobs for carol, a user made the owner, want 1", n)
	}
	if n := jobsOf(alice.ID); n != 0 {
		t.Errorf("%d jobs for alice, the owner made an admin, want none", n)
	}
}
