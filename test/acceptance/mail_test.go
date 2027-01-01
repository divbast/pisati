// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"context"
	"fmt"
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

// The words of the lines these tests read.
const (
	// mailOffLine is what a mail command says with no smtp section.
	mailOffLine = "pisati: nothing was sent: mail is off. Set the smtp section first."
	// halfSMTPLine is what Pisati says of an smtp section that has a
	// setting and no host.
	halfSMTPLine = "smtp.host (PISATI_SMTP_HOST) is not set, but smtp.username is. Set smtp.host to your relay's host " +
		"name to turn mail on, or remove the other smtp settings"
	// certificateLine opens what pisati mail test says of a certificate it
	// does not trust, and privateCALine ends it.
	certificateLine = "pisati: the relay's certificate was not accepted: "
	privateCALine   = ". If your relay uses a private CA, set smtp.ca_file"
)

// subscribePath is where a blog's subscribe form posts to, and
// subscriptionLink and unsubscribeLink match the links the mail carries.
var (
	subscriptionLink = regexp.MustCompile(`/_/subscription/[A-Za-z0-9_-]+`)
	unsubscribeLink  = regexp.MustCompile(`/_/unsubscribe/[A-Za-z0-9_-]+`)
	tlsStep          = regexp.MustCompile(`\ATLS 1\.[23] verified for (\S+)\z`)
)

// TestNoMailWithoutSMTP serves the default settings, with no smtp
// section, on a network with no route out, as the contract does: it
// serves, its health command succeeds, and its log shows no attempt to
// connect out. No page offers mail: the home page has no word of
// subscribing or of a newsletter, a mailed link's page says the link no
// longer works, and pisati settings show says mail is off, as pisati mail
// test does, without trying to connect.
func TestNoMailWithoutSMTP(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()
	checks := harness.NewChecks(t)

	network, err := e.Network(ctx, t, "", "", true)
	if err != nil {
		checks.True("a network with no route out is made", false, err.Error())
		return
	}
	spec := withSetupToken(t, e, image, serving(image, stateMount(t, e)))
	spec.Network = network
	spec.Probe = &harness.ProbeSpec{}
	spec.Extra = logDriver(e)
	c, err := e.Start(ctx, t, &spec)
	if err != nil {
		checks.True("the container starts on a network with no route out", false, err.Error())
		return
	}
	p, err := harness.AttachProbe(ctx, c)
	if err != nil {
		checks.True("the probe is installed", false, err.Error())
		return
	}
	if _, err := p.WaitHTTP(ctx, fmt.Sprintf("http://127.0.0.1:%d/", appPort), harness.ServeWithin); err != nil {
		checks.True("the container serves on a network with no route out", false, err.Error())
		return
	}
	records, err := p.Run(ctx, "probe-egress")
	if err != nil {
		checks.True("the probe tries to connect out", false, err.Error())
		return
	}
	checks.Records(records)

	health, err := c.Exec(ctx, nil, binary, "health")
	if err != nil {
		checks.True("pisati health runs", false, err.Error())
		return
	}
	harness.Equal(checks, "pisati health exits 0", 0, health.Code)

	get := fromInside(p)
	home, err := get(ctx, "/", nil)
	harness.Answers(t, "GET / on a site with no smtp section answers 200", http.StatusOK, home, err)
	if err == nil {
		page := strings.ToLower(string(home.Body))
		for _, word := range []string{"subscribe", "newsletter"} {
			harness.Lacks(t, "the home page has no word of "+word, word, page)
		}
	}
	link, err := get(ctx, "/_/subscription/AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", nil)
	if err != nil {
		checks.True("GET of a subscription link answers", false, err.Error())
	} else {
		harness.Contains(t, "a subscription link's page says the link no longer works", "This link no longer works", string(link.Body))
	}

	show, err := c.Exec(ctx, nil, binary, "settings", "show")
	if err != nil {
		checks.True("pisati settings show runs", false, err.Error())
		return
	}
	harness.Equal(checks, "pisati settings show exits 0", 0, show.Code)
	harness.Contains(t, "pisati settings show says mail is off", "mail: off (no smtp section)", string(show.Stdout))

	test, err := c.Exec(ctx, nil, binary, "mail", "test", "reader@example.org")
	if err != nil {
		checks.True("pisati mail test runs", false, err.Error())
		return
	}
	harness.Equal(checks, "pisati mail test exits 1", 1, test.Code)
	harness.Contains(t, "pisati mail test says mail is off", mailOffLine, string(test.Stderr))
	harness.Equal(checks, "pisati mail test prints no step", "", string(test.Stdout))
	stayedIn(ctx, t, checks, c, p)
}

// TestRefusesHalfAnSMTPSection starts serve with the smtp section's
// username and nothing else, as an operator leaves one who forgot the
// host: serve must exit 1 before it serves, with the line that says
// smtp.host is not set though another setting is, and what to do.
func TestRefusesHalfAnSMTPSection(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	spec := serving(image, stateMount(t, e))
	spec.Network = "none"
	spec.Env = map[string]string{baseURLVar: baseURL, "PISATI_SMTP_USERNAME": relayUser}
	stderr := refuses(t, e, &spec, "smtp.host (PISATI_SMTP_HOST)")
	harness.Contains(t, "serve's stderr says what is missing and what to do", "pisati: "+halfSMTPLine, stderr)
}

// TestMailThroughRelay has Pisati send real mail through a real relay,
// Mailpit, as an operator sets one up: STARTTLS on port 587, a certificate
// of a private authority that smtp.ca_file names, and a password that
// smtp.password_file reads from a mounted file. pisati mail test, run in
// the container, reports every step, and the test message reaches the
// relay. A reader subscribes to a blog, the confirmation mail arrives and
// its link confirms, a newsletter arrives with a valid List-Unsubscribe,
// and the one-click POST a mail client sends, with no Origin, unsubscribes:
// the next post reaches the subscriber who stayed, and not the one who left.
//
// This test proves that mail is delivered. It runs on an ordinary network
// of its own, which Pisati and Mailpit share, and both publish ports on
// the host's loopback, since the engine publishes none on a network with
// no route out and the owner's session cannot be read through the probe.
// That Pisati dials nowhere without an smtp section is proved by
// TestNoMailWithoutSMTP and the contract's own egress check, which run on a
// network with no route out.
func TestMailThroughRelay(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()
	checks := harness.NewChecks(t)

	network, err := e.Network(ctx, t, "", "", false)
	if err != nil {
		checks.True("a network is made", false, err.Error())
		return
	}
	r := startPublishedRelay(ctx, t, e, image, network)
	checks.True("the relay's password is long enough to look for", len(r.password) >= 24, strconv.Itoa(len(r.password)))

	spec := serving(image, stateMount(t, e))
	spec.Network = network
	spec.Env = mergeEnv(spec.Env, r.envWithCA())
	spec.Mounts = append(spec.Mounts, r.pisati)
	spec.Extra = logDriver(e)
	s, err := e.Serve(ctx, t, &harness.ServeSpec{Run: spec, AppPort: appPort})
	if err != nil {
		checks.True("the container serves", false, err.Error())
		return
	}

	if !checkMailTest(ctx, t, checks, s.C, r, "tester@example.org") {
		return
	}
	v, blog, ok := writer(ctx, t, checks, s, "uma")
	if !ok || !setUpNewsletter(ctx, t, checks, v, blog) {
		return
	}
	for _, address := range []string{"reader@example.org", "other@example.org"} {
		if !subscribed(ctx, t, checks, s, r, blog, address) {
			return
		}
	}

	if !publishNews(ctx, t, checks, v, blog, "First news") {
		return
	}
	mailed, err := r.arrives(ctx, "reader@example.org", "First news")
	if err != nil {
		checks.True("the first post's newsletter reaches the first reader", false, err.Error())
		return
	}
	if _, err := r.arrives(ctx, "other@example.org", "First news"); err != nil {
		checks.True("the first post's newsletter reaches the other reader", false, err.Error())
		return
	}
	if !unsubscribedByOneClick(ctx, t, checks, s, mailed) {
		return
	}

	// The other reader's copy of the next post has come: had the first
	// reader's been sent, it would have come with it.
	if !publishNews(ctx, t, checks, v, blog, "Second news") {
		return
	}
	if _, err := r.arrives(ctx, "other@example.org", "Second news"); err != nil {
		checks.True("the second post's newsletter reaches the reader who stayed", false, err.Error())
		return
	}
	all, err := r.messages(ctx)
	if err != nil {
		checks.True("the relay's messages can be listed", false, err.Error())
		return
	}
	left := 0
	for _, m := range all {
		if m.Subject == "Second news" && slices.Contains(m.To, "reader@example.org") {
			left++
		}
	}
	harness.Equal(checks, "no copy of the second post reaches the reader who unsubscribed", 0, left)

	logs, err := s.C.Logs(ctx)
	if err != nil {
		checks.True("Pisati's log can be read", false, err.Error())
		return
	}
	lacksSecret(checks, "Pisati's log never holds the relay's password", r.password, logs)
}

// mergeEnv returns base with more added.
func mergeEnv(base, more map[string]string) map[string]string {
	out := maps.Clone(base)
	maps.Copy(out, more)
	return out
}

// checkMailTest runs pisati mail test to address in c, which has the
// relay's settings, and checks that it exits 0 and reports each step of
// the way, and that the relay holds the message. It reports whether it
// went as it should.
func checkMailTest(ctx context.Context, tb testing.TB, checks *harness.Checks, c *harness.Container, r relay, address string) bool {
	tb.Helper()
	res, err := c.Exec(ctx, nil, binary, "mail", "test", address)
	if err != nil {
		checks.True("pisati mail test runs", false, err.Error())
		return false
	}
	out := string(res.Stdout)
	harness.Equal(checks, "pisati mail test exits 0", 0, res.Code)
	harness.Equal(checks, "pisati mail test prints nothing on stderr", "", string(res.Stderr))
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 5 {
		checks.True("pisati mail test prints five steps", false, harness.Clip(out))
		return false
	}
	harness.Equal(checks, "the first step is the connection", fmt.Sprintf("connected to %s:%d", r.name, smtpPort), lines[0])
	m := tlsStep.FindStringSubmatch(lines[1])
	checks.True("the second step is TLS, verified for the relay's name", m != nil && m[1] == r.name, lines[1])
	harness.Equal(checks, "the third step is the sign-in", "signed in as "+relayUser, lines[2])
	checks.True("the fourth step says whether the relay offers SMTPUTF8",
		strings.Contains(lines[3], "SMTPUTF8"), lines[3])
	harness.Equal(checks, "the last step is the relay's acceptance", "the relay accepted the message for "+address, lines[4])
	lacksSecret(checks, "pisati mail test's output never holds the password", r.password, out+string(res.Stderr))
	if _, err := r.arrives(ctx, address, "Pisati test message"); err != nil {
		checks.True("the test message reaches the relay", false, err.Error())
		return false
	}
	return !tb.Failed()
}

// setUpNewsletter makes the blog public and turns its newsletter on, with
// no hold, as v, its owner's browser, and reports whether the pages said
// they are saved.
func setUpNewsletter(ctx context.Context, tb testing.TB, checks *harness.Checks, v *visitor, blog string) bool {
	tb.Helper()
	if !setVisibility(ctx, tb, checks, v, scene{name: "uma", id: blog, mode: modeMulti}, "public", "") {
		return false
	}
	what := "the newsletter's settings, sent on"
	resp, err := v.post(ctx, "/blogs/"+blog+"/newsletter", url.Values{
		"newsletter-on": {"on"}, "newsletter-format": {"html"}, "newsletter-length": {"full"},
		"hold": {"0"}, "postal": {""}, "reply-to": {""},
	})
	if !shown(tb, checks, what, resp, err) {
		return false
	}
	harness.Contains(tb, what+" are saved", "Saved.", string(resp.Body))
	return !tb.Failed()
}

// subscribed has a reader subscribe address from outside, as a visitor
// with no account does, takes the link of the confirmation mail that
// reaches the relay, and confirms it, and reports whether each step went
// as it should.
func subscribed(ctx context.Context, tb testing.TB, checks *harness.Checks, s *harness.Serving, r relay, blog, address string) bool {
	tb.Helper()
	reader := newVisitor(s)
	what := address + " subscribing"
	resp, err := reader.post(ctx, "/_/subscribe/"+blog, url.Values{"email": {address}})
	if !sentTo(tb, checks, what, resp, err, "/_/subscribe/"+blog+"/sent") {
		return false
	}
	confirm, err := r.arrives(ctx, address, "Confirm your subscription")
	if err != nil {
		checks.True(what+" sends a confirmation mail", false, err.Error())
		return false
	}
	link := subscriptionLink.FindString(confirm.Text)
	checks.True("the confirmation mail carries a link to confirm", link != "", harness.Clip(confirm.Text))
	if link == "" {
		return false
	}
	resp, err = reader.get(ctx, link)
	if !shown(tb, checks, "GET of the confirmation link", resp, err) {
		return false
	}
	resp, err = reader.post(ctx, link, url.Values{})
	if !shown(tb, checks, "the confirmation link's button, pressed", resp, err) {
		return false
	}
	harness.Contains(tb, "the confirmation says "+address+" is subscribed", "subscribed to uma.", string(resp.Body))
	return !tb.Failed()
}

// publishNews publishes a post titled title to blog as v, its owner's
// browser, and reports whether it was made.
func publishNews(ctx context.Context, tb testing.TB, checks *harness.Checks, v *visitor, blog, title string) bool {
	tb.Helper()
	_, ok := writePost(ctx, tb, checks, v, blog, padForm(tb, title, "Something happened.", doPublish, ""))
	return ok
}

// unsubscribedByOneClick checks the List-Unsubscribe headers of mailed, a
// newsletter, and sends the POST a mail client sends from them, as RFC 8058
// says, form-encoded, with no Origin and no cookie, and reports whether
// the site answered it with 200.
func unsubscribedByOneClick(ctx context.Context, tb testing.TB, checks *harness.Checks, s *harness.Serving, mailed mail) bool {
	tb.Helper()
	post := mailed.Headers.Get("List-Unsubscribe-Post")
	harness.Equal(checks, "the newsletter's List-Unsubscribe-Post asks for one click", "List-Unsubscribe=One-Click", post)
	header := mailed.Headers.Get("List-Unsubscribe")
	link := unsubscribeLink.FindString(header)
	checks.True("the newsletter's List-Unsubscribe is a link to unsubscribe, in angle brackets",
		link != "" && strings.HasPrefix(header, "<"+baseURL+link+">"), header)
	if link == "" {
		return false
	}
	resp, err := s.Do(ctx, nil, http.MethodPost, link, http.Header{"Content-Type": {"application/x-www-form-urlencoded"}},
		[]byte("List-Unsubscribe=One-Click"))
	harness.Answers(tb, "the one-click POST, with no Origin, answers 200", http.StatusOK, resp, err)
	return err == nil && resp.Status == http.StatusOK
}

// TestRelayCertificateRefused gives Pisati a relay whose certificate an
// authority it does not know signed, with no smtp.ca_file: pisati mail
// test, run in the container, must exit 1 with the line that says the
// certificate was not accepted and where to set the authority, and the
// password, which is never sent to such a relay, is in no log of either
// container nor in anything the command printed.
func TestRelayCertificateRefused(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()
	checks := harness.NewChecks(t)

	network, err := e.Network(ctx, t, "", "", true)
	if err != nil {
		checks.True("a network with no route out is made", false, err.Error())
		return
	}
	r := startRelay(ctx, t, e, image, network)
	checks.True("the relay's password is long enough to look for", len(r.password) >= 24, strconv.Itoa(len(r.password)))
	spec := serving(image, stateMount(t, e))
	spec.Network = network
	spec.Env = mergeEnv(spec.Env, r.env())
	spec.Mounts = append(spec.Mounts, r.pisati)
	spec.Extra = logDriver(e)
	c, err := e.Start(ctx, t, &spec)
	if err != nil {
		checks.True("the container starts", false, err.Error())
		return
	}

	// Pisati must be serving, so that its log holds what it starts with.
	err = harness.Poll(ctx, harness.ServeWithin, time.Second, func(ctx context.Context) error {
		res, err := c.Exec(ctx, nil, binary, "health")
		if err != nil {
			return err
		}
		if res.Code != 0 {
			return harness.NotYet(fmt.Errorf("pisati health exited %d", res.Code))
		}
		return nil
	})
	if err != nil {
		checks.True("the container is healthy", false, err.Error())
		return
	}
	// Mailpit may still be starting: a refused connection is not the answer.
	var res harness.Result
	err = harness.Poll(ctx, harness.ServeWithin, time.Second, func(ctx context.Context) error {
		var err error
		if res, err = c.Exec(ctx, nil, binary, "mail", "test", "reader@example.org"); err != nil {
			return err
		}
		if strings.Contains(string(res.Stderr), "could not connect") {
			return harness.NotYet(fmt.Errorf("the relay is not up: %s", res.Stderr))
		}
		return nil
	})
	if err != nil {
		checks.True("pisati mail test answers", false, err.Error())
		return
	}
	stderr := string(res.Stderr)
	harness.Equal(checks, "pisati mail test exits 1", 1, res.Code)
	checks.True("pisati mail test says the certificate was not accepted, and where to set the authority",
		strings.HasPrefix(stderr, certificateLine) && strings.HasSuffix(strings.TrimSpace(stderr), privateCALine+"."), stderr)
	harness.Equal(checks, "pisati mail test printed only that it connected",
		fmt.Sprintf("connected to %s:%d\n", r.name, smtpPort), string(res.Stdout))
	lacksSecret(checks, "pisati mail test's output never holds the password", r.password, string(res.Stdout)+stderr)

	for name, container := range map[string]*harness.Container{"Pisati's": c, "the relay's": r.c} {
		logs, err := container.Logs(ctx)
		if err != nil {
			checks.True(name+" log can be read", false, err.Error())
			continue
		}
		lacksSecret(checks, name+" log never holds the password", r.password, logs)
	}
}

// freshKeyWarning is the one warning a first start on an empty volume logs.
const freshKeyWarning = "main key generated on the data volume"

// stayedIn checks that c, which has no smtp section, did not try to reach
// out: its log holds no error, no warning but the fresh volume's, and none
// of the phrases of a failed connection, and it listens on its two ports
// alone, as checkStayedIn does for a container that has had a fresh
// volume's warning of its own.
func stayedIn(ctx context.Context, tb testing.TB, checks *harness.Checks, c *harness.Container, p *harness.Probe) {
	tb.Helper()
	logs, err := c.Logs(ctx)
	if err != nil {
		checks.True("the container's log can be read", false, err.Error())
		return
	}
	checks.True("the container logged something", logs != "", "")
	harness.Lacks(tb, "the container's log holds no ERROR record", `"level":"ERROR"`, logs)
	for line := range strings.Lines(logs) {
		if strings.Contains(line, `"level":"WARN"`) && !strings.Contains(line, freshKeyWarning) {
			checks.True("the container's log holds no WARN record but the fresh volume's", false, harness.Clip(line))
		}
	}
	for _, word := range dialledIn(logs) {
		harness.Lacks(tb, "the container's log never says "+word, word, strings.ToLower(logs))
	}
	records, err := p.Run(ctx, "assert-listeners", strconv.Itoa(appPort), strconv.Itoa(healthPort))
	if err != nil {
		checks.True("the probe reads the container's sockets", false, err.Error())
		return
	}
	checks.Records(records)
}
