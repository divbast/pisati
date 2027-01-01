// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/importfile"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// MaxImportFiles is the most files one import takes.
const MaxImportFiles = 100

// FieldImportFiles is the files an import is given, which an
// *InvalidError names for none, Required, and for more than
// MaxImportFiles, TooLong.
const FieldImportFiles Field = "files"

// ImportFile is one file an import is given: the name the writer's
// computer gave it, and its bytes. Bytes past importfile.MaxFile only
// make the file too large, so a caller may stop reading one there.
type ImportFile struct {
	Name string
	Data []byte
}

// Imported is what became of one file of an import: its name; the
// draft it made, its public ID and kind, with what the writer is told
// of the file; or, when Refused is not nil, why it made none. Refused is
// an *importfile.RefusedError, an *InvalidError of a value the editor
// refuses, or a *ConflictError wrapping post.ErrPostLimit or
// post.ErrPageLimit.
type Imported struct {
	Name    string
	Post    account.PublicID
	Kind    post.Kind
	Notes   []importfile.Note
	Refused error
}

// ImportDeps is what NewImport builds Import from, each required: the
// store the blog is read from, and Posts, through which each draft is
// made, and whose renderer finds a text's hashtags.
type ImportDeps struct {
	Store *store.Store
	Posts *Posts
}

// Import makes drafts from the files a writer sends. Its methods are
// safe for concurrent use. The zero Import has no database: its methods
// return an error.
type Import struct {
	store *store.Store
	posts *Posts
}

// NewImport returns the Import d describes, or an error naming each
// dependency d lacks.
func NewImport(d ImportDeps) (*Import, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewImport was given a store that store.Open did not return, "+bug))
	}
	if d.Posts.Made() != nil {
		errs = append(errs, errors.New("app.NewImport was given no Posts that app.NewPosts made, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Import{store: d.Store, posts: d.Posts}, nil
}

// Made returns nil for an Import that NewImport made, and an error for
// any other, the zero Import and a nil one among them.
func (i *Import) Made() error {
	if i == nil || i.store == nil {
		return errors.New("app.Import was used without app.NewImport, " + bug)
	}
	return nil
}

// Files makes a draft in the blog blogID of the account of s from each
// of files, in order, and says what became of each. Each file is read
// by importfile.Read and made through Posts.Create, saved as HowSave
// under a key of its own, each in its own transaction, so that one
// file's refusal leaves the others. The key is made by fileKey, of key and
// the file, so that the same files sent again under the same key find the
// drafts they made, and another file makes its own.
// The zero key is none, and gives each file none. A page takes the
// place in the blog's menu after its last page's, and each page made
// after it the next, in the order of files; past MaxMenuPlace, they share
// it.
//
// It returns an *InvalidError of FieldImportFiles for no file, Required,
// and for more than MaxImportFiles, TooLong; ownedBlog's errors for
// blogID; and a *ConflictError wrapping ErrBlogSuspended for a suspended
// blog, before any file is read. A file Read refuses, and one Create
// refuses with an *InvalidError or the blog's limit of posts or pages,
// is that file's Refused. Any other error ends the import, and is
// returned with no result: the drafts made before it stay.
func (i *Import) Files(ctx context.Context, s Session, blogID account.PublicID, key CreateKey, files []ImportFile,
) ([]Imported, error) {
	if err := i.Made(); err != nil {
		return nil, err
	}
	switch {
	case len(files) == 0:
		return nil, &InvalidError{Field: FieldImportFiles, Reason: Required}
	case len(files) > MaxImportFiles:
		return nil, &InvalidError{Field: FieldImportFiles, Reason: TooLong}
	}
	var sw render.MathsSwitch
	var top int64
	if err := i.store.InReadTx(ctx, func(q *storedb.Queries) error {
		row, err := ownedBlog(ctx, q, s, blogID)
		if err != nil {
			return err
		}
		sw = mathsOf(row.Maths)
		if err := writable(row.Standing); err != nil {
			return err
		}
		top, err = q.HighestMenuPlace(ctx, row.ID)
		if err != nil {
			return fmt.Errorf("the last place in a blog's menu cannot be read: %w", err)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	core := i.posts.renderer.core
	tagsIn := func(text string, font render.Font) ([]string, error) {
		tags, err := core.Tags(text, font, sw)
		if err != nil {
			return nil, fmt.Errorf("the hashtags of an imported text cannot be found: %w", err)
		}
		written := make([]string, 0, len(tags))
		for _, t := range tags {
			written = append(written, t.Written())
		}
		return written, nil
	}
	out := make([]Imported, 0, len(files))
	for n, f := range files {
		im, err := i.file(ctx, s, blogID, fileKey(key, n, f), f, min(top+1, post.MaxMenuPlace), tagsIn)
		if err != nil {
			return nil, err
		}
		if im.Kind == post.KindPage && im.Refused == nil {
			top++
		}
		out = append(out, im)
	}
	return out, nil
}

// file makes a draft in the blog blogID of the account of s from f, under
// key, at the place menu in the blog's menu when it is a page, for Files.
func (i *Import) file(ctx context.Context, s Session, blogID account.PublicID, key CreateKey, f ImportFile, menu int64,
	tagsIn func(string, render.Font) ([]string, error),
) (Imported, error) {
	im := Imported{Name: f.Name}
	d, notes, err := importfile.Read(f.Name, f.Data, tagsIn)
	if _, ok := errors.AsType[*importfile.RefusedError](err); ok {
		im.Refused = err
		return im, nil
	}
	if err != nil {
		return Imported{}, err
	}
	im.Kind = d.Kind
	e := Edit{Title: d.Title, Text: d.Text, Lang: d.Lang, Date: d.Date, Font: d.Font, Dir: d.Dir, Kind: d.Kind}
	// A slug the front matter names is checked as the editor checks a
	// typed one; the file name's gets -2 and on when taken.
	if d.SlugGiven {
		e.Slug = d.Slug
	} else {
		e.SlugBase = d.Slug
	}
	if d.Kind == post.KindPage {
		e.Menu = strconv.FormatInt(menu, 10)
	}
	made, err := i.posts.Create(ctx, s, blogID, key, e, HowSave)
	if fileRefused(err) {
		im.Refused = err
		return im, nil
	}
	if err != nil {
		return Imported{}, err
	}
	im.Post, im.Notes = made.ID, notes
	return im, nil
}

// fileRefused reports whether err, from Posts.Create, refuses one file of
// an import: a value the editor refuses, or the blog at its limit of
// posts or pages.
func fileRefused(err error) bool {
	if _, ok := errors.AsType[*InvalidError](err); ok {
		return true
	}
	_, conflict := errors.AsType[*ConflictError](err)
	return conflict && (errors.Is(err, post.ErrPostLimit) || errors.Is(err, post.ErrPageLimit))
}

// fileKey returns the key of f, the file at place n of an import sent under
// key: the first 16 bytes of the SHA-256 of key; n and the length of f's
// name, each as 8 bytes, big-endian; the name; and f's bytes. It is the zero
// CreateKey for the zero key.
func fileKey(key CreateKey, n int, f ImportFile) CreateKey {
	if key == (CreateKey{}) {
		return CreateKey{}
	}
	b := slices.Clone(key[:])
	b = binary.BigEndian.AppendUint64(b, uint64(n)) //nolint:gosec // G115: n is a place in a slice, never negative
	b = binary.BigEndian.AppendUint64(b, uint64(len(f.Name)))
	b = slices.Concat(b, []byte(f.Name), f.Data)
	sum := sha256.Sum256(b)
	return CreateKey(sum[:16])
}
