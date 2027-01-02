// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb_test

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/indieweb"
	"github.com/pisati-platform/pisati/internal/testtier"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

func TestRecommendationExamplesMakePosts(t *testing.T) {
	testtier.Slow(t)

	p := newPublisher(t)
	example := func(file, at string) string {
		data, err := fs.ReadFile(os.DirFS("../micropub/testdata/w3c"), file)
		must(t, err)
		const original = "https://example.org/p"
		return strings.NewReplacer(original, at, url.QueryEscape(original), url.QueryEscape(at)).Replace(strings.TrimSpace(string(data)))
	}
	for _, name := range []string{"create.form", "create.json", "nested.json", "html.json"} {
		at := p.send(201, example(name, "")).Header().Get("Location")
		for _, op := range []string{"replace.json", "add.json"} {
			p.send(204, example(op, at))
		}
		s := p.send(200, source(at)).Body.String()
		for _, field := range []string{"Pier", "Lake", `"blue"`} {
			if !strings.Contains(s, field) {
				t.Fatal("missing property", field)
			}
		}
		for _, op := range []string{"remove.json", "add.json", "clear.json"} {
			p.send(204, example(op, at))
		}
		if strings.Contains(p.send(200, source(at)).Body.String(), "blue") {
			t.Fatal("category kept")
		}
		p.send(204, example("delete.form", at))
		p.send(400, source(at))
	}
}

func TestCreateWithAPhoto(t *testing.T) {
	testtier.Slow(t)

	p := newPublisher(t)
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	var b strings.Builder
	m := multipart.NewWriter(&b)
	must(t, m.WriteField("h", "entry"))
	f, err := m.CreateFormFile("photo", "x.jpg")
	must(t, err)
	_, err = io.WriteString(f, strings.Repeat("x", 5<<20))
	must(t, err)
	must(t, m.WriteField("content", "after"))
	must(t, m.WriteField("access_token", p.key))
	must(t, m.Close())
	a := p.call("POST", indieweb.MicropubPath, b.String(), func(r *http.Request) { r.Header.Set("Content-Type", m.FormDataContentType()) })
	files, err := os.ReadDir(dir)
	must(t, err)
	if a.Code != 201 || len(files) != 0 {
		t.Fatal("photo", a.Code, len(files))
	}
}

func TestCreateDates(t *testing.T) {
	testtier.Slow(t)

	p := newPublisher(t)
	_, err := p.db.DB().ExecContext(t.Context(), "UPDATE blogs SET time_zone='Asia/Tokyo',lang='ja',dir='rtl'")
	must(t, err)
	dates := map[string]string{
		"2020-01-02T12:45:56+02:00": "2020-01-02T10:45:56Z",
		"2020-01-02T12:45:56":       "2020-01-02T03:45:56Z",
		"2020-01-02":                "2020-01-01T15:00:00Z",
		"2020-01-02t12:45:56.123z":  "2020-01-02T12:45:56Z",
		"2020-01-02T12:45:56-23:59": "2020-01-03T12:44:56Z",
	}
	for value, want := range dates {
		at := p.create("content=data&published=" + url.QueryEscape(value))
		if !strings.Contains(p.send(200, source(at)).Body.String(), want) {
			t.Fatal("date", value)
		}
	}
	var n int
	must(t, p.db.DB().QueryRowContext(t.Context(), "SELECT count(*) FROM posts WHERE lang='ja' AND dir='rtl' AND font='serif'").Scan(&n))
	if n != len(dates) {
		t.Fatal("blog defaults")
	}
	if !strings.Contains(p.send(400, "h=entry&content=a&published=invalid").Body.String(), "published") {
		t.Fatal("missing field")
	}
}

func TestFutureDateSchedules(t *testing.T) {
	testtier.Slow(t)

	p := newPublisher(t)
	at := p.create("content=a&published=2099-01-01")
	if !strings.Contains(at, "/_post/") || !strings.Contains(p.send(200, source(at)).Body.String(), `"published":["2099-`) {
		t.Fatal("schedule")
	}
	p.checkState("scheduled")
}

func (p *publisher) checkState(want string) {
	var state string
	must(p.t, p.db.DB().QueryRowContext(p.t.Context(), "SELECT state FROM posts ORDER BY id DESC LIMIT 1").Scan(&state))
	if state != want {
		p.t.Fatal("post state", state)
	}
}

func TestPostStatusDraft(t *testing.T) {
	testtier.Slow(t)

	p := newPublisher(t)
	if !strings.HasPrefix(p.create("content=a&post-status=draft"), baseURL+"/alice/_post/") {
		t.Fatal("draft address")
	}
	p.checkState("draft")
}

// TestDraftTokenAlwaysDrafts: a token that may only draft makes drafts, and
// queues nothing for the fediverse or mail, which a published post does.
func TestDraftTokenAlwaysDrafts(t *testing.T) {
	testtier.Slow(t)

	p := newPublisher(t)
	p.create("content=a")
	var kinds []string
	for _, job := range p.jobs.queued {
		kinds = append(kinds, job.Kind())
	}
	if !slices.Contains(kinds, app.FederateArgs{}.Kind()) || !slices.Contains(kinds, app.MailingArgs{}.Kind()) {
		t.Fatal("a published post queued only", kinds)
	}
	p.jobs.queued = nil
	p.key = p.makeToken("draft")

	for _, extra := range []string{"", "&post-status=published"} {
		p.create("content=a" + extra)
		p.checkState("draft")
		for _, job := range p.jobs.queued {
			if _, ok := job.(app.IndexPostArgs); !ok {
				t.Fatal("unexpected work queued for draft", job.Kind())
			}
		}
	}
}

func TestDroppedProperties(t *testing.T) {
	testtier.Slow(t)

	p := newPublisher(t)
	at := p.create("content=hello&photo=drop&in-reply-to=drop&location=drop&mp-syndicate-to=drop")
	if strings.Contains(p.send(200, source(at)).Body.String(), "drop") {
		t.Fatal("property kept")
	}
	p.absentFromPosts("drop")
	p.send(400, "h=entry&like-of=x&category=tag")
}

func (p *publisher) absentFromPosts(value string) {
	t := p.t
	t.Helper()
	rows, err := p.db.DB().QueryContext(t.Context(), "SELECT * FROM posts")
	must(t, err)
	defer func() { must(t, rows.Close()) }()
	cols, err := rows.Columns()
	must(t, err)
	data := make([][]byte, len(cols))
	dest := make([]any, len(cols))
	for i := range dest {
		dest[i] = &data[i]
	}
	for rows.Next() {
		must(t, rows.Scan(dest...))
		for i, b := range data {
			if bytes.Contains(b, []byte(value)) {
				t.Fatal("unexpected value in", cols[i])
			}
		}
	}
	must(t, rows.Err())
}

func TestTypeMustBeEntry(t *testing.T) {
	testtier.Slow(t)
	newPublisher(t).send(400, "h=event&content=a")
}

func TestHTMLContentIsKept(t *testing.T) {
	testtier.Slow(t)

	p := newPublisher(t)
	p.send(201, `{"type":["h-entry"],"properties":{"content":[{"html":"<p>x</p><script>y</script>","value":"y"}]}}`)
	var body, html string
	must(t, p.db.DB().QueryRowContext(t.Context(), "SELECT body,html FROM revisions LIMIT 1").Scan(&body, &html))
	if body != "<p>x</p><script>y</script>" || strings.Contains(html, "<script>") {
		t.Fatal("HTML handling")
	}
}

func TestCategoriesBecomeHashtags(t *testing.T) {
	testtier.Slow(t)

	p := newPublisher(t)
	at := p.create("content=hello&category[]=red&category[]=blue")
	if !strings.Contains(p.send(200, source(at)).Body.String(), `"red","blue"`) {
		t.Fatal("categories")
	}
}

func TestTokenInHeaderOrBody(t *testing.T) {
	testtier.Slow(t)

	p := newPublisher(t)
	body := "h=entry&content=hello&access_token=" + p.key
	p.create("content=ok")
	p.send(400, body)
	p.send(400, body+"&access_token="+p.key)
	key := p.key
	p.key = ""
	p.send(201, body)
	p.absentFromPosts(key)
	a := p.send(401, "?q=config&access_token="+key)
	if a.Header().Get("WWW-Authenticate") != "Bearer" || strings.Contains(p.logs.String(), key) {
		t.Fatal("credential handling")
	}
}

func TestConfigAndSyndicateTo(t *testing.T) {
	testtier.Slow(t)

	p := newPublisher(t)
	p.key = p.makeToken("delete")
	c := p.send(200, "?q=config").Body.String()
	if strings.Contains(c, "media-endpoint") || !strings.Contains(c, "source") || p.send(200, "?q=syndicate-to").Body.String() != `{"syndicate-to":[]}` {
		t.Fatal("queries")
	}
	p.send(400, "?")
}

func TestOneBlogTokens(t *testing.T) {
	testtier.Slow(t)

	p := newPublisher(t)
	limited := p.token()
	p.key = limited
	p.create("content=app")
	m, err := p.d.Tokens.Make(t.Context(), p.session(), app.TokenRequest{Name: "all", Scopes: []string{"read"}, AllBlogs: true, Life: "90"})
	must(t, err)
	p.key = m.Secret.Reveal()
	if !strings.Contains(p.send(403, "?q=config").Body.String(), "one blog") {
		t.Fatal("missing explanation")
	}
	p.key = limited
	_, err = p.db.DB().ExecContext(t.Context(), "DELETE FROM api_token_blogs")
	must(t, err)
	if !strings.Contains(p.send(403, "?q=config").Body.String(), "its blogs were deleted") {
		t.Fatal("a token with no blog left is not told so")
	}
}

// TestUnfinishedTextStaysPrivate: while a published post has an autosaved
// text its readers don't see, an app's edit is refused and changes
// nothing; turning the post into a draft is not.
func TestUnfinishedTextStaysPrivate(t *testing.T) {
	testtier.Slow(t)
	p := newPublisher(t)
	at := p.create("content=finished")
	var raw string
	must(t, p.db.DB().QueryRowContext(t.Context(), "SELECT public_id FROM posts").Scan(&raw))
	id, ok := account.ParsePublicID(raw)
	if !ok {
		t.Fatal("post ID")
	}
	view := func() app.PostView {
		t.Helper()
		v, err := p.d.Posts.Get(t.Context(), p.session(), id)
		must(t, err)
		return v
	}
	v := view()
	e := v.Copy.Edit
	e.Blog, e.Text = account.PublicID{}, "half written"
	_, err := p.d.Posts.Save(t.Context(), p.session(), id, v.Copy.Version, e, app.HowAutosave)
	must(t, err)
	before := view()

	p.send(409, update(at, `"add":{"category":["red"]}`))
	p.send(409, update(at, `"replace":{"content":["new"]}`))
	if after := view(); after.Copy.Version != before.Copy.Version || !after.Changed {
		t.Fatal("a refused edit changed the post")
	}
	p.send(201, update(at, `"replace":{"post-status":["draft"]}`))
	p.checkState("draft")
	if text := view().Copy.Text; text != "half written" {
		t.Fatalf("the draft's text is %q", text)
	}
}

func TestUpdateOperations(t *testing.T) {
	testtier.Slow(t)

	p := newPublisher(t)
	at := p.create("content=hello&name=First&post-status=draft&mp-slug=first")
	p.send(204, update(at, `"add":{"category":["red","blue"]},"delete":["name"]`))
	p.send(204, update(at, `"delete":{"category":["blue"]},"replace":{"photo":[{"unsupported":true}]}`))
	s := p.send(200, source(at)).Body.String()
	if strings.Contains(s, "blue") || strings.Contains(s, "First") || !strings.Contains(s, `"red"`) || !strings.Contains(s, "hello") {
		t.Fatal("properties")
	}
	p.send(400, update(at, `"add":{"content":["bad"]}`))
	p.send(400, update(at, `"replace":{"content":[]}`))
	for _, name := range []string{"content", "published", "mp-slug", "post-status"} {
		p.send(400, update(at, `"delete":["`+name+`"]`))
		p.send(400, update(at, `"delete":{"`+name+`":["hello"]}`))
	}
	pub := p.send(201, update(at, `"replace":{"post-status":["published"]}`)).Header().Get("Location")
	if pub != baseURL+"/alice/first" {
		t.Fatal("published URL")
	}
	if p.send(201, update(pub, `"replace":{"post-status":["draft"]}`)).Header().Get("Location") != at {
		t.Fatal("draft URL")
	}
}

func TestAddresses(t *testing.T) {
	testtier.Slow(t)

	p := newPublisher(t)
	at := p.create("content=hello&mp-slug=first&post-status=draft")
	pub := p.send(201, update(at, `"replace":{"post-status":["published"]}`)).Header().Get("Location")
	next := p.send(201, update(pub, `"replace":{"mp-slug":["next"]}`)).Header().Get("Location")
	for _, u := range []string{at, pub, next} {
		p.send(200, source(u))
	}
	missing := p.send(400, source(baseURL+"/alice/missing"))
	for _, u := range []string{"https://else.example/alice/first", "http://blog.example/alice/first", baseURL + "/alice%2Ffirst", baseURL + "/bob/first", strings.Replace(at, "alice", "bob", 1), "https://user@blog.example/alice/first"} {
		same(t, missing, p.send(400, source(u)))
	}
}

func TestDeleteAndUndelete(t *testing.T) {
	testtier.Slow(t)

	p := newPublisher(t)
	at := p.create("content=hello")
	p.send(204, `{"action":"delete","url":"`+at+`"}`)
	p.send(400, "action=undelete&url="+url.QueryEscape(at))
}

func (p *publisher) sourceProperties(at string) map[string][]string {
	p.t.Helper()
	var item struct {
		Properties map[string][]string `json:"properties"`
	}
	must(p.t, json.Unmarshal(p.send(200, source(at)).Body.Bytes(), &item))
	return item.Properties
}

// TestTextAndTagsRoundTrip: an app reads a post's text without its last
// line of hashtags, and those as its categories, so that what it sends
// back of either changes that alone; and a text it sends keeps every
// hashtag in it.
func TestTextAndTagsRoundTrip(t *testing.T) {
	testtier.Slow(t)
	p := newPublisher(t)
	at := p.create("content=" + url.QueryEscape("Old #inline text\n\n#red #blue\n") + "&category=New+York")
	for _, step := range []struct {
		change, text string
		tags         []string
	}{
		{"", "Old #inline text", []string{"red", "blue", "NewYork"}},
		{`"delete":{"category":["New York"]}`, "Old #inline text", []string{"red", "blue"}},
		{`"replace":{"content":["Old #inline text"],"category":["red"]}`, "Old #inline text", []string{"red"}},
		{`"replace":{"content":["New #red #prose here"]}`, "New #red #prose here", []string{"red"}},
		{`"add":{"category":["prose"]}`, "New #red #prose here", []string{"red", "prose"}},
		{`"replace":{"content":["Newer\r\n\r\n#typed"]},"add":{"category":["green"]}`, "Newer", []string{"typed", "red", "prose", "green"}},
		{`"replace":{"content":["Newest"]},"delete":["category"]`, "Newest", []string{}},
	} {
		if step.change != "" {
			p.send(204, update(at, step.change))
		}
		props := p.sourceProperties(at)
		if !slices.Equal(props["content"], []string{step.text}) || !slices.Equal(props["category"], step.tags) {
			t.Errorf("after %s got %q", step.change, props)
		}
	}
	// A post of hashtags alone reads as no text, and takes that back.
	only := p.create("content=" + url.QueryEscape("#Paris"))
	p.send(204, update(only, `"replace":{"content":[""],"category":["Paris"]}`))
	if props := p.sourceProperties(only); !slices.Equal(props["content"], []string{""}) || !slices.Equal(props["category"], []string{"Paris"}) {
		t.Errorf("a post of hashtags alone came back as %q", props)
	}
	p.send(400, update(only, `"replace":{"content":[""],"category":[]}`))
	// Any other post keeps its text: categories alone cannot supply one.
	p.send(400, update(at, `"replace":{"content":[""],"category":["Rome"]}`))
}

func TestKeepDraft(t *testing.T) {
	testtier.Slow(t)
	p := newPublisher(t)
	at := p.create("content=old&post-status=draft")
	p.send(204, update(at, `"replace":{"post-status":["draft"],"content":["changed"]}`))
	props := p.sourceProperties(at)
	if !slices.Equal(props["content"], []string{"changed"}) || !slices.Equal(props["post-status"], []string{"draft"}) {
		t.Fatal("draft edit lost", props)
	}
	p.checkState("draft")
	for _, job := range p.jobs.queued {
		if _, ok := job.(app.IndexPostArgs); !ok {
			t.Fatal("unexpected work queued for draft", job.Kind())
		}
	}
}

func TestSourceQuery(t *testing.T) {
	testtier.Slow(t)

	p := newPublisher(t)
	at := p.create("content=hello&name=World")
	for _, scope := range []string{"read", "update"} {
		p.key = p.makeToken(scope)
		s := p.send(200, source(at)+"&properties[]=content").Body.String()
		if !strings.Contains(s, "hello") || strings.Contains(s, "World") {
			t.Fatal("properties")
		}
	}
	p.key = p.makeToken("create")
	if !strings.Contains(p.send(401, source(at)).Body.String(), "insufficient_scope") {
		t.Fatal("scope")
	}
}

// TestFaultIsLogged: a fault of the server's is logged with its cause.
func TestFaultIsLogged(t *testing.T) {
	testtier.Slow(t)
	p := newPublisher(t)
	at := p.create("content=hello")
	_, err := p.db.DB().ExecContext(t.Context(), "ALTER TABLE post_slugs RENAME TO gone")
	must(t, err)
	p.send(500, source(at))
	if logs := p.logs.String(); !strings.Contains(logs, "post_slugs") {
		t.Fatalf("logged %q", logs)
	}
}

func TestSuspendedBlog(t *testing.T) {
	testtier.Slow(t)

	p := newPublisher(t)
	_, err := p.db.DB().ExecContext(t.Context(), "UPDATE blogs SET standing='suspended',standing_at=1,standing_reason='test'")
	must(t, err)
	p.send(409, "h=entry&content=hello")
}

func TestCategoryEditsKeepTheLastLine(t *testing.T) {
	testtier.Slow(t)

	p := newPublisher(t)
	at := p.create("content=My+%23prose+here&category=red")
	p.send(204, update(at, `"add":{"category":["blue"]}`))
	p.send(204, update(at, `"delete":{"category":["red","prose"]}`))
	s := p.send(200, source(at)).Body.String()
	if !strings.Contains(s, "#prose") || !strings.Contains(s, `"blue"`) || strings.Contains(s, `"red"`) {
		t.Fatal("wrong line changed")
	}
	p.send(204, update(at, `"replace":{"category":["green"]}`))
	if !strings.Contains(p.send(200, source(at)).Body.String(), `"green"`) {
		t.Fatal("missing replacement")
	}
}

func TestUnsupportedValuesDoNotClearProperties(t *testing.T) {
	testtier.Slow(t)

	p := newPublisher(t)
	at := p.create("content=hello&category=red&name=World")
	p.send(204, update(at, `"replace":{"name":[{"html":"unsupported"}],"category":[{"html":"unsupported"}],"in-reply-to":["elsewhere"]}`))
	s := p.send(200, source(at)).Body.String()
	if !strings.Contains(s, "World") || !strings.Contains(s, `"red"`) {
		t.Fatal("unsupported values cleared fields")
	}
	p.send(204, update(at, `"replace":{"name":[],"category":[]}`))
	s = p.send(200, source(at)).Body.String()
	if strings.Contains(s, "World") || strings.Contains(s, `"red"`) {
		t.Fatal("empty replacements ignored")
	}
}

func TestCategoryBeyondIndexLimit(t *testing.T) {
	testtier.Slow(t)
	var text strings.Builder
	text.WriteString("Prose")
	for i := range render.MaxTags {
		text.WriteString(" #tag" + strconv.Itoa(i))
	}
	prose := text.String()
	for name, op := range map[string]struct {
		change string
		tags   []string
	}{
		"clear":   {`"delete":["category"]`, []string{}},
		"replace": {`"replace":{"category":["new"]}`, []string{"new"}},
		"remove":  {`"delete":{"category":["old"]}`, []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPublisher(t)
			at := p.create("content=" + url.QueryEscape(prose) + "&category=old")
			check := func(tags []string) {
				t.Helper()
				props := p.sourceProperties(at)
				if !slices.Equal(props["content"], []string{prose}) || !slices.Equal(props["category"], tags) {
					t.Fatalf("got %q", props)
				}
			}
			check([]string{"old"})
			p.send(204, update(at, op.change))
			check(op.tags)
		})
	}
}

func TestMalformedZonedDate(t *testing.T) {
	testtier.Slow(t)
	for _, date := range []string{"2020-01-02T12:45:56+24:00", "2020-01-02T12:45:56-01:60", "2020-01-02T1:45:56Z", "2020-01-02T12:45:56,123Z"} {
		for _, action := range []string{"create", "update"} {
			t.Run(action+"/"+date, func(t *testing.T) {
				p := newPublisher(t)
				at := p.create("content=original&published=2020-01-01")
				body := "h=entry&content=extra&published=" + url.QueryEscape(date)
				if action == "update" {
					body = update(at, `"replace":{"published":["`+date+`"],"content":["changed"]}`)
				}
				var refusal struct {
					Description string `json:"error_description"`
				}
				must(t, json.Unmarshal(p.send(400, body).Body.Bytes(), &refusal))
				if refusal.Description != "published: "+msg.DateMalformed(msg.English) {
					t.Fatal("expected the date field refusal")
				}
				var count int
				must(t, p.db.DB().QueryRowContext(t.Context(), "SELECT count(*) FROM posts").Scan(&count))
				s := p.send(200, source(at)).Body.String()
				if count != 1 || !strings.Contains(s, "original") || !strings.Contains(s, "2020-01-01T00:00:00Z") {
					t.Fatal("malformed date changed posts")
				}
			})
		}
	}
}
