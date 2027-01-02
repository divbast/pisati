// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/importfile"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// blogImportPattern is a blog's import page, whose form imports files.
const blogImportPattern = "/blogs/{blog}/import"

// The import form's fields: the files, and its send-once key, which the
// page draws as the pad draws a new post's.
const (
	importFilesField = app.FieldImportFiles
	importKeyField   = app.Field("key")
)

// importMB is ImportLimit in megabytes, as the import page says it.
const importMB = int(httpx.ImportLimit >> 20)

// isImport reports whether r came to the route of the import form.
func isImport(r *http.Request) bool {
	return r.Pattern == "POST "+blogImportPattern
}

// importView is what the import page shows: its heading; the form, where
// it posts and the key it sends, or, after an import, what became of
// each file; and what was wrong, "" for nothing.
type importView struct {
	heading, action, key, problem string
	results                       []importRow
}

// importRow is one file of an import as the result shows it: its place,
// which ids its name, its name, whether it made a draft, the link to the
// draft and its text, and the lines under it: its notes, or why it was
// refused.
type importRow struct {
	id, name       string
	made           bool
	edit, editText string
	lines          []string
}

// errTooManyFiles is a form of more than app.MaxImportFiles files.
var errTooManyFiles = errors.New("the form holds more files than an import takes")

// importForm is the import form as it was read: its key, false when it
// sent none that is a key, and its files.
type importForm struct {
	key   app.CreateKey
	keyed bool
	files []app.ImportFile
}

// readImport reads the import form r posts, a part at a time, never
// holding more of a file than importfile.MaxFile and a byte, and never
// writing anything to disk. A part that is neither the files nor the key
// is skipped, as a file part with no name is: a browser sends one for a
// field with no file chosen. The key is read wherever it comes, as
// nothing is made until every part is read. It stops at the file after
// app.MaxImportFiles with errTooManyFiles. Any other error is the body's
// own: an *http.MaxBytesError past ImportLimit, or a body that is not a
// form in parts.
func readImport(r *http.Request) (importForm, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return importForm{}, err
	}
	var f importForm
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return f, nil
		}
		if err != nil {
			return importForm{}, err
		}
		if err := f.read(part); err != nil {
			return importForm{}, errors.Join(err, part.Close())
		}
		if err := part.Close(); err != nil {
			return importForm{}, err
		}
	}
}

// read reads part into f, as readImport says.
func (f *importForm) read(part *multipart.Part) error {
	switch part.FormName() {
	case string(importKeyField):
		// A key is 32 hex digits: a byte more tells a longer value apart.
		b, err := io.ReadAll(io.LimitReader(part, 33))
		if err != nil {
			return err
		}
		f.key, f.keyed = parseDraftKey(string(b))
	case string(importFilesField):
		name := part.FileName()
		if name == "" {
			return nil
		}
		if len(f.files) == app.MaxImportFiles {
			return errTooManyFiles
		}
		data, err := io.ReadAll(io.LimitReader(part, importfile.MaxFile+1))
		if err != nil {
			return err
		}
		f.files = append(f.files, app.ImportFile{Name: name, Data: data})
	}
	return nil
}

// importPage serves the import page of the blog the path names, the
// account's own, with a fresh key.
func (s *Site) importPage(w http.ResponseWriter, r *http.Request) {
	id, ok := s.blogOf(w, r)
	if !ok {
		return
	}
	s.showImport(w, r, id, http.StatusOK, "")
}

// showImport answers with status and the import form of the blog id,
// with a fresh key, saying problem above it: the site's 404 page for a
// blog of another account, and for none. A suspended blog's form says it
// can't be changed.
func (s *Site) showImport(w http.ResponseWriter, r *http.Request, id account.PublicID, status int, problem string) {
	sess, _ := SessionFrom(r.Context())
	b, err := s.blogs.Get(r.Context(), sess, id)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	l := msg.English
	if problem == "" && b.Standing == blog.StandingSuspended {
		problem = msg.EditingRefused(l)
	}
	v := importView{
		heading: msg.ImportTitle(l, b.Blog.Settings.Title.String()), action: blogHref(id, "/import"),
		key: newDraftKey(), problem: problem,
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, status, v.heading, importContent(l, v))
}

// importPost answers the import form: its files go to app.Import.Files
// under the form's key, so that the same form sent again makes nothing
// new and answers as the first time, and the answer, 200, is the page
// that says what became of each file. The form is read only once the
// blog is found to be the account's. A form of too many files, or past
// ImportLimit, is the form again, 413, saying so; one with no file, or
// whose key is missing or malformed, which only a form built by hand
// sends, the form again, 400, asking for a file, as the writer can only
// choose the files again on a new form; a suspended blog, before its form
// is read, 409, saying it can't be changed.
func (s *Site) importPost(w http.ResponseWriter, r *http.Request) {
	id, ok := s.blogOf(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	b, err := s.blogs.Get(r.Context(), sess, id)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	l := msg.English
	// A suspended blog takes no import, so its form is never read.
	if b.Standing == blog.StandingSuspended {
		s.showImport(w, r, id, http.StatusConflict, msg.EditingRefused(l))
		return
	}
	f, err := readImport(r)
	_, tooLarge := errors.AsType[*http.MaxBytesError](err)
	switch {
	case tooLarge || errors.Is(err, errTooManyFiles):
		s.showImport(w, r, id, http.StatusRequestEntityTooLarge, msg.ImportTooMuch(l, app.MaxImportFiles, importMB))
		return
	case err != nil:
		s.WriteError(w, r, &app.InvalidError{Field: importFilesField, Reason: app.Malformed})
		return
	case !f.keyed:
		s.showImport(w, r, id, http.StatusBadRequest, msg.ImportNoFile(l))
		return
	}
	results, err := s.imports.Files(r.Context(), sess, id, f.key, f.files)
	if err != nil {
		s.importRefused(w, r, id, err)
		return
	}
	title := b.Blog.Settings.Title.String()
	v := importView{results: make([]importRow, 0, len(results))}
	made := 0
	for n, im := range results {
		row := importRowOf(l, n, im)
		if row.made {
			made++
		}
		v.results = append(v.results, row)
	}
	v.heading = msg.ImportResultTitle(l, title, made, len(results)-made)
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, http.StatusOK, v.heading, importContent(l, v))
}

// The imports the site serves at once: each may hold a form of up to
// ImportLimit while it is read, so the site holds no more than this many
// of them, whichever accounts send them.
const (
	// maxImports is how many imports the site serves at once.
	maxImports = 4
	// importsBusyWait is how long a client is asked to wait when the
	// site is serving maxImports imports already, or one of its account.
	importsBusyWait = 10 * time.Second
)

// importSeconds is how many seconds the files of an import may take to
// arrive: how long the server reads any request.
func importSeconds() int { return int(httpx.DefaultTimeouts().Read.Seconds()) }

// importLimited serves next only while the site serves no import of the
// account of the request's session, and fewer than maxImports in all, and
// the account has imports left in its bucket of the import limiter, and
// otherwise answers 429 as every limiter does. So no account holds more
// than one of the site's places. An import refused for the first two
// takes nothing from its account's bucket.
func (s *Site) importLimited(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess, _ := SessionFrom(r.Context())
		id := sess.Account().PublicID
		if _, busy := s.importing.LoadOrStore(id, nil); busy {
			httpx.RefuseTooMany(w, r, importsBusyWait, s)
			return
		}
		defer s.importing.Delete(id)
		select {
		case s.importSlots <- struct{}{}:
			defer func() { <-s.importSlots }()
		default:
			httpx.RefuseTooMany(w, r, importsBusyWait, s)
			return
		}
		if wait, ok := s.importLimit.AdmitKey(id.String()); !ok {
			httpx.RefuseTooMany(w, r, wait, s)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// importRefused answers an import of the blog id that err refused as a
// whole: no file, the form again, 400; too many, 413; a suspended blog,
// 409; any other as WriteError answers it.
func (s *Site) importRefused(w http.ResponseWriter, r *http.Request, id account.PublicID, err error) {
	l := msg.English
	if inv, ok := errors.AsType[*app.InvalidError](err); ok && inv.Field == app.FieldImportFiles {
		if inv.Reason == app.TooLong {
			s.showImport(w, r, id, http.StatusRequestEntityTooLarge, msg.ImportTooMuch(l, app.MaxImportFiles, importMB))
			return
		}
		s.showImport(w, r, id, http.StatusBadRequest, msg.ImportNoFile(l))
		return
	}
	if _, conflict := errors.AsType[*app.ConflictError](err); conflict && errors.Is(err, app.ErrBlogSuspended) {
		s.showImport(w, r, id, http.StatusConflict, msg.EditingRefused(l))
		return
	}
	s.WriteError(w, r, err)
}

// importRowOf returns im, the file at place n of an import, as the
// result shows it.
func importRowOf(l msg.Lang, n int, im app.Imported) importRow {
	row := importRow{id: fmt.Sprintf("import-%d", n), name: im.Name}
	if im.Refused != nil {
		row.lines = importRefusal(l, im.Refused)
		return row
	}
	row.made, row.edit, row.editText = true, padPath(im.Post), msg.ImportEditDraft(l)
	if im.Kind == post.KindPage {
		row.editText = msg.ImportEditPage(l)
	}
	for _, note := range im.Notes {
		switch note := note.(type) {
		case importfile.KeysNotUsed:
			row.lines = append(row.lines, msg.ImportKeysNotUsed(l, note.Keys))
		case importfile.TagsLeftOut:
			row.lines = append(row.lines, msg.ImportTagsLeftOut(l, note.Tags))
		case importfile.FrontMatterUnread:
			row.lines = append(row.lines, msg.ImportFrontMatterUnread(l))
		}
	}
	return row
}

// importRefusal returns why a file was refused, err as app.Imported holds
// it, in lines: one, but for values the editor refuses, one each, each
// the editor's line after its front matter key, but for the text, which
// no key names.
func importRefusal(l msg.Lang, err error) []string {
	if re, ok := errors.AsType[*importfile.RefusedError](err); ok {
		switch re.Why {
		case importfile.RefusedEnding:
			return []string{msg.ImportEnding(l)}
		case importfile.RefusedExtraCopy:
			return []string{msg.ImportExtraCopy(l)}
		case importfile.RefusedTooLarge:
			return []string{msg.ImportTooLarge(l)}
		case importfile.RefusedNotText:
			return []string{msg.ImportNotText(l)}
		case importfile.RefusedValue:
			line := msg.InvalidReason(l, app.Malformed)
			if re.Key == "date" {
				line = msg.DateMalformed(l)
			}
			return []string{msg.ImportValueRefused(l, re.Key, line)}
		}
	}
	switch {
	case errors.Is(err, post.ErrPageLimit):
		return []string{msg.ImportPagesLimit(l)}
	case errors.Is(err, post.ErrPostLimit):
		return []string{msg.ImportPostsLimit(l)}
	}
	var lines []string
	for _, inv := range invalidsOf(err) {
		line, ok := msg.PadProblem(l, err, inv, "UTC")
		if !ok {
			line = msg.InvalidReason(l, inv.Reason)
		}
		if key, named := importKeys()[inv.Field]; named {
			line = msg.ImportValueRefused(l, key, line)
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		lines = []string{msg.InvalidReason(l, 0)}
	}
	return lines
}

// importKeys returns the front matter key of each field of a post the
// editor may refuse, as a file names it. The text is no key's.
func importKeys() map[app.Field]string {
	return map[app.Field]string{
		app.FieldPostTitle: "title", app.FieldSlug: "slug", app.FieldLang: "lang", app.FieldDate: "date",
	}
}
