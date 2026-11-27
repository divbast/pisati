// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package throttle

import (
	"context"
	"crypto/sha256"
	"sync"
)

// DefaultTableSize is how many subjects a Table holds by default: 65,536.
const DefaultTableSize = 1 << 16

// Table keeps the failures of subjects in memory, for subjects a caller
// keeps no record of in its storage, so that a Throttle judges them by its
// subject policy, Options.Subject, as it judges the subjects the caller
// keeps, and the waits show nothing of which a subject is. It keeps no
// devices. Its memory is bounded: it holds at most its size of subjects,
// each by its key's SHA-256, whatever the key's length. A failure of a
// new subject when it is full forgets the subject whose last failure is
// the oldest; a subject reset to no failures is forgotten at once. What
// it holds is lost when the program stops.
//
// So a table forgets: a flood of new subjects takes the counts of those
// failed longest ago, and a restart takes them all, after which their
// attempts are free again. It suits a caller that can bear that, for
// subjects it keeps apart from all others. A caller that must not tell
// subjects apart by how they are kept, or must keep their counts across
// a flood and a restart, keeps every subject in its own storage instead.
//
// Make one with NewTable. Its methods are safe for concurrent use. A nil
// Table, or one NewTable did not make, holds nothing, and its Counters
// return errors.
type Table struct {
	mu    sync.Mutex
	size  int
	byKey map[[sha256.Size]byte]*entry
	// newest and oldest end the list of entries in the order of their
	// last failures.
	newest, oldest *entry
}

// entry is one subject the table holds: its key's SHA-256, its failures,
// and its neighbours in the list of entries.
type entry struct {
	key          [sha256.Size]byte
	failures     Failures
	newer, older *entry
}

// NewTable returns an empty Table that holds at most size subjects, or an
// error wrapping ErrInvalid when size is below 1.
func NewTable(size int) (*Table, error) {
	if size < 1 {
		return nil, invalid("throttle.NewTable was given the size %d, but a table holds 1 subject or more", size)
	}
	return &Table{size: size, byKey: make(map[[sha256.Size]byte]*entry)}, nil
}

// Counters returns the counters of the subject key, as the table keeps
// them: its own, and no device.
func (t *Table) Counters(key string) TableCounters {
	return TableCounters{table: t, key: sha256.Sum256([]byte(key))}
}

// Len returns how many subjects t holds: never more than its size. A nil
// Table holds none.
func (t *Table) Len() int {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.byKey)
}

// made returns an error unless NewTable made t.
func (t *Table) made() error {
	if t == nil || t.byKey == nil {
		return misused("a throttle.Table was used that throttle.NewTable did not make")
	}
	return nil
}

// failures returns the failures of key, the zero Failures when t holds
// none. It is called with t.mu held.
func (t *Table) failures(key [sha256.Size]byte) Failures {
	if e, ok := t.byKey[key]; ok {
		return e.failures
	}
	return Failures{}
}

// store keeps f as the failures of key: it forgets key for f with no
// failures, and otherwise makes key the subject whose last failure is the
// newest, forgetting the oldest when the table is full and key is new. It
// is called with t.mu held.
func (t *Table) store(key [sha256.Size]byte, f Failures) {
	e, held := t.byKey[key]
	switch {
	case f.Count <= 0:
		if held {
			t.remove(e)
		}
	case held:
		e.failures = f
		t.unlink(e)
		t.pushNewest(e)
	default:
		if len(t.byKey) >= t.size {
			t.remove(t.oldest)
		}
		e = &entry{key: key, failures: f}
		t.byKey[key] = e
		t.pushNewest(e)
	}
}

// remove forgets e. It is called with t.mu held.
func (t *Table) remove(e *entry) {
	t.unlink(e)
	delete(t.byKey, e.key)
}

// unlink takes e out of the list of entries. It is called with t.mu held.
func (t *Table) unlink(e *entry) {
	if e.newer != nil {
		e.newer.older = e.older
	} else {
		t.newest = e.older
	}
	if e.older != nil {
		e.older.newer = e.newer
	} else {
		t.oldest = e.newer
	}
	e.newer, e.older = nil, nil
}

// pushNewest puts e at the newest end of the list of entries. It is
// called with t.mu held.
func (t *Table) pushNewest(e *entry) {
	e.older = t.newest
	if t.newest != nil {
		t.newest.newer = e
	}
	t.newest = e
	if t.oldest == nil {
		t.oldest = e
	}
}

// TableCounters are one subject's Counters in a Table, as Table.Counters
// returns them. The zero TableCounters belong to no Table: their methods
// that read or write the subject return an error.
type TableCounters struct {
	table *Table
	key   [sha256.Size]byte
}

// Subject returns the subject's failures; it never blocks.
func (c TableCounters) Subject(context.Context) (Failures, error) {
	if err := c.table.made(); err != nil {
		return Failures{}, err
	}
	c.table.mu.Lock()
	defer c.table.mu.Unlock()
	return c.table.failures(c.key), nil
}

// Device returns false: the table keeps no devices.
func (TableCounters) Device(context.Context) (Failures, bool, error) {
	return Failures{}, false, nil
}

// UpdateSubject stores next's result as the subject's failures, with the
// table's lock held throughout: a result that changes nothing leaves the
// subject where it is among the others.
func (c TableCounters) UpdateSubject(_ context.Context, next func(Failures) Failures) error {
	if err := c.table.made(); err != nil {
		return err
	}
	c.table.mu.Lock()
	defer c.table.mu.Unlock()
	cur := c.table.failures(c.key)
	if f := next(cur); f.Count != cur.Count || !f.Last.Equal(cur.Last) {
		c.table.store(c.key, f)
	}
	return nil
}

// UpdateDevice returns false: the table keeps no devices.
func (TableCounters) UpdateDevice(context.Context, func(Failures) Failures) (bool, error) {
	return false, nil
}
