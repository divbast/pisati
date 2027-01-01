// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/pisati-platform/ci/contract"
	"github.com/pisati-platform/ci/harness"
)

// mathsText is the post the render tests write: inline maths, a display
// formula with mhchem's \ce, and a fenced block of Go.
const mathsText = "Euler's identity, $e^{i\\pi}+1=0$, and water:\n\n" +
	"$$\\ce{H2O}$$\n\n" +
	"```go\nfunc main() {}\n```\n"

// mathsTitle is the post's title.
const mathsTitle = "Euler and water"

// What a preview that draws maths holds: a MathML element whose
// annotation keeps the TeX it was drawn from, for each formula, and the
// link to the maths stylesheet, under the address of its set of files.
// Its tags are what highlighted code's text is read without, as the
// highlighter puts each token in a span of its own.
var (
	mathDrawn   = regexp.MustCompile(`(?s)<math[ >].*?<annotation encoding="application/x-tex">.*?</math>`)
	anyTag      = regexp.MustCompile(`<[^>]*>`)
	mathsLinked = regexp.MustCompile(`<link[^>]*href="(/static/maths/[0-9a-f]{16}/temml\.css)"`)
	fontOfMaths = regexp.MustCompile(`url\(\s*['"]?([^'")]+\.woff2)['"]?\s*\)`)
)

// mathsFontCount is how many fonts the maths stylesheet loads.
const mathsFontCount = 2

// formulaCount is how many formulas mathsText holds: the inline identity
// and the display formula with \ce.
const formulaCount = 2

// immutableCaching is the Cache-Control of every maths file: kept for
// good, since a changed file is served under a new address.
const immutableCaching = "public, max-age=31536000, immutable"

// mathsOn sends the settings form of blog, in v, with every setting at
// the value a new blog starts with, but the maths box ticked, and checks
// the page says the settings are saved, with no field refused. It
// reports whether it did.
func mathsOn(ctx context.Context, tb testing.TB, checks *harness.Checks, v *visitor, blog, name string) bool {
	tb.Helper()
	resp, err := v.post(ctx, "/blogs/"+blog+"/settings", url.Values{
		"title": {name}, "description": {""}, "visibility": {"unlisted"}, "format": {"blog"}, "lang": {"en"},
		"dir": {"auto"}, "zone": {"UTC"}, "maths": {"on"}, "signature": {""}, "accent": {"250"},
		"width": {"medium"}, "scheme": {"system"}, "verification": {""}, "feed": {"full"},
	})
	if !shown(tb, checks, "the blog's settings, with maths ticked,", resp, err) {
		return false
	}
	page := string(resp.Body)
	saved := strings.Contains(page, `<p role="status">`) && !strings.Contains(page, `aria-invalid="true"`)
	checks.True("the blog's settings are saved, maths on, with no field refused", saved, harness.Clip(page))
	return saved
}

// drawsMaths checks that page, the preview of the post mathsText wrote
// on a blog with maths on, what names, draws both its formulas,
// highlights its fenced code, and holds no style attribute; and returns
// the address of the maths stylesheet it links, and whether it links one.
func drawsMaths(tb testing.TB, checks *harness.Checks, what, page string) (string, bool) {
	tb.Helper()
	harness.Equal(checks, what+" draws both formulas as MathML that keeps its TeX", formulaCount,
		len(mathDrawn.FindAllString(page, -1)))
	harness.Contains(tb, what+" shows the title", mathsTitle, page)
	harness.Contains(tb, what+" highlights the fenced code", `<pre class="chroma">`, page)
	harness.Contains(tb, what+" shows the fenced code", "func main() {}", anyTag.ReplaceAllString(page, ""))
	harness.Lacks(tb, what+" holds no style attribute", "style=", page)
	m := mathsLinked.FindStringSubmatch(page)
	checks.True(what+" links the maths stylesheet", m != nil, "")
	if m == nil {
		return "", false
	}
	return m[1], true
}

// fontsOf returns the addresses of the fonts css, the maths stylesheet
// at sheet, loads, each once, resolved against sheet.
func fontsOf(sheet, css string) []string {
	var out []string
	for _, u := range uniqueMatches(fontOfMaths, css) {
		out = append(out, path.Join(path.Dir(sheet), u))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// scriptSrc returns the script-src directive of the policy csp, and
// whether it has one.
func scriptSrc(csp string) (string, bool) {
	for d := range strings.SplitSeq(csp, ";") {
		if d = strings.TrimSpace(d); strings.HasPrefix(d, "script-src ") {
			return d, true
		}
	}
	return "", false
}

// TestPostRendersInTheImage has a writer, enrolled over HTTP, find the
// blog its set-up made, turn maths on there, and write a draft with
// inline maths, an mhchem formula and a fenced block of Go, through the
// pad's plain form and its Preview button. The preview answers 200,
// draws both formulas as MathML that keeps its TeX in an annotation,
// highlights the Go in chroma's classes, holds no style attribute, and is served under a policy whose script-src never
// allows inline script. The maths stylesheet it links, and both fonts
// that stylesheet loads, answer 200, kept for good.
func TestPostRendersInTheImage(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()

	s, err := e.Serve(ctx, t, &harness.ServeSpec{Run: serving(image, stateMount(t, e)), AppPort: appPort})
	checks := harness.NewChecks(t)
	if err != nil {
		checks.True("the container serves", false, err.Error())
		return
	}
	v, blog, ok := writer(ctx, t, checks, s, "maryam")
	if !ok || !mathsOn(ctx, t, checks, v, blog, "maryam") {
		return
	}
	id, ok := writePost(ctx, t, checks, v, blog, padForm(t, mathsTitle, mathsText, doPreview, ""))
	if !ok {
		return
	}
	preview := "/posts/" + id + "/preview"
	resp, err := v.get(ctx, preview)
	if !shown(t, checks, "GET "+preview, resp, err) {
		return
	}
	csp := resp.Header.Get("Content-Security-Policy")
	scripts, ok := scriptSrc(csp)
	checks.True("the preview's policy has a script-src", ok, harness.Clip(csp))
	harness.Lacks(t, "the preview's script-src never allows inline script", "'unsafe-inline'", scripts)
	sheet, ok := drawsMaths(t, checks, "the preview", string(resp.Body))
	if !ok {
		return
	}

	resp, err = s.Get(ctx, sheet, nil)
	harness.Answers(t, "the maths stylesheet answers 200", http.StatusOK, resp, err)
	if err != nil || resp.Status != http.StatusOK {
		return
	}
	harness.Equal(checks, "the maths stylesheet is kept for good", immutableCaching, resp.Header.Get("Cache-Control"))
	fonts := fontsOf(sheet, string(resp.Body))
	harness.Equal(checks, "the maths stylesheet loads two fonts", mathsFontCount, len(fonts))
	for _, font := range fonts {
		resp, err := s.Get(ctx, font, nil)
		harness.Answers(t, "the maths font "+font+" answers 200", http.StatusOK, resp, err)
		if err == nil {
			harness.Equal(checks, "the maths font "+font+" is kept for good", immutableCaching,
				resp.Header.Get("Cache-Control"))
		}
	}
	harness.LogLacks(t, s.C, "serve's log finds every security log as Pisati wrote it", chainBroken)
}

// inside is the site's address from inside its own container, where the
// probe sends its requests.
const inside = "http://127.0.0.1:8080"

// errNotDrawn is a render through the probe that did not answer as it
// should; the checks say which step.
var errNotDrawn = errors.New("the post with maths was not drawn on the network with no route out")

// drawnInside writes the post TestPostRendersInTheImage writes, to blog,
// through the probe p in the container under the contract, as the
// browser v, signed in on the volume that container serves, sends it:
// with v's cookies, from the site's own page. It checks the preview draws
// the maths, and that the maths stylesheet and its fonts answer 200,
// there, and returns errNotDrawn unless every step did.
func drawnInside(ctx context.Context, tb testing.TB, checks *harness.Checks, p *harness.Probe, v *visitor,
	blog string,
) error {
	tb.Helper()
	pairs := make([]string, 0, len(v.cookies))
	for _, name := range slices.Sorted(maps.Keys(v.cookies)) {
		pairs = append(pairs, name+"="+v.cookies[name])
	}
	cookies := "Cookie: " + strings.Join(pairs, "; ")
	form := padForm(tb, mathsTitle, mathsText, doPreview, "").Encode()
	resp, err := p.HTTP(ctx, http.MethodPost, inside+"/blogs/"+blog+"/write",
		[]string{cookies, "Sec-Fetch-Site: same-origin", "Origin: " + baseURL}, form)
	if !answersInside(checks, "the pad's form, sent through the probe,", http.StatusSeeOther, resp, err) {
		return errNotDrawn
	}
	get := func(what, path string) (string, bool) {
		resp, err := p.HTTP(ctx, http.MethodGet, inside+path, []string{cookies}, "")
		return string(resp.Body), answersInside(checks, what, http.StatusOK, resp, err)
	}
	list, ok := get("the blog's posts, through the probe,", "/blogs/"+blog)
	if !ok {
		return errNotDrawn
	}
	posts := uniqueMatches(postListed, list)
	harness.Equal(checks, "the blog lists the one post the probe wrote", 1, len(posts))
	if len(posts) != 1 {
		return errNotDrawn
	}
	page, ok := get("the preview, through the probe,", "/posts/"+posts[0]+"/preview")
	if !ok {
		return errNotDrawn
	}
	sheet, ok := drawsMaths(tb, checks, "the preview, on a network with no route out,", page)
	if !ok || len(mathDrawn.FindAllString(page, -1)) != formulaCount {
		return errNotDrawn
	}
	css, ok := get("the maths stylesheet, through the probe,", sheet)
	if !ok {
		return errNotDrawn
	}
	fonts := fontsOf(sheet, css)
	harness.Equal(checks, "the maths stylesheet, through the probe, loads two fonts", mathsFontCount, len(fonts))
	drawn := len(fonts) == mathsFontCount
	for _, font := range fonts {
		_, ok := get("the maths font "+font+", through the probe,", font)
		drawn = drawn && ok
	}
	if !drawn {
		return errNotDrawn
	}
	return nil
}

// answersInside checks that resp, the answer through the probe to what,
// has the status want, and reports whether it has.
func answersInside(checks *harness.Checks, what string, want int, resp harness.HTTPResponse, err error) bool {
	if err != nil {
		checks.True(what+" gets an answer", false, err.Error())
		return false
	}
	harness.Equal(checks, fmt.Sprintf("%s answers %d", what, want), want, resp.Status)
	return resp.Status == want
}

// TestMathsNeedsNoEgress shows that drawing maths needs no connection
// out. A writer, enrolled over HTTP on a first container, turns maths on
// for its blog; that container is stopped, and the contract suite runs on
// its volume, so the container under the contract, on the contract's
// network with no route out, is the site the writer is signed in to.
// Before the contract's checks, the post TestPostRendersInTheImage writes
// is written there through the probe, with the writer's cookies, and its
// preview draws the maths, and the maths stylesheet and fonts answer.
// Every check of the contract then passes, its no-egress check among
// them.
func TestMathsNeedsNoEgress(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()
	state := stateMount(t, e)

	s, err := e.Serve(ctx, t, &harness.ServeSpec{Run: serving(image, state), AppPort: appPort})
	checks := harness.NewChecks(t)
	if err != nil {
		checks.True("the first container serves", false, err.Error())
		return
	}
	v, blog, ok := writer(ctx, t, checks, s, "nasrin")
	if !ok || !mathsOn(ctx, t, checks, v, blog, "nasrin") {
		return
	}
	if out, _, err := stop(ctx, e, s.C); err != nil {
		checks.True(e.Name()+" stop stops the first container", false, fmt.Sprintf("%v: %s", err, out))
		return
	}

	cfg := contractOf(image, func(testing.TB) []harness.Mount { return []harness.Mount{state} }, pisatiEnv(), nil, "")
	cfg.Scenario = "maths drawn"
	cfg.ReadyProbe = func(ctx context.Context, _ *harness.Container, p *harness.Probe) error {
		return drawnInside(ctx, t, checks, p, v, blog)
	}
	contract.Run(t, cfg)
}
