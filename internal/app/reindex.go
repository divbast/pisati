// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/store/storedb"
	"github.com/pisati-platform/pisati/internal/tokenizer"
)

// ReindexBatch is the most posts one try of a texts reindex writes the
// search documents of, in one transaction: each has at most two, so a
// try writes at most 100 documents, and the write lock is held briefly.
const ReindexBatch = 50

// ReindexPart is what a reindex job makes again. Its values are spelt as
// a job's arguments hold them. The zero ReindexPart is none, which a job
// refuses.
type ReindexPart string

// ReindexTexts is every post's documents, written again from the posts,
// a batch at a time: queued when the plain text's version differs from
// the one the documents were written with. It is the one part: the words
// index made by another tokenizer is rebuilt as Pisati starts
// (Renderer.QueueReindex), never by a job.
const ReindexTexts ReindexPart = "texts"

// ReindexArgs are a reindex job's arguments: its part, and, for texts,
// After, the ID of the last post the try before it wrote, 0 for the
// first. A job is queued once by its arguments while one with the same
// waits, and again while one runs.
type ReindexArgs struct {
	Part  ReindexPart `json:"part"`
	After int64       `json:"after"`
}

// Kind returns reindex, the kind River runs ReindexWorker for.
func (ReindexArgs) Kind() string { return "reindex" }

// WaitingOnce has the job queued once by its arguments while one with the
// same waits (jobs.WaitingOnce): a start while one waits queues no second.
func (ReindexArgs) WaitingOnce() {}

// check returns an error, a bug, for arguments no reindex job takes.
func (a ReindexArgs) check() error {
	if a.Part != ReindexTexts {
		return fmt.Errorf("a reindex job has the part %q, which is none, %s", a.Part, bug)
	}
	if a.After < 0 {
		return fmt.Errorf("a reindex job starts after %d, below every ID, %s", a.After, bug)
	}
	return nil
}

// QueueReindex makes the search indexes current as Pisati starts, before
// it serves. When the database says the words index was made under
// another tokenizer.Fingerprint, by another version of the tokenizer or
// under other Unicode tables, it rebuilds that index from the documents
// and records this one, at once, in one transaction: a document's entries
// must be removed as they were cut, so no document may be written while
// the index and the tokenizer differ. When the documents were written
// from another version of the plain text (render.TextVersion), it queues,
// through j, the job that writes them all again, unless the same job
// waits. It logs what it did.
func (r *Renderer) QueueReindex(ctx context.Context, j Jobs) error {
	return inSQLTx(ctx, r.store, func(tx *sql.Tx, q *storedb.Queries, ops *opLog) error {
		state, err := q.SearchState(ctx)
		if err != nil {
			return fmt.Errorf("the versions the search indexes were made with cannot be read from the database: %w", err)
		}
		log := r.log
		if was := state.TokenizerVersion; was != tokenizer.Fingerprint() {
			if err := q.RebuildSearchWords(ctx); err != nil {
				return fmt.Errorf("the words search index cannot be rebuilt in the database: %w", err)
			}
			state.TokenizerVersion = tokenizer.Fingerprint()
			if err := q.SetSearchState(ctx, storedb.SetSearchStateParams(state)); err != nil {
				return fmt.Errorf("the versions the search indexes were made with cannot be saved: %w", err)
			}
			ops.add(func(ctx context.Context) {
				log.InfoContext(ctx, "the words search index was made by another version of Pisati and was rebuilt",
					"was", was, "tokenizer", tokenizer.Identity())
			})
		}
		if state.TextVersion == render.TextVersion {
			return nil
		}
		if j == nil {
			return errors.New("app.Renderer.QueueReindex was given nothing to queue jobs with, " + bug)
		}
		queued, err := j.InsertTx(ctx, tx, ReindexArgs{Part: ReindexTexts})
		if err != nil {
			return fmt.Errorf("the job that indexes every post again cannot be queued: %w", err)
		}
		if !queued {
			return nil
		}
		was := state.TextVersion
		ops.add(func(ctx context.Context) {
			log.InfoContext(ctx, "the search documents were written by another version of Pisati and were queued to "+
				"be written again", "was", was, "text", int64(render.TextVersion))
		})
		return nil
	})
}

// ReindexWorker runs reindex jobs: each try, in one transaction, writes
// again the documents of at most ReindexBatch posts, those with IDs above
// its After, in order: each post's writer's document from its working
// copy, and its public one from its public revision, deleted when it has
// none. While more may remain it queues the next try; the last records
// the plain text's version.
type ReindexWorker struct {
	river.WorkerDefaults[ReindexArgs]

	r *Renderer
}

// NewReindexWorker returns the worker of reindex jobs, which takes the
// plain text of each post with r, or an error for a nil r.
func NewReindexWorker(r *Renderer) (*ReindexWorker, error) {
	if r == nil {
		return nil, errors.New("app.NewReindexWorker was given no Renderer, " + bug)
	}
	return &ReindexWorker{r: r}, nil
}

// Work runs one try of the job j. Arguments no reindex job takes cancel
// it, as no try would do better.
func (w *ReindexWorker) Work(ctx context.Context, j *river.Job[ReindexArgs]) error {
	a := j.Args
	if err := a.check(); err != nil {
		return river.JobCancel(err)
	}
	return inSQLTx(ctx, w.r.store, func(tx *sql.Tx, q *storedb.Queries, ops *opLog) error {
		return w.r.reindexTexts(ctx, tx, q, ops, a)
	})
}

// reindexTexts runs one try of a texts job with arguments a, through q,
// in tx: see ReindexWorker.
func (r *Renderer) reindexTexts(ctx context.Context, tx *sql.Tx, q *storedb.Queries, ops *opLog, a ReindexArgs) error {
	ids, err := q.PostIDsFrom(ctx, storedb.PostIDsFromParams{After: a.After, Most: ReindexBatch})
	if err != nil {
		return fmt.Errorf("the posts to index again cannot be read from the database: %w", err)
	}
	for _, id := range ids {
		if err := indexWriter(ctx, q, r, id); err != nil {
			return err
		}
		if err := indexPublic(ctx, q, r, id); err != nil {
			return err
		}
	}
	more := len(ids) == ReindexBatch
	if more {
		if err := queueReindex(ctx, tx, ReindexArgs{Part: ReindexTexts, After: ids[len(ids)-1]}); err != nil {
			return err
		}
	} else if err := q.SetSearchState(ctx, storedb.SetSearchStateParams{
		TokenizerVersion: tokenizer.Fingerprint(), TextVersion: render.TextVersion,
	}); err != nil {
		return fmt.Errorf("the versions the search indexes were made with cannot be saved: %w", err)
	}
	log, n := r.log, len(ids)
	ops.add(func(ctx context.Context) {
		log.InfoContext(ctx, "posts were indexed again", "posts", n, "left", more)
	})
	return nil
}

// queueReindex queues the next try of a reindex job, a, in tx, through
// the Client running the job.
func queueReindex(ctx context.Context, tx *sql.Tx, a ReindexArgs) error {
	if _, err := (jobs.Running{}).InsertTx(ctx, tx, a); err != nil {
		return fmt.Errorf("the next try of the job that indexes posts again cannot be queued: %w", err)
	}
	return nil
}

// ErrSearchIndexStale is a deletion refused because the database says its
// words index was made under another tokenizer.Fingerprint, which only
// QueueReindex, as Pisati serves, rebuilds: the deleted documents'
// entries would be removed as this tokenizer cuts them, and the old ones
// left in the index.
var ErrSearchIndexStale = errors.New("the words search index was made by another version of Pisati and is not " +
	"rebuilt yet")

// searchIndexCurrent returns ErrSearchIndexStale while the words index
// was made under another fingerprint than this tokenizer's, read through
// q. A database no index was made in yet, which records 0, holds no
// document: QueueReindex records the fingerprint before any is written.
func searchIndexCurrent(ctx context.Context, q *storedb.Queries) error {
	state, err := q.SearchState(ctx)
	if err != nil {
		return fmt.Errorf("the versions the search indexes were made with cannot be read from the database: %w", err)
	}
	if was := state.TokenizerVersion; was != 0 && was != tokenizer.Fingerprint() {
		return ErrSearchIndexStale
	}
	return nil
}
