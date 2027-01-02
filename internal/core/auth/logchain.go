// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
)

// logKeyBytes is how long a LogKey is: 32 bytes, HMAC-SHA-256's own key
// length.
const logKeyBytes = 32

// LogKey is the secret key each account's security log is chained under:
// every entry carries an HMAC-SHA-256 under it, over the entry and the MAC
// of the entry before, and each account's head carries one over the
// chain's end, as OWASP's Logging Cheat Sheet asks for tamper detection.
// So whoever changes the database without the key cannot change, add or
// remove an entry unseen. A site has one LogKey, of 32 random bytes, kept
// apart from the log, and apart from the pepper.
//
// fmt (every verb), slog and encoding/json show a LogKey as [redacted],
// also when it sits in another value's field. The zero LogKey is no key:
// Sign refuses it, and Verify matches no MAC under it. LogKeys do not
// compare with ==.
type LogKey struct {
	// A function rather than the bytes, for the reason Password holds one.
	secret func() [logKeyBytes]byte
}

// NewLogKey returns the LogKey whose key is b, 32 bytes the caller draws
// from crypto/rand, or an error wrapping ErrInvalid when every byte of b
// is zero, which is what a buffer never filled holds.
func NewLogKey(b [logKeyBytes]byte) (LogKey, error) {
	if b == ([logKeyBytes]byte{}) {
		return LogKey{}, refuseZero("NewLogKey", "a security log key", len(b))
	}
	return LogKey{secret: func() [logKeyBytes]byte { return b }}, nil
}

// ParseLogKey returns the LogKey whose key is raw, as Raw gave it, or an
// error wrapping ErrInvalid unless raw is exactly 32 bytes, not all zero.
// It keeps a copy, so a later change to raw does not change the key. Its
// errors never show raw.
func ParseLogKey(raw []byte) (LogKey, error) {
	var b [logKeyBytes]byte
	if len(raw) != len(b) {
		return LogKey{}, refuse("the stored security log key is %s long, but a security log key is %s",
			count(uint64(len(raw)), "byte", "bytes"), count(uint64(len(b)), "byte", "bytes"))
	}
	copy(b[:], raw)
	if b == ([logKeyBytes]byte{}) {
		return LogKey{}, refuse("the stored security log key's 32 bytes are all zero")
	}
	return NewLogKey(b)
}

// Raw returns a copy of the key's 32 bytes, to seal before they are
// stored; nil for the zero LogKey.
func (k LogKey) Raw() []byte {
	if k.secret == nil {
		return nil
	}
	b := k.secret()
	return b[:]
}

// Format prints the LogKey as [redacted], whatever the verb and flags.
func (LogKey) Format(f fmt.State, _ rune) {
	io.WriteString(f, redacted) //nolint:errcheck // fmt.State writes into fmt's own buffer, which cannot fail, and Format has no error to return
}

// MarshalText returns [redacted], so encoding/json and slog's handlers,
// which use it, never show the key.
func (LogKey) MarshalText() ([]byte, error) {
	return []byte(redacted), nil
}

// LogMAC is an HMAC-SHA-256 under a LogKey: an entry's, or a head's. It is
// no secret. The zero LogMAC is none: the previous MAC of an account's
// first entry, and the last MAC of a log with no entry yet.
type LogMAC [sha256.Size]byte

// ParseLogMAC returns the LogMAC whose bytes are b, as Bytes gave them, or
// false unless b is exactly 32 bytes.
func ParseLogMAC(b []byte) (LogMAC, bool) {
	var m LogMAC
	if len(b) != len(m) {
		return LogMAC{}, false
	}
	copy(m[:], b)
	return m, true
}

// Bytes returns a copy of the MAC's 32 bytes, as they are stored.
func (m LogMAC) Bytes() []byte {
	return m[:]
}

// LogSeq numbers an account's log entries in the order they were made: 1
// for its first, then 2, 3 and on, with no gap. The zero LogSeq numbers
// none, and so does a negative one, which a chain never holds.
type LogSeq int64

// LogField is one field of a log entry as its MAC covers it: some text, or
// none, as a column that is NULL holds none, which is not the same as
// empty text. The zero LogField holds none; LogText makes one that holds
// text.
type LogField struct {
	text string
	held bool
}

// LogText returns the LogField that holds s, which may be empty.
func LogText(s string) LogField {
	return LogField{text: s, held: true}
}

// LogRecord is what a LogKey signs: a LogEntry or a LogHead. Encode gives
// the bytes its MAC is over, which no other record of either kind shares.
//
//sumtype:decl
type LogRecord interface {
	Encode() []byte
	logRecord()
}

// The two records.
var (
	_ LogRecord = LogEntry{}
	_ LogRecord = LogHead{}
)

// The tags each encoding starts with, which keep an entry's encoding from
// ever being a head's, and a head's from being that of one with the other
// mark.
const (
	entryTag            = "pisati security log entry 1"
	headTag             = "pisati security log head 1"
	acknowledgedHeadTag = "pisati security log head 2"
)

// LogEntry is one entry of an account's security log, as its MAC covers
// it: the account's ID, the entry's number, the MAC of the entry before
// it (the zero LogMAC for the first), when it happened, in Unix
// milliseconds, and its other fields, in the order the caller keeps.
type LogEntry struct {
	User   UserID
	Seq    LogSeq
	Prev   LogMAC
	At     int64
	Fields []LogField
}

func (LogEntry) logRecord() {}

// Encode returns the bytes the entry's MAC is over: the tag
// "pisati security log entry 1", its length first as a uvarint; then
// the user and the number, each as a varint, the previous MAC's 32 bytes
// and the time, as a varint; then the count of fields as a uvarint, and
// each field as a byte, 0 for none and 1 for text, followed, for text, by
// its length as a uvarint and its bytes. Every part has a fixed length or
// says its own, so no two entries share an encoding.
func (e LogEntry) Encode() []byte {
	b := appendText(nil, entryTag)
	b = binary.AppendVarint(b, int64(e.User))
	b = binary.AppendVarint(b, int64(e.Seq))
	b = append(b, e.Prev[:]...)
	b = binary.AppendVarint(b, e.At)
	b = binary.AppendUvarint(b, uint64(len(e.Fields)))
	for _, f := range e.Fields {
		if !f.held {
			b = append(b, 0)
			continue
		}
		b = appendText(append(b, 1), f.text)
	}
	return b
}

// LogHead is the end of an account's chain, as the account's row holds
// it: the account's ID, the number of its newest entry and that entry's
// MAC, and the highest number the retention's sweep removed. The zero
// numbers and MAC are those of a log with no entry yet.
//
// Acknowledged says that the chain begins again at the entry after
// Swept, which has no previous MAC: an operator acknowledged that the
// entries up to Swept no longer match what Pisati wrote. Those may still
// be there, and are not proven.
type LogHead struct {
	User         UserID
	Seq          LogSeq
	Last         LogMAC
	Swept        LogSeq
	Acknowledged bool
}

func (LogHead) logRecord() {}

// Encode returns the bytes the head's MAC is over: the tag
// "pisati security log head 1", or "pisati security log head 2" for an
// Acknowledged one, its length first as a uvarint, then the user and the
// number, each as a varint, the last MAC's 32 bytes and the swept number,
// as a varint.
func (h LogHead) Encode() []byte {
	tag := headTag
	if h.Acknowledged {
		tag = acknowledgedHeadTag
	}
	b := appendText(nil, tag)
	b = binary.AppendVarint(b, int64(h.User))
	b = binary.AppendVarint(b, int64(h.Seq))
	b = append(b, h.Last[:]...)
	return binary.AppendVarint(b, int64(h.Swept))
}

// appendText appends s to b, its length first, as a uvarint.
func appendText(b []byte, s string) []byte {
	return append(binary.AppendUvarint(b, uint64(len(s))), s...)
}

// Sign returns r's MAC under k: HMAC-SHA-256 of r.Encode(). It returns an
// error wrapping ErrInvalid for the zero LogKey, which signs nothing.
func (k LogKey) Sign(r LogRecord) (LogMAC, error) {
	if k.secret == nil {
		return LogMAC{}, refuse("auth.LogKey.Sign was given the zero LogKey, which is a bug in Pisati")
	}
	key := k.secret()
	mac := hmac.New(sha256.New, key[:])
	mac.Write(r.Encode())
	var m LogMAC
	mac.Sum(m[:0])
	return m, nil
}

// Verify reports whether m is r's MAC under k, comparing in constant
// time. Under the zero LogKey, no MAC is.
func (k LogKey) Verify(r LogRecord, m LogMAC) bool {
	want, err := k.Sign(r)
	if err != nil {
		return false
	}
	return hmac.Equal(want[:], m[:])
}

// ChainCheck checks one account's chain: its head, then its entries, fed
// to Next in the order of their numbers, and says, at End, whether the
// chain holds, and if not, the number of the first entry it cannot
// vouch for. It finds:
//   - a head whose MAC fails, or that has none: someone changed it;
//   - an entry whose MAC fails: someone changed it;
//   - a number missing or out of order, or an entry whose previous MAC is
//     not the MAC of the entry before: someone removed or moved one;
//   - fewer entries than the head says: someone removed the newest;
//   - a first entry after the number the head says was swept: someone
//     removed the oldest outside the retention's sweep;
//   - an entry past the head's number: someone added one.
//
// Of a chain whose head is Acknowledged, it reads past the entries up to
// the swept number, which are not proven, and checks those after it.
//
// It cannot find a chain and head that are both an older copy of their
// own: the key signed those too. A ChainCheck from NewChainCheck is for
// one chain.
type ChainCheck struct {
	key  LogKey
	head LogHead
	// bad is the first number the check cannot vouch for; 0 while it has
	// found nothing.
	bad LogSeq
	// next is the number the next entry must have, and prev the MAC it
	// must name as its previous one: known only once an entry has been
	// read, or from the start for a chain nothing was swept from.
	next      LogSeq
	prev      LogMAC
	prevKnown bool
}

// NewChainCheck returns the check of the chain whose head is h, with the
// head's MAC, m, under k. A head whose MAC fails, the zero LogMAC among
// them, breaks the chain at once, at the number after the swept one it
// holds.
func NewChainCheck(k LogKey, h LogHead, m LogMAC) *ChainCheck {
	c := &ChainCheck{key: k, head: h, next: h.Swept + 1, prevKnown: h.Swept == 0}
	if m == (LogMAC{}) || !k.Verify(h, m) {
		c.bad = h.Swept + 1
	}
	return c
}

// Next checks e, the next entry of the chain, whose MAC is m. Once the
// check has found the chain broken, Next changes nothing, and neither does
// it for an entry an Acknowledged head says is not proven.
func (c *ChainCheck) Next(e LogEntry, m LogMAC) {
	if c.bad != 0 || c.head.Acknowledged && e.Seq <= c.head.Swept {
		return
	}
	switch {
	case e.Seq != c.next, e.User != c.head.User:
		c.bad = c.next
	case c.prevKnown && e.Prev != c.prev, !c.key.Verify(e, m), e.Seq > c.head.Seq:
		c.bad = e.Seq
	default:
		c.next, c.prev, c.prevKnown = e.Seq+1, m, true
	}
}

// Broken returns the first number the check cannot vouch for, and true,
// once what it has read breaks the chain; and false while it does not.
func (c *ChainCheck) Broken() (LogSeq, bool) {
	return c.bad, c.bad != 0
}

// End returns what Broken does, once every entry has been read: and so
// also the number after the last entry read, and true, when the head says
// there are more, or when the last entry's MAC is not the head's.
func (c *ChainCheck) End() (LogSeq, bool) {
	if c.bad != 0 {
		return c.bad, true
	}
	switch {
	case c.next != c.head.Seq+1:
		return c.next, true
	case c.prevKnown && c.head.Seq > c.head.Swept && c.prev != c.head.Last:
		return c.head.Seq, true
	}
	return 0, false
}
