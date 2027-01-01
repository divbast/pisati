// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb_test

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/indieweb"
	"github.com/pisati-platform/pisati/internal/testtier"
)

func TestScopeTable(t *testing.T) {
	testtier.Slow(t)
	p := newPublisher(t)
	full := p.key
	for mask := 1; mask < 32; mask++ {
		p.key = full
		at := p.create("content=hello")
		var scopes []string
		for bit, name := range []string{"read", "create", "update", "delete", "draft"} {
			if mask&(1<<bit) != 0 {
				scopes = append(scopes, name)
			}
		}
		p.key = p.makeToken(scopes...)
		check := func(bits, status int, body string) {
			t.Helper()
			if mask&bits == 0 {
				status = 401
			}
			p.send(status, body)
		}
		check(2|16, 201, "h=entry&content=hello")
		if mask&(2|16) != 0 && mask&2 == 0 {
			p.checkState("draft")
		}
		check(2|16, 201, "h=entry&content=hello&post-status=draft")
		check(1|4, 200, source(at))
		check(4, 204, update(at, `"replace":{"content":["updated"]}`))
		check(8, 204, "action=delete&url="+url.QueryEscape(at))
		p.send(200, "?q=config")
		p.send(200, "?q=syndicate-to")
		must(t, p.d.Tokens.RevokePresented(t.Context(), p.key))
	}
}

func TestUpdateMeetsANewerVersion(t *testing.T) {
	testtier.Slow(t)

	for n := 1; n <= 2; n++ {
		p := newPublisher(t)
		at := p.create("content=first&mp-slug=first")
		left := n
		// Tags are found between the scoped read and save. Change the post
		// at that point through a second client with the original renderer.
		peer := *p.world
		other := &publisher{world: &peer, key: p.key}
		p.d.Tags = func(text string, f render.Font, sw render.MathsSwitch) ([]render.Tag, error) {
			if text == "#added" && left > 0 {
				left--
				other.send(204, update(at, `"replace":{"content":["`+strings.Repeat("next", left+1)+`"]}`))
			}
			return p.core.Tags(text, f, sw)
		}
		var err error
		p.h, err = indieweb.New(p.d)
		must(t, err)
		status := 204
		if n == 2 {
			status = 409
		}
		p.send(status, update(at, `"add":{"category":["added"]}`))
		s := p.send(200, source(at)).Body.String()
		if left != 0 || !strings.Contains(s, "next") || strings.Contains(s, `"added"`) != (n == 1) {
			t.Fatal("stale save", n)
		}
	}
}

func TestMicropubLimits(t *testing.T) {
	testtier.Slow(t)

	p := newPublisher(t)
	revoked := p.makeToken("read")
	must(t, p.d.Tokens.RevokePresented(t.Context(), revoked))
	synctest.Test(t, func(t *testing.T) {
		p.t = t
		options := httpx.LimiterOptions{Rate: 1, Burst: 1, MaxEntries: 10, Idle: time.Hour}
		var err error
		p.d.ByToken, err = httpx.NewLimiter(options, time.Now)
		must(t, err)
		p.d.ByBadToken, err = httpx.NewLimiter(options, time.Now)
		must(t, err)
		p.h, err = indieweb.New(p.d)
		must(t, err)
		p.send(200, "?q=config")
		if p.send(429, "?q=config").Header().Get("Retry-After") == "" {
			t.Fatal("retry")
		}
		time.Sleep(time.Second)
		p.send(200, "?q=config")
		p.key = revoked
		p.send(401, "?q=config")
		p.key = ""
		p.send(429, "?q=config")
	})
}

func TestMicropubBounds(t *testing.T) {
	testtier.Slow(t)

	p := newPublisher(t)
	p.send(413, strings.Repeat("x", 1<<20+1))
	p.send(413, "{"+strings.Repeat("x", 1<<20))
	p.send(400, "h=entry&content=a&"+strings.Repeat("a=b&", 1000))
	p.send(400, `{"type":["h-entry"],"properties":{"content":"ok","x":[[[[[[["x"]]]]]]]}}`)
	p.send(400, "h=entry&category=test&content="+strings.Repeat("a", render.MaxTextBytes+1))
	a := p.call("POST", indieweb.MicropubPath, "h=entry&content=x", func(r *http.Request) {
		r.Header.Add("Authorization", "Bearer "+p.key)
		r.Header.Add("Authorization", "Bearer "+p.key)
	})
	if a.Code != 400 {
		t.Fatal("two credentials", a.Code)
	}
}

func TestMicropubNoPages(t *testing.T) {
	testtier.Slow(t)

	p := newPublisher(t)
	made, err := p.d.Posts.Create(t.Context(), p.session(), p.id, app.CreateKey{}, app.Edit{Text: "hello", Kind: post.KindPage, Slug: "about", Menu: "1", Font: render.FontSerif, Dir: render.DirAuto, Date: post.NoDate{}}, app.HowPublish)
	must(t, err)
	missing := p.send(400, source(baseURL+"/alice/missing"))
	for _, at := range []string{baseURL + "/alice/about", baseURL + "/alice/_post/" + made.ID.String()} {
		same(t, missing, p.send(400, source(at)))
		same(t, missing, p.send(400, update(at, `"replace":{"content":["changed"]}`)))
		same(t, missing, p.send(400, "action=delete&url="+url.QueryEscape(at)))
	}
	caller, err := p.d.Tokens.CallerFor(t.Context(), p.key, app.SurfaceMicropub)
	must(t, err)
	if _, ok := errors.AsType[*app.NotFoundError](p.d.Posts.Delete(t.Context(), caller, made.ID)); !ok {
		t.Fatal("the delete transaction must exclude pages")
	}
	if _, err = p.d.Posts.Get(t.Context(), p.session(), made.ID); err != nil {
		t.Fatal("session lost page")
	}
}

func TestMicropubReach(t *testing.T) {
	testtier.Slow(t)

	p := newPublisher(t)
	second := publicID(t)
	_, err := p.db.DB().ExecContext(t.Context(), `INSERT INTO blogs(public_id,user_id,name,title,visibility,renderer_version,renderer_fingerprint,rendered_role,render_stamp,created_at)
 SELECT ?,user_id,'notes','Notes','public',0,'','user','old',1 FROM blogs`, second)
	must(t, err)
	id, ok := account.ParsePublicID(second)
	if !ok {
		t.Fatal("id")
	}
	m, err := p.d.Tokens.Make(t.Context(), p.session(), app.TokenRequest{Name: "both", Scopes: []string{"read"}, Blogs: []account.PublicID{p.id, id}, Life: "90"})
	must(t, err)
	at := p.create("content=private&post-status=draft")
	pub := p.create("content=public")
	p.key = m.Secret.Reveal()
	p.send(403, "?q=config")
	p.id = id
	p.key = p.makeToken("read")
	missing := p.send(400, source(baseURL+"/notes/nothing"))
	same(t, missing, p.send(400, source(pub)))
	same(t, missing, p.send(400, source(strings.Replace(at, "alice", "notes", 1))))
}

func FuzzMicropubAddress(f *testing.F) {
	testtier.Slow(f)

	f.Add("https://else.example/alice/first")
	f.Add(baseURL + "/alice/first")
	p := newPublisher(f)
	p.create("content=hello&mp-slug=first")
	f.Fuzz(func(t *testing.T, raw string) {
		p.t = t
		p.now = p.now.Add(time.Millisecond)
		a := p.call("GET", indieweb.MicropubPath+source(raw), "", func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+p.key) })
		if a.Code != 200 && a.Code != 400 {
			t.Fatal("address", a.Code)
		}
		if u, err := url.Parse(raw); a.Code == 200 && (err != nil || !strings.EqualFold(u.Host, "blog.example") || u.Scheme != "https") {
			t.Fatal("different site")
		}
	})
}

func TestMicropubHeaderBeforeBody(t *testing.T) {
	testtier.Slow(t)
	p := newPublisher(t)
	key := p.makeToken("read")
	must(t, p.d.Tokens.RevokePresented(t.Context(), key))
	a := p.call("POST", indieweb.MicropubPath, "broken=%", func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+key) })
	if a.Code != 401 {
		t.Fatal("parsed form before token", a.Code)
	}
}
