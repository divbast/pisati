// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package store_test

import (
	"testing"

	"github.com/pisati-platform/pisati/internal/testtier"
)

func TestAppsSchema(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	if err := insertUser(t, s, 1, "alice", "user"); err != nil {
		t.Fatal(err)
	}
	mustInsert(t, s, "blogs", blogRow(1, 1, "notes"))
	mustInsert(t, s, "posts", postRow(1, 1, "first"))
	exec(t, s, `INSERT INTO api_tokens (id, public_id, user_id, name, digest, may_read, may_create, may_update, may_delete,
 all_blogs, created_at, expires_at) VALUES (1,'a',1,'first',zeroblob(32),1,0,0,0,0,1,2)`)
	exec(t, s, `INSERT INTO api_token_blogs VALUES (1,1)`)
	exec(t, s, `INSERT INTO security_events (user_id,seq,prev_mac,mac,kind,actor,at)
 VALUES (1,1,zeroblob(32),randomblob(32),'account-created','account',1)`)
	if countRows(t, s, `SELECT count(*) FROM users WHERE id=1 AND editor='pad'`) != 1 {
		t.Fatal("a new account does not start with the pad")
	}
	if countRows(t, s, `SELECT count(*) FROM posts WHERE id=1 AND rich=0`) != 1 {
		t.Fatal("a new post is marked as written in the rich editor")
	}
	refusedBy(t, s, `UPDATE users SET editor='other'`, `UPDATE posts SET rich=2`)
	if countRows(t, s, `SELECT count(*) FROM api_token_blogs tb JOIN api_tokens t ON t.id=tb.token_id
 WHERE t.public_id='a' AND tb.blog_id=1 AND t.may_draft=0 AND t.app_client_id IS NULL AND t.app_name IS NULL`) != 1 {
		t.Fatal("the limited token is not as it was made")
	}
	exec(t, s, `UPDATE api_tokens SET may_read=0, may_draft=1`)
	refusedBy(t, s, `UPDATE api_tokens SET may_draft=0`, `UPDATE api_tokens SET app_name='only'`)
	for _, kind := range []string{"app-approved", "app-signed-in", "token-code-reused"} {
		exec(t, s, `INSERT INTO security_events (user_id,seq,prev_mac,mac,kind,actor,at)
 SELECT 1,max(seq)+1,zeroblob(32),randomblob(32),?,'account',2 FROM security_events`, kind)
	}
	addCode := func() {
		exec(t, s, `INSERT INTO app_codes (digest,user_id,blog_id,client_id,client_name,redirect_uri,challenge,
 may_read,may_create,may_update,may_delete,may_draft,profile,created_at,expires_at)
 VALUES (zeroblob(32),1,1,'id','name','redirect','challenge',0,0,0,0,0,1,1,2)`)
	}
	addCode()
	exec(t, s, `UPDATE app_codes SET token_id=1`)
	exec(t, s, `DELETE FROM api_tokens WHERE id=1`)
	if countRows(t, s, `SELECT count(*) FROM app_codes WHERE token_id IS NULL`) != 1 {
		t.Fatal("token deletion lost the code")
	}
	exec(t, s, `DELETE FROM blogs WHERE id=1`)
	if countRows(t, s, `SELECT count(*) FROM app_codes`) != 0 {
		t.Fatal("blog deletion kept the code")
	}
	if err := insertUser(t, s, 2, "bob", "user"); err != nil {
		t.Fatal(err)
	}
	mustInsert(t, s, "blogs", blogRow(1, 2, "more"))
	addCode()
	exec(t, s, `DELETE FROM users WHERE id=1`)
	if countRows(t, s, `SELECT count(*) FROM app_codes`) != 0 {
		t.Fatal("account deletion kept the code")
	}
}
