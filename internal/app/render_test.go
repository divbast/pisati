// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"strings"
	"testing"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/render"
	"github.com/divbast/pisati/internal/store"
)

func TestRendererBindsContext(t *testing.T) {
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
	if _, err := app.NewRenderer(app.RendererDeps{}); err == nil {
		t.Error("NewRenderer with nothing: no error")
	}
	if _, err := app.NewRerenderWorker(nil); err == nil {
		t.Error("NewRerenderWorker with no Renderer: no error")
	}
}

func TestRenderStamp(t *testing.T) {
	starter, err := render.NewEmbedHosts(render.StarterEmbedHosts())
	if err != nil {
		t.Fatal(err)
	}
	fewer, err := render.NewEmbedHosts(render.StarterEmbedHosts()[:1])
	if err != nil {
		t.Fatal(err)
	}
	safe := app.RenderStamp(render.TrustSafe, render.MathsOff, starter)
	for name, other := range map[string]app.Stamp{
		"another trust":     app.RenderStamp(render.TrustRich, render.MathsOff, starter),
		"maths on":          app.RenderStamp(render.TrustSafe, render.MathsOn, starter),
		"another host list": app.RenderStamp(render.TrustSafe, render.MathsOff, fewer),
		"the zero Stamp":    {},
	} {
		if other == safe {
			t.Errorf("the stamp with %s equals the safe set's: %q", name, safe)
		}
	}
	if again := app.RenderStamp(render.TrustSafe, render.MathsOff, starter); again != safe {
		t.Errorf("RenderStamp of the same inputs = %q, then %q", safe, again)
	}
	// The rich set embeds from any https host: its renders do not depend
	// on the list.
	if a, b := app.RenderStamp(render.TrustRich, render.MathsOn, starter),
		app.RenderStamp(render.TrustRich, render.MathsOn, fewer); a != b {
		t.Errorf("the rich set's stamps differ by host list: %q, %q", a, b)
	}
}

func TestFresh(t *testing.T) {
	starter, err := render.NewEmbedHosts(render.StarterEmbedHosts())
	if err != nil {
		t.Fatal(err)
	}
	richStamp := app.RenderStamp(render.TrustRich, render.MathsOff, starter)
	safeStamp := app.RenderStamp(render.TrustSafe, render.MathsOff, starter)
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
		{"made with other inputs", rich, account.RoleTrusted, app.RenderStamp(render.TrustRich, render.MathsOn, starter), false},
		{"a writer demoted since", rich, account.RoleUser, safeStamp, false},
		// Even with stamps that agree, a render with more trust than its
		// writer has is never served.
		{"more trust than the writer's, whatever the stamp", rich, account.RoleUser, richStamp, false},
		{"less trust than the writer's", app.StoredRender{
			Version: render.CurrentVersion, Role: account.RoleUser,
			Stamp: safeStamp,
		}, account.RoleTrusted, app.RenderStamp(render.TrustRich, render.MathsOff, starter), false},
		{"the zero StoredRender", app.StoredRender{}, account.RoleUser, safeStamp, false},
	} {
		if got := app.Fresh(c.stored, c.writer, c.current); got != c.want {
			t.Errorf("%s: Fresh = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestDemotionNeverServesRichRender(t *testing.T) {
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
		Version: out.Version, Role: tess.Role, Stamp: app.RenderStamp(in.Trust, in.Maths, in.Embeds),
	}
	if !app.Fresh(stored, tess.Role, stored.Stamp) {
		t.Fatal("the render is not fresh for the writer it was made for")
	}

	if err := w.accounts.SetRole(ctx, app.ActorOperatorCLI, tess.Username, account.RoleUser); err != nil {
		t.Fatalf("SetRole: %v", err)
	}
	// Before the job has run: the stored render is not fresh, so the page
	// renders the text again, for the writer's role now.
	writer := w.get(t, tess.ID).Role
	now := app.RenderStamp(render.TrustOf(writer), in.Maths, in.Embeds)
	if app.Fresh(stored, writer, now) {
		t.Fatal("the rich render is fresh for the demoted writer")
	}
	in.Trust = render.TrustOf(writer)
	again, err := r.Render(ctx, post, in)
	if err != nil {
		t.Fatal(err)
	}
	wantSafe(t, "the render made in its place", again.Body.String())
	if jobs := rerenderJobs(t, w.store); len(jobs) != 1 ||
		jobs[0].args != (app.RerenderArgs{Scope: app.RerenderUser, ID: int64(tess.ID)}) {
		t.Errorf("jobs %+v, want the one that draws tess's posts again", jobs)
	}
}
