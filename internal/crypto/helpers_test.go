// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package crypto_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/tink-crypto/tink-go/v2/keyset"
	tinkpb "github.com/tink-crypto/tink-go/v2/proto/tink_go_proto"
	"golang.org/x/crypto/chacha20poly1305"
	"google.golang.org/protobuf/proto"

	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/crypto"
	"github.com/divbast/pisati/internal/jobs"
	"github.com/divbast/pisati/internal/store"
)

// newStore returns a store at Pisati's schema, in a new state directory of
// its own, and closes it when the test ends.
func newStore(t testing.TB) *store.Store {
	t.Helper()
	dir := t.TempDir()
	state, err := config.ParseStateDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := store.AcquireLock(t.Context(), state)
	if err != nil {
		t.Fatalf("AcquireLock(%s): %v", dir, err)
	}
	s, err := store.Open(t.Context(), store.DatabasePath(state))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	_, _, err = s.Migrate(t.Context(), lock)
	if rerr := lock.Release(); rerr != nil {
		t.Fatal(rerr)
	}
	if err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return s
}

// exec runs each statement on s, outside any transaction.
func exec(t testing.TB, s *store.Store, statements ...string) {
	t.Helper()
	for _, q := range statements {
		if _, err := s.DB().ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

// randomKey returns a new 32-byte key from crypto/rand. Each test makes
// its own, and no failure message prints one.
func randomKey(t testing.TB) []byte {
	t.Helper()
	return randomBytes(t, 32)
}

// keyText returns key as a key file holds it: standard base64, as
// openssl rand -base64 32 writes it, and a newline.
func keyText(key []byte) []byte {
	return append(base64.StdEncoding.AppendEncode(nil, key), '\n')
}

// writeFile writes data to the file name in dir, with exactly mode, and
// returns its path.
func writeFile(t testing.TB, dir, name string, data []byte, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	// WriteFile's mode passes through the umask; Chmod's does not.
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

// discard returns a logger that drops every record.
func discard() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

// fromFile loads the main key from the key file at path.
func fromFile(t testing.TB, path string, log *slog.Logger) (crypto.MainKey, error) {
	t.Helper()
	return crypto.LoadMainKey(t.Context(), config.FromFile{Path: path}, nil, nil, log)
}

// newMainKeyBytes returns a main key loaded from a key file of its own,
// mode 0400, and the key that file holds.
func newMainKeyBytes(t testing.TB) (crypto.MainKey, []byte) {
	t.Helper()
	key := randomKey(t)
	path := writeFile(t, t.TempDir(), "main.key", keyText(key), 0o400)
	m, err := fromFile(t, path, discard())
	if err != nil {
		t.Fatalf("LoadMainKey(%s): %v", path, err)
	}
	return m, key
}

// newMainKey returns a main key loaded from a key file of its own.
func newMainKey(t testing.TB) crypto.MainKey {
	t.Helper()
	m, _ := newMainKeyBytes(t)
	return m
}

// openKeyring opens the keyring in s with m.
func openKeyring(t testing.TB, s *store.Store, m crypto.MainKey) *crypto.Keyring {
	t.Helper()
	k, err := crypto.OpenKeyring(t.Context(), s, m)
	if err != nil {
		t.Fatalf("OpenKeyring: %v", err)
	}
	return k
}

// seal seals plain with k under assoc, failing the test on an error.
func seal(t testing.TB, k *crypto.Keyring, plain, assoc string) []byte {
	t.Helper()
	sealed, err := k.Seal([]byte(plain), []byte(assoc))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	return sealed
}

// wantOpens fails the test unless k opens sealed under assoc to plain.
func wantOpens(t testing.TB, k *crypto.Keyring, sealed []byte, assoc, plain string) {
	t.Helper()
	got, err := k.Open(sealed, []byte(assoc))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if string(got) != plain {
		t.Fatalf("Open gave %q, want %q", got, plain)
	}
}

// The sealed format's parts, as the package documents them.
const (
	headerSize = 5
	nonceSize  = 24
	tagSize    = 16
	overhead   = headerSize + nonceSize + tagSize
)

// keyIDOf returns the data key ID a sealed value names.
func keyIDOf(sealed []byte) uint32 {
	return binary.BigEndian.Uint32(sealed[1:headerSize])
}

// withKeyID returns a copy of sealed that names the data key id.
func withKeyID(sealed []byte, id uint32) []byte {
	c := bytes.Clone(sealed)
	binary.BigEndian.PutUint32(c[1:headerSize], id)
	return c
}

// keysetRows counts the rows of the keyset table.
func keysetRows(t testing.TB, s *store.Store) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRowContext(t.Context(), `SELECT count(*) FROM keyset`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// keysetRow returns the keyset table's one row, as stored: Tink's
// EncryptedKeyset, in its binary form.
func keysetRow(t testing.TB, s *store.Store) []byte {
	t.Helper()
	var row []byte
	if err := s.DB().QueryRowContext(t.Context(), `SELECT encrypted FROM keyset WHERE id = 1`).Scan(&row); err != nil {
		t.Fatalf("the keyset row: %v", err)
	}
	return row
}

// setKeysetRow stores row as the keyset table's one row.
func setKeysetRow(t testing.TB, s *store.Store, row []byte) {
	t.Helper()
	result, err := s.DB().ExecContext(t.Context(), `UPDATE keyset SET encrypted = ? WHERE id = 1`, row)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		t.Fatalf("the keyset row was not replaced: %d rows, %v", n, err)
	}
}

// wantRow fails the test unless the keyset row is still before: what
// failed changed nothing.
func wantRow(t testing.TB, s *store.Store, before []byte, what string) {
	t.Helper()
	if !bytes.Equal(keysetRow(t, s), before) {
		t.Errorf("%s changed the keyset row", what)
	}
}

// encryptedKeyset returns the keyset row, read as Tink reads it.
func encryptedKeyset(t testing.TB, s *store.Store) *tinkpb.EncryptedKeyset {
	t.Helper()
	ek, err := keyset.NewBinaryReader(bytes.NewReader(keysetRow(t, s))).ReadEncrypted()
	if err != nil {
		t.Fatalf("the keyset row does not read as an EncryptedKeyset: %v", err)
	}
	return ek
}

// setEncryptedKeyset stores ek as the keyset row, written as Tink writes
// it.
func setEncryptedKeyset(t testing.TB, s *store.Store, ek *tinkpb.EncryptedKeyset) {
	t.Helper()
	var buf bytes.Buffer
	if err := keyset.NewBinaryWriter(&buf).WriteEncrypted(ek); err != nil {
		t.Fatal(err)
	}
	setKeysetRow(t, s, buf.Bytes())
}

// keyInfo is one key of the keyset, as the keyset describes it: never its
// key material.
type keyInfo struct {
	id      uint32
	typeURL string
	prefix  tinkpb.OutputPrefixType
	status  tinkpb.KeyStatusType
}

// keyListing is the keyset's list of its keys: the primary key's ID, and
// each key, in the order they were made. It holds no key material.
type keyListing struct {
	primary uint32
	keys    []keyInfo
}

// keyList returns the list of the keys in the keyset row, which it reads
// from the keyset decrypted under mainKey, the main key's bytes: the row
// holds no list in the clear.
func keyList(t testing.TB, s *store.Store, mainKey []byte) keyListing {
	t.Helper()
	ks := decryptKeyset(t, s, mainKey)
	l := keyListing{primary: ks.GetPrimaryKeyId()}
	for _, k := range ks.GetKey() {
		l.keys = append(l.keys, keyInfo{
			id: k.GetKeyId(), typeURL: k.GetKeyData().GetTypeUrl(), prefix: k.GetOutputPrefixType(), status: k.GetStatus(),
		})
	}
	return l
}

// xchachaType is the type URL Tink gives an XChaCha20-Poly1305 key, the
// one kind Pisati makes.
const xchachaType = "type.googleapis.com/google.crypto.tink.XChaCha20Poly1305Key"

// wantKeys fails the test unless l lists n keys, each an XChaCha20-Poly1305
// key with Tink's prefix, enabled, of an ID of its own, and the last made
// the primary.
func wantKeys(t testing.TB, l keyListing, n int) {
	t.Helper()
	if len(l.keys) != n {
		t.Fatalf("the keyset holds %d keys, want %d", len(l.keys), n)
	}
	seen := map[uint32]bool{}
	for i, k := range l.keys {
		if k.typeURL != xchachaType || k.prefix != tinkpb.OutputPrefixType_TINK || k.status != tinkpb.KeyStatusType_ENABLED {
			t.Errorf("key %d is %s, %s, %s; want %s, TINK, ENABLED", i, k.typeURL, k.prefix, k.status, xchachaType)
		}
		if seen[k.id] {
			t.Errorf("key %d has the ID %d, which another key has", i, k.id)
		}
		seen[k.id] = true
	}
	if last := l.keys[n-1].id; l.primary != last {
		t.Errorf("the primary key is %d, want the newest, %d", l.primary, last)
	}
}

// unheldKeyID returns a key ID that no key in l has.
func unheldKeyID(l keyListing) uint32 {
	for id := l.primary + 1; ; id++ {
		if !slices.ContainsFunc(l.keys, func(k keyInfo) bool { return k.id == id }) {
			return id
		}
	}
}

// keysetAssoc is the associated data the main key encrypts the keyset
// with.
const keysetAssoc = "pisati keyset"

// decryptKeyset returns the keyset the keyset row holds, decrypted with
// XChaCha20-Poly1305 itself under mainKey, the main key's bytes, as the
// package documents its wrapping. No failure prints what it holds.
func decryptKeyset(t testing.TB, s *store.Store, mainKey []byte) *tinkpb.Keyset {
	t.Helper()
	wrapped := encryptedKeyset(t, s).GetEncryptedKeyset()
	aead, err := chacha20poly1305.NewX(mainKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(wrapped) < nonceSize+tagSize {
		t.Fatalf("the encrypted keyset is %d bytes long, shorter than a nonce and a tag", len(wrapped))
	}
	plain, err := aead.Open(nil, wrapped[:nonceSize], wrapped[nonceSize:], []byte(keysetAssoc))
	if err != nil {
		t.Fatalf("the encrypted keyset does not open under the main key with %q: %v", keysetAssoc, err)
	}
	ks := new(tinkpb.Keyset)
	if err := proto.Unmarshal(plain, ks); err != nil {
		t.Fatalf("the decrypted keyset is no Keyset: %v", err)
	}
	return ks
}

// storeKeyset encrypts ks with XChaCha20-Poly1305 under mainKey, the main
// key's bytes, as the package wraps a keyset, and stores it as the keyset
// row, as Tink writes one.
func storeKeyset(t testing.TB, s *store.Store, mainKey []byte, ks *tinkpb.Keyset) {
	t.Helper()
	plain, err := proto.Marshal(ks)
	if err != nil {
		t.Fatal(err)
	}
	aead, err := chacha20poly1305.NewX(mainKey)
	if err != nil {
		t.Fatal(err)
	}
	nonce := randomBytes(t, nonceSize)
	setEncryptedKeyset(t, s, &tinkpb.EncryptedKeyset{EncryptedKeyset: aead.Seal(nonce, nonce, plain, []byte(keysetAssoc))})
}

// randomBytes returns n bytes from crypto/rand.
func randomBytes(t testing.TB, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

// job is the part of a row of River's job table the tests look at.
type job struct {
	id                int64
	kind, state, args string
	attempt           int64
}

// jobRows returns every row of River's job table, in the order they were
// added.
func jobRows(t testing.TB, s *store.Store) []job {
	t.Helper()
	rows, err := s.DB().QueryContext(t.Context(), `SELECT id, kind, state, json(args), attempt FROM river_job ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var all []job
	for rows.Next() {
		var j job
		if err := rows.Scan(&j.id, &j.kind, &j.state, &j.args, &j.attempt); err != nil {
			t.Fatal(errors.Join(err, rows.Close()))
		}
		all = append(all, j)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	return all
}

// queuedJob returns the one job queued in s, a crypto.reencrypt job, as
// River hands it to its worker, failing the test unless there is exactly
// one.
func queuedJob(t testing.TB, s *store.Store) *river.Job[crypto.ReencryptArgs] {
	t.Helper()
	all := jobRows(t, s)
	if len(all) != 1 || all[0].kind != "crypto.reencrypt" {
		t.Fatalf("jobs %+v, want one crypto.reencrypt job", all)
	}
	var args crypto.ReencryptArgs
	if err := json.Unmarshal([]byte(all[0].args), &args); err != nil {
		t.Fatalf("the job's arguments, %s: %v", all[0].args, err)
	}
	return &river.Job[crypto.ReencryptArgs]{
		JobRow: &rivertype.JobRow{ID: all[0].id, Kind: all[0].kind, Attempt: 1},
		Args:   args,
	}
}

// reencryptJob returns a crypto.reencrypt job for the data key id, as
// River hands it to its worker.
func reencryptJob(id uint32) *river.Job[crypto.ReencryptArgs] {
	return &river.Job[crypto.ReencryptArgs]{
		JobRow: &rivertype.JobRow{ID: 1, Kind: "crypto.reencrypt", Attempt: 1},
		Args:   crypto.ReencryptArgs{KeyID: id},
	}
}

// jobsClient returns a Client of s's job tables that runs re's jobs, with
// Pisati's Options, the clock time.Now (the bubble's inside one), and log.
func jobsClient(t testing.TB, s *store.Store, re *crypto.Reencrypter, log *slog.Logger) *jobs.Client {
	t.Helper()
	workers := river.NewWorkers()
	if err := river.AddWorkerSafely(workers, re); err != nil {
		t.Fatal(err)
	}
	c, err := jobs.New(jobs.Deps{
		Store: s, Workers: workers, Clock: time.Now, Rand: rand.Reader, Log: log, Options: jobs.DefaultOptions(),
	})
	if err != nil {
		t.Fatalf("jobs.New: %v", err)
	}
	return c
}

// newJobs returns a Client of s's job tables that only queues, as pisati
// keys rotate's does, with a Reencrypter of k registered for its jobs.
func newJobs(t testing.TB, s *store.Store, k *crypto.Keyring) *jobs.Client {
	t.Helper()
	re, err := crypto.NewReencrypter(k)
	if err != nil {
		t.Fatalf("NewReencrypter: %v", err)
	}
	log, _ := newLogger()
	return jobsClient(t, s, re, log)
}

// logRecord is one record a recorder kept: its level, message and
// attributes, each value as slog resolves it.
type logRecord struct {
	level slog.Level
	msg   string
	attrs map[string]string
}

// recorder is a slog.Handler that keeps every record, for a test to read.
type recorder struct {
	mu      sync.Mutex
	records []logRecord
}

// newLogger returns a logger that writes to a new recorder.
func newLogger() (*slog.Logger, *recorder) {
	r := &recorder{}
	return slog.New(r), r
}

func (*recorder) Enabled(context.Context, slog.Level) bool { return true }

func (r *recorder) Handle(_ context.Context, rec slog.Record) error {
	attrs := map[string]string{}
	rec.Attrs(func(a slog.Attr) bool {
		attrs[a.Key] = a.Value.Resolve().String()
		return true
	})
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = append(r.records, logRecord{level: rec.Level, msg: rec.Message, attrs: attrs})
	return nil
}

// LoadMainKey logs through its logger as given, so these need do nothing
// more than satisfy slog.Handler.
func (r *recorder) WithAttrs([]slog.Attr) slog.Handler { return r }
func (r *recorder) WithGroup(string) slog.Handler      { return r }

// all returns every record kept.
func (r *recorder) all() []logRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]logRecord(nil), r.records...)
}

// mentions reports whether any record's message or attribute value
// contains text.
func (r *recorder) mentions(text string) bool {
	for _, rec := range r.all() {
		if strings.Contains(rec.msg, text) {
			return true
		}
		for _, v := range rec.attrs {
			if strings.Contains(v, text) {
				return true
			}
		}
	}
	return false
}

// testKEK is the main key's wrapping of the keyset as the package
// documents it, rebuilt with x/crypto: XChaCha20-Poly1305 under the main
// key's bytes, the nonce first. Tests hand it to Tink to write keysets of
// their own making, as the AEAD Tink's keyset handle takes.
type testKEK []byte

func (k testKEK) Encrypt(plain, assoc []byte) ([]byte, error) {
	aead, err := chacha20poly1305.NewX(k)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, nonceSize, nonceSize+len(plain)+tagSize)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return aead.Seal(nonce, nonce, plain, assoc), nil
}

func (k testKEK) Decrypt(sealed, assoc []byte) ([]byte, error) {
	aead, err := chacha20poly1305.NewX(k)
	if err != nil {
		return nil, err
	}
	if len(sealed) < nonceSize {
		return nil, errors.New("shorter than a nonce")
	}
	return aead.Open(nil, sealed[:nonceSize], sealed[nonceSize:], assoc)
}

// storeManaged stores the keyset km manages as the keyset row, encrypted
// under mainKey, the main key's bytes, and written as Tink writes one.
func storeManaged(t testing.TB, s *store.Store, mainKey []byte, km *keyset.Manager) {
	t.Helper()
	h, err := km.Handle()
	if err != nil {
		t.Fatal(err)
	}
	var row bytes.Buffer
	if err := h.WriteWithAssociatedData(keyset.NewBinaryWriter(&row), testKEK(mainKey), []byte(keysetAssoc)); err != nil {
		t.Fatal(err)
	}
	setKeysetRow(t, s, row.Bytes())
}

// fillKeyset stores as the keyset row a keyset of exactly size bytes,
// written as Tink writes one, and returns its primary key's ID. It holds
// the row's own primary key, then copies of that key under other IDs,
// whose varint lengths it picks so that the row comes to size: IDs from
// 1<<14 take 3 bytes, from 1<<21 4, and from 1<<28 5.
func fillKeyset(t testing.TB, s *store.Store, mainKey []byte, size int) uint32 {
	t.Helper()
	ks := decryptKeyset(t, s, mainKey)
	model := ks.GetKey()[0]
	rowSize := func() int {
		return proto.Size(&tinkpb.EncryptedKeyset{EncryptedKeyset: make([]byte, nonceSize+proto.Size(ks)+tagSize)})
	}
	free := func(id uint32) bool { return id != model.GetKeyId() }
	next := uint32(1 << 14)
	add := func() {
		for !free(next) {
			next++
		}
		k := proto.CloneOf(model)
		k.KeyId = next
		ks.Key = append(ks.Key, k)
		next++
	}
	before := rowSize()
	add()
	per := rowSize() - before
	for rowSize()+per <= size {
		for range max(1, (size-rowSize())/per-1) {
			add()
		}
	}
	// Each key's ID raised from 3 bytes to 4, then 5, adds a byte.
	for i := 1; rowSize() < size; i++ {
		k := ks.Key[1+(i-1)%(len(ks.Key)-1)]
		switch id := k.GetKeyId(); {
		case id < 1<<21:
			k.KeyId = id - 1<<14 + 1<<21
		case id < 1<<28:
			k.KeyId = id - 1<<21 + 1<<28
		default:
			t.Fatalf("cannot raise the keyset row from %d to %d bytes", rowSize(), size)
		}
		if !free(k.KeyId) {
			t.Fatalf("the key ID %d is the primary's", k.KeyId)
		}
	}
	if got := rowSize(); got != size {
		t.Fatalf("the keyset row comes to %d bytes, want %d", got, size)
	}
	storeKeyset(t, s, mainKey, ks)
	if got := len(keysetRow(t, s)); got != size {
		t.Fatalf("the keyset row stored is %d bytes, want %d", got, size)
	}
	return model.GetKeyId()
}

// library is what the library that keeps the keyset says in its own
// errors: its packages' names, and its own.
var library = []string{"keyset.handle", "chacha20poly1305", "tink", "proto"}

// wantNoLibraryText fails the test if err says any of library's words.
func wantNoLibraryText(t testing.TB, what string, err error) {
	t.Helper()
	for _, word := range library {
		if strings.Contains(strings.ToLower(err.Error()), word) {
			t.Errorf("%s: %q holds %q", what, err, word)
		}
	}
}
