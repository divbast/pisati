// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package auth_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/auth"
)

// logKeySeed is the tests' chain key: text, so that a leak of it is easy
// to see. otherLogKeySeed is another.
const (
	logKeySeed      = "pisati-test-log-key,32-bytes-lng"
	otherLogKeySeed = "pisati-other-log-key-of-32-bytes"
)

// newLogKey returns the LogKey whose key is seed.
func newLogKey(t testing.TB, seed string) auth.LogKey {
	t.Helper()
	k, err := auth.NewLogKey([32]byte([]byte(seed)))
	if err != nil {
		t.Fatalf("NewLogKey: %v", err)
	}
	return k
}

func TestLogKey(t *testing.T) {
	k := newLogKey(t, logKeySeed)
	raw := k.Raw()
	if string(raw) != logKeySeed {
		t.Fatalf("Raw() = %q, want %q", raw, logKeySeed)
	}
	raw[0] ^= 0xff
	if string(k.Raw()) != logKeySeed {
		t.Errorf("changing what Raw returned changed the key to %q", k.Raw())
	}
	in := []byte(logKeySeed)
	parsed, err := auth.ParseLogKey(in)
	if err != nil {
		t.Fatalf("ParseLogKey: %v", err)
	}
	in[0] ^= 0xff
	if string(parsed.Raw()) != logKeySeed {
		t.Errorf("ParseLogKey kept the caller's slice: %q", parsed.Raw())
	}
	if (auth.LogKey{}).Raw() != nil {
		t.Error("the zero LogKey has bytes")
	}
	for name, raw := range map[string][]byte{
		"none": nil, "short": make([]byte, 31), "long": make([]byte, 33), "all zero": make([]byte, 32),
	} {
		_, err := auth.ParseLogKey(raw)
		if !errors.Is(err, auth.ErrInvalid) {
			t.Errorf("ParseLogKey(%s) = %v, want ErrInvalid", name, err)
		}
	}
	if _, err := auth.NewLogKey([32]byte{}); !errors.Is(err, auth.ErrInvalid) {
		t.Errorf("NewLogKey(zero) = %v, want ErrInvalid", err)
	}
}

func TestLogKeyRedacted(t *testing.T) {
	k := newLogKey(t, logKeySeed)
	type holder struct {
		Key auth.LogKey `json:"key"`
	}
	j, err := json.Marshal(holder{k})
	if err != nil {
		t.Fatal(err)
	}
	for _, shown := range []string{
		fmt.Sprint(k), fmt.Sprintf("%v %+v %#v %s %q %x", k, k, k, k, k, k), fmt.Sprintf("%+v", holder{k}), string(j),
	} {
		if strings.Contains(shown, logKeySeed) || strings.Contains(shown, fmt.Sprintf("%x", logKeySeed)) {
			t.Errorf("the key shows in %q", shown)
		}
		if !strings.Contains(shown, "[redacted]") {
			t.Errorf("%q does not say [redacted]", shown)
		}
	}
}

// entry returns an entry of the account 7's log, number seq, after prev,
// holding fields.
func entry(seq auth.LogSeq, prev auth.LogMAC, fields ...auth.LogField) auth.LogEntry {
	return auth.LogEntry{User: 7, Seq: seq, Prev: prev, At: 1_700_000_000_000 + int64(seq), Fields: fields}
}

// someFields are an entry's fields: two held and one not.
func someFields() []auth.LogField {
	return []auth.LogField{auth.LogText("signed-in"), auth.LogText("passkey"), {}, auth.LogText("")}
}

func TestLogSignVerify(t *testing.T) {
	k, other := newLogKey(t, logKeySeed), newLogKey(t, otherLogKeySeed)
	e := entry(3, auth.LogMAC{1}, someFields()...)
	m, err := k.Sign(e)
	if err != nil {
		t.Fatal(err)
	}
	if m == (auth.LogMAC{}) {
		t.Fatal("Sign gave the zero MAC")
	}
	if again, err := k.Sign(e); err != nil || again != m {
		t.Error("Sign gives two MACs for one entry")
	}
	if !k.Verify(e, m) {
		t.Error("Verify refuses the entry's own MAC")
	}
	if other.Verify(e, m) {
		t.Error("another key verifies the MAC")
	}
	if (auth.LogKey{}).Verify(e, m) {
		t.Error("the zero LogKey verifies a MAC")
	}
	if _, err := (auth.LogKey{}).Sign(e); !errors.Is(err, auth.ErrInvalid) {
		t.Errorf("the zero LogKey's Sign = %v, want ErrInvalid", err)
	}
	changed := map[string]auth.LogEntry{
		"user":          {User: 8, Seq: e.Seq, Prev: e.Prev, At: e.At, Fields: e.Fields},
		"number":        {User: e.User, Seq: 4, Prev: e.Prev, At: e.At, Fields: e.Fields},
		"previous MAC":  {User: e.User, Seq: e.Seq, Prev: auth.LogMAC{2}, At: e.At, Fields: e.Fields},
		"time":          {User: e.User, Seq: e.Seq, Prev: e.Prev, At: e.At + 1, Fields: e.Fields},
		"a field":       entry(3, auth.LogMAC{1}, auth.LogText("signed-out"), auth.LogText("passkey"), auth.LogField{}, auth.LogText("")),
		"a field held":  entry(3, auth.LogMAC{1}, auth.LogText("signed-in"), auth.LogText("passkey"), auth.LogText(""), auth.LogText("")),
		"a field less":  entry(3, auth.LogMAC{1}, auth.LogText("signed-in"), auth.LogText("passkey"), auth.LogField{}),
		"fields joined": entry(3, auth.LogMAC{1}, auth.LogText("signed-inpasskey"), auth.LogField{}, auth.LogText("")),
	}
	for name, c := range changed {
		if k.Verify(c, m) {
			t.Errorf("a change of the %s keeps the MAC", name)
		}
	}
	h := auth.LogHead{User: 7, Seq: 3, Last: m, Swept: 1}
	hm, err := k.Sign(h)
	if err != nil {
		t.Fatal(err)
	}
	if !k.Verify(h, hm) {
		t.Error("Verify refuses the head's own MAC")
	}
	for name, c := range map[string]auth.LogHead{
		"user": {User: 8, Seq: 3, Last: m, Swept: 1}, "number": {User: 7, Seq: 4, Last: m, Swept: 1},
		"last MAC": {User: 7, Seq: 3, Last: auth.LogMAC{9}, Swept: 1}, "swept": {User: 7, Seq: 3, Last: m, Swept: 0},
		"acknowledged": {User: 7, Seq: 3, Last: m, Swept: 1, Acknowledged: true},
	} {
		if k.Verify(c, hm) {
			t.Errorf("a change of the head's %s keeps its MAC", name)
		}
	}
	// A head and an entry never share an encoding, so a MAC of one is
	// never a MAC of the other.
	if slices.Equal(h.Encode(), auth.LogEntry{User: 7, Seq: 3, Prev: m, At: 1}.Encode()) {
		t.Error("a head and an entry encode alike")
	}
}

func TestLogMACParse(t *testing.T) {
	m := auth.LogMAC{1, 2, 3}
	got, ok := auth.ParseLogMAC(m.Bytes())
	if !ok || got != m {
		t.Errorf("ParseLogMAC(Bytes()) = %x, %v", got, ok)
	}
	for _, b := range [][]byte{nil, make([]byte, 31), make([]byte, 33)} {
		if _, ok := auth.ParseLogMAC(b); ok {
			t.Errorf("ParseLogMAC(%d bytes) parsed", len(b))
		}
	}
}

// chain is n signed entries of the account 7's log, numbered from first,
// the first after prev, and the head that ends them, with swept, signed.
type chain struct {
	entries []auth.LogEntry
	macs    []auth.LogMAC
	head    auth.LogHead
	headMAC auth.LogMAC
}

// newChain returns the chain of the entries numbered first to last, the
// first after none, and its head, which says the entries before first were swept.
func newChain(t *testing.T, k auth.LogKey, first, last auth.LogSeq) chain {
	t.Helper()
	c, prev := chain{}, auth.LogMAC{}
	for seq := first; seq <= last; seq++ {
		e := entry(seq, prev, auth.LogText(fmt.Sprintf("event-%d", seq)), auth.LogText("account"), auth.LogField{})
		m, err := k.Sign(e)
		if err != nil {
			t.Fatal(err)
		}
		c.entries, c.macs, prev = append(c.entries, e), append(c.macs, m), m
	}
	c.head = auth.LogHead{User: 7, Seq: last, Last: prev, Swept: first - 1}
	c.sign(t, k)
	return c
}

// sign signs c's head, as it now stands.
func (c *chain) sign(t *testing.T, k auth.LogKey) {
	t.Helper()
	m, err := k.Sign(c.head)
	if err != nil {
		t.Fatal(err)
	}
	c.headMAC = m
}

// drop removes the entry at index i.
func (c *chain) drop(i int) {
	c.entries, c.macs = slices.Delete(c.entries, i, i+1), slices.Delete(c.macs, i, i+1)
}

// check runs c through a ChainCheck of k and returns what it found.
func (c *chain) check(k auth.LogKey) (auth.LogSeq, bool) {
	ch := auth.NewChainCheck(k, c.head, c.headMAC)
	for i, e := range c.entries {
		ch.Next(e, c.macs[i])
	}
	return ch.End()
}

func TestChainCheck(t *testing.T) {
	k := newLogKey(t, logKeySeed)
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, c *chain)
		// bad is the first entry the check names, 0 for none.
		bad auth.LogSeq
	}{
		{"untouched", func(*testing.T, *chain) {}, 0},
		{"an entry changed", func(_ *testing.T, c *chain) {
			c.entries[2].Fields[0] = auth.LogText("exported")
		}, 3},
		{"an entry changed and its MAC with it, by another key", func(t *testing.T, c *chain) {
			c.entries[2].Fields[0] = auth.LogText("exported")
			m, err := newLogKey(t, otherLogKeySeed).Sign(c.entries[2])
			if err != nil {
				t.Fatal(err)
			}
			c.macs[2] = m
		}, 3},
		{"a middle entry removed", func(_ *testing.T, c *chain) { c.drop(2) }, 3},
		{"the newest entry removed", func(_ *testing.T, c *chain) { c.drop(4) }, 5},
		{"the oldest entry removed outside the sweep", func(_ *testing.T, c *chain) { c.drop(0) }, 1},
		{"every entry removed", func(_ *testing.T, c *chain) { c.entries, c.macs = nil, nil }, 1},
		{"the head moved back with the newest entry, unsigned", func(_ *testing.T, c *chain) {
			c.drop(4)
			c.head.Seq, c.head.Last = 4, c.macs[3]
		}, 1},
		{"the head's MAC gone", func(_ *testing.T, c *chain) { c.headMAC = auth.LogMAC{} }, 1},
		{"an entry added past the head", func(t *testing.T, c *chain) {
			e := entry(6, c.macs[4], auth.LogText("event-6"))
			m, err := newLogKey(t, otherLogKeySeed).Sign(e)
			if err != nil {
				t.Fatal(err)
			}
			c.entries, c.macs = append(c.entries, e), append(c.macs, m)
		}, 6},
		{"two entries swapped", func(_ *testing.T, c *chain) {
			c.entries[1], c.entries[2] = c.entries[2], c.entries[1]
			c.macs[1], c.macs[2] = c.macs[2], c.macs[1]
		}, 2},
		{"the swept number raised, unsigned", func(_ *testing.T, c *chain) {
			c.head.Swept = 1
			c.drop(0)
		}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newChain(t, k, 1, 5)
			tc.change(t, &c)
			bad, broken := c.check(k)
			if broken != (tc.bad != 0) || bad != tc.bad {
				t.Errorf("End() = %d, %v; want %d, %v", bad, broken, tc.bad, tc.bad != 0)
			}
		})
	}
}

// TestChainCheckAcknowledged: with the mark, signed, on its head, a chain
// is proven from the entry after the swept number on, whatever became of
// the entries before it; and the mark cannot be set without the key.
func TestChainCheckAcknowledged(t *testing.T) {
	k := newLogKey(t, logKeySeed)
	for _, tc := range []struct {
		name   string
		change func(c *chain)
		// bad is the first entry the check names, 0 for none.
		bad auth.LogSeq
	}{
		{"an old entry changed", func(c *chain) { c.entries[2].Fields[0] = auth.LogText("exported") }, 0},
		{"an old entry removed", func(c *chain) { c.drop(2) }, 0},
		{"every old entry removed", func(c *chain) { c.entries, c.macs = c.entries[5:], c.macs[5:] }, 0},
		{"a new entry changed", func(c *chain) { c.entries[6].Fields[0] = auth.LogText("exported") }, 7},
		{"the mark set on a head signed without it", func(c *chain) {
			c.head.Acknowledged = false
			c.sign(t, k)
			c.head.Acknowledged = true
		}, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old, c := newChain(t, k, 1, 5), newChain(t, k, 6, 8)
			c.entries, c.macs = append(old.entries, c.entries...), append(old.macs, c.macs...)
			c.head.Acknowledged = true
			c.sign(t, k)
			tc.change(&c)
			bad, broken := c.check(k)
			if broken != (tc.bad != 0) || bad != tc.bad {
				t.Errorf("End() = %d, %v; want %d, %v", bad, broken, tc.bad, tc.bad != 0)
			}
		})
	}
}

func TestChainCheckAfterSweep(t *testing.T) {
	k := newLogKey(t, logKeySeed)
	whole := newChain(t, k, 1, 5)
	// The sweep removed the first two and signed the head that says so.
	swept := chain{entries: whole.entries[2:], macs: whole.macs[2:], head: whole.head}
	swept.head.Swept = 2
	swept.sign(t, k)
	if bad, broken := swept.check(k); broken {
		t.Errorf("a chain the sweep shortened is broken at %d", bad)
	}
	// One more removed, outside the sweep.
	outside := swept
	outside.entries, outside.macs = swept.entries[1:], swept.macs[1:]
	if bad, broken := outside.check(k); !broken || bad != 3 {
		t.Errorf("End() = %d, %v; want 3, true: the head says 2 were swept", bad, broken)
	}
	// Everything swept: no entries, and a head that says so.
	all := chain{head: whole.head}
	all.head.Swept = 5
	all.sign(t, k)
	if bad, broken := all.check(k); broken {
		t.Errorf("a chain the sweep emptied is broken at %d", bad)
	}
	// No entries at all, and no head: an account whose log is gone.
	none := chain{head: auth.LogHead{User: 7}}
	if bad, broken := none.check(k); !broken || bad != 1 {
		t.Errorf("End() of no head = %d, %v; want 1, true", bad, broken)
	}
}

func TestChainCheckSoFar(t *testing.T) {
	k := newLogKey(t, logKeySeed)
	c := newChain(t, k, 1, 5)
	ch := auth.NewChainCheck(k, c.head, c.headMAC)
	for i := range 3 {
		ch.Next(c.entries[i], c.macs[i])
	}
	if bad, broken := ch.Broken(); broken {
		t.Errorf("the first three entries are broken at %d", bad)
	}
	if bad, broken := ch.End(); !broken || bad != 4 {
		t.Errorf("End() after three of five = %d, %v; want 4, true", bad, broken)
	}
	unsigned := auth.NewChainCheck(k, c.head, auth.LogMAC{})
	if bad, broken := unsigned.Broken(); !broken || bad != 1 {
		t.Errorf("Broken() of an unsigned head = %d, %v; want 1, true", bad, broken)
	}
}

// decoded is an entry or a head as decodeEntry or decodeHead reads one
// back: a head's last MAC in prev, and its swept number in at.
type decoded struct {
	user   int64
	seq    int64
	prev   []byte
	at     int64
	fields []auth.LogField
	// acknowledged is a head's mark.
	acknowledged bool
}

// reader reads an encoding, part by part, as the encodings' doc comments
// describe them, and remembers the first part it could not read.
type reader struct {
	b   []byte
	err error
}

func (r *reader) fail(format string, args ...any) {
	if r.err == nil {
		r.err = fmt.Errorf(format, args...)
	}
}

func (r *reader) varint(what string) int64 {
	v, n := binary.Varint(r.b)
	if n <= 0 {
		r.fail("no %s in the encoding", what)
		return 0
	}
	r.b = r.b[n:]
	return v
}

func (r *reader) uvarint(what string) uint64 {
	v, n := binary.Uvarint(r.b)
	if n <= 0 {
		r.fail("no %s in the encoding", what)
		return 0
	}
	r.b = r.b[n:]
	return v
}

func (r *reader) take(n uint64, what string) []byte {
	if uint64(len(r.b)) < n {
		r.fail("the encoding ends inside the %s", what)
		r.b = nil
		return nil
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

// tag reads the encoding's tag, and fails unless it is want.
func (r *reader) tag(want string) {
	if got := string(r.take(r.uvarint("tag's length"), "tag")); r.err == nil && got != want {
		r.fail("the encoding starts with the tag %q, not %q", got, want)
	}
}

// end fails when anything is left after the encoding.
func (r *reader) end() error {
	if r.err == nil && len(r.b) != 0 {
		r.fail("%d bytes left after the encoding", len(r.b))
	}
	return r.err
}

// decodeEntry reads an encoded entry back, independently of Encode, and
// returns an error on anything left over or missing: so a round trip
// shows that no two entries share an encoding.
func decodeEntry(b []byte) (decoded, error) {
	r := &reader{b: b}
	r.tag("pisati security log entry 1")
	var d decoded
	d.user, d.seq = r.varint("user"), r.varint("number")
	d.prev = r.take(32, "previous MAC")
	d.at = r.varint("time")
	for n := r.uvarint("count of fields"); n > 0 && r.err == nil; n-- {
		switch held := r.take(1, "field's mark"); {
		case r.err != nil:
		case held[0] == 0:
			d.fields = append(d.fields, auth.LogField{})
		case held[0] == 1:
			d.fields = append(d.fields, auth.LogText(string(r.take(r.uvarint("field's length"), "field"))))
		default:
			r.fail("a field is marked %d", held[0])
		}
	}
	return d, r.end()
}

// decodeHead reads an encoded head back, as decodeEntry reads an entry,
// its mark from which of the two tags it starts with.
func decodeHead(b []byte) (decoded, error) {
	r := &reader{b: b}
	var d decoded
	tag := "pisati security log head 1"
	// Its length, one byte, comes first.
	if len(b) > 0 && bytes.HasPrefix(b[1:], []byte("pisati security log head 2")) {
		d.acknowledged, tag = true, "pisati security log head 2"
	}
	r.tag(tag)
	d.user, d.seq = r.varint("user"), r.varint("number")
	d.prev = r.take(32, "last MAC")
	d.at = r.varint("swept number")
	return d, r.end()
}

// fieldsOf returns the fields raw spells: none when empty, and otherwise
// each piece between 0xff bytes, a piece that starts with 0xfe none, and
// any other text.
func fieldsOf(raw string) []auth.LogField {
	if raw == "" {
		return nil
	}
	var out []auth.LogField
	for piece := range strings.SplitSeq(raw, "\xff") {
		if strings.HasPrefix(piece, "\xfe") {
			out = append(out, auth.LogField{})
			continue
		}
		out = append(out, auth.LogText(piece))
	}
	return out
}

func FuzzLogEntryEncode(f *testing.F) {
	f.Add(int64(7), int64(1), []byte{}, int64(0), "signed-in\xffpasskey\xff\xfe\xff")
	f.Add(int64(-1), int64(-1<<63), []byte{0xff}, int64(-5), "")
	f.Add(int64(0), int64(0), make([]byte, 40), int64(1<<62), "\xfe")
	f.Fuzz(func(t *testing.T, user, seq int64, prev []byte, at int64, raw string) {
		var p auth.LogMAC
		copy(p[:], prev)
		e := auth.LogEntry{User: auth.UserID(user), Seq: auth.LogSeq(seq), Prev: p, At: at, Fields: fieldsOf(raw)}
		b := e.Encode()
		d, err := decodeEntry(b)
		if err != nil {
			t.Fatalf("the entry %+v encodes as bytes that do not read back: %v", e, err)
		}
		if d.user != user || d.seq != seq || !slices.Equal(d.prev, p[:]) || d.at != at || !slices.Equal(d.fields, e.Fields) {
			t.Errorf("the entry %+v encodes as %+v", e, d)
		}
		if _, err := decodeHead(b); err == nil {
			t.Errorf("the entry %+v encodes as a head does", e)
		}
	})
}

func FuzzLogHeadEncode(f *testing.F) {
	f.Add(int64(7), int64(5), []byte{1}, int64(2), false)
	f.Add(int64(-1), int64(-1<<63), make([]byte, 40), int64(1<<62), true)
	f.Fuzz(func(t *testing.T, user, seq int64, last []byte, swept int64, acknowledged bool) {
		var m auth.LogMAC
		copy(m[:], last)
		h := auth.LogHead{User: auth.UserID(user), Seq: auth.LogSeq(seq), Last: m, Swept: auth.LogSeq(swept), Acknowledged: acknowledged}
		b := h.Encode()
		d, err := decodeHead(b)
		if err != nil {
			t.Fatalf("the head %+v encodes as bytes that do not read back: %v", h, err)
		}
		if d.user != user || d.seq != seq || !slices.Equal(d.prev, m[:]) || d.at != swept || d.acknowledged != acknowledged {
			t.Errorf("the head %+v encodes as %+v", h, d)
		}
		if _, err := decodeEntry(b); err == nil {
			t.Errorf("the head %+v encodes as an entry does", h)
		}
	})
}
