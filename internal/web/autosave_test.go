// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/testtier"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// autosavePath is where the pad's script saves the post id as the writer
// types, and newAutosavePath where it saves a new post of the blog id.
func autosavePath(id account.PublicID) string { return "/posts/" + id.String() + "/autosave" }

func newAutosavePath(id account.PublicID) string { return "/blogs/" + id.String() + "/autosave" }

// withField returns a copy of form with key set to value.
func withField(form url.Values, key, value string) url.Values {
	out := url.Values{}
	for k, v := range form {
		out[k] = append([]string(nil), v...)
	}
	out.Set(key, value)
	return out
}

// wantJSON fails the test unless w answered status with exactly body, as
// JSON that no cache keeps.
func wantJSON(t *testing.T, w *httptest.ResponseRecorder, status int, body, when string) {
	t.Helper()
	if w.Code != status {
		t.Errorf("%s: status %d, want %d; body:\n%s", when, w.Code, status, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("%s: Content-Type %q, want application/json", when, ct)
	}
	wantCache(t, w, noStore, when)
	if got := w.Body.String(); got != body {
		t.Errorf("%s: body\n%s\nwant\n%s", when, got, body)
	}
}

// jsonString is s as a JSON string.
func jsonString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAutosaveEndpoint(t *testing.T) {
	t.Parallel()

	l := msg.English
	clock := newTestClock(blogsAt)
	p := newPisati(t, options{clock: clock.now})
	uma := p.writer("uma", account.RoleUser)
	write := blogPath(uma.blog.PublicID, "/write")
	_, doc := p.page(write, http.StatusOK, uma.cookie)
	form := padOf(t, doc, write)
	form.Set("text", "First words.")
	form.Set("do", "autosave")

	// A new post's first autosave makes it, under the pad's draft key, and
	// names it.
	w := p.post(newAutosavePath(uma.blog.PublicID), form, uma.cookie)
	list, err := p.posts.ListBlog(t.Context(), p.session(uma.cookie), uma.blog.PublicID, app.GroupPages{})
	if err != nil || len(list.Drafts.Posts) != 1 {
		t.Fatalf("after the first autosave the blog has %d drafts (%v), want 1; answer %d:\n%s", len(list.Drafts.Posts), err,
			w.Code, w.Body.String())
	}
	id := list.Drafts.Posts[0].PublicID
	saved := jsonString(t, msg.DateTime(l, blogsAt))
	wantJSON(t, w, http.StatusOK, `{"version":1,"saved":`+saved+`,"post":"`+id.String()+`"}`, "the first autosave")
	if n := p.revisionCount(id); n != 0 {
		t.Errorf("the autosave kept %d revisions, want none", n)
	}

	// Its first answer lost, the script sends a newer copy under the same
	// key: it saves on the post the key made, and is no other version.
	clock.set(blogsAt.Add(time.Minute))
	form.Set("text", "First words, and more.")
	w = p.post(newAutosavePath(uma.blog.PublicID), form, uma.cookie)
	saved = jsonString(t, msg.DateTime(l, blogsAt.Add(time.Minute)))
	wantJSON(t, w, http.StatusOK, `{"version":2,"saved":`+saved+`,"post":"`+id.String()+`"}`, "a newer copy under the key")

	// Then on the post itself, on the version it answered with.
	onPost := withField(form, "version", "2")
	onPost.Del("draft")
	onPost.Set("text", "Third.")
	clock.set(blogsAt.Add(2 * time.Minute))
	w = p.post(autosavePath(id), onPost, uma.cookie)
	saved = jsonString(t, msg.DateTime(l, blogsAt.Add(2*time.Minute)))
	wantJSON(t, w, http.StatusOK, `{"version":3,"saved":`+saved+`,"post":"`+id.String()+`"}`, "an autosave of the post")
	if got := p.view(uma, id); got.Copy.Text != "Third." || got.Copy.Version != 3 {
		t.Errorf("after the autosave the post is %+v, want its text at version 3", got.Copy)
	}

	// On a version that is no longer the post's, the server's copy comes
	// back, 409, and nothing is written.
	stale := withField(onPost, "text", "From an older page.")
	w = p.post(autosavePath(id), stale, uma.cookie)
	var staleAnswer struct {
		Version  int         `json:"version"`
		Title    string      `json:"title"`
		Text     string      `json:"text"`
		Saved    string      `json:"saved"`
		Settings []shownJSON `json:"settings"`
		Yours    []shownJSON `json:"yours"`
	}
	if w.Code != http.StatusConflict || w.Header().Get("Content-Type") != "application/json" {
		t.Errorf("a stale autosave: %d, %q; want 409 in JSON", w.Code, w.Header().Get("Content-Type"))
	}
	wantCache(t, w, noStore, "a stale autosave")
	if err := json.Unmarshal(w.Body.Bytes(), &staleAnswer); err != nil || staleAnswer.Version != 3 ||
		staleAnswer.Title != "" || staleAnswer.Text != "Third." || jsonString(t, staleAnswer.Saved) != saved ||
		len(staleAnswer.Settings) != 9 || len(staleAnswer.Yours) != 9 {
		t.Errorf("a stale autosave: %s (%v); want the server's copy at version 3, saved %s, and both settings",
			w.Body, err, saved)
	}
	if got := p.view(uma, id); got.Copy.Text != "Third." || got.Copy.Version != 3 {
		t.Errorf("after the stale autosave the post is %+v, want it as it was", got.Copy)
	}

	// A refused field answers with the pad's line for it.
	long := withField(onPost, "version", "3")
	long.Set("text", strings.Repeat("a", 256<<10+1))
	w = p.post(autosavePath(id), long, uma.cookie)
	wantJSON(t, w, http.StatusBadRequest, `{"field":"text","problem":`+jsonString(t, msg.PostTextTooLong(l))+`}`,
		"a text past its limit")
	// An action that is not an autosave is no autosave's.
	w = p.post(autosavePath(id), withField(long, "do", "publish"), uma.cookie)
	wantJSON(t, w, http.StatusBadRequest,
		`{"field":"do","problem":`+jsonString(t, msg.InvalidReason(l, app.Malformed))+`}`, "an autosave sent as publish")
	if got := p.view(uma, id); got.Copy.Text != "Third." || got.Copy.Version != 3 {
		t.Errorf("after the refused autosaves the post is %+v, want it as it was", got.Copy)
	}

	// A body past the pad's limit is refused before it is read, in JSON,
	// as a text too long, so the pad says so rather than retry it
	// forever; whether it declares its length or not.
	tooLong := `{"field":"text","problem":` + jsonString(t, msg.PostTextTooLong(l)) + `}`
	over := url.Values{"do": {"autosave"}, "version": {"3"}, "text": {strings.Repeat("a", int(httpx.PadLimit))}}.Encode()
	for _, length := range []int64{int64(len(over)), -1} {
		w = p.do(request{
			method: http.MethodPost, target: autosavePath(id), body: over, length: length,
			cookies: []*http.Cookie{uma.cookie},
			header:  map[string]string{"Content-Type": "application/x-www-form-urlencoded"},
		})
		wantJSON(t, w, http.StatusRequestEntityTooLarge, tooLong, "an autosave past the pad's limit")
	}
	if got := p.view(uma, id); got.Copy.Text != "Third." {
		t.Errorf("after the autosave past the limit the post is %+v, want it as it was", got.Copy)
	}
}

// TestAutosaveLimited: the autosaves of one client pass their own
// limiter, whose burst is 60: the next is refused, 429, and writes
// nothing.
func TestAutosaveLimited(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()

	// The limiter's clock stands still, so no token comes back however
	// long the 60 autosaves take on a loaded machine.
	clock := newTestClock(time.Date(2026, time.December, 1, 9, 0, 0, 0, time.UTC))
	p := newPisati(t, options{clock: clock.now})
	uma := p.writer("uma", account.RoleUser)
	id := p.newPost(uma, edit("x"), app.HowSave)
	form := withField(saveForm(), "do", "autosave")
	for i := range 60 {
		form.Set("version", strconv.Itoa(i+1))
		form.Set("text", "x"+strconv.Itoa(i))
		if w := p.post(autosavePath(id), form, uma.cookie); w.Code != http.StatusOK {
			t.Fatalf("autosave %d = %d, want 200; body:\n%s", i+1, w.Code, w.Body.String())
		}
	}
	form.Set("version", "61")
	form.Set("text", "one too many")
	w := p.post(autosavePath(id), form, uma.cookie)
	if w.Code != http.StatusTooManyRequests {
		t.Errorf("the 61st autosave = %d, want 429", w.Code)
	}
	if got := p.view(uma, id); got.Copy.Version != 61 {
		t.Errorf("after the refused autosave the post is at version %d, want 61", got.Copy.Version)
	}
}

// TestPadLoadsItsScript: the pad, a new post's and a post's, loads the
// pad's script with the response's nonce, and its form says where the
// script saves and carries every text the script shows, as the catalogue
// has it; no other page of a writer's loads it.
func TestPadLoadsItsScript(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	id := p.newPost(uma, edit("x"), app.HowSave)
	for _, pad := range []struct{ path, action, autosave, post string }{
		{blogPath(uma.blog.PublicID, "/write"), blogPath(uma.blog.PublicID, "/write"), newAutosavePath(uma.blog.PublicID), ""},
		{padPath(id), postPath(id), autosavePath(id), id.String()},
	} {
		w, doc := p.page(pad.path, http.StatusOK, uma.cookie)
		scripts := byAttr(doc, "script", "src", "/static/"+padScript)
		if len(scripts) != 1 {
			t.Fatalf("%s loads the pad's script %d times, want once", pad.path, len(scripts))
		}
		if nonce, _ := attr(scripts[0], "nonce"); nonce != nonceOf(t, w) {
			t.Errorf("%s: the pad's script carries the nonce %q, want the response's", pad.path, nonce)
		}
		f := one(t, byAttr(doc, "form", "action", pad.action), "the pad's form")
		forms := msg.WordCountForms(l, "{N}")
		for key, want := range map[string]string{
			"data-autosave":           pad.autosave,
			"data-post":               pad.post,
			"data-saving":             msg.Saving(l),
			"data-saved-at":           msg.SavedAt(l, "{date}"),
			"data-kept-offline":       msg.KeptOffline(l),
			"data-other-tab":          msg.OtherTab(l),
			"data-newer-elsewhere":    msg.NewerElsewhere(l),
			"data-not-saved-yet":      msg.NotSavedYet(l),
			"data-words-one":          forms["one"],
			"data-words-other":        forms["other"],
			"data-two-versions-title": msg.TwoVersionsTitle(l),
			"data-two-versions-intro": msg.TwoVersionsIntro(l),
			"data-conflict-theirs":    msg.ConflictTheirs(l, "{date}"),
			"data-conflict-yours":     msg.ConflictYours(l),
			"data-keep-mine":          msg.KeepMineButton(l),
			"data-keep-theirs":        msg.KeepTheirsButton(l),
		} {
			if got, ok := attr(f, key); !ok || got != want {
				t.Errorf("%s: the form's %s is %q (%t), want %q", pad.path, key, got, ok, want)
			}
		}
		// A new post's pad keys its offline copy by the account, and
		// carries the texts of the notice that offers one back.
		newPad := map[string]string{
			"data-account":    uma.acct.PublicID.String(),
			"data-new-kept":   msg.NewPostKept(l),
			"data-use-it":     msg.UseItButton(l),
			"data-discard-it": msg.DiscardItButton(l),
		}
		for key, want := range newPad {
			got, ok := attr(f, key)
			if pad.post != "" {
				want = ""
			}
			if got != want || ok != (pad.post == "") {
				t.Errorf("%s: the form's %s is %q (%t), want %q", pad.path, key, got, ok, want)
			}
		}
		if kept := byAttr(doc, "section", "data-pad-kept", ""); len(kept) != 1 {
			t.Errorf("%s has %d sections for a kept new post, want 1", pad.path, len(kept))
		} else if _, hidden := attr(kept[0], "hidden"); !hidden {
			t.Errorf("%s shows the section for a kept new post without the script", pad.path)
		}
		count := one(t, byAttr(doc, "p", "data-word-count", ""), "the pad's word count")
		if live, _ := attr(count, "aria-live"); live != "polite" {
			t.Errorf("%s: the word count is aria-live %q, want polite", pad.path, live)
		}
		if _, hidden := attr(count, "hidden"); !hidden {
			t.Errorf("%s: the word count shows without the script, which fills it", pad.path)
		}
	}
	for _, other := range []string{blogPath(uma.blog.PublicID, ""), previewPath(id), "/blogs"} {
		_, doc := p.page(other, http.StatusOK, uma.cookie)
		if n := len(byAttr(doc, "script", "src", "/static/"+padScript)); n != 0 {
			t.Errorf("%s loads the pad's script", other)
		}
	}
}

// TestAutosaveNewPostOnTheVersionSent: a new post's pad whose first two
// answers were lost sends its third copy under the draft key, which gets
// back the post's copy, 409, the writer's own second; sent again on the
// version that answer gave, as Keep mine sends it, it saves, so the pad
// is never stuck.
func TestAutosaveNewPostOnTheVersionSent(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	target := newAutosavePath(uma.blog.PublicID)
	form := autosaveForm(writeForm())
	for i, text := range []string{"One.", "One. Two."} {
		form.Set("text", text)
		if w := p.post(target, form, uma.cookie); w.Code != http.StatusOK {
			t.Fatalf("copy %d under the key = %d, want 200; body:\n%s", i+1, w.Code, w.Body.String())
		}
	}
	form.Set("text", "One. Two. Three.")
	w := p.post(target, form, uma.cookie)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"version":2`) {
		t.Fatalf("the third copy under the key = %d, want 409 at version 2; body:\n%s", w.Code, w.Body.String())
	}
	form.Set("version", "2")
	w = p.post(target, form, uma.cookie)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"version":3`) {
		t.Fatalf("the copy sent on version 2 = %d, want 200 at version 3; body:\n%s", w.Code, w.Body.String())
	}
	list, err := p.posts.ListBlog(t.Context(), p.session(uma.cookie), uma.blog.PublicID, app.GroupPages{})
	if err != nil || len(list.Drafts.Posts) != 1 {
		t.Fatalf("the blog has %d drafts (%v), want 1", len(list.Drafts.Posts), err)
	}
	if got := p.view(uma, list.Drafts.Posts[0].PublicID); got.Copy.Text != "One. Two. Three." || got.Copy.Version != 3 {
		t.Errorf("the post is %+v, want the third copy at version 3", got.Copy)
	}
	form.Set("version", "two")
	if w := p.post(target, form, uma.cookie); w.Code != http.StatusBadRequest {
		t.Errorf("a version that is no number = %d, want 400", w.Code)
	}
}

// shownJSON is one setting as the stale answer gives it.
type shownJSON struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// TestStaleAutosaveCarriesBothSettings: the 409 answer to a stale
// autosave gives the server's title and settings, and the writer's as
// sent, each with the labels and values the page of two versions shows,
// so the pad can show what Keep mine would replace.
func TestStaleAutosaveCarriesBothSettings(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	// The date is read, and shown again, in the blog's zone.
	if w := p.post(blogPath(uma.blog.PublicID, "/settings"), with(settingsForm(), "zone", "Europe/Zagreb"),
		uma.cookie); w.Code != http.StatusOK {
		t.Fatalf("the blog's settings = %d", w.Code)
	}
	const date = "2026-01-02T03:04:05"
	id := p.newPost(uma, app.Edit{Date: formDate(date), Title: "Theirs", Text: "Text.", Lang: "en"}, app.HowSave)
	_, doc := p.page(padPath(id), http.StatusOK, uma.cookie)
	form := padOf(t, doc, postPath(id))
	form.Set("do", "autosave")
	form.Set("post-title", "Mine")
	form.Set("font", "mono")
	form.Set("dir", "rtl")
	form.Set("version", "0")
	w := p.post(autosavePath(id), form, uma.cookie)
	if w.Code != http.StatusConflict {
		t.Fatalf("a stale autosave: %d, want 409; body:\n%s", w.Code, w.Body)
	}
	var got struct {
		Title    string      `json:"title"`
		Settings []shownJSON `json:"settings"`
		Yours    []shownJSON `json:"yours"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("the answer %s: %v", w.Body, err)
	}
	set := func(title, font, dir string) []shownJSON {
		return []shownJSON{
			{msg.TitleLabel(l), title},
			{msg.BlogLabel(l), "Uma's notes"},
			{msg.KindLabel(l), msg.KindPost(l)},
			{msg.MenuPlaceLabel(l), ""},
			{msg.FontLabel(l), font},
			{msg.LanguageLabel(l), "en"},
			{msg.DirectionLabel(l), dir},
			{msg.SlugLabel(l), "theirs"},
			{msg.DateLabel(l), date},
		}
	}
	if want := set("Theirs", msg.FontSerif(l), msg.DirAuto(l)); got.Title != "Theirs" || !slices.Equal(got.Settings, want) {
		t.Errorf("theirs: %q, %+v; want %+v", got.Title, got.Settings, want)
	}
	if want := set("Mine", msg.FontMono(l), msg.DirRTL(l)); !slices.Equal(got.Yours, want) {
		t.Errorf("yours: %+v; want %+v", got.Yours, want)
	}
}
