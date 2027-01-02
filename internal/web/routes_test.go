// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"context"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/telemetry"
	"github.com/pisati-platform/pisati/internal/web"
)

// route is one route the site serves, as it is declared: a request that
// reaches it, and what Route applies to it.
type route struct {
	method, target string
	// pattern is the route's pattern without its method, as telemetry
	// records it.
	pattern  string
	isolated bool
	limit    httpx.ByteLimit
	// contentType is what a request to it sends its body as.
	contentType string
}

// aBlog is a blog's public ID, which no blog holds.
const aBlog = "aaaaaaaaaaaaaaaaaaaaaaaaaa"

// siteRoutes is every route the site serves, as NewSite declares them.
var siteRoutes = []route{
	{method: http.MethodGet, target: consentURL, pattern: consentURL, isolated: true},
	{method: http.MethodGet, target: authorizeURL, pattern: authorizeURL, isolated: true},
	{method: http.MethodPost, target: consentURL, pattern: consentURL, isolated: true, limit: httpx.FormLimit},
	{method: http.MethodGet, target: "/", pattern: "/{$}"},
	{method: http.MethodGet, target: "/login", pattern: "/login", isolated: true},
	{method: http.MethodPost, target: "/login", pattern: "/login", isolated: true, limit: httpx.FormLimit},
	{method: http.MethodGet, target: "/login/code", pattern: "/login/code", isolated: true},
	{method: http.MethodPost, target: "/login/code", pattern: "/login/code", isolated: true, limit: httpx.FormLimit},
	{method: http.MethodPost, target: "/_/theme", pattern: "/_/theme", limit: httpx.FormLimit},
	{method: http.MethodPost, target: "/_/unlock", pattern: "/_/unlock", limit: httpx.FormLimit},
	{
		method: http.MethodPost, target: "/_/csp-report", pattern: "/_/csp-report", limit: httpx.CSPReportLimit,
		contentType: "application/reports+json",
	},
	{method: http.MethodGet, target: "/account", pattern: "/account", isolated: true},
	{method: http.MethodPost, target: "/account/editor", pattern: "/account/editor", isolated: true, limit: httpx.FormLimit},
	{method: http.MethodGet, target: "/account/confirm", pattern: "/account/confirm", isolated: true},
	{method: http.MethodPost, target: "/account/confirm", pattern: "/account/confirm", isolated: true, limit: httpx.FormLimit},
	{method: http.MethodPost, target: "/account/password", pattern: "/account/password", isolated: true, limit: httpx.FormLimit},
	{
		method: http.MethodPost, target: "/account/password/remove", pattern: "/account/password/remove", isolated: true,
		limit: httpx.FormLimit,
	},
	{method: http.MethodPost, target: "/account/totp", pattern: "/account/totp", isolated: true, limit: httpx.FormLimit},
	{
		method: http.MethodPost, target: "/account/totp/remove", pattern: "/account/totp/remove", isolated: true,
		limit: httpx.FormLimit,
	},
	{method: http.MethodGet, target: "/account/recovery-codes", pattern: "/account/recovery-codes", isolated: true},
	{
		method: http.MethodPost, target: "/account/recovery-codes", pattern: "/account/recovery-codes", isolated: true,
		limit: httpx.FormLimit,
	},
	{
		method: http.MethodPost, target: "/account/recovery-codes/save", pattern: "/account/recovery-codes/save",
		isolated: true, limit: httpx.FormLimit,
	},
	{
		method: http.MethodPost, target: "/account/sessions/abc/revoke", pattern: "/account/sessions/{id}/revoke",
		isolated: true, limit: httpx.FormLimit,
	},
	{
		method: http.MethodPost, target: "/account/sessions/revoke-others", pattern: "/account/sessions/revoke-others",
		isolated: true, limit: httpx.FormLimit,
	},
	{method: http.MethodGet, target: "/enrol", pattern: "/enrol", isolated: true},
	{method: http.MethodPost, target: "/enrol/password", pattern: "/enrol/password", isolated: true, limit: httpx.FormLimit},
	{method: http.MethodGet, target: "/enrol/totp", pattern: "/enrol/totp", isolated: true},
	{method: http.MethodPost, target: "/enrol/totp", pattern: "/enrol/totp", isolated: true, limit: httpx.FormLimit},
	{method: http.MethodGet, target: "/enrol/recovery-codes", pattern: "/enrol/recovery-codes", isolated: true},
	{
		method: http.MethodPost, target: "/enrol/recovery-codes", pattern: "/enrol/recovery-codes", isolated: true,
		limit: httpx.FormLimit,
	},
	{method: http.MethodPost, target: "/enrol/prove", pattern: "/enrol/prove", isolated: true, limit: httpx.FormLimit},
	{method: http.MethodGet, target: "/link/" + aToken, pattern: "/link/{token}", isolated: true},
	{method: http.MethodPost, target: "/link/" + aToken, pattern: "/link/{token}", isolated: true, limit: httpx.FormLimit},
	{method: http.MethodGet, target: "/setup", pattern: "/setup", isolated: true},
	{method: http.MethodPost, target: "/setup", pattern: "/setup", isolated: true, limit: httpx.FormLimit},
	{method: http.MethodGet, target: "/signup", pattern: "/signup", isolated: true},
	{method: http.MethodPost, target: "/signup", pattern: "/signup", isolated: true, limit: httpx.FormLimit},
	{method: http.MethodGet, target: "/invite/" + aToken, pattern: "/invite/{token}", isolated: true},
	{method: http.MethodPost, target: "/invite/" + aToken, pattern: "/invite/{token}", isolated: true, limit: httpx.FormLimit},
	{method: http.MethodGet, target: "/account/invites", pattern: "/account/invites", isolated: true},
	{method: http.MethodPost, target: "/account/invites", pattern: "/account/invites", isolated: true, limit: httpx.FormLimit},
	{
		method: http.MethodPost, target: "/account/invites/abc/revoke", pattern: "/account/invites/{id}/revoke",
		isolated: true, limit: httpx.FormLimit,
	},
	{method: http.MethodGet, target: "/account/tokens", pattern: "/account/tokens", isolated: true},
	{method: http.MethodGet, target: "/account/tokens/new", pattern: "/account/tokens/new", isolated: true},
	{method: http.MethodPost, target: "/account/tokens", pattern: "/account/tokens", isolated: true, limit: httpx.FormLimit},
	{
		method: http.MethodPost, target: "/account/tokens/abc/revoke", pattern: "/account/tokens/{id}/revoke",
		isolated: true, limit: httpx.FormLimit,
	},
	{method: http.MethodPost, target: "/logout", pattern: "/logout", isolated: true, limit: httpx.FormLimit},
	{method: http.MethodPost, target: "/oidc/start", pattern: "/oidc/start", isolated: true, limit: httpx.FormLimit},
	{method: http.MethodGet, target: "/oidc/callback", pattern: "/oidc/callback", isolated: true},
	{method: http.MethodGet, target: "/oidc/username", pattern: "/oidc/username", isolated: true},
	{method: http.MethodGet, target: "/oidc/answer", pattern: "/oidc/answer", isolated: true},
	{
		method: http.MethodPost, target: "/login/passkey/autofill-options", pattern: "/login/passkey/autofill-options",
		isolated: true, limit: httpx.PasskeyLimit,
	},
	{method: http.MethodPost, target: "/oidc/username", pattern: "/oidc/username", isolated: true, limit: httpx.FormLimit},
	{
		method: http.MethodPost, target: "/account/oidc/link", pattern: "/account/oidc/link", isolated: true,
		limit: httpx.PasskeyLimit,
	},
	{
		method: http.MethodPost, target: "/account/oidc/unlink", pattern: "/account/oidc/unlink", isolated: true,
		limit: httpx.PasskeyLimit,
	},
	{
		method: http.MethodPost, target: "/account/confirm/oidc", pattern: "/account/confirm/oidc", isolated: true,
		limit: httpx.FormLimit,
	},
	{method: http.MethodGet, target: "/account/export", pattern: "/account/export", isolated: true},
	{method: http.MethodPost, target: "/account/export", pattern: "/account/export", isolated: true, limit: httpx.FormLimit},
	{method: http.MethodGet, target: "/account/delete", pattern: "/account/delete", isolated: true},
	{method: http.MethodPost, target: "/account/delete", pattern: "/account/delete", isolated: true, limit: httpx.FormLimit},
	{method: http.MethodGet, target: "/blogs", pattern: "/blogs", isolated: true},
	{method: http.MethodPost, target: "/blogs", pattern: "/blogs", isolated: true, limit: httpx.FormLimit},
	{method: http.MethodGet, target: "/blogs/" + aBlog, pattern: "/blogs/{blog}"},
	{method: http.MethodGet, target: "/blogs/search", pattern: "/blogs/search"},
	{method: http.MethodGet, target: "/blogs/" + aBlog + "/settings", pattern: "/blogs/{blog}/settings", isolated: true},
	{
		method: http.MethodPost, target: "/blogs/" + aBlog + "/settings", pattern: "/blogs/{blog}/settings", isolated: true,
		limit: httpx.FormLimit,
	},
	{method: http.MethodPost, target: "/blogs/" + aBlog + "/css", pattern: "/blogs/{blog}/css", isolated: true, limit: httpx.CSSLimit},
	{method: http.MethodGet, target: "/blogs/" + aBlog + "/delete", pattern: "/blogs/{blog}/delete", isolated: true},
	{
		method: http.MethodPost, target: "/blogs/" + aBlog + "/delete", pattern: "/blogs/{blog}/delete", isolated: true,
		limit: httpx.FormLimit,
	},
	{method: http.MethodGet, target: "/blogs/" + aBlog + "/write", pattern: "/blogs/{blog}/write"},
	{method: http.MethodPost, target: "/blogs/" + aBlog + "/write", pattern: "/blogs/{blog}/write", limit: httpx.PadLimit},
	{method: http.MethodPost, target: "/blogs/" + aBlog + "/editor/document", pattern: "/blogs/{blog}/editor/document", limit: httpx.PadLimit},
	{method: http.MethodPost, target: "/blogs/" + aBlog + "/editor/check", pattern: "/blogs/{blog}/editor/check", limit: httpx.CheckLimit},
	{method: http.MethodPost, target: "/blogs/" + aBlog + "/editor/draw", pattern: "/blogs/{blog}/editor/draw", limit: httpx.PadLimit},
	{method: http.MethodGet, target: "/posts/" + aBlog + "/edit", pattern: "/posts/{post}/edit"},
	{method: http.MethodPost, target: "/posts/" + aBlog, pattern: "/posts/{post}", limit: httpx.PadLimit},
	{method: http.MethodGet, target: "/posts/" + aBlog + "/delete", pattern: "/posts/{post}/delete", isolated: true},
	{
		method: http.MethodPost, target: "/posts/" + aBlog + "/delete", pattern: "/posts/{post}/delete",
		limit: httpx.FormLimit,
	},
	{method: http.MethodGet, target: "/posts/" + aBlog + "/share", pattern: "/posts/{post}/share"},
	{method: http.MethodPost, target: "/posts/" + aBlog + "/share", pattern: "/posts/{post}/share", limit: httpx.FormLimit},
	{
		method: http.MethodPost, target: "/posts/" + aBlog + "/share/withdraw", pattern: "/posts/{post}/share/withdraw",
		limit: httpx.FormLimit,
	},
	{method: http.MethodPost, target: "/blogs/" + aBlog + "/autosave", pattern: "/blogs/{blog}/autosave", limit: httpx.PadLimit},
	{method: http.MethodPost, target: "/posts/" + aBlog + "/autosave", pattern: "/posts/{post}/autosave", limit: httpx.PadLimit},
	{method: http.MethodGet, target: "/posts/" + aBlog + "/history", pattern: "/posts/{post}/history"},
	{method: http.MethodGet, target: "/posts/" + aBlog + "/history/1", pattern: "/posts/{post}/history/{rev}"},
	{
		method: http.MethodPost, target: "/posts/" + aBlog + "/history/1/restore",
		pattern: "/posts/{post}/history/{rev}/restore", limit: httpx.FormLimit,
	},
	{method: http.MethodGet, target: "/static/" + script, pattern: "/static/"},
	{method: http.MethodGet, target: "/no/such/page", pattern: "/"},
}

func TestEveryRouteDeclaresAccess(t *testing.T) {
	t.Parallel()

	providers, err := telemetry.NewProviders(t.Context(), config.Telemetry{}, "test", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 10*time.Second)
		defer cancel()
		if err := providers.Shutdown(ctx); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
	})
	p := newPisati(t, options{})
	p.h = providers.HTTP(time.Now, nil)(p.h)

	for _, rt := range siteRoutes {
		header := map[string]string{}
		if rt.contentType != "" {
			header["Content-Type"] = rt.contentType
		}
		// Within its limit, a route answers with its own isolation.
		w := p.do(request{method: rt.method, target: rt.target, header: header})
		if w.Code == http.StatusRequestEntityTooLarge {
			t.Errorf("%s %s with no body = 413", rt.method, rt.target)
		}
		coep := w.Header().Get("Cross-Origin-Embedder-Policy")
		if rt.isolated != (coep == "require-corp") {
			t.Errorf("%s %s: Cross-Origin-Embedder-Policy %q, want isolated %t", rt.method, rt.target, coep, rt.isolated)
		}
		// At its limit, the body is taken.
		if rt.limit > 0 {
			at := strings.Repeat("a", int(rt.limit))
			w = p.do(request{method: rt.method, target: rt.target, body: at, length: int64(len(at)), header: header})
			if w.Code == http.StatusRequestEntityTooLarge {
				t.Errorf("%s %s with a body of %d bytes, its limit, = 413", rt.method, rt.target, len(at))
			}
		}
		// Past it, by a byte, the body is refused.
		over := strings.Repeat("a", int(rt.limit)+1)
		w = p.do(request{method: rt.method, target: rt.target, body: over, length: int64(len(over)), header: header})
		if w.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("%s %s with a body of %d bytes = %d, want 413", rt.method, rt.target, len(over), w.Code)
		}
	}

	// Each route recorded its pattern, which only Route's wrapper does.
	scrape := httptest.NewRecorder()
	providers.Metrics().ServeHTTP(scrape, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", nil))
	metrics, err := io.ReadAll(scrape.Result().Body)
	if err != nil {
		t.Fatal(err)
	}
	for _, rt := range siteRoutes {
		if !strings.Contains(string(metrics), `http_route="`+rt.pattern+`"`) {
			t.Errorf("no request was recorded for the route %s: Route did not serve %s %s", rt.pattern, rt.method, rt.target)
		}
	}
	if strings.Contains(string(metrics), `http_route="unmatched"`) {
		t.Error("a request reached a handler Route did not wrap")
	}
}

// TestEveryPostRouteRefusesCrossSite: a POST to any route of the site,
// sent from another site, as its Sec-Fetch-Site and Origin say, is
// refused with 403 before any handler reads it.
func TestEveryPostRouteRefusesCrossSite(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	id := p.newPost(uma, edit("Before."), app.HowSave)
	// Each request names uma's own blog and post, and sends a form each
	// writer's route would take, so that only the refusal keeps it from
	// changing them.
	form := settingsForm()
	maps.Copy(form, saveForm())
	form.Set("draft", "0123456789abcdef0123456789abcdef")
	form.Set("blog-name", "other")
	form.Set("css", "p{color:red}")
	body := form.Encode()
	posts := 0
	for _, rt := range siteRoutes {
		if rt.method != http.MethodPost {
			continue
		}
		posts++
		target := strings.Replace(rt.target, "/blogs/"+aBlog, "/blogs/"+uma.blog.PublicID.String(), 1)
		target = strings.Replace(target, "/posts/"+aBlog, "/posts/"+id.String(), 1)
		header := map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://elsewhere.example"}
		if rt.contentType != "" {
			header["Content-Type"] = rt.contentType
		}
		w := p.do(request{method: rt.method, target: target, body: body, header: header, cookies: []*http.Cookie{uma.cookie}})
		if w.Code != http.StatusForbidden {
			t.Errorf("a cross-site POST %s = %d, want 403", target, w.Code)
		}
	}
	if posts == 0 {
		t.Fatal("siteRoutes holds no POST route")
	}
	sess := p.session(uma.cookie)
	if list, err := p.blogs.List(t.Context(), sess); err != nil || len(list) != 1 {
		t.Errorf("after the cross-site requests uma has %d blogs (%v), want 1", len(list), err)
	}
	if b, err := p.blogs.Get(t.Context(), sess, uma.blog.PublicID); err != nil || b.Blog.Settings != uma.blog.Settings ||
		b.CSS != "" {
		t.Errorf("the cross-site requests changed uma's blog: %v", err)
	}
	if list, err := p.posts.ListBlog(t.Context(), sess, uma.blog.PublicID, app.GroupPages{}); err != nil || len(list.Drafts.Posts) != 1 {
		t.Errorf("after the cross-site requests the blog has %d drafts (%v), want 1", len(list.Drafts.Posts), err)
	}
	if v := p.view(uma, id); v.Copy.Text != "Before." || v.Copy.Version != 1 {
		t.Errorf("the cross-site requests changed the post: %+v", v.Copy)
	}
	if st, err := p.shares.Status(t.Context(), sess, id); err != nil {
		t.Errorf("Status: %v", err)
	} else if _, made := st.Expires(); made {
		t.Error("the cross-site requests made a share link")
	}
}

func TestSignedInRouteNeedsASession(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	for name, access := range map[string]web.Access{"signed-in": &web.SignedIn{}, "enrolling": &web.Enrolling{}} {
		mux := http.NewServeMux()
		reached := false
		p.site.Route(mux, "GET /drafts", access, httpx.NotIsolated, 0, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			reached = true
			w.WriteHeader(http.StatusOK)
		}))
		h := web.SessionMiddleware(p.sessions, p.bad, p.log)(mux)

		w := get(t, h, http.MethodGet, "/drafts?page=2")
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login?next=%2Fdrafts" || reached {
			t.Errorf("%T, signed out: %d to %q, reached %t; want 303 to /login?next=%%2Fdrafts, not reached",
				access, w.Code, w.Header().Get("Location"), reached)
		}

		c := p.signIn(p.account(name, account.RoleUser), auth.MethodPasskey, firefoxOnMac)
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/drafts", nil)
		r.AddCookie(c)
		w = httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK || !reached {
			t.Errorf("%T, signed in: %d, reached %t; want the handler's 200", access, w.Code, reached)
		}
	}
}

func TestRoutePanicsOnABug(t *testing.T) {
	t.Parallel()

	ok := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	site := newPisati(t, options{}).site
	var none *web.Site
	for name, register := range map[string]func(){
		"no access":  func() { site.Route(http.NewServeMux(), "GET /x", nil, httpx.NotIsolated, 0, ok) },
		"no mux":     func() { site.Route(nil, "GET /x", &web.Public{}, httpx.NotIsolated, 0, ok) },
		"no handler": func() { site.Route(http.NewServeMux(), "GET /x", &web.Public{}, httpx.NotIsolated, 0, nil) },
		"no site":    func() { none.Route(http.NewServeMux(), "GET /x", &web.Public{}, httpx.NotIsolated, 0, ok) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			defer func() {
				if recover() == nil {
					t.Error("Route returned, want a panic: only a bug registers a route so")
				}
			}()
			register()
		})
	}
}

func TestNewSiteRefuses(t *testing.T) {
	t.Parallel()

	fields := []string{
		"Assets", "Base", "Reports", "IP", "Log", "SignIns", "Sessions", "Accounts", "Settings", "SecurityLog",
		"Flows", "Credentials", "Throttle", "SignIn", "Notices", "Enrolment", "StepUp", "Manage", "Links", "Setup",
		"Signups", "Invites", "Tokens", "Apps", "Reading", "Started", "Clock", "Addresses", "Writing",
	}
	limiters := []string{"Limiters.SignIn", "Limiters.NewAccount", "Limiters.Setup", "Limiters.Invites"}
	site, err := web.NewSite(web.Deps{})
	if err == nil || site != nil {
		t.Fatalf("NewSite(Deps{}) = %v, %v; want nil and an error", site, err)
	}
	for _, f := range append(slices.Clone(fields), limiters...) {
		if !strings.Contains(err.Error(), "Deps."+f) {
			t.Errorf("the error %q does not name Deps.%s", err, f)
		}
	}

	// Each field missing alone is named alone.
	full := newPisati(t, options{}).deps
	for i, f := range limiters {
		d := full
		reflect.ValueOf(&d.Limiters).Elem().FieldByName(strings.TrimPrefix(f, "Limiters.")).SetZero()
		site, err := web.NewSite(d)
		if err == nil || site != nil {
			t.Errorf("NewSite without Deps.%s = %v, %v; want nil and an error", f, site, err)
			continue
		}
		for j, other := range append(slices.Clone(fields), limiters...) {
			if named := strings.Contains(err.Error(), "Deps."+other+":"); named != (j == len(fields)+i) {
				t.Errorf("NewSite without Deps.%s: the error %q names Deps.%s: %t", f, err, other, named)
			}
		}
	}
	for i, f := range fields {
		d := full
		reflect.ValueOf(&d).Elem().FieldByName(f).SetZero()
		site, err := web.NewSite(d)
		if err == nil || site != nil {
			t.Errorf("NewSite without Deps.%s = %v, %v; want nil and an error", f, site, err)
			continue
		}
		for j, other := range fields {
			if named := strings.Contains(err.Error(), "Deps."+other+":"); named != (i == j) {
				t.Errorf("NewSite without Deps.%s: the error %q names Deps.%s: %t", f, err, other, named)
			}
		}
	}
	if site, err := web.NewSite(full); err != nil || site == nil {
		t.Errorf("NewSite with every field = %v, %v; want a site", site, err)
	}

	// A use case its constructor did not make is no use case.
	for f, zero := range map[string]func(*web.Deps){
		"Sessions":    func(d *web.Deps) { d.Sessions = &app.Sessions{} },
		"Accounts":    func(d *web.Deps) { d.Accounts = &app.Accounts{} },
		"Settings":    func(d *web.Deps) { d.Settings = &app.Settings{} },
		"SecurityLog": func(d *web.Deps) { d.SecurityLog = &app.SecurityLog{} },
		"Flows":       func(d *web.Deps) { d.Flows = &app.Flows{} },
		"Credentials": func(d *web.Deps) { d.Credentials = &app.Credentials{} },
		"Throttle":    func(d *web.Deps) { d.Throttle = &app.Throttle{} },
		"Notices":     func(d *web.Deps) { d.Notices = &app.Notices{} },
		"SignIn":      func(d *web.Deps) { d.SignIn = &app.SignIn{} },
		"Enrolment":   func(d *web.Deps) { d.Enrolment = &app.Enrolment{} },
		"StepUp":      func(d *web.Deps) { d.StepUp = &app.StepUp{} },
		"Links":       func(d *web.Deps) { d.Links = &app.Links{} },
		"Manage":      func(d *web.Deps) { d.Manage = &app.Manage{} },
		"Signups":     func(d *web.Deps) { d.Signups = &app.Signups{} },
		"Invites":     func(d *web.Deps) { d.Invites = &app.Invites{} },
		"Reading":     func(d *web.Deps) { d.Reading = &app.Reading{} },
		"Addresses":   func(d *web.Deps) { d.Addresses = &app.Addresses{} },
	} {
		d := full
		zero(&d)
		site, err := web.NewSite(d)
		if err == nil || site != nil || !strings.Contains(err.Error(), "Deps."+f+":") {
			t.Errorf("NewSite with the zero %s = %v, %v; want nil and an error naming Deps.%s", f, site, err, f)
		}
	}
	// Mail on beside an Addresses made with mail off is a bug.
	mismatched := full
	mismatched.Mail = true
	if site, err := web.NewSite(mismatched); err == nil || site != nil || !strings.Contains(err.Error(), "Deps.Mail") {
		t.Errorf("NewSite with Mail on and Addresses made with mail off = %v, %v; want an error naming Deps.Mail", site, err)
	}
	// A mode that is none of the modes is a bug.
	d := full
	d.Mode = 7
	if site, err := web.NewSite(d); err == nil || site != nil || !strings.Contains(err.Error(), "Deps.Mode") {
		t.Errorf("NewSite with the mode 7 = %v, %v; want nil and an error naming Deps.Mode", site, err)
	}
}
