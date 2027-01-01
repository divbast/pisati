// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/ci/harness"
)

// How the site's pages name a blog and a post: by its public ID, 26
// characters of lower-case base32. The list of an account's blogs links
// to each blog's settings; a new post's pad sends the browser to the
// post's pad or its preview; the list of a blog's posts gives each post's
// entry its ID; and the share page shows the link it made once, in its
// field.
var (
	blogLinked = regexp.MustCompile(`href="/blogs/([a-z2-7]{26})/settings"`)
	postAt     = regexp.MustCompile(`\A/posts/([a-z2-7]{26})/(?:edit|preview)\z`)
	postListed = regexp.MustCompile(`id="post-([a-z2-7]{26})"`)
	shareShown = regexp.MustCompile(`id="share-link"[^>]*value="` + regexp.QuoteMeta(baseURL) +
		`/share/([A-Za-z0-9_-]{43})"`)
)

// The pad's buttons, as each sends its action: Save, Preview, and Publish,
// which schedules a post dated in the future.
const (
	doSave    = "save"
	doPreview = "preview"
	doPublish = "publish"
)

// dateLayout is how the pad's date field sends a date and time, with
// seconds, in the blog's time zone, which starts as UTC.
const dateLayout = "2006-01-02T15:04:05"

// writer makes the owner name with pisati user create, beside s's serve,
// walks a new browser through its link and signs it in, as
// linkThenSignIn does, and returns the browser and the public ID of the
// one blog its set-up made, which the list of its blogs links to, and
// whether every step went as it should.
func writer(ctx context.Context, tb testing.TB, checks *harness.Checks, s *harness.Serving, name string,
) (*visitor, string, bool) {
	tb.Helper()
	link, err := cliCreate(ctx, tb, s, name, "owner")
	if err != nil {
		checks.True("pisati user create makes "+name+" beside the serve", false, err.Error())
		return nil, "", false
	}
	v := newVisitor(s)
	if _, ok := linkThenSignIn(ctx, tb, checks, v, link, name); !ok {
		return nil, "", false
	}
	resp, err := v.get(ctx, "/blogs")
	if !shown(tb, checks, "GET /blogs, signed in as "+name, resp, err) {
		return nil, "", false
	}
	blogs := uniqueMatches(blogLinked, string(resp.Body))
	harness.Equal(checks, name+"'s set-up made it one blog, which the list of its blogs links to", 1, len(blogs))
	if len(blogs) != 1 {
		return nil, "", false
	}
	return v, blogs[0], true
}

// uniqueMatches returns the first group of each match of re in text, each
// once, in order.
func uniqueMatches(re *regexp.Regexp, text string) []string {
	var out []string
	for _, m := range re.FindAllStringSubmatch(text, -1) {
		if !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	return out
}

// newDraftKey returns a new post's draft key, as the pad's hidden field
// holds one: 128 random bits in hex.
func newDraftKey(tb testing.TB) string {
	tb.Helper()
	key := make([]byte, 16)
	if _, err := rand.Read(key); err != nil {
		tb.Fatal(err)
	}
	return hex.EncodeToString(key)
}

// padForm returns a new post's pad as a browser sends it, with title and
// text, a new draft key, and the button do pressed, dated date, or with
// no date for "".
func padForm(tb testing.TB, title, text, do, date string) url.Values {
	tb.Helper()
	form := url.Values{
		"post-title": {title}, "text": {text}, "kind": {"post"}, "font": {"serif"}, "lang": {"en"},
		"dir": {"auto"}, "draft": {newDraftKey(tb)}, "do": {do},
	}
	if date != "" {
		form.Set("date", date)
	}
	return form
}

// writePost sends form, a new post's pad, to the blog blog, in v, and
// returns the public ID of the post it made, as the pad or the preview
// the answer sends the browser to names it, and whether it did.
func writePost(ctx context.Context, tb testing.TB, checks *harness.Checks, v *visitor, blog string, form url.Values,
) (string, bool) {
	tb.Helper()
	what := "a new post's pad, sent with " + form.Get("do")
	resp, err := v.post(ctx, "/blogs/"+blog+"/write", form)
	harness.Answers(tb, what+", answers 303", http.StatusSeeOther, resp, err)
	if err != nil || resp.Status != http.StatusSeeOther {
		answered(tb, what, resp, err)
		return "", false
	}
	where := resp.Header.Get("Location")
	m := postAt.FindStringSubmatch(where)
	checks.True(what+", sends the browser to the post's pad or preview", m != nil, where)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// groupOf matches each group of the list of a blog's posts: its name, as
// its heading's ID starts, and what the group holds.
var groupOf = regexp.MustCompile(`(?s)<section aria-labelledby="([a-z]+)-heading">(.*?)</section>`)

// listedIn returns the name of the group of the list of a blog's posts,
// page, that lists the post id: drafts, scheduled, published or pages;
// "" for none.
func listedIn(page, id string) string {
	for _, g := range groupOf.FindAllStringSubmatch(page, -1) {
		if strings.Contains(g[2], `id="post-`+id+`"`) {
			return g[1]
		}
	}
	return ""
}

// How far ahead the scheduled post is dated, and how long after its
// time the container that was stopped then starts again: long enough
// that the container is stopped before the post's time, and past it
// once it starts.
const (
	scheduleAhead = 30 * time.Second
	pastItsTime   = 2 * time.Second
)

// publishWithin bounds the poll for the scheduled post, once the
// container serves again: the job queue's leader is elected, and its
// scheduler finds the job that came due while the container was stopped,
// each within seconds.
const publishWithin = time.Minute

// TestScheduledPostPublishesAfterRestart has a writer, enrolled over
// HTTP, schedule a post 30 seconds ahead, with the pad's Publish button
// and a date in the future, which lists it as scheduled. The container is
// stopped before then, and started again after, on the same volume: the
// job that publishes the post came due while nothing ran, and the post is
// listed as published within a poll of the list of the blog's posts.
func TestScheduledPostPublishesAfterRestart(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()

	s, err := e.Serve(ctx, t, &harness.ServeSpec{Run: serving(image, stateMount(t, e)), AppPort: appPort})
	checks := harness.NewChecks(t)
	if err != nil {
		checks.True("the container serves", false, err.Error())
		return
	}
	v, blog, ok := writer(ctx, t, checks, s, "sam")
	if !ok {
		return
	}
	at := time.Now().UTC().Add(scheduleAhead)
	id, ok := writePost(ctx, t, checks, v, blog,
		padForm(t, "Later", "Out in thirty seconds.", doPublish, at.Format(dateLayout)))
	if !ok {
		return
	}
	list := "/blogs/" + blog
	resp, err := v.get(ctx, list)
	if !shown(t, checks, "GET "+list+", the blog's posts,", resp, err) {
		return
	}
	harness.Equal(checks, "the post dated 30 seconds ahead is listed as scheduled", "scheduled", listedIn(string(resp.Body), id))

	out, _, err := stop(ctx, e, s.C)
	if err != nil {
		checks.True(e.Name()+" stop stops the container", false, fmt.Sprintf("%v: %s", err, out))
		return
	}
	checks.True("the container is stopped before the post's time", time.Now().Before(at), at.Format(time.RFC3339))
	if err := harness.Pause(ctx, time.Until(at)+pastItsTime); err != nil {
		checks.True("the post's time passes", false, err.Error())
		return
	}
	if err := s.Restart(ctx); err != nil {
		checks.True("the container starts again, after the post's time", false, err.Error())
		return
	}

	where := "none"
	err = harness.Poll(ctx, publishWithin, time.Second, func(ctx context.Context) error {
		resp, err := v.get(ctx, list)
		if err != nil {
			return harness.NotYet(err)
		}
		if resp.Status != http.StatusOK {
			return harness.NotYet(fmt.Errorf("GET %s answered %d", list, resp.Status))
		}
		if where = listedIn(string(resp.Body), id); where != "published" {
			return harness.NotYet(fmt.Errorf("the post is listed in %q", where))
		}
		return nil
	})
	checks.True("the post is listed as published within "+publishWithin.String()+" of the container's start",
		err == nil, fmt.Sprintf("listed in %q: %v", where, err))
	harness.LogLacks(t, s.C, "serve's log finds every security log as Pisati wrote it", chainBroken)
}

// TestShareTokenNeverLogged has a writer, enrolled over HTTP, save a
// draft and make it a share link, which the share page shows once; a
// reader with no cookies then reads the draft through the link. The
// container's log, stdout and stderr, then holds no part of the link's
// token: neither the token, nor either half of it, nor its bytes as
// standard or padded base64 or as hex, in any spelling a request gives
// the site; nor the post's title.
func TestShareTokenNeverLogged(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()

	s, err := e.Serve(ctx, t, &harness.ServeSpec{Run: serving(image, stateMount(t, e)), AppPort: appPort})
	checks := harness.NewChecks(t)
	if err != nil {
		checks.True("the container serves", false, err.Error())
		return
	}
	v, blog, ok := writer(ctx, t, checks, s, "shirin")
	if !ok {
		return
	}
	const title = "Not yet out"
	id, ok := writePost(ctx, t, checks, v, blog, padForm(t, title, "A draft to show a friend.", doSave, ""))
	if !ok {
		return
	}
	share := "/posts/" + id + "/share"
	resp, err := v.post(ctx, share, url.Values{})
	if !shown(t, checks, "the share page's form, which makes a link,", resp, err) {
		return
	}
	m := shareShown.FindStringSubmatch(string(resp.Body))
	checks.True("the share page shows the link it made", m != nil, "")
	if m == nil {
		return
	}
	token := m[1]

	resp, err = newVisitor(s).get(ctx, "/share/"+token)
	if shown(t, checks, "the share link, from a reader with no cookies,", resp, err) {
		harness.Contains(t, "the share link shows the draft", title, string(resp.Body))
	}

	logs, err := s.C.Logs(ctx)
	if err != nil {
		checks.True("the container's log can be read", false, err.Error())
		return
	}
	secrets, err := tokenParts(token)
	if err != nil {
		checks.True("the share link's token is 32 bytes in unpadded base64url", false, err.Error())
		return
	}
	for _, sec := range secrets {
		for _, spelt := range spellings(sec) {
			lacksSecret(checks, "serve's log never holds "+spelt.what, spelt.value, logs)
		}
	}
	harness.Lacks(t, "serve's log finds every security log as Pisati wrote it", chainBroken, logs)
	harness.Lacks(t, "serve's log never holds the post's title", title, logs)
}

// tokenParts returns what of token, a share link's, a log must never
// hold: the token, each half of it, and its bytes in standard base64,
// with and without padding, in padded base64url, and in hex, in lower and
// upper case. Each is a long random text, which no log holds by chance.
func tokenParts(token string) ([]secret, error) {
	b, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return nil, err
	}
	half := len(token) / 2
	parts := map[string]string{
		"the share link's token":                        token,
		"the first half of the share link's token":      token[:half],
		"the second half of the share link's token":     token[half:],
		"the token's bytes in standard base64":          base64.StdEncoding.EncodeToString(b),
		"the token's bytes in unpadded standard base64": base64.RawStdEncoding.EncodeToString(b),
		"the token's bytes in padded base64url":         base64.URLEncoding.EncodeToString(b),
		"the token's bytes in hex":                      hex.EncodeToString(b),
		"the token's bytes in hex, in upper case":       strings.ToUpper(hex.EncodeToString(b)),
	}
	if len(b) != 32 {
		return nil, errors.New("the token is not 32 bytes")
	}
	out := make([]secret, 0, len(parts))
	for _, what := range slices.Sorted(maps.Keys(parts)) {
		out = append(out, secret{what, parts[what]})
	}
	return out, nil
}
