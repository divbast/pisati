// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// TestEmptyLangIsTheBlogs: a post created or saved with no language is
// in its blog's language, whatever that is.
func TestEmptyLangIsTheBlogs(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	if _, err := w.s.DB().ExecContext(t.Context(), `UPDATE blogs SET lang = 'fr' WHERE public_id = ?`,
		alice.blog.PublicID.String()); err != nil {
		t.Fatal(err)
	}
	e := titled("Bonjour", "Le texte")
	e.Lang = ""
	made, err := w.posts.Create(t.Context(), w.sess(t, alice), alice.blog.PublicID, newKey(t), e, app.HowSave)
	if err != nil {
		t.Fatalf("Create with no language: %v", err)
	}
	read := func(what string) {
		t.Helper()
		v, err := w.posts.Get(t.Context(), w.sess(t, alice), made.ID)
		if err != nil {
			t.Fatalf("Get after %s: %v", what, err)
		}
		if v.Copy.Lang != "fr" {
			t.Errorf("after %s the post's language is %q, want the blog's, fr", what, v.Copy.Lang)
		}
	}
	read("Create")
	e.Lang, e.Text = "de", "Der Text"
	if _, err := w.posts.Save(t.Context(), w.sess(t, alice), made.ID, 1, e, app.HowSave); err != nil {
		t.Fatalf("Save in de: %v", err)
	}
	e.Lang, e.Text = "", "Le texte encore"
	if _, err := w.posts.Save(t.Context(), w.sess(t, alice), made.ID, 2, e, app.HowSave); err != nil {
		t.Fatalf("Save with no language: %v", err)
	}
	read("Save")
}
