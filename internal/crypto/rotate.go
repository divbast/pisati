// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package crypto

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"github.com/riverqueue/river"
	"github.com/tink-crypto/tink-go/v2/keyset"

	"github.com/pisati-platform/pisati/internal/explain"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

const (
	// reencryptKind is the kind of job Rotate queues, and a Reencrypter
	// runs.
	reencryptKind = "crypto.reencrypt"
	// reencryptBatch is how many values one transaction of the job
	// re-seals at most, so that the job holds the write lock only
	// briefly at a time, however many values it has to re-seal.
	reencryptBatch = 100
)

// Rewrap encrypts the database s's keyset under to in place of from, in
// one IMMEDIATE transaction: once it returns nil, only to opens the
// database's keyring. It returns an error wrapping ErrMainKeyMismatch,
// changing nothing, unless from decrypts the keyset. A database no
// keyring has opened holds no keyset, and Rewrap leaves it as it is: the
// first OpenKeyring makes its keyset under the main key it is given. A
// nil or unopened s, or the zero MainKey for either, is refused with an
// error wrapping ErrInvalid. The nonce of the new encryption comes from
// crypto/rand. A Keyring opened before Rewrap still holds from, so Rotate
// refuses it: open it again with to.
func Rewrap(ctx context.Context, s *store.Store, from, to MainKey) error {
	var errs []error
	if s.DB() == nil {
		errs = append(errs, explain.New(ErrInvalid, "crypto.Rewrap was given a store that is not open, %s", bug))
	}
	if from.key == nil {
		errs = append(errs, explain.New(ErrInvalid, "crypto.Rewrap was given an old MainKey that holds no key, %s", bug))
	}
	if to.key == nil {
		errs = append(errs, explain.New(ErrInvalid, "crypto.Rewrap was given a new MainKey that holds no key, %s", bug))
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	err := s.InTx(ctx, func(q *storedb.Queries) error {
		encrypted, err := q.GetKeyset(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		ks, err := readKeyset(from, encrypted)
		if err != nil {
			return err
		}
		row, err := writeKeyset(to, ks.handle)
		if err != nil {
			return err
		}
		return updateKeyset(ctx, q, row)
	})
	if err != nil {
		return explain.Wrap(err, "Pisati cannot encrypt the data keys with the new main key")
	}
	return nil
}

// updateKeyset stores row as the keyset row, through q, which runs in a
// transaction, and returns an error unless that changes the one row.
func updateKeyset(ctx context.Context, q *storedb.Queries, row []byte) error {
	n, err := q.UpdateKeyset(ctx, row)
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("the database changed %d rows, not 1, to store the data keys, so Pisati undid the change", n)
	}
	return nil
}

// ReencryptArgs are the arguments of the crypto.reencrypt job, which Rotate
// queues and a Reencrypter runs: the ID of the data key it made, which the
// job re-seals the registered fields under. River queues one job only for
// each key.
type ReencryptArgs struct {
	KeyID uint32 `json:"key_id"`
}

// Kind returns the kind of the job, crypto.reencrypt.
func (ReencryptArgs) Kind() string {
	return reencryptKind
}

// InsertOpts has River queue a job only if no job kept with the same
// arguments is waiting, running or completed: one job for each key.
func (ReencryptArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{UniqueOpts: river.UniqueOpts{ByArgs: true}}
}

// Rotate makes a new data key the primary, in one IMMEDIATE transaction
// on s, the database k was opened on: the key is added to the database's
// keyset, which keeps every key it held, enabled, and is stored encrypted
// by k's main key, and j queues a crypto.reencrypt job for the new key, for
// a Reencrypter to re-seal the registered fields under it. Only once that
// commits does Seal use the new key: a Rotate that fails leaves k and the
// database as they were, with no job. A running pisati serve's jobs Client
// finds the job at its next poll; one that j only queues for, as pisati
// keys rotate's, leaves it for serve's next start.
//
// Rotate refuses, with an error wrapping ErrInvalid, a Keyring OpenKeyring
// did not return, an s other than the one it was opened on, or a nil j.
// j must have a Reencrypter registered for crypto.reencrypt. It returns
// an error wrapping ErrMainKeyMismatch when the database's keyset is no
// longer encrypted by k's main key, as after a Rewrap, and an error when
// k's primary key is no longer the database's: either way, open the
// keyring again. It returns an error wrapping ErrKeysetDamaged when the
// keyset row is gone or damaged, and an error when one more key would
// take the row past the 1 MiB Pisati reads. Rotates of one Keyring run
// one at a time.
func Rotate(ctx context.Context, s *store.Store, k *Keyring, j *jobs.Client) error {
	if err := k.opened(); err != nil {
		return err
	}
	if s != k.store {
		return explain.New(ErrInvalid, "crypto.Rotate was given a store other than the one its keyring was opened on, %s", bug)
	}
	if j == nil {
		return explain.New(ErrInvalid, "crypto.Rotate was given no jobs client to queue the re-encryption with, %s", bug)
	}
	k.rotating.Lock()
	defer k.rotating.Unlock()
	old, _ := k.current()

	var next keys
	err := s.InSQLTx(ctx, func(tx *sql.Tx, q *storedb.Queries) error {
		encrypted, err := q.GetKeyset(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return damaged("the database's data keys are missing: the row that holds them is gone")
		}
		if err != nil {
			return err
		}
		// Read here, under the write lock: after a Rewrap, a keyset
		// encrypted by the keyring's old main key would leave no main key
		// that opens it.
		stored, err := readKeyset(k.mainKey, encrypted)
		if err != nil {
			return err
		}
		if stored.primary != old.primary {
			return fmt.Errorf("the database's primary data key is %d, but the keyring's is %d, so the keys changed "+
				"after the keyring was opened. Open the keyring again", stored.primary, old.primary)
		}
		h, id, err := addPrimary(keyset.NewManagerFromHandle(stored.handle))
		if err != nil {
			return err
		}
		row, err := writeKeyset(k.mainKey, h)
		if err != nil {
			return err
		}
		if err := updateKeyset(ctx, q, row); err != nil {
			return err
		}
		if next, err = newKeys(h); err != nil {
			return explain.New(err, "Pisati cannot use the data keys it made, %s", bug)
		}
		added, err := j.InsertTx(ctx, tx, ReencryptArgs{KeyID: uint32(id)})
		if err == nil && !added {
			// No key's ID is used twice, as no key is ever deleted from
			// the keyset, so this is a bug: say so, rather than leave the
			// fields under the old key with no job to move them.
			err = fmt.Errorf("a %s job for the data key %d is in the queue already, %s", reencryptKind, id, bug)
		}
		return err
	})
	if err != nil {
		return explain.Wrap(err, "Pisati cannot make a new data key")
	}
	// Installed only now: a value sealed under a key whose transaction
	// then failed would have no key left to open it.
	k.install(next)
	return nil
}

// identifier is what each name of a Field must be: a table or column
// name SQLite takes quoted, with nothing in it that quoting must escape.
var identifier = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// Field is a column whose values are sealed: Column of table Table, in
// the row whose integer ID is in IDColumn. A Reencrypter re-seals the
// fields it is given; each column must hold BLOBs that Seal made, or
// NULL, which is left as it is. IDColumn must be a unique integer key of
// Table: best its INTEGER PRIMARY KEY, or else a column with a unique
// index, so that each batch seeks to where the one before it ended rather
// than reading the table from its start. A batch that would write more
// than one row of one ID fails, changing nothing.
type Field struct {
	Table, IDColumn, Column string
}

// Assoc returns the associated data a value of f is sealed with in the
// row id: Table, Column and id, so that the value opens only in that
// column of that row, never copied to another. Callers sealing a value of
// a registered Field must use it, as the Reencrypter does. It returns a
// new buffer on each call, and no two fields and rows share one: the
// names are quoted and the ID last.
func (f Field) Assoc(id int64) []byte {
	b := []byte("field ")
	b = strconv.AppendQuote(b, f.Table)
	b = append(b, '.')
	b = strconv.AppendQuote(b, f.Column)
	b = append(b, '#')
	return strconv.AppendInt(b, id, 10)
}

// check returns an error wrapping ErrInvalid, naming fn, the function f
// was given to, unless each of f's names is an identifier: a lower-case
// ASCII letter or underscore, then any of those and digits.
func (f Field) check(fn string) error {
	for _, n := range []struct{ what, name string }{
		{"table", f.Table}, {"ID column", f.IDColumn}, {"column", f.Column},
	} {
		if !identifier.MatchString(n.name) {
			return explain.New(ErrInvalid, "%s was given a Field whose %s name, %q, is not a lower-case letter or "+
				"underscore followed by lower-case letters, digits and underscores, %s", fn, n.what, n.name, bug)
		}
	}
	return nil
}

// Reencrypter is River's worker of the crypto.reencrypt job, which
// re-seals the values of the fields registered with it under the current
// data key. Make one with NewReencrypter, once, at start, and register it
// with River (river.AddWorkerSafely). The zero Reencrypter has no keyring:
// its Work fails, cancelling the job.
type Reencrypter struct {
	river.WorkerDefaults[ReencryptArgs]
	keyring *Keyring
	fields  []registered
}

// registered is a Field, with the statements that re-seal it.
type registered struct {
	Field
	// first selects the first rows whose value is not sealed under the
	// data key a header names, up to a number of rows, and next the same
	// after an ID. They are two, not one with an optional ID: SQLite seeks
	// by the ID only when the condition on it is plain, and would read
	// every row before it in each batch otherwise. reseal writes one
	// row's value, and anyValue reports whether any row holds one.
	first, next, reseal, anyValue string
}

// NewReencrypter returns the Reencrypter of k, for fields: the registry
// of sealed fields, made once at start. It refuses, with an error
// wrapping ErrInvalid naming every problem, a Keyring OpenKeyring did not
// return, a Field any of whose names is not a lower-case identifier, and a
// Field given twice. Every name goes into SQL quoted.
func NewReencrypter(k *Keyring, fields ...Field) (*Reencrypter, error) {
	var errs []error
	if err := k.opened(); err != nil {
		errs = append(errs, err)
	}
	regs := make([]registered, 0, len(fields))
	seen := map[[2]string]bool{}
	for _, f := range fields {
		if err := f.check("crypto.NewReencrypter"); err != nil {
			errs = append(errs, err)
			continue
		}
		where := [2]string{f.Table, f.Column}
		if seen[where] {
			errs = append(errs, explain.New(ErrInvalid, "crypto.NewReencrypter was given the Field %s.%s twice, %s", f.Table,
				f.Column, bug))
			continue
		}
		seen[where] = true
		regs = append(regs, register(f))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Reencrypter{keyring: k, fields: regs}, nil
}

// register returns f with its statements. f's names are identifiers, as
// check says, so quoting them in double quotes needs no escape.
func register(f Field) registered {
	table, id, col := `"`+f.Table+`"`, `"`+f.IDColumn+`"`, `"`+f.Column+`"`
	selected := "SELECT " + id + ", " + col + " FROM " + table + " WHERE "
	pending := col + " IS NOT NULL AND substr(" + col + ", 1, " + strconv.Itoa(headerSize) + ") <> ?"
	return registered{
		Field:    f,
		first:    selected + pending + " ORDER BY " + id + " LIMIT ?",
		next:     selected + id + " > ? AND " + pending + " ORDER BY " + id + " LIMIT ?",
		reseal:   "UPDATE " + table + " SET " + col + " = ? WHERE " + id + " = ?",
		anyValue: "SELECT EXISTS (SELECT 1 FROM " + table + " WHERE " + col + " IS NOT NULL)",
	}
}

// Work runs a crypto.reencrypt job, for the data key job.Args.KeyID, which
// Rotate made. It re-seals, under the keyring's current key, each value of
// each registered field that is sealed under another, with the Field's
// Assoc for its row, in batches of up to 100 rows, each in an IMMEDIATE
// transaction of its own. So it can stop at any point and be run again:
// what it committed stays done, and what it did not is pending still. It
// makes passes over each field until one re-seals nothing, so that a value
// written under the old key while a pass ran is caught by the next, and
// running it again changes nothing.
//
// A job done does not mean that no value is left under an older key: a
// writer that sealed a value under the old key before Rotate switched the
// keyring, and wrote it after the last pass went by its row, leaves it
// there. Such a value still opens, as no data key is ever deleted, and
// the job of the next rotation re-seals it.
//
// A value that no key in the keyring opens, under its row's Assoc, is
// left as it is, and once every other is re-sealed Work fails, naming the
// field and how many, so that the job is tried again and, failing still,
// is discarded for an operator to see. A key the keyring does not hold, as
// when another process rotated it, fails for a later try, once Pisati
// restarts with it. A Reencrypter that NewReencrypter did not make, or no
// job, is a bug, which trying again would only repeat: Work's error then
// cancels the job (river.JobCancel).
func (r *Reencrypter) Work(ctx context.Context, job *river.Job[ReencryptArgs]) error {
	if r == nil || r.keyring == nil {
		return river.JobCancel(explain.New(nil, "The re-encryption job ran on a crypto.Reencrypter that "+
			"crypto.NewReencrypter did not make, %s", bug))
	}
	if job == nil {
		return river.JobCancel(explain.New(nil, "The re-encryption job ran with no job, %s", bug))
	}
	target := keyID(job.Args.KeyID)
	if ks, _ := r.keyring.current(); !ks.holds(target) {
		return explain.New(nil, "The re-encryption job is for the data key %d, which this Pisati has not loaded, as "+
			"the key was made after this Pisati loaded its keys. The job can run once pisati serve restarts", target)
	}
	for _, f := range r.fields {
		if err := r.reencrypt(ctx, f); err != nil {
			return err
		}
	}
	return nil
}

// reencrypt re-seals f's values in passes, until a pass re-seals none.
func (r *Reencrypter) reencrypt(ctx context.Context, f registered) error {
	for {
		resealed, unopened, err := r.pass(ctx, f)
		if err != nil {
			return explain.Wrap(err, "Pisati cannot re-encrypt the values in %s.%s", f.Table, f.Column)
		}
		if resealed > 0 {
			continue
		}
		if unopened > 0 {
			return explain.New(nil, "The job could not decrypt %s in %s.%s, and left them as they were",
				explain.Count(int64(unopened), "value", "values"), f.Table, f.Column)
		}
		return nil
	}
}

// pass re-seals the values of f in ID order, a batch at a time, and
// returns how many it re-sealed and how many it could not open.
func (r *Reencrypter) pass(ctx context.Context, f registered) (resealed, unopened int, err error) {
	// None at first, so that the first batch starts at the first row,
	// whatever its ID.
	var after sql.NullInt64
	for {
		b, err := r.batch(ctx, f, after)
		if err != nil {
			return resealed, unopened, err
		}
		resealed += b.resealed
		unopened += b.unopened
		if b.rows < reencryptBatch {
			return resealed, unopened, nil
		}
		after = sql.NullInt64{Int64: b.last, Valid: true}
	}
}

// batchResult is what one batch did: how many rows it read, the last of
// their IDs, and how many it re-sealed and could not open.
type batchResult struct {
	rows, resealed, unopened int
	last                     int64
}

// batch re-seals, in one transaction, the values of f in the next batch
// of rows after the ID after, or from the first when it is NULL, that are
// not sealed under the current key.
func (r *Reencrypter) batch(ctx context.Context, f registered, after sql.NullInt64) (batchResult, error) {
	var res batchResult
	err := inTx(ctx, r.keyring.store.DB(), func(tx *sql.Tx) error {
		ks, _ := r.keyring.current()
		header := ks.header()
		var rows *sql.Rows
		var err error
		if after.Valid {
			rows, err = tx.QueryContext(ctx, f.next, after.Int64, header, reencryptBatch)
		} else {
			rows, err = tx.QueryContext(ctx, f.first, header, reencryptBatch)
		}
		if err != nil {
			return err
		}
		type value struct {
			id     int64
			sealed []byte
		}
		var values []value
		for rows.Next() {
			var v value
			if err := rows.Scan(&v.id, &v.sealed); err != nil {
				return errors.Join(err, rows.Close())
			}
			values = append(values, v)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for _, v := range values {
			res.rows++
			res.last = v.id
			assoc := f.Assoc(v.id)
			plain, err := r.keyring.Open(v.sealed, assoc)
			if err != nil {
				res.unopened++
				continue
			}
			sealed, err := r.keyring.Seal(plain, assoc)
			if err != nil {
				return err
			}
			result, err := tx.ExecContext(ctx, f.reseal, sealed, v.id)
			if err != nil {
				return err
			}
			// More than one row with the ID would each get this row's
			// value: the batch rolls back rather than write over them.
			if n, err := result.RowsAffected(); err != nil {
				return err
			} else if n != 1 {
				return fmt.Errorf("%d rows have the %s %d, not 1, so Pisati undid this batch: the column %s must be a "+
					"unique integer key, %s", n, f.IDColumn, v.id, f.IDColumn, bug)
			}
			res.resealed++
		}
		return nil
	})
	return res, err
}

// inTx runs fn in a transaction on db, and commits it when fn returns nil;
// otherwise, or when fn panics, it rolls it back. The store's connections
// begin every transaction IMMEDIATE, as Store.InTx says, so this one
// takes the write lock as it begins too. It serves the statements built
// from a Field's names, which the generated queries cannot hold.
func inTx(ctx context.Context, db *sql.DB, fn func(*sql.Tx) error) (err error) {
	if db == nil {
		return errors.New("the keyring's store is not open, which is a bug in Pisati")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	committing := false
	defer func() {
		if committing {
			return
		}
		if rerr := tx.Rollback(); rerr != nil && !errors.Is(rerr, sql.ErrTxDone) {
			err = errors.Join(err, rerr)
		}
	}()
	if err := fn(tx); err != nil {
		return err
	}
	committing = true
	return tx.Commit()
}
