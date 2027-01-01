// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/maths"
	"github.com/pisati-platform/pisati/internal/testtier"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

func editorPath(id account.PublicID, action string) string {
	return blogPath(id, "/editor/"+action)
}

func wantEditorJSON(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("editor answered %d, want 200", w.Code)
	}
	for name, want := range map[string]string{
		"Content-Type": "application/json", "Content-Security-Policy": httpx.DataOnlyPolicy,
		"Cross-Origin-Embedder-Policy": "", "Cache-Control": "no-store",
	} {
		if got := w.Header().Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func wantEditorProblem(t *testing.T, w *httptest.ResponseRecorder, status int, heading string) {
	t.Helper()
	if w.Code != status || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("editor answered %d with %q, want %d with HTML", w.Code, w.Header().Get("Content-Type"), status)
	}
	wantCache(t, w, noStore, heading)
	if got := h1s(parse(t, w)); len(got) != 1 || got[0] != heading {
		t.Errorf("heading = %q, want %q", got, heading)
	}
}

func TestEditorDocumentAnswer(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.exec(`UPDATE blogs SET maths = 1 WHERE public_id = ?`, uma.blog.PublicID.String())
	w := p.post(editorPath(uma.blog.PublicID, "document"), url.Values{"font": {"serif"}, "text": {"A post."}}, uma.cookie)
	wantEditorJSON(t, w)
	const want = `{"version":1,"maths":true,"doc":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"A post."}]}]}}`
	if got := w.Body.String(); got != want {
		t.Errorf("document answer = %s, want %s", got, want)
	}
}

func TestEditorCheckAnswer(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	for _, tc := range []struct{ text, written, want string }{
		{"*a*", "_a_", `{"kept":true}`},
		{"- a\n- b", "- a\n\n- b", `{"kept":false}`},
	} {
		w := p.post(editorPath(uma.blog.PublicID, "check"),
			url.Values{"font": {"serif"}, "text": {tc.text}, "written": {tc.written}}, uma.cookie)
		wantEditorJSON(t, w)
		if got := w.Body.String(); got != tc.want {
			t.Errorf("check of %q against %q = %s, want %s", tc.text, tc.written, got, tc.want)
		}
	}
}

func TestEditorDrawAnswer(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.exec(`UPDATE blogs SET maths = 1 WHERE public_id = ?`, uma.blog.PublicID.String())
	for _, tc := range []struct{ kind, source, info, state, markup string }{
		{"maths", "x^2", "", "drawn", "<math"},
		{"maths-display", "x^2", "", "drawn", "<math"},
		{"maths-block", "x^2", "", "drawn", "<math"},
		{"maths", `\notacommand`, "", "plain", ""},
		{"maths", "a$b", "", "not-one", ""},
		{"code", "", "go", "drawn", "<pre"},
	} {
		w := p.post(editorPath(uma.blog.PublicID, "draw"),
			url.Values{"kind": {tc.kind}, "source": {tc.source}, "info": {tc.info}}, uma.cookie)
		wantEditorJSON(t, w)
		var got struct {
			HTML  string `json:"html"`
			State string `json:"state"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.State != tc.state || !strings.HasPrefix(got.HTML, tc.markup) || (tc.markup == "" && got.HTML != "") {
			t.Errorf("draw %s %q %q = %+v, want %s and markup %q", tc.kind, tc.source, tc.info, got, tc.state, tc.markup)
		}
	}
}

func TestEditorNeedsASession(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	for _, action := range []string{"document", "check", "draw"} {
		body := &beforeRead{r: strings.NewReader("font=serif"), before: func() {
			t.Errorf("signed-out %s read the body", action)
		}}
		w := p.do(request{target: editorPath(uma.blog.PublicID, action), method: http.MethodPost, stream: body})
		if got := w.Header().Get("Location"); w.Code != http.StatusSeeOther || !strings.HasPrefix(got, "/login?") {
			t.Errorf("signed-out %s answered %d to %q, want sign-in redirect", action, w.Code, got)
		}
		wantCache(t, w, noStore, action)
	}
}

func TestEditorAnotherBlog(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	other := p.writer("cleo", account.RoleUser)
	for action, form := range map[string]url.Values{
		"document": {"font": {"serif"}, "text": {"a"}},
		"check":    {"font": {"serif"}, "text": {"a"}, "written": {"a"}},
		"draw":     {"kind": {"code"}, "source": {""}, "info": {"no-lexer"}},
	} {
		missing := p.post("/blogs/"+aBlog+"/editor/"+action, form, uma.cookie)
		foreign := p.post(editorPath(other.blog.PublicID, action), form, uma.cookie)
		for _, w := range []*httptest.ResponseRecorder{missing, foreign} {
			wantEditorProblem(t, w, http.StatusNotFound, msg.NotFoundTitle(msg.English))
		}
		if strings.ReplaceAll(missing.Body.String(), nonceOf(t, missing), "") !=
			strings.ReplaceAll(foreign.Body.String(), nonceOf(t, foreign), "") {
			t.Errorf("%s discloses whether another blog exists", action)
		}
	}
}

func TestEditorRefuses(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	l := msg.English
	for _, tc := range []struct {
		action, body string
		limit        httpx.ByteLimit
	}{
		{"document", "font=code&text=a", httpx.PadLimit},
		{"check", "font=code&text=a&written=a", httpx.CheckLimit},
		{"draw", "kind=unknown", httpx.PadLimit},
	} {
		req := request{target: editorPath(uma.blog.PublicID, tc.action), method: http.MethodPost, cookies: []*http.Cookie{uma.cookie}}
		req.body = tc.body
		wantEditorProblem(t, p.do(req), http.StatusBadRequest, msg.InvalidTitle(l))
		req.body = strings.Repeat("a", int(tc.limit)+1)
		wantEditorProblem(t, p.do(req), http.StatusRequestEntityTooLarge, msg.InvalidTitle(l))
		req.length = -1
		wantEditorProblem(t, p.do(req), http.StatusRequestEntityTooLarge, msg.InvalidTitle(l))
		req.stream = &beforeRead{r: strings.NewReader(tc.body), before: func() {
			t.Errorf("cross-origin %s read the body", tc.action)
		}}
		req.header = map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://elsewhere.example"}
		wantEditorProblem(t, p.do(req), http.StatusForbidden, msg.ForbiddenTitle(l))
	}
}

func TestEditorRefusesUnexpectedFields(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	for _, tc := range []struct {
		action     string
		form       url.Values
		unexpected string
	}{
		{"document", url.Values{"font": {"serif"}, "text": {""}}, "written"},
		{"check", url.Values{"font": {"serif"}, "text": {""}, "written": {""}}, "source"},
		{"draw", url.Values{"kind": {"code"}, "source": {""}, "info": {"no-lexer"}}, "text"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			target := editorPath(uma.blog.PublicID, tc.action)
			wantEditorJSON(t, p.post(target, tc.form, uma.cookie))
			tc.form.Set(tc.unexpected, "extra")
			wantEditorProblem(t, p.post(target, tc.form, uma.cookie), http.StatusBadRequest, msg.InvalidTitle(msg.English))
		})
	}
}

func TestEditorLimits(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	at := time.Date(2026, time.December, 1, 9, 0, 0, 0, time.UTC)
	clock := newTestClock(at)
	p := newPisati(t, options{clock: clock.now})
	uma := p.writer("uma", account.RoleUser)
	other := p.writer("cleo", account.RoleUser)
	type call struct {
		action string
		form   url.Values
	}
	for _, tc := range []struct {
		calls []call
		burst int
		wait  time.Duration
		retry string
	}{
		{[]call{
			{"document", url.Values{"font": {"serif"}, "text": {"a"}}},
			{"check", url.Values{"font": {"serif"}, "text": {"a"}, "written": {"a"}}},
		}, 40, 2 * time.Second, "2"},
		{[]call{
			{"draw", url.Values{"kind": {"code"}, "source": {""}, "info": {"no-lexer"}}},
		}, 60, 500 * time.Millisecond, "1"},
	} {
		for i := range tc.burst {
			c := tc.calls[i%len(tc.calls)]
			w := p.post(editorPath(uma.blog.PublicID, c.action), c.form, uma.cookie)
			if w.Code != http.StatusOK {
				t.Fatalf("editor %s call %d answered %d, want 200", c.action, i+1, w.Code)
			}
		}
		for _, c := range tc.calls {
			w := p.post(editorPath(uma.blog.PublicID, c.action), c.form, uma.cookie)
			wantEditorProblem(t, w, http.StatusTooManyRequests, msg.TooManyTitle(msg.English))
			if got := w.Header().Get("Retry-After"); got != tc.retry {
				t.Errorf("Retry-After = %q, want %s", got, tc.retry)
			}
		}
		c := tc.calls[0]
		wantEditorJSON(t, p.post(editorPath(other.blog.PublicID, c.action), c.form, other.cookie))
		at = at.Add(tc.wait)
		clock.set(at)
		wantEditorJSON(t, p.post(editorPath(uma.blog.PublicID, c.action), c.form, uma.cookie))
	}
}

func TestEditorBusyAnswer(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	limits := maths.DefaultOptions(2)
	limits.Budget = time.Nanosecond
	p := newPisati(t, options{mathsOptions: &limits})
	uma := p.writer("uma", account.RoleUser)
	p.exec(`UPDATE blogs SET maths = 1 WHERE public_id = ?`, uma.blog.PublicID.String())
	w := p.post(editorPath(uma.blog.PublicID, "draw"), url.Values{"kind": {"maths"}, "source": {"x"}}, uma.cookie)
	wantEditorProblem(t, w, http.StatusServiceUnavailable, msg.BusyTitle(msg.English))
	if got := w.Header().Get("Retry-After"); got != "5" {
		t.Errorf("Retry-After = %q, want 5", got)
	}
}

func TestEditorTakesTheLargestPost(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	text := strings.Repeat("é", render.MaxTextBytes/2)
	for _, action := range []string{"document", "check"} {
		target := editorPath(uma.blog.PublicID, action)
		form := url.Values{"font": {"serif"}, "text": {text}}
		if action == "check" {
			form.Set("written", text)
		}
		wantEditorJSON(t, p.post(target, form, uma.cookie))
		form.Set("text", text+"a")
		wantEditorProblem(t, p.post(target, form, uma.cookie), http.StatusBadRequest, msg.InvalidTitle(msg.English))
	}
}
