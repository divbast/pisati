// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/riverqueue/river"

	"github.com/divbast/pisati/internal/core/post"
	"github.com/divbast/pisati/internal/store/storedb"
)

// IndexPostArgs are the arguments of the job that writes a post's
// writer's search document from its working copy: the post's ID alone,
// never its text or title. A job is queued once while one for the same
// post waits, and again while one runs, so that many autosaves queue one
// job, and a save made as a job reads the copy gets a job of its own.
type IndexPostArgs struct {
	Post post.ID `json:"post"`
}

// Kind returns index-post, the kind River runs IndexWorker for.
func (IndexPostArgs) Kind() string { return "index-post" }

// WaitingOnce has the job queued once by its arguments while one with the
// same waits (jobs.WaitingOnce).
func (IndexPostArgs) WaitingOnce() {}

// queueIndex queues, through j, in tx, the transaction of a write to the
// working copy of the post postID, the job that writes its writer's
// search document: so that an autosave never waits for the index.
func queueIndex(ctx context.Context, tx *sql.Tx, j Jobs, postID int64) error {
	if j == nil {
		return fmt.Errorf("the job that indexes a post must be queued, but nothing queues jobs here, %s", bug)
	}
	if _, err := j.InsertTx(ctx, tx, IndexPostArgs{Post: post.ID(postID)}); err != nil {
		return fmt.Errorf("the job that indexes a post's working copy cannot be queued: %w", err)
	}
	return nil
}

// reindexBlog queues, through j, in tx, the job that writes the writer's
// search document of each post of the blog id, read through q: drafts and
// pages too, as each document's text is read with the blog's maths
// switch.
func reindexBlog(ctx context.Context, tx *sql.Tx, q *storedb.Queries, j Jobs, id int64) error {
	ids, err := q.PostsOfBlogFrom(ctx, storedb.PostsOfBlogFromParams{BlogID: id, After: 0, Most: post.MaxPosts})
	if err != nil {
		return fmt.Errorf("a blog's posts cannot be read from the database: %w", err)
	}
	for _, p := range ids {
		if err := queueIndex(ctx, tx, j, p); err != nil {
			return err
		}
	}
	return nil
}

// IndexWorker runs index-post jobs: each writes, in one write
// transaction, the writer's search document of its post from the post's
// working copy as it is then. A post that is gone is a success, as its
// documents went with it.
type IndexWorker struct {
	river.WorkerDefaults[IndexPostArgs]

	r *Renderer
}

// NewIndexWorker returns the worker of index-post jobs, which takes the
// plain text of each post with r, or an error for a nil r.
func NewIndexWorker(r *Renderer) (*IndexWorker, error) {
	if r == nil {
		return nil, errors.New("app.NewIndexWorker was given no Renderer, " + bug)
	}
	return &IndexWorker{r: r}, nil
}

// Work runs the job j. Arguments that name no post, which no Pisati
// queues, cancel it, as no try would do better.
func (w *IndexWorker) Work(ctx context.Context, j *river.Job[IndexPostArgs]) error {
	id := j.Args.Post
	if id <= 0 {
		return river.JobCancel(fmt.Errorf("an index job names the post %d, which is none, %s", id, bug))
	}
	return w.r.store.InTx(ctx, func(q *storedb.Queries) error {
		_, err := indexWriter(ctx, q, w.r, int64(id))
		return err
	})
}
