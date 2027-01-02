// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"bytes"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/importfile"
	"github.com/pisati-platform/pisati/internal/testtier"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// importPath is the address of the import page of bw's blog.
func importPath(bw blogWriter) string {
	return "/blogs/" + bw.blog.PublicID.String() + "/import"
}

// importForm returns the body and Content-Type of an import form, as a
// browser sends one: the key, when it is not "", then each file.
func importForm(t *testing.T, key string, files ...app.ImportFile) (string, string) {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	if key != "" {
		if err := mw.WriteField("key", key); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range files {
		w, err := mw.CreateFormFile("files", f.Name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(f.Data); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String(), mw.FormDataContentType()
}

// importKey returns the key the import page of bw's blog draws.
func (p *pisati) importKey(bw blogWriter) string {
	p.t.Helper()
	_, doc := p.page(importPath(bw), http.StatusOK, bw.cookie)
	fields := byAttr(doc, "input", "name", "key")
	if len(fields) != 1 {
		p.t.Fatalf("the import page has %d key fields, want one", len(fields))
	}
	key, _ := attr(fields[0], "value")
	return key
}

// sendImport posts the import form body, of Content-Type ct, to the
// import page of to's blog as bw.
func (p *pisati) sendImport(bw, to blogWriter, body, ct string) *httptest.ResponseRecorder {
	p.t.Helper()
	return p.do(request{
		method: http.MethodPost, target: importPath(to), body: body, header: map[string]string{"Content-Type": ct},
		cookies: []*http.Cookie{bw.cookie},
	})
}

// postsOf returns how many posts bw's blog holds.
func (p *pisati) postsOf(bw blogWriter) int {
	p.t.Helper()
	return p.count(`SELECT count(*) FROM posts WHERE blog_id = ?`, int64(bw.blog.ID))
}

// wantImportProblem fails the test unless w has status and says line.
func wantImportProblem(t *testing.T, w *httptest.ResponseRecorder, status int, line string) {
	t.Helper()
	if says := strings.Contains(text(parse(t, w)), line); w.Code != status || !says {
		t.Errorf("= %d, saying %q: %t; want %d saying it\n%s", w.Code, line, says, status, w.Body.String())
	}
}

// TestImportSentTwice: the posts page links to the import page; a form
// of two files, one refused, answers 200 with the result, its heading,
// the draft's link and the refused file's line; the same form again
// makes nothing and shows the same result, links included.
func TestImportSentTwice(t *testing.T) {
	t.Parallel()
	en := msg.English
	p := newPisati(t, options{})
	alice := p.writer("alice", account.RoleUser)
	_, doc := p.page("/blogs/"+alice.blog.PublicID.String(), http.StatusOK, alice.cookie)
	one(t, byAttr(doc, "a", "href", importPath(alice)), "links to the import page")

	body, ct := importForm(t, p.importKey(alice),
		app.ImportFile{Name: "trip.md", Data: []byte("---\nlayout: post\n---\n\nWe went north.")},
		app.ImportFile{Name: "photo.jpg", Data: []byte("\xff\xd8")},
	)
	results := make([]string, 0, 2)
	for range 2 {
		w := p.sendImport(alice, alice, body, ct)
		if w.Code != http.StatusOK {
			t.Fatalf("the import = %d, want 200\n%s", w.Code, w.Body.String())
		}
		wantCache(t, w, noStore, "the import's result")
		doc := parse(t, w)
		if h := text(one(t, all(doc, "h1"), "headings")); h != msg.ImportResultTitle(en, "alice", 1, 1) {
			t.Errorf("the heading is %q", h)
		}
		list := one(t, all(doc, "ul"), "lists")
		var b strings.Builder
		b.WriteString(text(list))
		for _, a := range all(list, "a") {
			href, _ := attr(a, "href")
			b.WriteString(" " + href)
		}
		results = append(results, b.String())
	}
	for _, want := range []string{
		"trip.md", msg.ImportMade(en), msg.ImportEditDraft(en), msg.ImportKeysNotUsed(en, []string{"layout"}),
		"photo.jpg", msg.ImportRefused(en), msg.ImportEnding(en), "/posts/",
	} {
		if !strings.Contains(results[0], want) {
			t.Errorf("the result does not say %q: %s", want, results[0])
		}
	}
	if results[1] != results[0] {
		t.Errorf("the form sent again shows\n%s\nwant the first result\n%s", results[1], results[0])
	}
	if n := p.postsOf(alice); n != 1 {
		t.Errorf("the blog holds %d posts, want the one draft", n)
	}
}

// TestImportCaps: 101 files, a form past ImportLimit, declared or not,
// and a form with no file, or no key, are refused whole, making nothing;
// a file a byte past importfile.MaxFile is refused alone.
func TestImportCaps(t *testing.T) {
	t.Parallel()
	en := msg.English
	p := newPisati(t, options{})
	alice := p.writer("alice", account.RoleUser)
	tooMuch := msg.ImportTooMuch(en, app.MaxImportFiles, 16)

	files := make([]app.ImportFile, 0, app.MaxImportFiles+1)
	for n := range app.MaxImportFiles + 1 {
		files = append(files, app.ImportFile{Name: strconv.Itoa(n) + ".md", Data: []byte("x")})
	}
	body, ct := importForm(t, p.importKey(alice), files...)
	wantImportProblem(t, p.sendImport(alice, alice, body, ct), http.StatusRequestEntityTooLarge, tooMuch)

	big, ct := sizedImport(t, p.importKey(alice), int(httpx.ImportLimit)+1)
	for _, length := range []int64{0, -1} {
		w := p.do(request{
			method: http.MethodPost, target: importPath(alice), body: big, length: length,
			header: map[string]string{"Content-Type": ct}, cookies: []*http.Cookie{alice.cookie},
		})
		wantImportProblem(t, w, http.StatusRequestEntityTooLarge, tooMuch)
	}

	for _, form := range []func() (string, string){
		func() (string, string) { return importForm(t, p.importKey(alice)) },
		func() (string, string) {
			return importForm(t, p.importKey(alice), app.ImportFile{Name: "", Data: nil})
		},
		func() (string, string) { return importForm(t, "", app.ImportFile{Name: "a.md", Data: []byte("x")}) },
		func() (string, string) {
			return importForm(t, "not a key", app.ImportFile{Name: "a.md", Data: []byte("x")})
		},
	} {
		body, ct := form()
		wantImportProblem(t, p.sendImport(alice, alice, body, ct), http.StatusBadRequest, msg.ImportNoFile(en))
	}
	if n := p.postsOf(alice); n != 0 {
		t.Fatalf("the refused forms made %d posts", n)
	}

	body, ct = importForm(t, p.importKey(alice),
		app.ImportFile{Name: "big.md", Data: bytes.Repeat([]byte("a"), importfile.MaxFile+1)})
	wantImportProblem(t, p.sendImport(alice, alice, body, ct), http.StatusOK, msg.ImportTooLarge(en))
}

// sizedImport returns an import form under key of one file, big.md,
// whose body is size bytes long, with its Content-Type.
func sizedImport(t *testing.T, key string, size int) (string, string) {
	t.Helper()
	empty, _ := importForm(t, key, app.ImportFile{Name: "big.md"})
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	if err := mw.WriteField("key", key); err != nil {
		t.Fatal(err)
	}
	w, err := mw.CreateFormFile("files", "big.md")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(bytes.Repeat([]byte("a"), size-len(empty))); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	if b.Len() != size {
		t.Fatalf("the form is %d bytes, want %d", b.Len(), size)
	}
	return b.String(), mw.FormDataContentType()
}

// TestImportNeedsTheOwner: another account's blog's import page, and its
// form, are the missing page, and the form makes nothing.
func TestImportNeedsTheOwner(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	alice, bob := p.writer("alice", account.RoleUser), p.writer("bob", account.RoleUser)
	p.page(importPath(alice), http.StatusNotFound, bob.cookie)
	body, ct := importForm(t, p.importKey(bob), app.ImportFile{Name: "a.md", Data: []byte("x")})
	if w := p.sendImport(bob, alice, body, ct); w.Code != http.StatusNotFound {
		t.Errorf("bob's import into alice's blog = %d, want 404", w.Code)
	}
	if n := p.postsOf(alice) + p.postsOf(bob); n != 0 {
		t.Errorf("%d posts made, want none", n)
	}
}

// TestImportSuspendedBlog: a suspended blog's import page says it can't
// be changed, and its form is refused with 409 before it is read, making
// nothing.
func TestImportSuspendedBlog(t *testing.T) {
	t.Parallel()
	en := msg.English
	p := newPisati(t, options{})
	alice := p.writer("alice", account.RoleUser)
	key := p.importKey(alice)
	p.exec(`UPDATE blogs SET standing = 'suspended' WHERE id = ?`, int64(alice.blog.ID))
	w, _ := p.page(importPath(alice), http.StatusOK, alice.cookie)
	if !strings.Contains(text(parse(t, w)), msg.EditingRefused(en)) {
		t.Error("the suspended blog's import page does not say it can't be changed")
	}
	body, ct := importForm(t, key, app.ImportFile{Name: "a.md", Data: []byte("x")})
	wantImportProblem(t, p.sendImport(alice, alice, body, ct), http.StatusConflict, msg.EditingRefused(en))
	// The blog is refused before the form is read, so a form with no
	// key, which reading it refuses, is refused the same way.
	body, ct = importForm(t, "", app.ImportFile{Name: "a.md", Data: []byte("x")})
	wantImportProblem(t, p.sendImport(alice, alice, body, ct), http.StatusConflict, msg.EditingRefused(en))
	if n := p.postsOf(alice); n != 0 {
		t.Errorf("%d posts made, want none", n)
	}
}

// TestImportRateLimit: an account sends 10 imports at once, and its 11th
// is refused with 429, while another account's goes through; a minute
// later it may send one more.
func TestImportRateLimit(t *testing.T) {
	t.Parallel()
	clock := newTestClock(time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC))
	lims := limiters(t, clock.now)
	// The import limiter reads the bubble's clock, as each request is
	// served in the bubble.
	var err error
	if lims.Import, err = httpx.NewLimiter(httpx.ImportLimiterOptions(), time.Now); err != nil {
		t.Fatal(err)
	}
	p := newPisati(t, options{limiters: &lims, clock: clock.now})
	alice, bob := p.writer("alice", account.RoleUser), p.writer("bob", account.RoleUser)
	synctest.Test(t, func(t *testing.T) {
		send := func(bw blogWriter) int {
			body, ct := importForm(t, "")
			return p.sendImport(bw, bw, body, ct).Code
		}
		for n := range 10 {
			if code := send(alice); code != http.StatusBadRequest {
				t.Fatalf("import %d = %d, want 400, past the limiter", n+1, code)
			}
		}
		if code := send(alice); code != http.StatusTooManyRequests {
			t.Errorf("the 11th import = %d, want 429", code)
		}
		if code := send(bob); code != http.StatusBadRequest {
			t.Errorf("bob's import = %d, want 400, past the limiter", code)
		}
		time.Sleep(time.Minute)
		if code := send(alice); code != http.StatusBadRequest {
			t.Errorf("an import a minute later = %d, want 400, past the limiter", code)
		}
	})
}

// TestOneImportInFlightPerAccount: while an account's import is being
// read, its second is refused with 429 and the wait the site asks for,
// and another account's goes through; once the first ends, its next does.
func TestOneImportInFlightPerAccount(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	alice, bob := p.writer("alice", account.RoleUser), p.writer("bob", account.RoleUser)
	body, ct := importForm(t, "")
	send := func(bw blogWriter, stream io.Reader) *httptest.ResponseRecorder {
		return p.do(request{
			method: http.MethodPost, target: importPath(bw), header: map[string]string{"Content-Type": ct},
			cookies: []*http.Cookie{bw.cookie}, body: body, stream: stream,
		})
	}
	synctest.Test(t, func(t *testing.T) {
		r, held := io.Pipe()
		ended := make(chan int, 1)
		go func() { ended <- send(alice, r).Code }()
		// Alice's first is now reading a body that never comes.
		synctest.Wait()
		if w := send(alice, nil); w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "10" {
			t.Errorf("alice's second import = %d, Retry-After %q; want 429, 10", w.Code, w.Header().Get("Retry-After"))
		}
		if code := send(bob, nil).Code; code != http.StatusBadRequest {
			t.Errorf("bob's import meanwhile = %d, want 400, past both caps", code)
		}
		held.CloseWithError(errors.New("the client hung up"))
		<-ended
		if code := send(alice, nil).Code; code != http.StatusBadRequest {
			t.Errorf("alice's import once her first ended = %d, want 400, past both caps", code)
		}
	})
}

// TestImportsInFlightCapped: while four imports are being read, a fifth,
// of any account, is refused with 429 and the wait the site asks for;
// once those four end, an import goes through again.
func TestImportsInFlightCapped(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	bob := p.writer("bob", account.RoleUser)
	var writers []blogWriter
	for _, name := range []string{"alice", "carol", "dave", "erin"} {
		writers = append(writers, p.writer(name, account.RoleUser))
	}
	body, ct := importForm(t, "")
	send := func(bw blogWriter, stream io.Reader) *httptest.ResponseRecorder {
		return p.do(request{
			method: http.MethodPost, target: importPath(bw), header: map[string]string{"Content-Type": ct},
			cookies: []*http.Cookie{bw.cookie}, body: body, stream: stream,
		})
	}
	synctest.Test(t, func(t *testing.T) {
		held := make([]*io.PipeWriter, 0, 4)
		ended := make(chan int, 4)
		for _, bw := range writers {
			r, w := io.Pipe()
			held = append(held, w)
			go func() { ended <- send(bw, r).Code }()
		}
		// Each of the four is now reading a body that never comes.
		synctest.Wait()
		refused := send(bob, nil)
		if refused.Code != http.StatusTooManyRequests || refused.Header().Get("Retry-After") != "10" {
			t.Errorf("a fifth import = %d, Retry-After %q; want 429, 10", refused.Code,
				refused.Header().Get("Retry-After"))
		}
		for _, w := range held {
			w.CloseWithError(errors.New("the client hung up"))
		}
		for range 4 {
			<-ended
		}
		if code := send(bob, nil).Code; code != http.StatusBadRequest {
			t.Errorf("an import once the four ended = %d, want 400, past the cap", code)
		}
	})
}

// TestImportNeverTouchesDisk: a 16 MiB form leaves the temporary
// directory as empty as it was: no part of it is written to disk.
func TestImportNeverTouchesDisk(t *testing.T) {
	testtier.Slow(t)
	en := msg.English
	p := newPisati(t, options{})
	alice := p.writer("alice", account.RoleUser)
	big, ct := sizedImport(t, p.importKey(alice), int(httpx.ImportLimit))
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	if os.TempDir() != tmp {
		t.Fatalf("the temporary directory is %s, want %s", os.TempDir(), tmp)
	}
	wantImportProblem(t, p.sendImport(alice, alice, big, ct), http.StatusOK, msg.ImportTooLarge(en))
	left, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Errorf("the temporary directory holds %d entries after the import, want none", len(left))
	}
}
