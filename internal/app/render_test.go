// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"maps"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/maths"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
)

func TestRendererBindsContext(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	r, _ := newRenderer(t, s)
	post := newPublicID(t)
	in := render.Input{Text: "Inline $x^2$ and display $$y$$.", Maths: render.MathsOn}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	out, err := r.Render(ctx, post, in)
	if err != nil {
		t.Fatalf("Render under an ended context: %v", err)
	}
	if out.MathsFailed != 2 || strings.Count(out.Body.String(), `class="math-failed"`) != 2 ||
		strings.Contains(out.Body.String(), "<math") {
		t.Errorf("Render under an ended context = %d failed, %q; want both spans shown as TeX", out.MathsFailed, out.Body)
	}

	// The same text under a live context is drawn.
	out, err = r.Render(t.Context(), post, in)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if out.MathsFailed != 0 || strings.Count(out.Body.String(), "<math") != 2 {
		t.Errorf("Render = %d failed, %q; want both spans drawn", out.MathsFailed, out.Body)
	}
}

func TestNewRendererRefusesMissing(t *testing.T) {
	t.Parallel()
	_, err := app.NewRenderer(app.RendererDeps{Mode: site.Mode(9)})
	for _, want := range []string{"store", "core renderer", "maths engine", "logger", "clock", "site mode 9"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("NewRenderer with nothing and an unknown mode: %v, want it to name the %s", err, want)
		}
	}
	if _, err := app.NewRerenderWorker(nil); err == nil {
		t.Error("NewRerenderWorker with no Renderer: no error")
	}
}

func TestRenderStamp(t *testing.T) {
	t.Parallel()
	starter, err := render.NewEmbedHosts(render.StarterEmbedHosts())
	if err != nil {
		t.Fatal(err)
	}
	fewer, err := render.NewEmbedHosts(render.StarterEmbedHosts()[:1])
	if err != nil {
		t.Fatal(err)
	}
	safe := app.RenderStamp(testFingerprint(), render.TrustSafe, render.MathsOff, starter)
	for name, other := range map[string]app.Stamp{
		"another trust":     app.RenderStamp(testFingerprint(), render.TrustRich, render.MathsOff, starter),
		"maths on":          app.RenderStamp(testFingerprint(), render.TrustSafe, render.MathsOn, starter),
		"another host list": app.RenderStamp(testFingerprint(), render.TrustSafe, render.MathsOff, fewer),
		"other libraries":   app.RenderStamp(otherFingerprint(), render.TrustSafe, render.MathsOff, starter),
		"the zero Stamp":    {},
	} {
		if other == safe {
			t.Errorf("the stamp with %s equals the safe set's: %q", name, safe)
		}
	}
	if again := app.RenderStamp(testFingerprint(), render.TrustSafe, render.MathsOff, starter); again != safe {
		t.Errorf("RenderStamp of the same inputs = %q, then %q", safe, again)
	}
	// The rich set embeds from any https host: its renders do not depend
	// on the list.
	if a, b := app.RenderStamp(testFingerprint(), render.TrustRich, render.MathsOn, starter),
		app.RenderStamp(testFingerprint(), render.TrustRich, render.MathsOn, fewer); a != b {
		t.Errorf("the rich set's stamps differ by host list: %q, %q", a, b)
	}
}

func TestFresh(t *testing.T) {
	t.Parallel()
	starter, err := render.NewEmbedHosts(render.StarterEmbedHosts())
	if err != nil {
		t.Fatal(err)
	}
	richStamp := app.RenderStamp(testFingerprint(), render.TrustRich, render.MathsOff, starter)
	safeStamp := app.RenderStamp(testFingerprint(), render.TrustSafe, render.MathsOff, starter)
	rich := app.StoredRender{Version: render.CurrentVersion, Role: account.RoleTrusted, Stamp: richStamp}
	for _, c := range []struct {
		name    string
		stored  app.StoredRender
		writer  account.Role
		current app.Stamp
		want    bool
	}{
		{"made with the same inputs", rich, account.RoleTrusted, richStamp, true},
		{"another role of the same trust", rich, account.RoleAdmin, richStamp, true},
		{"made by an older renderer", app.StoredRender{
			Version: render.CurrentVersion - 1, Role: account.RoleTrusted,
			Stamp: richStamp,
		}, account.RoleTrusted, richStamp, false},
		{"made with other inputs", rich, account.RoleTrusted, app.RenderStamp(testFingerprint(), render.TrustRich, render.MathsOn, starter), false},
		{"made with other libraries", rich, account.RoleTrusted, app.RenderStamp(otherFingerprint(), render.TrustRich, render.MathsOff, starter), false},
		{"a writer demoted since", rich, account.RoleUser, safeStamp, false},
		// Even with stamps that agree, a render with more trust than its
		// writer has is never served.
		{"more trust than the writer's, whatever the stamp", rich, account.RoleUser, richStamp, false},
		{"less trust than the writer's", app.StoredRender{
			Version: render.CurrentVersion, Role: account.RoleUser,
			Stamp: safeStamp,
		}, account.RoleTrusted, app.RenderStamp(testFingerprint(), render.TrustRich, render.MathsOff, starter), false},
		{"the zero StoredRender", app.StoredRender{}, account.RoleUser, safeStamp, false},
	} {
		if got := app.Fresh(c.stored, c.writer, c.current); got != c.want {
			t.Errorf("%s: Fresh = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestDemotionNeverServesRichRender(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorldWith(t, func(s *store.Store) app.Jobs {
		r, _ := newRenderer(t, s)
		return newRerenderJobs(t, s, r)
	})
	ctx := t.Context()
	r, _ := newRenderer(t, w.store)
	tess := w.create(t, "tess", account.RoleTrusted, app.OriginCLI)
	starter, err := render.NewEmbedHosts(render.StarterEmbedHosts())
	if err != nil {
		t.Fatal(err)
	}
	post := newPublicID(t)
	in := render.Input{Text: richBody, Trust: render.TrustOf(tess.Role), Embeds: starter, IDs: render.NewIDPrefix(post)}
	out, err := r.Render(ctx, post, in)
	if err != nil {
		t.Fatal(err)
	}
	wantRich(t, "the trusted writer's render", out.Body.String())
	stored := app.StoredRender{
		Version: out.Version, Role: tess.Role, Stamp: app.RenderStamp(testFingerprint(), in.Trust, in.Maths, in.Embeds),
	}
	if !app.Fresh(stored, tess.Role, stored.Stamp) {
		t.Fatal("the render is not fresh for the writer it was made for")
	}

	if err := w.accounts.SetRole(ctx, app.ByOperator{}, tess.Username, account.RoleUser); err != nil {
		t.Fatalf("SetRole: %v", err)
	}
	// Before the job has run: the stored render is not fresh, so the page
	// renders the text again, for the writer's role now.
	writer := w.get(t, tess.ID).Role
	now := app.RenderStamp(testFingerprint(), render.TrustOf(writer), in.Maths, in.Embeds)
	if app.Fresh(stored, writer, now) {
		t.Fatal("the rich render is fresh for the demoted writer")
	}
	in.Trust = render.TrustOf(writer)
	again, err := r.Render(ctx, post, in)
	if err != nil {
		t.Fatal(err)
	}
	wantSafe(t, "the render made in its place", again.Body.String())
	if jobs := storedJobs[app.RerenderArgs](t, w.store, "rerender"); len(jobs) != 1 ||
		jobs[0].args != (app.RerenderArgs{Scope: app.RerenderUser, ID: int64(tess.ID)}) {
		t.Errorf("jobs %+v, want the one that draws tess's posts again", jobs)
	}
}

func TestUncheckedMathsLoggedByKind(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	r, logs := newRenderer(t, s)
	post := newPublicID(t)
	// Temml writes \ref as a link, which the allow-list refuses, naming
	// the element.
	out, err := r.Render(t.Context(), post, render.Input{Text: `See $\ref{x}$.`, Maths: render.MathsOn})
	if err != nil {
		t.Fatal(err)
	}
	if out.MathsFailed != 1 {
		t.Fatalf("%d spans failed, want the one", out.MathsFailed)
	}
	// Exactly these fields: no other carries the markup or the TeX.
	recs := logRecords(t, logs, "a maths expression could not be checked")
	want := map[string]any{
		"level": "WARN", "msg": "a maths expression could not be checked", "post": post.String(),
		"reason": maths.ErrUnchecked.Error(),
	}
	if len(recs) != 1 {
		t.Fatalf("logged %v, want one warning", recs)
	}
	delete(recs[0], "time")
	if !maps.Equal(recs[0], want) {
		t.Errorf("logged %v, want %v", recs[0], want)
	}
}

func TestFreshBlogTexts(t *testing.T) {
	t.Parallel()
	starter, err := render.NewEmbedHosts(render.StarterEmbedHosts())
	if err != nil {
		t.Fatal(err)
	}
	rich := app.BlogTextsStamp(testFingerprint(), render.TrustRich, starter)
	safe := app.BlogTextsStamp(testFingerprint(), render.TrustSafe, starter)
	if rich == safe || safe == (app.Stamp{}) {
		t.Fatalf("the blog texts' stamps %q and %q do not tell the trusts apart", rich, safe)
	}
	stored := app.StoredBlogTexts{Version: render.CurrentVersion, Role: account.RoleTrusted, Stamp: rich}
	for _, c := range []struct {
		name    string
		stored  app.StoredBlogTexts
		writer  account.Role
		current app.Stamp
		want    bool
	}{
		{"made with the same inputs", stored, account.RoleAdmin, rich, true},
		{"a writer demoted since", stored, account.RoleUser, safe, false},
		{"more trust than the writer's, whatever the stamp", stored, account.RoleUser, rich, false},
		{
			"made by an older renderer",
			app.StoredBlogTexts{Role: account.RoleTrusted, Stamp: rich},
			account.RoleTrusted,
			rich, false,
		},
	} {
		if got := app.FreshBlogTexts(c.stored, c.writer, c.current); got != c.want {
			t.Errorf("%s: FreshBlogTexts = %v, want %v", c.name, got, c.want)
		}
	}
}

// TestMaxMathSpansIsTheEngines: the core draws at most as many spans as
// the engine's defaults draw in one call, so no span the core places is
// refused by the engine for being one too many.
func TestMaxMathSpansIsTheEngines(t *testing.T) {
	t.Parallel()
	if got := maths.DefaultOptions(1).MaxExpressions; got != render.MaxMathSpans {
		t.Fatalf("the engine draws %d spans a call, the core places %d", got, render.MaxMathSpans)
	}
}
