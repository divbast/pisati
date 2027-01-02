// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package micropub_test

import (
	"bytes"
	"crypto/rand"
	"embed"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	mp "github.com/pisati-platform/pisati/internal/micropub"
)

//go:embed testdata/w3c/*
var examples embed.FS

var limits = mp.Limits{MaxDepth: 8, MaxValues: 1000, MaxFields: 1024}

func check(t *testing.T, got, want any, err error) {
	t.Helper()
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v (%v), want %#v", got, err, want)
	}
}

func TestRecommendationExamples(t *testing.T) {
	const u = "https://example.org/p"
	note := mp.Create{Type: "h-entry", Props: mp.Properties{"content": {mp.Text("Lake")}}}
	tag := mp.Properties{"category": {mp.Text("blue")}}
	cases := map[string]any{
		"create.form":   note,
		"create.json":   note,
		"nested.json":   note,
		"html.json":     mp.Create{Type: "h-entry", Props: mp.Properties{"content": {mp.HTML("<b>Lake</b>")}}},
		"replace.json":  mp.Update{URL: u, Replace: mp.Properties{"name": {mp.Text("Pier")}}},
		"add.json":      mp.Update{URL: u, Add: tag},
		"remove.json":   mp.Update{URL: u, Delete: tag},
		"clear.json":    mp.Update{URL: u, DeleteAll: []string{"category"}},
		"delete.form":   mp.Delete{URL: u},
		"undelete.json": mp.Undelete{URL: u},
		"config.query":  mp.ConfigQuery{},
		"source.query":  mp.SourceQuery{URL: u, Properties: []string{"name"}},
		"targets.query": mp.SyndicateToQuery{},
	}
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			b, err := examples.ReadFile("testdata/w3c/" + name)
			if err != nil {
				t.Fatal(err)
			}
			if filepath.Ext(name) == ".json" {
				got, err := mp.ParseJSON(b, limits)
				check(t, got, want, err)
				return
			}
			v, err := url.ParseQuery(strings.TrimSpace(string(b)))
			if err != nil {
				t.Fatal(err)
			}
			if filepath.Ext(name) == ".form" {
				got, err := mp.ParseForm(v, limits)
				check(t, got, want, err)
				return
			}
			got, err := mp.ParseQuery(v)
			check(t, got, want, err)
		})
	}
}

func TestExtensions(t *testing.T) {
	want := mp.Create{Type: "h-entry", Props: mp.Properties{"post-status": {mp.Text("draft")}}, Commands: map[string][]string{"mp-slug": {"lake"}}}
	a, err := mp.ParseForm(url.Values{"h": {"entry"}, "post-status": {"draft"}, "mp-slug": {"lake"}}, limits)
	check(t, a, want, err)
	b, err := mp.ParseJSON([]byte(`{"type":["h-entry"],"properties":{"post-status":["draft"]},"mp-slug":["lake"]}`), limits)
	check(t, b, want, err)
}

func TestValueShapes(t *testing.T) {
	dates := []string{"2026-01-04", "2026-01-04T12:00:00", "2026-01-04T12:00:00+10:00"}
	v := url.Values{"h": {"entry"}, "published": dates, "category[]": {"blue", "water"}}
	got, err := mp.ParseForm(v, limits)
	check(t, got, mp.Create{Type: "h-entry", Props: mp.Properties{"published": {mp.Text(dates[0]), mp.Text(dates[1]), mp.Text(dates[2])}, "category": {mp.Text("blue"), mp.Text("water")}}}, err)
	j, err := mp.ParseJSON([]byte(`{"type":["h-entry"],"properties":{"content":[{"html":"lake","value":"water"},""],"category":"blue"}}`), limits)
	check(t, j, mp.Create{Type: "h-entry", Props: mp.Properties{"content": {mp.HTML("lake")}, "category": {mp.Text("blue")}}}, err)
}

// TestContentIsNeverLost: a text sent as an object's value, or as a form's
// content[html], is read, and one in a shape not read is refused.
func TestContentIsNeverLost(t *testing.T) {
	entry := func(v mp.Value) mp.Create {
		return mp.Create{Type: "h-entry", Props: mp.Properties{"content": {v}}}
	}
	got, err := mp.ParseJSON([]byte(`{"type":["h-entry"],"properties":{"content":[{"value":"lake"}]}}`), limits)
	check(t, got, entry(mp.Text("lake")), err)
	got, err = mp.ParseForm(url.Values{"h": {"entry"}, "content[html]": {"<p>lake</p>"}}, limits)
	check(t, got, entry(mp.HTML("<p>lake</p>")), err)
	got, err = mp.ParseForm(url.Values{"h": {"entry"}, "content": {"lake"}, "content[html]": {"<p>lake</p>"}}, limits)
	check(t, got, entry(mp.Text("lake")), err)

	got, err = mp.ParseJSON([]byte(`{"type":["h-entry"],"properties":{"content":["",{"html":"","value":"lake"}]}}`), limits)
	check(t, got, entry(mp.Text("lake")), err)
	got, err = mp.ParseJSON([]byte(`{"type":["h-entry"],"properties":{"content":[{"html":null,"value":""}]}}`), limits)
	check(t, got, entry(mp.Text("")), err)

	for _, form := range []url.Values{
		{"h": {"entry"}, "content[text]": {"lake"}},
		{"h": {"entry"}, "content[]": {"lake", "pier"}},
	} {
		_, err = mp.ParseForm(form, limits)
		invalid(t, err)
	}
	for _, body := range []string{
		`{"type":["h-entry"],"properties":{"name":["pier"],"content":[{"text":"lake"}]}}`,
		`{"type":["h-entry"],"properties":{"content":["pier","lake"]}}`,
		`{"type":["h-entry"],"properties":{"content":["pier",{"text":"lake"}]}}`,
		`{"type":["h-entry"],"properties":{"name":["pier"],"content":[{"html":["lake"],"value":""}]}}`,
		`{"action":"update","url":"u","replace":{"content":[["lake"]]}}`,
	} {
		_, err = mp.ParseJSON([]byte(body), limits)
		invalid(t, err)
	}
}

func TestFormTokenIsTakenOut(t *testing.T) {
	secret := rand.Text()
	token, v := mp.FormToken(url.Values{"access_token": {secret}, "h": {"entry"}})
	if token != secret || v.Has("access_token") || v.Get("h") != "entry" {
		t.Fatal("wrong credential separation")
	}
}

func body(t *testing.T, size int) (string, []byte) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.WriteField("h", "entry"); err != nil {
		t.Fatal(err)
	}
	p, err := w.CreateFormFile("photo", "lake.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.Write(make([]byte, size)); err != nil {
		t.Fatal(err)
	}
	if err = w.WriteField("content", "Lake"); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	return w.Boundary(), buf.Bytes()
}

// parseMultipart reads a create's fields and parses them, as the server
// does once it has taken the token out.
func parseMultipart(r *multipart.Reader, l mp.Limits) (mp.Request, error) {
	v, err := mp.ReadMultipart(r, l)
	if err != nil {
		return nil, err
	}
	return mp.ParseForm(v, l)
}

func TestMultipartFilesAreDropped(t *testing.T) {
	boundary, b := body(t, 5<<20)
	r := multipart.NewReader(bytes.NewReader(b), boundary)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got, err := parseMultipart(r, limits)
	runtime.ReadMemStats(&after)
	check(t, got, mp.Create{Type: "h-entry", Props: mp.Properties{"content": {mp.Text("Lake")}}}, err)
	if n := after.TotalAlloc - before.TotalAlloc; n >= 1<<20 {
		t.Fatalf("allocated %d bytes", n)
	}
}

func invalid(t *testing.T, err error) {
	t.Helper()
	if e, ok := errors.AsType[mp.Error](err); !ok || e.Code != mp.ErrInvalidRequest || e.Description != "The request is not valid" {
		t.Fatal("expected generic invalid request")
	}
}

func TestLimits(t *testing.T) {
	for _, value := range []string{strings.Repeat("[", 7) + strings.Repeat("]", 7), "[" + strings.Repeat(`"x",`, 1000) + `"x"]`} {
		_, err := mp.ParseJSON([]byte(`{"type":["h-entry"],"properties":{"content":`+value+`}}`), limits)
		invalid(t, err)
	}
	_, err := mp.ParseForm(url.Values{"h": {"entry"}, "name": make([]string, 1001)}, limits)
	invalid(t, err)
	boundary, b := body(t, 100)
	l := limits
	l.MaxFields = 8
	_, err = parseMultipart(multipart.NewReader(bytes.NewReader(b), boundary), l)
	invalid(t, err)
	reader := http.MaxBytesReader(nil, io.NopCloser(bytes.NewReader(b)), int64(len(b)/2))
	defer func() {
		if err := reader.Close(); err != nil {
			t.Fatal(err)
		}
	}()
	_, err = mp.ReadMultipart(multipart.NewReader(reader, boundary), limits)
	if _, ok := errors.AsType[*http.MaxBytesError](err); !ok {
		t.Fatal("lost body limit")
	}
}

func TestInvalid(t *testing.T) {
	for _, s := range []string{`{}`, `{"type":["a","b"],"properties":{}}`, `{"action":"update","url":"u","delete":3}`, `{"action":"delete"}`, `{"type":["h-entry"],"properties":{},"properties":{}}`, `{"action":"delete","url":"u"}{}`} {
		_, err := mp.ParseJSON([]byte(s), limits)
		invalid(t, err)
	}
	_, err := mp.ParseForm(url.Values{"action": {"update"}}, limits)
	invalid(t, err)
	_, err = mp.ParseQuery(url.Values{"q": {"source"}})
	invalid(t, err)
}

func TestErrorStatuses(t *testing.T) {
	for code, status := range map[mp.ErrorCode]int{mp.ErrInvalidRequest: 400, mp.ErrUnauthorized: 401, mp.ErrForbidden: 403, mp.ErrInsufficientScope: 401} {
		if code.Status() != status {
			t.Error(code)
		}
	}
	b, err := (mp.Error{Code: mp.ErrInvalidRequest, Description: "bad"}).JSON()
	check(t, string(b), `{"error":"invalid_request","error_description":"bad"}`, err)
}

func TestConfigJSON(t *testing.T) {
	b, err := (mp.Config{Queries: []string{"source"}, PostTypes: []mp.PostType{{Type: "note", Name: "Note"}}}).JSON()
	check(t, string(b), `{"q":["source"],"post-types":[{"type":"note","name":"Note"}],"syndicate-to":[]}`, err)
	check(t, string(mp.SyndicateToJSON()), `{"syndicate-to":[]}`, nil)
	b, err = (mp.Source{Type: "h-entry", Props: map[string][]string{"name": {"Lake"}}}).JSON()
	check(t, string(b), `{"type":["h-entry"],"properties":{"name":["Lake"]}}`, err)
}

// TestJSONDropsBothTokenNames: a credential among the properties of a JSON
// request is no property, under either of the names a form gives it.
func TestJSONDropsBothTokenNames(t *testing.T) {
	got, err := mp.ParseJSON([]byte(`{"type":["h-entry"],"properties":{"name":["lake"],"access_token":["x"],"access_token[]":["x"]}}`), limits)
	check(t, got, mp.Create{Type: "h-entry", Props: mp.Properties{"name": {mp.Text("lake")}}}, err)
}

func noToken(t *testing.T, r mp.Request, err error) {
	t.Helper()
	if err != nil {
		invalid(t, err)
		return
	}
	var props []mp.Properties
	switch v := r.(type) {
	case mp.Create:
		props = []mp.Properties{v.Props}
	case mp.Update:
		props = []mp.Properties{v.Add, v.Replace, v.Delete}
	case mp.Delete, mp.Undelete:
		return
	default:
		t.Fatal("unknown request")
	}
	for _, p := range props {
		for _, name := range []string{"access_token", "access_token[]"} {
			if _, ok := p[name]; ok {
				t.Fatal("credential property")
			}
		}
	}
}

func FuzzForm(f *testing.F) {
	f.Add("h=entry&access_token[]=" + rand.Text())
	f.Add("h=entry&access_token[][]=" + rand.Text())
	f.Fuzz(func(t *testing.T, s string) {
		v, err := url.ParseQuery(s)
		if err == nil {
			r, err := mp.ParseForm(v, limits)
			noToken(t, r, err)
		}
	})
}

func FuzzJSON(f *testing.F) {
	f.Add(`{"type":["h-entry"],"properties":{"access_token":["` + rand.Text() + `"]}}`)
	f.Fuzz(func(t *testing.T, s string) { r, err := mp.ParseJSON([]byte(s), limits); noToken(t, r, err) })
}

func TestMultipartCredential(t *testing.T) {
	secret := rand.Text()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.WriteField("access_token", secret); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	v, err := mp.ReadMultipart(multipart.NewReader(&buf, w.Boundary()), limits)
	if err != nil || v.Get("access_token") != secret {
		t.Fatal("could not authenticate before parsing")
	}
	_, err = mp.ReadMultipart(multipart.NewReader(strings.NewReader(secret), "boundary"), limits)
	invalid(t, err)
}

func TestUpdateOperations(t *testing.T) {
	got, err := mp.ParseJSON([]byte(`{"action":"update","url":"u","replace":{"mp-slug":["lake"]},"add":{"category":["blue"]},"delete":["name","access_token"]}`), limits)
	check(t, got, mp.Update{URL: "u", Replace: mp.Properties{"mp-slug": {mp.Text("lake")}}, Add: mp.Properties{"category": {mp.Text("blue")}}, DeleteAll: []string{"name"}}, err)
	_, err = mp.ParseJSON([]byte(`{"action":"update","url":"u","delete":{"name":"lake"}}`), limits)
	invalid(t, err)
}

func TestLimitEdges(t *testing.T) {
	boundary, b := body(t, 0)
	l := limits
	l.MaxFields = 9
	_, err := parseMultipart(multipart.NewReader(bytes.NewReader(b), boundary), l)
	if err != nil {
		t.Fatal(err)
	}
	raw := `{"type":["h-entry"],"properties":{"photo":` + strings.Repeat("[", 6) + strings.Repeat("]", 6) + `}}`
	if _, err := mp.ParseJSON([]byte(raw), limits); err != nil {
		t.Fatal(err)
	}
}

func TestCreateURL(t *testing.T) {
	const address = "https://example.org/p"
	want := mp.Create{Type: "h-entry", Props: mp.Properties{"url": {mp.Text(address)}}}
	v := url.Values{"h": {"entry"}, "url": {address}}
	t.Run("form", func(t *testing.T) {
		got, err := mp.ParseForm(v, limits)
		check(t, got, want, err)
	})
	t.Run("multipart", func(t *testing.T) {
		var b bytes.Buffer
		w := multipart.NewWriter(&b)
		for name := range v {
			if err := w.WriteField(name, v.Get(name)); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		got, err := parseMultipart(multipart.NewReader(&b, w.Boundary()), limits)
		check(t, got, want, err)
	})
	t.Run("json", func(t *testing.T) {
		got, err := mp.ParseJSON([]byte(`{"type":["h-entry"],"properties":{"url":["https://example.org/p"]}}`), limits)
		check(t, got, want, err)
	})
}

func TestEmptyReplacement(t *testing.T) {
	got, err := mp.ParseJSON([]byte(`{"action":"update","url":"u",
 "replace":{"category":[ ],"name":[{"value":"ignored"}],"photo":[["ignored"]],"access_token":[]},
 "add":{"category":[]},"delete":{"name":[]}}`), limits)
	check(t, got, mp.Update{URL: "u", Replace: mp.Properties{"category": {}}, Add: mp.Properties{}, Delete: mp.Properties{}}, err)
}

func TestNilMultipartReader(t *testing.T) {
	_, err := mp.ReadMultipart(nil, limits)
	invalid(t, err)
}
