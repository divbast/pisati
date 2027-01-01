// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
	"github.com/pisati-platform/pisati/internal/tokenizer"
)

// liveSession stores a session in the database at state that expires in
// an hour, and returns its ID's hash.
func liveSession(t *testing.T, state string) []byte {
	t.Helper()
	now := time.Now()
	return storeSession(t, state, now, now.Add(time.Hour))
}

// dataKeys returns how many data keys the keyset in the site s's
// database holds, in its one row.
func dataKeys(t *testing.T, s *site) int {
	t.Helper()
	withStore(t, s.state, func(db *store.Store) {
		if n := count(t, db, `SELECT count(*) FROM keyset`); n != 1 {
			t.Fatalf("%d keyset rows, want 1", n)
		}
	})
	return len(keyStates(t, s))
}

func TestBackupRestoreCommands(t *testing.T) {
	testtier.Slow(t)
	t.Run("no database to back up", func(t *testing.T) {
		s := newEmptySite(t)
		dest := filepath.Join(t.TempDir(), "copy.db")
		r := s.run(t, "backup", dest)
		want := "pisati: there is no database to back up at " + filepath.Join(s.state, "pisati.db") + ". Nothing was written."
		if r.code != 1 || r.line(t) != want || r.stdout != "" {
			t.Errorf("pisati backup = %d, %q, %q; want 1, %q", r.code, r.stdout, r.stderr, want)
		}
		if entries, err := os.ReadDir(s.state); err != nil || len(entries) != 0 {
			t.Errorf("the state directory holds %v (%v), want nothing", entries, err)
		}
		if _, err := os.Lstat(dest); !os.IsNotExist(err) {
			t.Errorf("backup wrote %s: %v", dest, err)
		}
	})

	t.Run("back up while serving, restore once stopped", func(t *testing.T) {
		s := newSite(t)
		v := s.serve(t)

		// Relative paths are resolved against the working directory.
		copies := t.TempDir()
		t.Chdir(copies)
		if r := s.mustRun(t, "backup", "copy.db"); r.stdout != "" || r.stderr != "" {
			t.Errorf("pisati backup wrote %q and %q, want nothing", r.stdout, r.stderr)
		}
		info, err := os.Stat(filepath.Join(copies, "copy.db"))
		if err != nil {
			t.Fatalf("the backup is not where its relative path names: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("the backup has mode %04o, want 0600", perm)
		}

		// A session made after the backup would be gone, had the restore
		// gone ahead.
		later := liveSession(t, s.state)
		r := s.run(t, "restore", "copy.db")
		if want := lockedLine(s.state); r.code != 1 || r.line(t) != want {
			t.Errorf("pisati restore while serving = %d, %q; want 1, %q", r.code, r.stderr, want)
		}
		withStore(t, s.state, func(db *store.Store) {
			if n := count(t, db, `SELECT count(*) FROM sessions WHERE id_hash = ?`, later); n != 1 {
				t.Error("the refused restore changed the database: the session made after the backup is gone")
			}
		})
		if code := v.stop(); code != 0 {
			t.Fatalf("serve exited %d", code)
		}

		// A second data key, made after the backup, is gone once it is
		// restored.
		s.mustRun(t, "keys", "rotate")
		if n := dataKeys(t, s); n != 2 {
			t.Fatalf("%d data keys after the rotation, want 2", n)
		}
		if r := s.mustRun(t, "restore", "copy.db"); r.stdout != "" || r.stderr != "" {
			t.Errorf("pisati restore wrote %q and %q, want nothing", r.stdout, r.stderr)
		}
		if n := dataKeys(t, s); n != 1 {
			t.Errorf("%d data keys after the restore, want the backup's 1", n)
		}
	})
}

func TestBackupStopped(t *testing.T) {
	testtier.Slow(t)
	// No connection can open the database while another holds this lock,
	// so the backup waits, as a slow one would, when the signal comes.
	for _, tc := range []struct {
		name string
		stop func(cancel func(), halt func())
		want string
	}{
		{
			"by a first signal", func(cancel, _ func()) { cancel() },
			"pisati: the backup stopped before it finished, because a SIGTERM or SIGINT signal arrived. " +
				"No backup was made, and nothing of it is left at %s.",
		},
		{
			// Host.Halt closes first, so Run, parked in its select while
			// the copy waits, sees the halt whatever the scheduler does.
			// Run stops the copy itself; the cancel only ends run's
			// context, as the process's exit does after a real second
			// signal.
			"by a second signal", func(cancel, halt func()) { halt(); cancel() },
			"pisati: the backup stopped at once, before it finished, because a second SIGTERM or SIGINT signal " +
				"arrived. No backup was made, and nothing of it is left at %s.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSite(t)
			s.mustRun(t, "migrate")
			release := holdReadLock(t, s.state)
			dir := t.TempDir()
			dest := filepath.Join(dir, "copy.db")
			h, stdout, stderr := s.host("backup", dest)
			halted := make(chan struct{})
			h.Halt = halted
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan int, 1)
			go func() { done <- run(ctx, h) }()
			time.Sleep(500 * time.Millisecond)
			stopping := time.Now()
			tc.stop(cancel, func() { close(halted) })
			var code int
			select {
			case code = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("pisati backup did not stop within 10 s")
			}
			took := time.Since(stopping)
			r := result{code: code, stdout: stdout.String(), stderr: stderr.String()}
			if want := fmt.Sprintf(tc.want, dest); r.code != 1 || r.line(t) != want || r.stdout != "" || took >= time.Second {
				t.Errorf("pisati backup stopped after %v = %d, %q, %q; want 1, %q, at once", took, r.code, r.stdout, r.stderr, want)
			}
			// Once the database is free again, the backup does not go on.
			release()
			settle(t)
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
				t.Errorf("the backup's directory holds %v (%v), want nothing", entries, err)
			}
		})
	}
}

// indexedWord is the word of the post indexedPost writes, found nowhere
// else.
const indexedWord = "sanderlings"

// indexedPost makes the account pat in the site s, with a public blog, pat,
// whose one post, p, is published and holds indexedWord, with its public
// search document, written as the database's triggers write it: both
// indexes hold it. The versions the indexes were made with are the
// current ones, so that a start rebuilds nothing.
func indexedPost(t *testing.T, s *site) {
	t.Helper()
	pat := makeAccount(t, s, "pat", account.RoleUser, account.StateActive)
	execIn(t, s.state, `INSERT INTO blogs (public_id, user_id, name, title, visibility, renderer_version,
		renderer_fingerprint, rendered_role, render_stamp, created_at)
		VALUES (?, ?, 'pat', 'Pat''s notes', 'public', ?, '', 'user', '', 1)`, publicID(t, 1), pat.ID, render.CurrentVersion)
	execIn(t, s.state, `INSERT INTO posts (public_id, blog_id, kind, state, slug, lang, dir, first_public_at,
		writer_date, created_at, updated_at)
		VALUES (?, (SELECT id FROM blogs WHERE name = 'pat'), 'post', 'published', 'p', 'en', 'auto', 1000, 1000, 1, 1)`,
		publicID(t, 2))
	execIn(t, s.state, `INSERT INTO revisions (post_id, number, role, title, body, font, lang, dir, saved_at, html,
		summary, display_title, tags, needs_maths, needs_code, needs_styles, signature_hidden, maths_failed,
		renderer_version, renderer_fingerprint, rendered_role, render_stamp)
		VALUES ((SELECT id FROM posts), 1, 'public', 'At dawn', 'We watched the `+indexedWord+` run.', 'serif', 'en',
		'auto', 1, '<p>We watched the `+indexedWord+` run.</p>', 'We watched the `+indexedWord+` run.', 'At dawn',
		'[]', 0, 0, 0, 0, 0, ?, '', 'user', '')`, render.CurrentVersion)
	execIn(t, s.state, `INSERT INTO search_docs (post_id, blog_id, audience, title, tags, body)
		SELECT id, blog_id, 'public', 'At dawn', '', 'We watched the `+indexedWord+` run.' FROM posts`)
	execIn(t, s.state, `UPDATE search_state SET tokenizer_version = ?, text_version = ?`, tokenizer.Fingerprint(), render.TextVersion)
}

// indexHits returns how many documents each index of the database in the
// state directory state finds for indexedWord, the words index then the
// trigram index.
func indexHits(t *testing.T, state string) (words, trigram int) {
	t.Helper()
	withStore(t, state, func(db *store.Store) {
		words = count(t, db, `SELECT count(*) FROM search_words WHERE search_words MATCH ?`, `"`+indexedWord+`"`)
		trigram = count(t, db, `SELECT count(*) FROM search_trigram WHERE search_trigram MATCH ?`, `"`+indexedWord[2:8]+`"`)
	})
	return words, trigram
}

// TestBackupCarriesTheIndexes: a database restored from a backup answers a
// search of either index with no index rebuilt: the indexes are in the
// backup, as they were, and the versions they were made with.
func TestBackupCarriesTheIndexes(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	s := newSite(t)
	s.mustRun(t, "migrate")
	indexedPost(t, s)
	copied := filepath.Join(t.TempDir(), "copy.db")
	s.mustRun(t, "backup", copied)

	// Everything of the search is gone from the database before it is
	// restored: the documents and, with them, both indexes.
	execIn(t, s.state, `DELETE FROM search_docs`)
	if words, trigram := indexHits(t, s.state); words != 0 || trigram != 0 {
		t.Fatalf("the indexes find %d and %d before the restore, want none, so the test proves nothing", words, trigram)
	}
	s.mustRun(t, "restore", copied)

	if words, trigram := indexHits(t, s.state); words != 1 || trigram != 1 {
		t.Errorf("the restored indexes find %d and %d documents, want 1 and 1", words, trigram)
	}
	if n := query(t, s.state, `SELECT count(*) FROM search_state WHERE tokenizer_version = ? AND text_version = ?`,
		tokenizer.Fingerprint(), render.TextVersion); n != 1 {
		t.Error("the restored database does not record the versions the indexes were made with")
	}
	if n := query(t, s.state, `SELECT count(*) FROM river_job WHERE kind = 'reindex'`); n != 0 {
		t.Errorf("%d reindex jobs are queued after the restore, want none: no index needed rebuilding", n)
	}
	withStore(t, s.state, func(db *store.Store) {
		for _, index := range []string{"search_words", "search_trigram"} {
			if _, err := db.DB().ExecContext(t.Context(),
				`INSERT INTO `+index+` (`+index+`, rank) VALUES ('integrity-check', 1)`); err != nil {
				t.Errorf("the integrity check of the restored %s: %v", index, err)
			}
		}
	})
}

// TestRestoreFromAnOlderTokenizerReindexes: a database restored from a
// backup whose words index another version of the tokenizer made is not
// served as it is: serve rebuilds the index as it starts, before the first
// request, and records the current version, so that a search finds the
// post.
func TestRestoreFromAnOlderTokenizerReindexes(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.mustRun(t, "migrate")
	indexedPost(t, s)
	// An index made by another tokenizer cuts words as this one does not:
	// here, it finds nothing, and the database says it is version 0.
	execIn(t, s.state, `INSERT INTO search_words (search_words) VALUES ('delete-all')`)
	execIn(t, s.state, `UPDATE search_state SET tokenizer_version = 0`)
	copied := filepath.Join(t.TempDir(), "copy.db")
	s.mustRun(t, "backup", copied)
	// A session made after the backup is gone once it is restored.
	later := liveSession(t, s.state)
	s.mustRun(t, "restore", copied)

	if n := query(t, s.state, `SELECT count(*) FROM sessions WHERE id_hash = ?`, later); n != 0 {
		t.Fatal("the restore did not put the backup's database back")
	}
	if n := query(t, s.state, `SELECT count(*) FROM search_state WHERE tokenizer_version = 0`); n != 1 {
		t.Fatal("the restored database does not say its words index is from an older tokenizer")
	}
	if words, _ := indexHits(t, s.state); words != 0 {
		t.Fatalf("the restored words index finds %d documents before serve starts, want none, so the test proves nothing", words)
	}

	v := s.serve(t)
	// serve answered /healthz, so it has finished its start: the index is
	// rebuilt and its version recorded, before the first request.
	if n := query(t, s.state, `SELECT count(*) FROM search_state WHERE tokenizer_version = ?`, tokenizer.Fingerprint()); n != 1 {
		t.Errorf("the words index is not recorded as the tokenizer %d's once serve is up", tokenizer.Fingerprint())
	}
	if words, _ := indexHits(t, s.state); words != 1 {
		t.Errorf("the words index finds %d documents once serve is up, want 1", words)
	}
	target := fmt.Sprintf("http://localhost:%d/pat/search?%s", s.public, url.Values{"q": {indexedWord}}.Encode())
	status, body := get(t, "GET", target)
	if status != 200 || !strings.Contains(body, `href="/pat/p"`) {
		t.Errorf("the blog's search for %q = %d, want 200 with a link to the post /pat/p:\n%s", indexedWord, status, body)
	}
	if code := v.stop(); code != 0 {
		t.Errorf("serve exited %d", code)
	}
	if found := v.stdout.logged(t, "the words search index was made by another version of Pisati and was rebuilt"); len(found) != 1 {
		t.Errorf("serve logged %d rebuilds of the words index, want 1", len(found))
	}
}

// TestBackupAndRestoreKeepKeys: a database restored from a backup holds the
// actor's key as the backup had it, and it signs with the main key that
// sealed it, for the public key it always had; a key made after the backup
// is gone, and a main key that is not the backup's opens nothing.
func TestBackupAndRestoreKeepKeys(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	dir := t.TempDir()
	keyFile := writeKeyFile(t, dir, "main.key")
	s.env["PISATI_KEYS_MAIN_KEY_FILE"] = keyFile
	if code := s.serve(t).stop(); code != 0 {
		t.Fatalf("serve exited %d", code)
	}
	made, sealed := siteKeyOf(t, s, keyFile)
	wantPEM := made.PEM
	copyPath := filepath.Join(dir, "copy.db")
	s.mustRun(t, "backup", copyPath)

	// What the database holds after the backup: the key made again.
	execIn(t, s.state, `UPDATE local_actors SET public_key = NULL, private_key = NULL WHERE public_id = 'site'`)
	again, _ := siteKeyOf(t, s, keyFile)
	if again.PEM == wantPEM {
		t.Fatal("a second key has the first one's public half, so the test proves nothing")
	}

	s.mustRun(t, "restore", copyPath)
	restored, afterRestore := siteKeyOf(t, s, keyFile)
	mustSignAs(t, "the restored database", restored, wantPEM)
	if !bytes.Equal(afterRestore, sealed) {
		t.Error("the restored actor's sealed key is not the backup's")
	}

	m, err := crypto.LoadMainKey(t.Context(), config.FromFile{Path: writeKeyFile(t, dir, "other.key")}, nil, nil,
		slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("LoadMainKey: %v", err)
	}
	withStore(t, s.state, func(db *store.Store) {
		if _, err := crypto.OpenKeyring(t.Context(), db, m, app.SealedFields()...); err == nil {
			t.Error("a main key that is not the backup's opens the restored keyring")
		}
	})
}
