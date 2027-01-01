// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieauth_test

import (
	_ "embed"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	ia "github.com/pisati-platform/pisati/internal/indieauth"
)

//go:embed testdata/clients/app.json
var clientJSON string

//go:embed testdata/clients/app.html
var clientHTML string

const (
	appURL   = "https://app.example/doc/id"
	docStart = `{"client_id":"` + appURL + `",`
)

type page struct {
	kind, body string
	links      []string
	status     int
	calls      int
}

func (p *page) Do(r *http.Request) (*http.Response, error) {
	p.calls++
	if r.Method != http.MethodGet || r.URL.String() != appURL || r.Header.Get("Accept") != "application/json, text/html;q=0.9" || r.Header.Get("Cookie") != "" {
		return nil, errors.New("unexpected request")
	}
	status := p.status
	if status == 0 {
		status = http.StatusOK
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {p.kind}, "Link": p.links}, Body: io.NopCloser(strings.NewReader(p.body))}, nil
}

func clientID(t *testing.T, raw string) ia.ClientID {
	t.Helper()
	id, err := ia.ParseClientID(raw)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func callback(t *testing.T, raw string) ia.Redirect {
	t.Helper()
	r, err := ia.ParseRedirect(raw)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func fetch(t *testing.T, p page) ia.Client {
	t.Helper()
	c, err := ia.FetchClient(t.Context(), &p, clientID(t, appURL))
	if err != nil || !c.Fetched() || p.calls != 1 {
		t.Fatal(c, err, p.calls)
	}
	return c
}

func allows(c ia.Client, id ia.ClientID, r ia.Redirect) bool {
	_, ok := c.Approve(id, r)
	return ok
}

func checkRedirects(t *testing.T, c ia.Client, want ...string) {
	t.Helper()
	var got []string
	for _, r := range c.Redirects() {
		got = append(got, r.String())
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestClientFromJSON(t *testing.T) {
	id := clientID(t, appURL)
	for _, kind := range []string{"application/json; charset=utf-8", "Application/Client+JSON"} {
		c := fetch(t, page{kind: kind, body: clientJSON})
		if c.Name() != "Ink" || c.URI() != "https://home.example/" || !c.URIElsewhere(id) {
			t.Error(c)
		}
		c.Redirects()[0] = ia.Redirect{} // changes the caller's copy alone
		checkRedirects(t, c, "https://other.example")
	}
	c := fetch(t, page{kind: "application/json", body: docStart + `"client_uri":"https://APP.example/","redirect_uris":[` + strings.Repeat(`"https://app.example/a",`, ia.MaxRedirects) + `"https://app.example/b"]}`})
	if len(c.Redirects()) != 20 || c.URIElsewhere(id) || allows(c, id, callback(t, "https://app.example/b")) {
		t.Error(c)
	}
}

func TestJSONClientIDMustMatch(t *testing.T) {
	for _, body := range []string{"[]", "null", "{}", `{"client_id":"https://app.example/"}`, docStart + `"client_name":"Ink"}{}`} {
		p := page{kind: "application/json", body: body}
		c, err := ia.FetchClient(t.Context(), &p, clientID(t, appURL))
		if err == nil || c.Fetched() || c.Name() != "" {
			t.Errorf("accepted %q", body)
		}
	}
}

// TestJSONClientIDInAnyForm: the document may write its own address in any
// form ParseClientID takes for the same one.
func TestJSONClientIDInAnyForm(t *testing.T) {
	for _, host := range []string{"App.Example", "app.example:443"} {
		own := strings.Replace(appURL, "app.example", host, 1)
		p := page{kind: "application/json", body: `{"client_id":"` + own + `","client_name":"Ink"}`}
		if c, err := ia.FetchClient(t.Context(), &p, clientID(t, appURL)); err != nil || c.Name() != "Ink" {
			t.Errorf("%s: %+v, %v", own, c, err)
		}
	}
}

func TestClientJSONFieldNames(t *testing.T) {
	for _, body := range []string{
		`{"CLIENT_ID":"` + appURL + `"}`,
		docStart + `"client_id":"` + appURL + `"}`,
	} {
		p := page{kind: "application/json", body: body}
		if _, err := ia.FetchClient(t.Context(), &p, clientID(t, appURL)); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
	c := fetch(t, page{kind: "application/json", body: docStart + `"REDIRECT_URIS":["https://other.example/"]}`})
	checkRedirects(t, c)
	if !allows(c, clientID(t, appURL), callback(t, "https://app.example/return")) {
		t.Error("unknown field restricted the app")
	}
}

func TestClientFromHTMLLinks(t *testing.T) {
	c := fetch(t, page{body: clientHTML})
	if c.Name() != "" {
		t.Error(c)
	}
	checkRedirects(t, c, "https://app.example/cb", "https://other.example/")
}

func TestClientFromLinkHeader(t *testing.T) {
	c := fetch(t, page{links: []string{`</a,b>; rel="redirect_uri"; title="a\",b", </b>; rel=redirect_uri`, `</c>; rel="other redirect_uri"`}})
	checkRedirects(t, c, "https://app.example/a,b", "https://app.example/b", "https://app.example/c")
}

func TestRelativeRedirectsResolve(t *testing.T) {
	c := fetch(t, page{body: `<link rel="redirect_uri" href="cb"><link rel="redirect_uri" href="../bad"><link rel="redirect_uri" href="%2e/bad"><link rel="redirect_uri" href="/bad#">`})
	checkRedirects(t, c, "https://app.example/doc/cb")
	c = fetch(t, page{kind: "application/json", body: docStart + `"redirect_uris":["cb","/return","../bad","%2e/bad","/bad#"]}`})
	checkRedirects(t, c, "https://app.example/doc/cb", "https://app.example/return")
}

func TestRemoteHTTPRedirects(t *testing.T) {
	for _, p := range []page{
		{kind: "application/json", body: docStart + `"redirect_uris":["http://other.example/back"]}`},
		{body: `<link rel="redirect_uri" href="http://other.example/back">`},
		{links: []string{`<http://other.example/back>; rel=redirect_uri`}},
	} {
		c := fetch(t, p)
		checkRedirects(t, c)
		if allows(c, clientID(t, appURL), callback(t, "https://app.example/back")) {
			t.Error("invalid declaration allowed origin fallback")
		}
	}
}

func TestAllowsTable(t *testing.T) {
	id := clientID(t, appURL)
	local := clientID(t, "http://localhost/")
	same := callback(t, "https://app.example/other")
	listed := callback(t, "https://other.example/return")
	c := fetch(t, page{kind: "application/json", body: docStart + `"redirect_uris":["` + listed.String() + `"]}`})
	if !allows(c, id, listed) || allows(c, id, same) || allows(c, id, callback(t, listed.String()+"/")) {
		t.Error("list mismatch")
	}
	empty := fetch(t, page{kind: "application/json", body: docStart + `"redirect_uris":[]}`})
	if !allows(empty, id, same) || !allows(empty, local, callback(t, "http://[::1]:9090/")) || allows(empty, local, same) {
		t.Error("empty list or loopback")
	}
	for _, raw := range []string{"https://app.example:8443/", listed.String()} {
		if allows(empty, id, callback(t, raw)) {
			t.Error(raw)
		}
	}
	for _, p := range []page{{kind: "application/json", body: docStart + `"redirect_uris":["../bad"]}`}, {body: `<link rel="redirect_uri" href="../bad">`}, {links: []string{`</bad#>; rel=redirect_uri`}}} {
		if allows(fetch(t, p), id, same) {
			t.Error("ignored invalid list")
		}
	}
	p := page{status: http.StatusFound, body: `<link rel="redirect_uri" href="/cb">`}
	failed, err := ia.FetchClient(t.Context(), &p, id)
	if err == nil || failed.Fetched() || !allows(failed, id, same) || allows(failed, id, listed) {
		t.Error("failed fetch")
	}
}

func TestNameIsCleaned(t *testing.T) {
	c := fetch(t, page{kind: "application/json", body: docStart + `"client_name":"\n\u202e` + strings.Repeat("é", 200) + `"}`})
	if c.Name() != strings.Repeat("é", 60) {
		t.Error(c.Name())
	}
}

func TestFetchRefusesLoopback(t *testing.T) {
	p := page{}
	if _, err := ia.FetchClient(t.Context(), &p, clientID(t, "http://localhost/")); err == nil || p.calls != 0 {
		t.Error("fetched local app")
	}
}

// movedPage answers from another address, as an HTTP client that follows
// redirects does.
type movedPage struct{ page }

func (p *movedPage) Do(r *http.Request) (*http.Response, error) {
	res, err := p.page.Do(r)
	if err != nil {
		return nil, err
	}
	res.Request = r.Clone(r.Context())
	res.Request.URL.Path = "/elsewhere"
	return res, nil
}

func TestFetchBoundsTheAnswer(t *testing.T) {
	doc := page{kind: "application/json", body: docStart + `"client_name":"Ink"}`}
	long := doc
	long.body += strings.Repeat(" ", ia.MaxClientBody)
	for name, d := range map[string]ia.Doer{"moved": &movedPage{doc}, "too long": &long} {
		if c, err := ia.FetchClient(t.Context(), d, clientID(t, appURL)); err == nil || c.Fetched() {
			t.Errorf("%s: read %+v", name, c)
		}
	}
}

func fuzzPage(t *testing.T, p page) {
	t.Helper()
	c, err := ia.FetchClient(t.Context(), &p, clientID(t, appURL))
	if err != nil {
		return
	}
	if len(c.Redirects()) > ia.MaxRedirects {
		t.Fatal("too many redirects")
	}
	for _, r := range c.Redirects() {
		if callback(t, r.String()) != r {
			t.Fatal("changed redirect")
		}
	}
}

func FuzzClientDocument(f *testing.F) {
	f.Add(docStart + `"redirect_uris":["https://app.example/"]}`)
	f.Fuzz(func(t *testing.T, body string) { fuzzPage(t, page{kind: "application/json", body: body}) })
}

func FuzzLinks(f *testing.F) {
	f.Add(`<link rel="redirect_uri" href="/cb">`, `</a>; rel=redirect_uri`)
	f.Fuzz(func(t *testing.T, body, header string) { fuzzPage(t, page{body: body, links: []string{header}}) })
}

type interruptedPage struct {
	closed bool
}

func (p *interruptedPage) Do(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: p}, nil
}
func (*interruptedPage) Read([]byte) (int, error) { return 0, errors.New(appURL) }
func (p *interruptedPage) Close() error           { p.closed = true; return nil }

func TestClientReadError(t *testing.T) {
	p := new(interruptedPage)
	c, err := ia.FetchClient(t.Context(), p, clientID(t, appURL))
	if !p.closed || err == nil || strings.Contains(err.Error(), appURL) || c.Fetched() {
		t.Error("failed read must close the body and give a generic error")
	}
}
