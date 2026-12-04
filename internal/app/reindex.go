// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/riverqueue/river"

	"github.com/divbast/pisati/internal/core/render"
	"github.com/divbast/pisati/internal/jobs"
	"github.com/divbast/pisati/internal/store/storedb"
	"github.com/divbast/pisati/internal/tokenizer"
)

// ReindexBatch is the most posts one try of a texts reindex writes the
// search documents of, in one transaction: each has at most two, so a
// try writes at most 100 documents, and the write lock is held briefly.
const ReindexBatch = 50

// ReindexPart is what a reindex job makes again. Its values are spelt as
// a job's arguments hold them. The zero ReindexPart is none, which a job
// refuses.
type ReindexPart string

// The parts.
const (
	// ReindexWords is the words index, rebuilt from the documents as they
	// are, in one statement: queued when the tokenizer's version alone
	// differs from the one the index was made with.
	ReindexWords ReindexPart = "words"
	// ReindexTexts is every post's documents, written again from the
	// posts, a batch at a time, after the words index is rebuilt if the
	// tokenizer's version differs too: queued when the plain text's
	// version differs, whatever the tokenizer's.
	ReindexTexts ReindexPart = "texts"
)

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
	switch a.Part {
	case ReindexWords:
		if a.After != 0 {
			return fmt.Errorf("a reindex job of the words index starts after %d, but it has no batches, %s", a.After, bug)
		}
	case ReindexTexts:
		if a.After < 0 {
			return fmt.Errorf("a reindex job starts after %d, below every ID, %s", a.After, bug)
		}
	default:
		return fmt.Errorf("a reindex job has the part %q, which is none, %s", a.Part, bug)
	}
	return nil
}

// QueueReindex queues, through j, the job that makes the search indexes
// again when the database says they were made with another version of
// the tokenizer (tokenizer.Version) or of the plain text
// (render.TextVersion) than this Pisati's: the texts part when the text's
// differs, which covers both, else the words part when the tokenizer's
// does; and logs which. It queues nothing while both are current, and
// nothing while the same job waits.
func (r *Renderer) QueueReindex(ctx context.Context, j Jobs) error {
	return inSQLTx(ctx, r.store, func(tx *sql.Tx, q *storedb.Queries, ops *opLog) error {
		state, err := q.SearchState(ctx)
		if err != nil {
			return fmt.Errorf("the versions the search indexes were made with cannot be read from the database: %w", err)
		}
		var part ReindexPart
		switch {
		case state.TextVersion != render.TextVersion:
			part = ReindexTexts
		case state.TokenizerVersion != tokenizer.Version:
			part = ReindexWords
		default:
			return nil
		}
		if j == nil {
			return errors.New("app.Renderer.QueueReindex was given nothing to queue jobs with, " + bug)
		}
		queued, err := j.InsertTx(ctx, tx, ReindexArgs{Part: part})
		if err != nil {
			return fmt.Errorf("the job that makes the search indexes again cannot be queued: %w", err)
		}
		if !queued {
			return nil
		}
		log := r.log
		ops.add(func(ctx context.Context) {
			log.InfoContext(ctx, "the search indexes were made by another version of Pisati and were queued to be "+
				"made again", "part", string(part), "tokenizer", state.TokenizerVersion, "text", state.TextVersion)
		})
		return nil
	})
}

// ReindexWorker runs reindex jobs. A words job rebuilds the words index
// from the documents, and records the tokenizer's version, in one
// transaction. Each try of a texts job, in one transaction, first
// rebuilds the words index if the tokenizer's version differs from the
// one recorded, so that the documents' old entries are removed as they
// were cut; then writes again the documents of at most ReindexBatch
// posts, those with IDs above its After, in order: each post's writer's
// document from its working copy, and its public one from its public
// revision, deleted when it has none. While more may remain it queues the
// next try; the last records both versions.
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
		state, err := q.SearchState(ctx)
		if err != nil {
			return fmt.Errorf("the versions the search indexes were made with cannot be read from the database: %w", err)
		}
		if state.TokenizerVersion != tokenizer.Version {
			if err := q.RebuildSearchWords(ctx); err != nil {
				return fmt.Errorf("the words search index cannot be rebuilt in the database: %w", err)
			}
			state.TokenizerVersion = tokenizer.Version
			if err := q.SetSearchState(ctx, storedb.SetSearchStateParams(state)); err != nil {
				return fmt.Errorf("the versions the search indexes were made with cannot be saved: %w", err)
			}
		}
		if a.Part == ReindexWords {
			log := w.r.log
			ops.add(func(ctx context.Context) {
				log.InfoContext(ctx, "the words search index was rebuilt", "tokenizer", int64(tokenizer.Version))
			})
			return nil
		}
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
		if _, err := indexWriter(ctx, q, r, id); err != nil {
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
		TokenizerVersion: tokenizer.Version, TextVersion: render.TextVersion,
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
