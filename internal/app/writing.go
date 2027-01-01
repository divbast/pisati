// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// Writing reads and saves a writer's editor preference.
type Writing struct {
	store *store.Store
}

// NewWriting makes the writing use case backed by db.
func NewWriting(db *store.Store) *Writing {
	return &Writing{store: db}
}

// Editor reads the editor chosen by the writer of s. It asks for no step-up.
func (w *Writing) Editor(ctx context.Context, s Session) (account.Editor, error) {
	acct, err := writerOf(s)
	if err != nil {
		return account.EditorPad, err
	}
	q, err := w.queries()
	if err != nil {
		return account.EditorPad, err
	}
	return editorOf(ctx, q, acct.ID)
}

// SetEditor saves to as the editor chosen by the writer of s. It asks for no step-up.
func (w *Writing) SetEditor(ctx context.Context, s Session, to account.Editor) error {
	acct, err := writerOf(s)
	if err != nil {
		return err
	}
	editor := to.String()
	if editor == "" {
		return fmt.Errorf("app.Writing.SetEditor was given an unknown editor: %w", account.ErrInvalid)
	}
	q, err := w.queries()
	if err != nil {
		return err
	}
	if err := q.SetEditor(ctx, storedb.SetEditorParams{Editor: editor, ID: int64(acct.ID)}); err != nil {
		return fmt.Errorf("the account's editor cannot be saved in the database: %w", err)
	}
	return nil
}

func (w *Writing) queries() (*storedb.Queries, error) {
	if w != nil {
		if q := w.store.Queries(); q != nil {
			return q, nil
		}
	}
	return nil, errors.New("app.Writing was used without a store, " + bug)
}

func editorOf(ctx context.Context, q *storedb.Queries, user auth.UserID) (account.Editor, error) {
	s, err := q.EditorOf(ctx, int64(user))
	if err != nil {
		return account.EditorPad, fmt.Errorf("the account's editor cannot be read from the database: %w", err)
	}
	editor, ok := account.ParseEditor(s)
	if !ok {
		return account.EditorPad, fmt.Errorf("the account's editor in the database is unknown: %w", account.ErrInvalid)
	}
	return editor, nil
}
