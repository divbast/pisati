// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"context"
	"fmt"
	"html"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/ci/harness"
)

// The one post every test here publishes. Its text holds a Latin word and
// one Han character, which the search tests look for, and its slug is
// its address's last segment.
const (
	postTitle = "The Lighthouse Keeper"
	postText  = "The lamp turned all night over the cold sea, and a single 灯 burned in the window."
	postSlug  = "lighthouse-keeper"
)

// The reading pages' own words: where the sitemap and robots.txt are, the
// cache policy a stranger's public page gets, and the address nothing
// names, whose 404 page every missing page is.
const (
	sitemapPath  = "/sitemap.xml"
	robotsPath   = "/robots.txt"
	publicPage   = "public, max-age=300"
	nothingThere = "/no/such/page"
)

// readWithin bounds the wait for a published post to be served.
const readWithin = time.Minute

// siteMode is how the site serves its blogs: under their names, or the one
// blog at its root, as PISATI_SITE_MODE says.
type siteMode string

const (
	modeMulti  siteMode = "multi"
	modeSingle siteMode = "single"
)

// headerSet says whether a fetcher's answers carry the headers of the
// site's answer: a fetch from the host does, and a fetch from inside the
// container, through the probe, gives a status and a body alone.
type headerSet uint8

const (
	withHeaders headerSet = iota + 1
	withoutHeaders
)

// scene is the blog the tests here read: its name, which is its writer's,
// its public ID in the writer's pages, and how the site serves it.
type scene struct {
	name, id string
	mode     siteMode
}

// path returns rest, a path in the blog that starts with "/", as the site
// serves it: under the blog's name, or as it is in single mode.
func (sc scene) path(rest string) string {
	if sc.mode == modeSingle {
		return rest
	}
	return "/" + sc.name + rest
}

// post is the post's path, and postURL its address as feeds and the
// sitemap write it.
func (sc scene) post() string    { return sc.path("/" + postSlug) }
func (sc scene) postURL() string { return baseURL + sc.post() }

// fetcher sends a GET to the site and returns its answer: from the host,
// through the published port, or from inside the container, through the
// probe, which is how a container on a network with no route out is
// reached, and which gives a status and a body alone.
type fetcher func(ctx context.Context, path string, header http.Header) (harness.Response, error)

// fromHost returns the fetcher of s's published port.
func fromHost(s *harness.Serving) fetcher { return s.Get }

// fromInside returns the fetcher of the probe p, which sends each request
// from inside its container to the app port.
func fromInside(p *harness.Probe) fetcher {
	return func(ctx context.Context, path string, header http.Header) (harness.Response, error) {
		lines := make([]string, 0, len(header))
		for _, name := range slices.Sorted(maps.Keys(header)) {
			lines = append(lines, name+": "+header.Get(name))
		}
		got, err := p.HTTP(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d%s", appPort, path), lines, "")
		return harness.Response{Status: got.Status, Header: http.Header{}, Body: got.Body}, err
	}
}

// settingsForm returns the blog's settings form as its page sends it, in
// the defaults a new blog starts with, but for its visibility and the
// password of a password blog.
func settingsForm(title, visibility, password string) url.Values {
	return url.Values{
		"title": {title}, "description": {""}, "visibility": {visibility}, "blog-password": {password},
		"format": {"blog"}, "lang": {"en"}, "dir": {"auto"}, "zone": {"UTC"}, "signature": {""},
		"accent": {"250"}, "width": {"medium"}, "scheme": {"system"}, "verification": {""}, "feed": {"full"},
	}
}

// setVisibility sends the blog's settings, in v, with visibility and
// password, and reports whether the page said they are saved.
func setVisibility(ctx context.Context, tb testing.TB, checks *harness.Checks, v *visitor, sc scene, visibility, password string,
) bool {
	tb.Helper()
	what := "the settings of " + sc.name + ", sent with visibility " + visibility + ","
	resp, err := v.post(ctx, "/blogs/"+sc.id+"/settings", settingsForm(sc.name, visibility, password))
	if !shown(tb, checks, what, resp, err) {
		return false
	}
	harness.Contains(tb, what+" are saved", "Saved.", string(resp.Body))
	return !tb.Failed()
}

// publishPost makes the owner name beside s's serve, in the mode
// mode, signs it in, makes its blog public, and publishes the post, which
// it waits to see served. It returns the blog and the writer's browser.
func publishPost(ctx context.Context, tb testing.TB, checks *harness.Checks, s *harness.Serving, name string, mode siteMode,
) (scene, *visitor, bool) {
	tb.Helper()
	return publishText(ctx, tb, checks, s, name, mode, postText)
}

// publishText is publishPost for a post of the text text.
func publishText(ctx context.Context, tb testing.TB, checks *harness.Checks, s *harness.Serving, name string, mode siteMode,
	text string,
) (scene, *visitor, bool) {
	tb.Helper()
	v, id, ok := writer(ctx, tb, checks, s, name)
	if !ok {
		return scene{}, nil, false
	}
	sc := scene{name: name, id: id, mode: mode}
	if !setVisibility(ctx, tb, checks, v, sc, "public", "") {
		return sc, v, false
	}
	form := padForm(tb, postTitle, text, doPublish, "")
	form.Set("slug", postSlug)
	if _, ok := writePost(ctx, tb, checks, v, id, form); !ok {
		return sc, v, false
	}
	err := harness.Poll(ctx, readWithin, time.Second, func(ctx context.Context) error {
		resp, err := s.Get(ctx, sc.post(), nil)
		if err != nil {
			return harness.NotYet(err)
		}
		if resp.Status != http.StatusOK {
			return harness.NotYet(fmt.Errorf("GET %s answered %d", sc.post(), resp.Status))
		}
		return nil
	})
	checks.True("the published post is served within "+readWithin.String(), err == nil, fmt.Sprint(err))
	return sc, v, err == nil
}

// checkPublished checks what a stranger, with no cookie, gets of the
// published post sc: its page, with the answer's headers when headers is
// withHeaders, which only a fetch from the host has; the sitemap and robots.txt.
func checkPublished(ctx context.Context, tb testing.TB, checks *harness.Checks, get fetcher, sc scene, headers headerSet) {
	tb.Helper()
	what := "GET " + sc.post()
	resp, err := get(ctx, sc.post(), nil)
	harness.Answers(tb, what+" answers 200", http.StatusOK, resp, err)
	if err != nil || resp.Status != http.StatusOK {
		answered(tb, what, resp, err)
	} else {
		body := string(resp.Body)
		harness.Contains(tb, what+" shows the post's title", postTitle, body)
		harness.Lacks(tb, what+" holds no nonce", "nonce", body)
		if headers == withHeaders {
			checkPostHeaders(ctx, tb, checks, get, sc, resp)
		}
	}
	checkSitemap(ctx, tb, get, sc)
}

// checkPostHeaders checks the headers of resp, a stranger's answer for the
// post's page: no script and no nonce, an ETag, five minutes in any cache,
// and 304 for the ETag.
func checkPostHeaders(ctx context.Context, tb testing.TB, checks *harness.Checks, get fetcher, sc scene, resp harness.Response) {
	tb.Helper()
	what := "GET " + sc.post()
	isPage(checks, what, resp)
	csp := resp.Header.Get("Content-Security-Policy")
	harness.Contains(tb, what+"'s policy allows no script", "script-src 'none'", csp)
	harness.Lacks(tb, what+"'s policy holds no nonce", "nonce", csp)
	harness.Equal(checks, what+" may be kept by any cache for 5 minutes", publicPage, resp.Header.Get("Cache-Control"))
	etag := resp.Header.Get("ETag")
	checks.True(what+" has an ETag", etag != "", "")
	if etag == "" {
		return
	}
	again, err := get(ctx, sc.post(), http.Header{"If-None-Match": {etag}})
	harness.Answers(tb, what+" with its ETag answers 304", http.StatusNotModified, again, err)
}

// checkSitemap checks that the sitemap holds the post's address, and
// robots.txt names the sitemap.
func checkSitemap(ctx context.Context, tb testing.TB, get fetcher, sc scene) {
	tb.Helper()
	resp, err := get(ctx, sitemapPath, nil)
	harness.Answers(tb, "GET "+sitemapPath+" answers 200", http.StatusOK, resp, err)
	if err == nil {
		harness.Contains(tb, "the sitemap holds the post's address", "<loc>"+sc.postURL()+"</loc>", string(resp.Body))
	}
	resp, err = get(ctx, robotsPath, nil)
	harness.Answers(tb, "GET "+robotsPath+" answers 200", http.StatusOK, resp, err)
	if err == nil {
		harness.Contains(tb, "robots.txt names the sitemap", "Sitemap: "+baseURL+sitemapPath, string(resp.Body))
	}
}

// TestPublishedPostIsServedInTheImage has a writer, enrolled over HTTP,
// publish a post in a public blog. A client with no cookie then gets the
// post's page, with no script and no nonce, an ETag and five minutes in a
// cache, and 304 for the ETag; the blog's Atom and RSS feeds, each read to
// its end and holding the post; the sitemap, which holds the post's
// address; and robots.txt, which names the sitemap.
func TestPublishedPostIsServedInTheImage(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()

	s, err := e.Serve(ctx, t, &harness.ServeSpec{Run: serving(image, stateMount(t, e)), AppPort: appPort})
	checks := harness.NewChecks(t)
	if err != nil {
		checks.True("the container serves", false, err.Error())
		return
	}
	sc, _, ok := publishPost(ctx, t, checks, s, "pia", modeMulti)
	if !ok {
		return
	}
	checkPublished(ctx, t, checks, fromHost(s), sc, withHeaders)
	checkFeeds(ctx, t, checks, fromHost(s), sc)
	harness.LogLacks(t, s.C, "serve's log finds every security log as Pisati wrote it", chainBroken)
}

// TestSingleModeServesTheBlogAtRoot serves with PISATI_SITE_MODE=single:
// the post is at /<slug>, its feeds and the home page at the root, and
// the reader's /read, which only a site of many blogs has, is the 404
// page.
func TestSingleModeServesTheBlogAtRoot(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()

	run := serving(image, stateMount(t, e))
	run.Env = maps.Clone(run.Env)
	run.Env["PISATI_SITE_MODE"] = string(modeSingle)
	s, err := e.Serve(ctx, t, &harness.ServeSpec{Run: run, AppPort: appPort})
	checks := harness.NewChecks(t)
	if err != nil {
		checks.True("the container serves", false, err.Error())
		return
	}
	sc, _, ok := publishPost(ctx, t, checks, s, "sol", modeSingle)
	if !ok {
		return
	}
	checkPublished(ctx, t, checks, fromHost(s), sc, withHeaders)
	checkFeeds(ctx, t, checks, fromHost(s), sc)
	resp, err := s.Get(ctx, "/", nil)
	if shown(t, checks, "GET /, the blog's home,", resp, err) {
		harness.Contains(t, "the blog's home lists the post", postTitle, string(resp.Body))
	}
	missing, err := s.Get(ctx, nothingThere, nil)
	harness.Answers(t, "GET "+nothingThere+" answers 404", http.StatusNotFound, missing, err)
	resp, err = s.Get(ctx, "/read", nil)
	harness.Answers(t, "GET /read answers 404", http.StatusNotFound, resp, err)
	if err == nil && missing.Status == http.StatusNotFound {
		harness.Equal(checks, "GET /read is the 404 page",
			notFoundText(checks, nothingThere, missing), notFoundText(checks, "/read", resp))
	}
	harness.LogLacks(t, s.C, "serve's log finds every security log as Pisati wrote it", chainBroken)
}

// themeNext is the hidden field of the theme switch, whose value is the
// address the page was asked for, so that the switch sends the browser
// back to it: the one thing in the 404 page that is the address's own.
var themeNext = regexp.MustCompile(`(<input type="hidden" name="next" value=")([^"]*)(">)`)

// notFoundText returns the body of resp, the 404 page for path, without
// the address it was asked for, so that the pages of two addresses can be
// compared. It first checks that the page holds that field once, and that
// its value is path: what it empties is what it says it is.
func notFoundText(checks *harness.Checks, path string, resp harness.Response) string {
	body := string(resp.Body)
	found := themeNext.FindAllStringSubmatch(body, -1)
	checks.True("the 404 page for "+path+" holds the theme switch's next field once", len(found) == 1, strconv.Itoa(len(found)))
	if len(found) == 1 {
		harness.Equal(checks, "the 404 page for "+path+" has the address in its next field", path, html.UnescapeString(found[0][2]))
	}
	return themeNext.ReplaceAllString(body, "${1}${3}")
}

// checkHidden checks that every page of the blog sc, but the post's own,
// which is checked beside it, answers a stranger with the 404 page, the
// one a missing address gets, and that the sitemap no longer holds the
// post.
func checkHidden(ctx context.Context, tb testing.TB, checks *harness.Checks, get fetcher, sc scene) {
	tb.Helper()
	missing, err := get(ctx, nothingThere, nil)
	harness.Answers(tb, "GET "+nothingThere+" answers 404", http.StatusNotFound, missing, err)
	if err != nil {
		return
	}
	want := notFoundText(checks, nothingThere, missing)
	for _, path := range []string{
		sc.path("/"), sc.post(), sc.path("/feed/atom"), sc.path("/feed/rss"), sc.path("/search?q=lamp"),
	} {
		what := "GET " + path + ", the blog being private,"
		resp, err := get(ctx, path, nil)
		harness.Answers(tb, what+" answers 404", http.StatusNotFound, resp, err)
		if err == nil {
			harness.Equal(checks, what+" is the 404 page a missing address gets", want, notFoundText(checks, path, resp))
		}
	}
	resp, err := get(ctx, sitemapPath, nil)
	harness.Answers(tb, "GET "+sitemapPath+" answers 200", http.StatusOK, resp, err)
	if err == nil {
		harness.Lacks(tb, "the sitemap, the blog being private, no longer holds the post", sc.postURL(), string(resp.Body))
	}
}

// TestPrivateBlogIsMissingInTheImage has a writer publish a post, then
// make the blog private: a stranger gets the 404 page, the same as for
// an address nothing names, for the blog's home, the post, both feeds and
// the search, and the sitemap no longer holds the post.
func TestPrivateBlogIsMissingInTheImage(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()

	s, err := e.Serve(ctx, t, &harness.ServeSpec{Run: serving(image, stateMount(t, e)), AppPort: appPort})
	checks := harness.NewChecks(t)
	if err != nil {
		checks.True("the container serves", false, err.Error())
		return
	}
	sc, v, ok := publishPost(ctx, t, checks, s, "pru", modeMulti)
	if !ok || !setVisibility(ctx, t, checks, v, sc, "private", "") {
		return
	}
	checkHidden(ctx, t, checks, fromHost(s), sc)
	harness.LogLacks(t, s.C, "serve's log finds every security log as Pisati wrote it", chainBroken)
}

// TestReadingNeedsNoEgress reads the post, the feeds, the sitemap, the
// robots.txt, the search, the site's root and /read from inside a container
// on the contract's network with no route out, which then cannot connect
// out, and reads the blog as missing there once it is private. Reads from
// inside compare status and body only, as the probe gives no headers. That
// the app never tried to reach out is shown by its log, which holds no
// warning, no error and no phrase of a failed lookup or connection, and by
// the probe's reading of its sockets: it listens on its two ports and
// holds no UDP socket. The harness cannot read outbound sockets, which a
// refused connect leaves none of. The writer works in a
// container on the same state beside it, which is stopped before each
// read, since a network with no route out publishes no port to write
// through.
func TestReadingNeedsNoEgress(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()
	state := stateMount(t, e)
	checks := harness.NewChecks(t)

	s, err := e.Serve(ctx, t, &harness.ServeSpec{Run: serving(image, state), AppPort: appPort})
	if err != nil {
		checks.True("the container serves", false, err.Error())
		return
	}
	sc, v, ok := publishPost(ctx, t, checks, s, "nea", modeMulti)
	if !ok {
		return
	}
	res, err := s.C.Exec(ctx, nil, binary, "settings", "set", "reader", "on")
	if err != nil || res.Code != 0 {
		checks.True("pisati settings set reader on turns the reader on", false, fmt.Sprintf("%v, exit %d", err, res.Code))
		return
	}
	if !stopped(ctx, t, checks, e, s) {
		return
	}
	get, c, p, ok := offline(ctx, t, checks, e, image, state)
	if !ok {
		return
	}
	checkPublished(ctx, t, checks, get, sc, withoutHeaders)
	checkFeeds(ctx, t, checks, get, sc)
	checkSearch(ctx, t, get, sc)
	checkReaderPages(ctx, t, get)
	checkStayedIn(ctx, t, checks, c, p)
	if !stoppedContainer(ctx, checks, e, c) {
		return
	}

	if err := s.Restart(ctx); err != nil {
		checks.True("the writer's container starts again", false, err.Error())
		return
	}
	if !setVisibility(ctx, t, checks, v, sc, "private", "") || !stopped(ctx, t, checks, e, s) {
		return
	}
	get, _, _, ok = offline(ctx, t, checks, e, image, state)
	if !ok {
		return
	}
	checkHidden(ctx, t, checks, get, sc)
}

// checkReaderPages checks that the site's root and the reader, /read, once
// it is on, answer 200 to a stranger, and the reader lists the post.
func checkReaderPages(ctx context.Context, tb testing.TB, get fetcher) {
	tb.Helper()
	for _, path := range []string{"/", "/read"} {
		resp, err := get(ctx, path, nil)
		harness.Answers(tb, "GET "+path+" answers 200", http.StatusOK, resp, err)
		if err == nil && path == "/read" {
			harness.Contains(tb, "the reader lists the post", postTitle, string(resp.Body))
		}
	}
}

// dialled are the phrases Go's resolver and dialer write of a lookup or a
// connection that did not go out, in lower case: whole phrases, not bare
// words such as timeout, which an ordinary record, as one naming the
// settings, holds too.
var dialled = []string{
	"dial tcp", "dial udp", "no such host", "server misbehaving", "network is unreachable", "i/o timeout",
	"connection refused",
}

// dialledIn returns each of dialled that logs holds, in any case.
func dialledIn(logs string) []string {
	lower := strings.ToLower(logs)
	var out []string
	for _, word := range dialled {
		if strings.Contains(lower, word) {
			out = append(out, word)
		}
	}
	return out
}

// checkStayedIn checks, after the reads, that the app did not try to reach
// out and degrade: its whole log holds no warning or error record and
// none of the phrases of a failed connection, and the probe finds no socket
// it holds but the two it listens on and no UDP socket. The harness has no
// way to read a container's outbound sockets, which a failed connect
// leaves none of, so the log is what shows an attempt.
func checkStayedIn(ctx context.Context, tb testing.TB, checks *harness.Checks, c *harness.Container, p *harness.Probe) {
	tb.Helper()
	logs, err := c.Logs(ctx)
	if err != nil {
		checks.True("the offline container's log can be read", false, err.Error())
		return
	}
	checks.True("the offline container logged something", logs != "", "")
	for _, level := range []string{"WARN", "ERROR"} {
		harness.Lacks(tb, "the offline container's log holds no "+level+" record", `"level":"`+level+`"`, logs)
	}
	for _, word := range dialledIn(logs) {
		harness.Lacks(tb, "the offline container's log never says "+word, word, strings.ToLower(logs))
	}
	records, err := p.Run(ctx, "assert-listeners", strconv.Itoa(appPort), strconv.Itoa(healthPort))
	if err != nil {
		checks.True("the probe reads the container's sockets", false, err.Error())
		return
	}
	checks.Records(records)
}

// stopped stops s's container, as a user does, and reports whether it did.
func stopped(ctx context.Context, tb testing.TB, checks *harness.Checks, e harness.Engine, s *harness.Serving) bool {
	tb.Helper()
	return stoppedContainer(ctx, checks, e, s.C)
}

// stoppedContainer stops c, as a user does, and reports whether it did.
func stoppedContainer(ctx context.Context, checks *harness.Checks, e harness.Engine, c *harness.Container) bool {
	out, _, err := stop(ctx, e, c)
	if err != nil {
		checks.True(e.Name()+" stop stops the container", false, fmt.Sprintf("%v: %s", err, out))
		return false
	}
	return true
}

// offline starts the image on state, under the contract, on a network
// with no route out, waits for it to serve, checks it cannot connect out,
// and returns the fetcher that reads it from inside, the container and its probe.
func offline(ctx context.Context, tb testing.TB, checks *harness.Checks, e harness.Engine, image string, state harness.Mount,
) (fetcher, *harness.Container, *harness.Probe, bool) {
	tb.Helper()
	network, err := e.Network(ctx, tb, "", "", true)
	if err != nil {
		checks.True("a network with no route out is made", false, err.Error())
		return nil, nil, nil, false
	}
	spec := serving(image, state)
	spec.Network = network
	spec.Probe = &harness.ProbeSpec{}
	c, err := e.Start(ctx, tb, &spec)
	if err != nil {
		checks.True("the container starts on a network with no route out", false, err.Error())
		return nil, nil, nil, false
	}
	p, err := harness.AttachProbe(ctx, c)
	if err != nil {
		checks.True("the probe is installed", false, err.Error())
		return nil, nil, nil, false
	}
	if _, err := p.WaitHTTP(ctx, fmt.Sprintf("http://127.0.0.1:%d/", appPort), harness.ServeWithin); err != nil {
		checks.True("the container serves on a network with no route out", false, err.Error())
		return nil, nil, nil, false
	}
	records, err := p.Run(ctx, "probe-egress")
	if err != nil {
		checks.True("the probe tries to connect out", false, err.Error())
		return nil, nil, nil, false
	}
	checks.Records(records)
	return fromInside(p), c, p, true
}

// unlockCookie is the cookie that holds a browser's unlock of the blog
// name, as the site names it over plain http on localhost, which is
// without the __Host- prefix a Secure cookie takes.
func unlockCookie(name string) string { return "pisati-unlock-" + name }

// TestUnlockTokenAndPasswordNeverLogged has a writer make a blog a
// password blog, and a reader with no cookie try a wrong password, then the
// right one, which unlocks the blog for that reader alone. The container's
// log, stdout and stderr, then holds neither password, nor the unlock
// cookie's value, in any spelling a request gives the site; and no answer
// sent the reader on to an address that holds one.
func TestUnlockTokenAndPasswordNeverLogged(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()

	s, err := e.Serve(ctx, t, &harness.ServeSpec{Run: serving(image, stateMount(t, e)), AppPort: appPort})
	checks := harness.NewChecks(t)
	if err != nil {
		checks.True("the container serves", false, err.Error())
		return
	}
	sc, w, ok := publishPost(ctx, t, checks, s, "ula", modeMulti)
	if !ok {
		return
	}
	right, wrong := "blog-"+newDraftKey(t), "blog-"+newDraftKey(t)
	if !setVisibility(ctx, t, checks, w, sc, "password", right) {
		return
	}

	reader := newVisitor(s)
	resp, err := reader.get(ctx, sc.post())
	harness.Answers(t, "GET "+sc.post()+", the blog being locked, answers 303", http.StatusSeeOther, resp, err)
	next := sc.post()
	form := func(password string) url.Values {
		return url.Values{"blog": {sc.name}, "password": {password}, "next": {next}}
	}
	unlock := "/_/unlock"
	resp, err = reader.post(ctx, unlock, form(wrong))
	harness.Answers(t, "the unlock form, sent a wrong password, answers 200", http.StatusOK, resp, err)
	checks.True("a wrong password sets no unlock cookie", !reader.has(unlockCookie(sc.name)), "")

	resp, err = reader.post(ctx, unlock, form(right))
	if !sentTo(t, checks, "the unlock form, sent the right password,", resp, err, next) {
		return
	}
	where := resp.Header.Get("Location")
	harness.Lacks(t, "the answer to the right password sends the browser to no address that holds it", right, where)
	token := reader.cookies[unlockCookie(sc.name)]
	harness.Lacks(t, "the answer to the right password sends the browser to no address that holds the unlock cookie's value", token, where)
	checks.True("the right password sets the blog's unlock cookie", token != "", "")
	resp, err = reader.get(ctx, sc.post())
	harness.Answers(t, "GET "+sc.post()+", unlocked, answers 200", http.StatusOK, resp, err)
	if err == nil {
		harness.Contains(t, "the unlocked post shows its title", postTitle, string(resp.Body))
	}
	resp, err = newVisitor(s).get(ctx, sc.post())
	harness.Answers(t, "GET "+sc.post()+", from a reader who did not unlock, answers 303", http.StatusSeeOther, resp, err)

	logs, err := s.C.Logs(ctx)
	if err != nil {
		checks.True("the container's log can be read", false, err.Error())
		return
	}
	for _, sec := range []secret{
		{"the blog's password", right}, {"the wrong password tried", wrong}, {"the unlock cookie's value", token},
	} {
		for _, spelt := range spellings(sec) {
			lacksSecret(checks, "serve's log never holds "+spelt.what, spelt.value, logs)
		}
	}
	harness.Lacks(t, "serve's log finds every security log as Pisati wrote it", chainBroken, logs)
}
