// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package crypto_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/riverqueue/river/rivertype"

	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
)

func TestRewrap(t *testing.T) {
	testtier.Slow(t)
	s := newStore(t)
	old, oldKey := newMainKeyBytes(t)
	next, nextKey := newMainKeyBytes(t)
	k := openKeyring(t, s, old)
	first := seal(t, k, "first", "assoc")
	if err := crypto.Rotate(t.Context(), s, k, newJobs(t, s, k)); err != nil {
		t.Fatal(err)
	}
	second := seal(t, k, "second", "assoc")
	before, listed := keysetRow(t, s), keyList(t, s, oldKey)

	t.Run("refuses a main key that does not unwrap the keys", func(t *testing.T) {
		if err := crypto.Rewrap(t.Context(), s, newMainKey(t), next); !errors.Is(err, crypto.ErrMainKeyMismatch) {
			t.Fatalf("Rewrap from another main key: %v, want ErrMainKeyMismatch", err)
		}
		wantRow(t, s, before, "a refused Rewrap")
	})

	t.Run("refuses what it cannot use", func(t *testing.T) {
		var zero crypto.MainKey
		for _, c := range []struct {
			name     string
			s        *store.Store
			from, to crypto.MainKey
		}{
			{"no store", nil, old, next},
			{"the zero old main key", s, zero, next},
			{"the zero new main key", s, old, zero},
		} {
			if err := crypto.Rewrap(t.Context(), c.s, c.from, c.to); !errors.Is(err, crypto.ErrInvalid) {
				t.Errorf("%s: %v, want ErrInvalid", c.name, err)
			}
		}
		wantRow(t, s, before, "a refused Rewrap")
	})

	if err := crypto.Rewrap(t.Context(), s, old, next); err != nil {
		t.Fatalf("Rewrap: %v", err)
	}
	if n := keysetRows(t, s); n != 1 {
		t.Fatalf("%d keyset rows after Rewrap, want 1", n)
	}
	if bytes.Equal(keysetRow(t, s), before) {
		t.Error("Rewrap left the keyset encrypted as it was")
	}
	if after := keyList(t, s, nextKey); !slices.Equal(after.keys, listed.keys) || after.primary != listed.primary {
		t.Errorf("Rewrap changed the keys beyond their encryption: %+v, was %+v", after, listed)
	}
	if _, err := crypto.OpenKeyring(t.Context(), s, old); !errors.Is(err, crypto.ErrMainKeyMismatch) {
		t.Errorf("OpenKeyring with the old main key after Rewrap: %v, want ErrMainKeyMismatch", err)
	}
	reopened := openKeyring(t, s, next)
	wantOpens(t, reopened, first, "assoc", "first")
	wantOpens(t, reopened, second, "assoc", "second")
	if keyIDOf(seal(t, reopened, "third", "")) != listed.primary {
		t.Error("after Rewrap the primary data key is not the one it was")
	}
}

func TestRewrapBeforeAnyKeyring(t *testing.T) {
	testtier.Slow(t)
	// A database no keyring has opened holds no keyset: there is nothing
	// to encrypt, and the first keyring makes it under the new main key.
	s := newStore(t)
	old, next := newMainKey(t), newMainKey(t)
	if err := crypto.Rewrap(t.Context(), s, old, next); err != nil {
		t.Fatalf("Rewrap of a database with no keyset: %v", err)
	}
	if n := keysetRows(t, s); n != 0 {
		t.Fatalf("Rewrap of a database with no keyset made %d rows", n)
	}
	openKeyring(t, s, next)
	if _, err := crypto.OpenKeyring(t.Context(), s, old); !errors.Is(err, crypto.ErrMainKeyMismatch) {
		t.Errorf("OpenKeyring with the old main key: %v, want ErrMainKeyMismatch", err)
	}
}

func TestRotateSwitchesOnlyAfterCommit(t *testing.T) {
	s := newStore(t)
	m, key := newMainKeyBytes(t)
	k := openKeyring(t, s, m)
	// A trigger on the job Rotate enqueues adds a row that breaks a
	// deferred foreign key, which SQLite checks only at the commit: the
	// commit fails, after everything else Rotate does has succeeded.
	exec(t, s,
		`CREATE TABLE guard_parent (id INTEGER PRIMARY KEY) STRICT`,
		`CREATE TABLE guard (parent INTEGER REFERENCES guard_parent (id) DEFERRABLE INITIALLY DEFERRED) STRICT`,
		`CREATE TRIGGER guard_jobs AFTER INSERT ON river_job BEGIN INSERT INTO guard (parent) VALUES (1); END`)
	before, first := keysetRow(t, s), keyList(t, s, key).primary

	if err := crypto.Rotate(t.Context(), s, k, newJobs(t, s, k)); err == nil {
		t.Fatal("Rotate committed despite the guard")
	}
	wantRow(t, s, before, "a Rotate that did not commit")
	if j := jobRows(t, s); len(j) != 0 {
		t.Fatalf("a Rotate that did not commit left %d jobs", len(j))
	}
	sealed := seal(t, k, "value", "assoc")
	if id := keyIDOf(sealed); id != first {
		t.Fatalf("after a Rotate that did not commit, Seal uses key %d, want %d: the keyring switched before the commit", id, first)
	}
	wantOpens(t, openKeyring(t, s, m), sealed, "assoc", "value")

	exec(t, s, `DROP TRIGGER guard_jobs`)
	if err := crypto.Rotate(t.Context(), s, k, newJobs(t, s, k)); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	l := keyList(t, s, key)
	wantKeys(t, l, 2)
	if l.keys[0].id != first {
		t.Errorf("the keyset's first key is %d, want the one before the rotation, %d", l.keys[0].id, first)
	}
	if id := keyIDOf(seal(t, k, "value", "assoc")); id != l.primary {
		t.Errorf("after Rotate, Seal uses key %d, want the new one, %d", id, l.primary)
	}
	wantOpens(t, k, sealed, "assoc", "value")
}

func TestRotateRefusesWhatItCannotUse(t *testing.T) {
	testtier.Slow(t)
	s := newStore(t)
	m, key := newMainKeyBytes(t)
	k := openKeyring(t, s, m)
	before, first := keysetRow(t, s), keyList(t, s, key).primary
	j := newJobs(t, s, k)
	for _, c := range []struct {
		name string
		s    *store.Store
		k    *crypto.Keyring
		j    *jobs.Client
		want error
	}{
		{"no keyring", s, nil, j, crypto.ErrInvalid},
		{"the zero keyring", s, new(crypto.Keyring), j, crypto.ErrInvalid},
		{"another store", newStore(t), k, j, crypto.ErrInvalid},
		{"no jobs client", s, k, nil, crypto.ErrInvalid},
	} {
		if err := crypto.Rotate(t.Context(), c.s, c.k, c.j); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	wantRow(t, s, before, "a refused Rotate")
	if q := jobRows(t, s); len(q) != 0 {
		t.Errorf("a refused Rotate queued %+v", q)
	}

	// A keyring whose main key the database's keyset is no longer
	// encrypted by would encrypt it so that nothing could open it.
	if err := crypto.Rewrap(t.Context(), s, m, newMainKey(t)); err != nil {
		t.Fatal(err)
	}
	rewrapped := keysetRow(t, s)
	if err := crypto.Rotate(t.Context(), s, k, newJobs(t, s, k)); !errors.Is(err, crypto.ErrMainKeyMismatch) {
		t.Errorf("Rotate after Rewrap, on the keyring opened before: %v, want ErrMainKeyMismatch", err)
	}
	wantRow(t, s, rewrapped, "a refused Rotate")
	if id := keyIDOf(seal(t, k, "value", "")); id != first {
		t.Errorf("after a refused Rotate, Seal uses key %d, want %d", id, first)
	}

	// The row gone, there is no keyset to add a key to, and opening the
	// keyring again would make a new one: the database is damaged.
	exec(t, s, `DELETE FROM keyset`)
	err := crypto.Rotate(t.Context(), s, k, newJobs(t, s, k))
	wantDamaged(t, "Rotate with no keyset row", err)
	if strings.Contains(err.Error(), "Open the keyring again") {
		t.Errorf("Rotate with no keyset row: %q; opening the keyring again would make a new keyset", err)
	}
	if n := keysetRows(t, s); n != 0 {
		t.Errorf("a refused Rotate made %d keyset rows", n)
	}
}

func TestRotateKeepsEveryKey(t *testing.T) {
	testtier.Slow(t)
	s := newStore(t)
	m, key := newMainKeyBytes(t)
	k := openKeyring(t, s, m)
	var sealed [][]byte
	for range 2 {
		sealed = append(sealed, seal(t, k, "value", "assoc"))
		if err := crypto.Rotate(t.Context(), s, k, newJobs(t, s, k)); err != nil {
			t.Fatal(err)
		}
	}
	sealed = append(sealed, seal(t, k, "value", "assoc"))

	l := keyList(t, s, key)
	wantKeys(t, l, 3)
	for i, v := range sealed {
		if id := keyIDOf(v); id != l.keys[i].id {
			t.Errorf("value %d is sealed under key %d, want key %d of the keyset, %d", i, id, i, l.keys[i].id)
		}
		wantOpens(t, k, v, "assoc", "value")
		wantOpens(t, openKeyring(t, s, m), v, "assoc", "value")
	}
}

// secrets is the test table whose fields the tests register.
const secrets = `CREATE TABLE secrets (id INTEGER PRIMARY KEY, value BLOB, note BLOB) STRICT`

// insertSecret stores value and note, each sealed with k for its field
// and row unless nil, as row id of secrets.
func insertSecret(t *testing.T, s *store.Store, k *crypto.Keyring, id int64, value, note []byte) {
	t.Helper()
	var sealed [2][]byte
	for i, c := range []struct {
		f     crypto.Field
		plain []byte
	}{{valueField(), value}, {noteField(), note}} {
		if c.plain == nil {
			continue
		}
		var err error
		if sealed[i], err = k.Seal(c.plain, c.f.Assoc(id)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DB().ExecContext(t.Context(), `INSERT INTO secrets (id, value, note) VALUES (?, ?, ?)`,
		id, sealed[0], sealed[1]); err != nil {
		t.Fatal(err)
	}
}

func valueField() crypto.Field {
	return crypto.Field{Table: "secrets", IDColumn: "id", Column: "value"}
}

func noteField() crypto.Field { return crypto.Field{Table: "secrets", IDColumn: "id", Column: "note"} }

// secretRow is one row of secrets, as stored.
type secretRow struct {
	id          int64
	value, note []byte
}

// secretRows returns every row of secrets, in the order of their IDs.
func secretRows(t *testing.T, s *store.Store) []secretRow {
	t.Helper()
	rows, err := s.DB().QueryContext(t.Context(), `SELECT id, value, note FROM secrets ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var all []secretRow
	for rows.Next() {
		var r secretRow
		if err := rows.Scan(&r.id, &r.value, &r.note); err != nil {
			t.Fatal(errors.Join(err, rows.Close()))
		}
		all = append(all, r)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	return all
}

// plainValue and plainNote are what the tests seal in row id; every third
// row has no note.
func plainValue(id int64) []byte { return fmt.Appendf(nil, "value %d", id) }

func plainNote(id int64) []byte {
	if id%3 == 0 {
		return nil
	}
	return fmt.Appendf(nil, "note %d", id)
}

func TestRotateReencryptsRegisteredFields(t *testing.T) {
	testtier.Slow(t)
	s := newStore(t)
	exec(t, s, secrets)
	m, key := newMainKeyBytes(t)
	k := openKeyring(t, s, m)
	re, err := crypto.NewReencrypter(k, valueField(), noteField())
	if err != nil {
		t.Fatalf("NewReencrypter: %v", err)
	}
	// More than two batches of 100.
	const rows = 250
	for id := int64(1); id <= rows; id++ {
		insertSecret(t, s, k, id, plainValue(id), plainNote(id))
	}

	var newest uint32
	var fresh secretRow
	// Rotate too runs in the bubble: River queues the job at the clock it
	// is given, which the bubble starts in 2000, and runs it once that
	// clock reaches the time it was queued at.
	synctest.Test(t, func(t *testing.T) {
		if err := crypto.Rotate(t.Context(), s, k, newJobs(t, s, k)); err != nil {
			t.Fatalf("Rotate: %v", err)
		}
		newest = keyList(t, s, key).primary
		queued := jobRows(t, s)
		if len(queued) != 1 || queued[0].kind != "crypto.reencrypt" || queued[0].state != "available" {
			t.Fatalf("jobs %+v, want one crypto.reencrypt job, available", queued)
		}
		if want := fmt.Sprintf(`{"key_id":%d}`, newest); queued[0].args != want {
			t.Errorf("the job's arguments are %s, want the new key's ID, %s", queued[0].args, want)
		}
		// Rows written after the rotation are sealed under the new key from
		// the start, and the job leaves them as they are.
		insertSecret(t, s, k, rows+1, plainValue(rows+1), plainNote(rows+1))
		fresh = secretRows(t, s)[rows]

		log, rec := newLogger()
		c := jobsClient(t, s, re, log)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- c.Run(ctx) }()
		time.Sleep(jobs.DefaultOptions().Poll)
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
		for _, r := range rec.all() {
			if r.level >= slog.LevelWarn {
				t.Errorf("the jobs logged %s %q %v", r.level, r.msg, r.attrs)
			}
		}
	})

	ran := jobRows(t, s)
	if len(ran) != 1 || ran[0].state != "completed" || ran[0].attempt != 1 {
		t.Fatalf("jobs %+v, want the one completed at its first attempt", ran)
	}
	stored := secretRows(t, s)
	if len(stored) != rows+1 {
		t.Fatalf("%d rows, want %d", len(stored), rows+1)
	}
	for _, r := range stored {
		for _, c := range []struct {
			f             crypto.Field
			sealed, plain []byte
		}{{valueField(), r.value, plainValue(r.id)}, {noteField(), r.note, plainNote(r.id)}} {
			if c.plain == nil {
				if c.sealed != nil {
					t.Errorf("row %d %s: an empty field was given a value", r.id, c.f.Column)
				}
				continue
			}
			if id := keyIDOf(c.sealed); id != newest {
				t.Errorf("row %d %s: sealed under key %d, want %d", r.id, c.f.Column, id, newest)
			}
			// Re-sealed for the field and row it lives in.
			wantOpens(t, k, c.sealed, string(c.f.Assoc(r.id)), string(c.plain))
		}
	}
	if last := stored[rows]; !bytes.Equal(last.value, fresh.value) || !bytes.Equal(last.note, fresh.note) {
		t.Error("the job re-sealed a value already under the current key")
	}

	// Run again, it finds nothing to do: idempotent.
	if err := re.Work(t.Context(), queuedJob(t, s)); err != nil {
		t.Fatalf("Work again: %v", err)
	}
	again := secretRows(t, s)
	for i := range again {
		if !bytes.Equal(again[i].value, stored[i].value) || !bytes.Equal(again[i].note, stored[i].note) {
			t.Fatalf("running the job again changed row %d", again[i].id)
		}
	}
}

func TestReencryptArgs(t *testing.T) {
	a := crypto.ReencryptArgs{KeyID: 3_000_000_001}
	if kind := a.Kind(); kind != "crypto.reencrypt" {
		t.Errorf("the kind is %q, want crypto.reencrypt", kind)
	}
	// Queued once by the key's ID: Rotate counts a second job for one key
	// as a bug.
	if opts := a.InsertOpts(); !opts.UniqueOpts.ByArgs {
		t.Errorf("InsertOpts = %+v, want a job unique by its arguments", opts)
	}
	b, err := json.Marshal(a)
	if err != nil || string(b) != `{"key_id":3000000001}` {
		t.Errorf("the arguments as JSON = %s, %v; want {\"key_id\":3000000001}", b, err)
	}
	var back crypto.ReencryptArgs
	if err := json.Unmarshal(b, &back); err != nil || back != a {
		t.Errorf("the JSON read back = %+v, %v; want %+v", back, err, a)
	}
}

func TestReencryptLeavesWhatItCannotOpen(t *testing.T) {
	s := newStore(t)
	exec(t, s, secrets)
	m, key := newMainKeyBytes(t)
	k := openKeyring(t, s, m)
	re, err := crypto.NewReencrypter(k, valueField())
	if err != nil {
		t.Fatal(err)
	}
	for id := int64(1); id <= 5; id++ {
		insertSecret(t, s, k, id, plainValue(id), nil)
	}
	// The cursor starts before the first row, whatever its ID.
	insertSecret(t, s, k, math.MinInt64, plainValue(0), nil)
	// Row 2 holds a value sealed for another row; row 4, no sealed value.
	moved, err := k.Seal(plainValue(2), valueField().Assoc(99))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().ExecContext(t.Context(), `UPDATE secrets SET value = ? WHERE id = 2`, moved); err != nil {
		t.Fatal(err)
	}
	exec(t, s, `UPDATE secrets SET value = x'0102' WHERE id = 4`)
	if err := crypto.Rotate(t.Context(), s, k, newJobs(t, s, k)); err != nil {
		t.Fatal(err)
	}
	newest := keyList(t, s, key).primary

	err = re.Work(t.Context(), queuedJob(t, s))
	if err == nil {
		t.Fatal("Work with two values it cannot open: no error")
	}
	if _, cancelled := errors.AsType[*rivertype.JobCancelError](err); cancelled {
		t.Errorf("Work: %v, which cancels the job; the job should be tried again", err)
	}
	if msg := err.Error(); !strings.Contains(msg, "secrets.value") || !strings.Contains(msg, "2") {
		t.Errorf("Work: %q; want it to name the field and how many values it left", msg)
	}
	for _, r := range secretRows(t, s) {
		switch r.id {
		case 2:
			if !bytes.Equal(r.value, moved) {
				t.Error("row 2 changed")
			}
		case 4:
			if !bytes.Equal(r.value, []byte{1, 2}) {
				t.Error("row 4 changed")
			}
		default:
			if r.id == math.MinInt64 {
				wantOpens(t, k, r.value, string(valueField().Assoc(r.id)), string(plainValue(0)))
			}
			if keyIDOf(r.value) != newest {
				t.Errorf("row %d: sealed under key %d, want %d: the rows it can open are re-sealed all the same", r.id,
					keyIDOf(r.value), newest)
			}
			if r.id != math.MinInt64 {
				wantOpens(t, k, r.value, string(valueField().Assoc(r.id)), string(plainValue(r.id)))
			}
		}
	}

	t.Run("a key the keyring does not hold", func(t *testing.T) {
		unheld := unheldKeyID(keyList(t, s, key))
		err := re.Work(t.Context(), reencryptJob(unheld))
		if err == nil {
			t.Fatalf("Work for key %d: no error", unheld)
		}
		if _, cancelled := errors.AsType[*rivertype.JobCancelError](err); cancelled {
			t.Errorf("Work for key %d: %v, which cancels the job; a restart would know the key", unheld, err)
		}
	})
	t.Run("a Reencrypter NewReencrypter did not make", func(t *testing.T) {
		for _, r := range []*crypto.Reencrypter{nil, new(crypto.Reencrypter)} {
			// A bug, which trying again would only repeat.
			if _, cancelled := errors.AsType[*rivertype.JobCancelError](r.Work(t.Context(), reencryptJob(newest))); !cancelled {
				t.Errorf("Work of %#v: want an error that cancels the job", r)
			}
		}
		if _, cancelled := errors.AsType[*rivertype.JobCancelError](re.Work(t.Context(), nil)); !cancelled {
			t.Error("Work of no job: want an error that cancels it")
		}
	})
}

func TestReencrypterRegistersFields(t *testing.T) {
	testtier.Slow(t)
	s := newStore(t)
	k := openKeyring(t, s, newMainKey(t))
	good := crypto.Field{Table: "_t1", IDColumn: "id", Column: "a_b"}
	if _, err := crypto.NewReencrypter(k, good); err != nil {
		t.Errorf("NewReencrypter(%+v): %v", good, err)
	}
	if _, err := crypto.NewReencrypter(k); err != nil {
		t.Errorf("NewReencrypter with no fields, as stage 0 has: %v", err)
	}
	for _, bad := range []string{"", "Users", "1st", "a-b", "a b", `a"b`, "a.b", "ä", "a;b"} {
		for _, f := range []crypto.Field{
			{Table: bad, IDColumn: "id", Column: "value"},
			{Table: "secrets", IDColumn: bad, Column: "value"},
			{Table: "secrets", IDColumn: "id", Column: bad},
		} {
			if _, err := crypto.NewReencrypter(k, f); !errors.Is(err, crypto.ErrInvalid) ||
				!strings.HasPrefix(err.Error(), "crypto.NewReencrypter was given a Field whose ") {
				t.Errorf("NewReencrypter(%+v): %v, want ErrInvalid, naming NewReencrypter", f, err)
			}
			// OpenKeyring takes the same fields, by the same rule.
			if _, err := crypto.OpenKeyring(t.Context(), s, newMainKey(t), f); !errors.Is(err, crypto.ErrInvalid) ||
				!strings.HasPrefix(err.Error(), "crypto.OpenKeyring was given a Field whose ") {
				t.Errorf("OpenKeyring(%+v): %v, want ErrInvalid, naming OpenKeyring", f, err)
			}
		}
	}
	if _, err := crypto.NewReencrypter(k, valueField(), noteField(), valueField()); !errors.Is(err, crypto.ErrInvalid) {
		t.Errorf("NewReencrypter with a field twice: %v, want ErrInvalid", err)
	}
	for _, k := range []*crypto.Keyring{nil, new(crypto.Keyring)} {
		if _, err := crypto.NewReencrypter(k, valueField()); !errors.Is(err, crypto.ErrInvalid) {
			t.Errorf("NewReencrypter(%v): %v, want ErrInvalid", k, err)
		}
	}
}

func TestFieldAssoc(t *testing.T) {
	f := valueField()
	seen := map[string]string{}
	for _, c := range []struct {
		name string
		f    crypto.Field
		id   int64
	}{
		{"the field", f, 1},
		{"another row", f, 2},
		{"row 11", f, 11},
		{"a negative row", f, -1},
		{"another column", crypto.Field{Table: "secrets", IDColumn: "id", Column: "note"}, 1},
		{"another table", crypto.Field{Table: "others", IDColumn: "id", Column: "value"}, 1},
		{"the names split elsewhere", crypto.Field{Table: "secretsv", IDColumn: "id", Column: "alue"}, 1},
		{"the names split elsewhere again", crypto.Field{Table: "secrets_", IDColumn: "id", Column: "value"}, 1},
		{"a column whose name runs into the row ID", crypto.Field{Table: "secrets", IDColumn: "id", Column: "value1"}, 1},
	} {
		a := string(c.f.Assoc(c.id))
		if other, ok := seen[a]; ok {
			t.Errorf("%s and %s share associated data %q", c.name, other, a)
		}
		seen[a] = c.name
	}
	// The ID column names how a row is found, not where the value lives.
	if !bytes.Equal(f.Assoc(1), crypto.Field{Table: "secrets", IDColumn: "rowid", Column: "value"}.Assoc(1)) {
		t.Error("the ID column changes the associated data")
	}
	a := f.Assoc(1)
	a[0] ^= 0xff
	if bytes.Equal(a, f.Assoc(1)) {
		t.Error("Assoc returns a buffer it keeps")
	}
}

func TestOneCurrentKey(t *testing.T) {
	testtier.Slow(t)
	s := newStore(t)
	m, key := newMainKeyBytes(t)
	// Two keyrings on one database, as two processes would have: the
	// second's current key is no longer the database's once the first
	// rotates.
	first, second := openKeyring(t, s, m), openKeyring(t, s, m)
	if err := crypto.Rotate(t.Context(), s, first, newJobs(t, s, first)); err != nil {
		t.Fatalf("Rotate the first keyring: %v", err)
	}
	before, listed := keysetRow(t, s), keyList(t, s, key)
	if err := crypto.Rotate(t.Context(), s, second, newJobs(t, s, second)); err == nil {
		t.Fatal("Rotate of a keyring whose primary key is no longer the keyset's: no error")
	}
	wantRow(t, s, before, "the refused Rotate")
	wantKeys(t, listed, 2)
	if id := keyIDOf(seal(t, first, "value", "")); id != listed.primary {
		t.Errorf("the first keyring seals under key %d, want the primary, %d", id, listed.primary)
	}
}

func TestOneKeysetRow(t *testing.T) {
	s := newStore(t)
	openKeyring(t, s, newMainKey(t))
	row := keysetRow(t, s)
	// The schema holds it, whatever writes to the table.
	_, err := s.DB().ExecContext(t.Context(), `INSERT INTO keyset (id, encrypted) VALUES (2, ?)`, row)
	if err == nil || !strings.Contains(err.Error(), "CHECK constraint failed") {
		t.Errorf("a second keyset row: %v, want the schema's CHECK (id = 1) to refuse it", err)
	}
	if n := keysetRows(t, s); n != 1 {
		t.Errorf("%d keyset rows, want 1", n)
	}
}

func TestReencryptCommitsEachBatch(t *testing.T) {
	testtier.Slow(t)
	s := newStore(t)
	exec(t, s, secrets)
	m, key := newMainKeyBytes(t)
	k := openKeyring(t, s, m)
	re, err := crypto.NewReencrypter(k, valueField())
	if err != nil {
		t.Fatal(err)
	}
	const rows = 250
	for id := int64(1); id <= rows; id++ {
		insertSecret(t, s, k, id, plainValue(id), nil)
	}
	old := keyList(t, s, key).primary
	if err := crypto.Rotate(t.Context(), s, k, newJobs(t, s, k)); err != nil {
		t.Fatal(err)
	}
	newest := keyList(t, s, key).primary
	job := queuedJob(t, s)

	// Stopped in its second batch, the job keeps the first.
	exec(t, s, `CREATE TRIGGER stop_at_150 BEFORE UPDATE ON secrets WHEN NEW.id = 150
		BEGIN SELECT RAISE(ABORT, 'stopped at row 150'); END`)
	if err := re.Work(t.Context(), job); err == nil {
		t.Fatal("Work stopped at row 150: no error")
	}
	for _, r := range secretRows(t, s) {
		want := old
		if r.id <= 100 {
			want = newest
		}
		if got := keyIDOf(r.value); got != want {
			t.Errorf("row %d under key %d after the stop, want %d: each batch of 100 commits on its own", r.id, got, want)
		}
		wantOpens(t, k, r.value, string(valueField().Assoc(r.id)), string(plainValue(r.id)))
	}

	// Run again, it takes up where it stopped.
	exec(t, s, `DROP TRIGGER stop_at_150`)
	if err := re.Work(t.Context(), job); err != nil {
		t.Fatalf("Work again: %v", err)
	}
	for _, r := range secretRows(t, s) {
		if got := keyIDOf(r.value); got != newest {
			t.Errorf("row %d under key %d, want %d", r.id, got, newest)
		}
		wantOpens(t, k, r.value, string(valueField().Assoc(r.id)), string(plainValue(r.id)))
	}
}

func TestReencryptRefusesAnIDColumnThatIsNotUnique(t *testing.T) {
	testtier.Slow(t)
	s := newStore(t)
	exec(t, s, `CREATE TABLE dupes (rid INTEGER, value BLOB) STRICT`)
	f := crypto.Field{Table: "dupes", IDColumn: "rid", Column: "value"}
	k := openKeyring(t, s, newMainKey(t))
	re, err := crypto.NewReencrypter(k, f)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		id    int64
		value string
	}{{1, "one"}, {1, "another one"}, {2, "two"}} {
		if _, err := s.DB().ExecContext(t.Context(), `INSERT INTO dupes (rid, value) VALUES (?, ?)`,
			row.id, seal(t, k, row.value, string(f.Assoc(row.id)))); err != nil {
			t.Fatal(err)
		}
	}
	if err := crypto.Rotate(t.Context(), s, k, newJobs(t, s, k)); err != nil {
		t.Fatal(err)
	}
	before := dupeValues(t, s)

	// Re-sealing row 1 would write both rows of ID 1, the one value over
	// the other.
	err = re.Work(t.Context(), queuedJob(t, s))
	if err == nil || !strings.Contains(err.Error(), "unique") {
		t.Fatalf("Work with an ID column that is not unique: %v; want an error saying it must be unique", err)
	}
	if after := dupeValues(t, s); !slices.EqualFunc(before, after, bytes.Equal) {
		t.Error("Work changed rows of an ID column that is not unique")
	}
}

// dupeValues returns the values of the dupes table, in the order of its
// rows.
func dupeValues(t *testing.T, s *store.Store) [][]byte {
	t.Helper()
	rows, err := s.DB().QueryContext(t.Context(), `SELECT value FROM dupes ORDER BY rowid`)
	if err != nil {
		t.Fatal(err)
	}
	var all [][]byte
	for rows.Next() {
		var v []byte
		if err := rows.Scan(&v); err != nil {
			t.Fatal(errors.Join(err, rows.Close()))
		}
		all = append(all, v)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	return all
}
