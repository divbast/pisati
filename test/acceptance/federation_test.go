// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/pisati-platform/ci/harness"

	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
)

// The address a federating site has here: https, a name and no port, as
// federation needs. No listener of the suite is at such an address, so the
// site's container is told it, as its base URL, and each request that
// reaches it names it as its host; the site answers by what the base URL
// says, not by the port a request came in at.
const (
	fedHost = "blog.pisati.example"
	fedBase = "https://" + fedHost
)

// The words federation answers and asks with: the type of an actor's
// document, of WebFinger's and of NodeInfo's, and NodeInfo's schema.
const (
	activityType = "application/activity+json"
	jrdType      = "application/jrd+json"
	nodeInfoRel  = "http://nodeinfo.diaspora.software/ns/schema/2.1"
	noDocument   = "{}"
)

// The refusal and the answer of pisati settings set federation on, as the
// approved text words them.
const (
	needsHTTPS = "Federation stays off: the site's address (server.base_url, PISATI_SERVER_BASE_URL) must be https, " +
		"with a host name and no port. Other servers find blogs as name@host."
	federationIsOn = "Federation is on. Public blogs can be followed from other servers. Posts already published " +
		"are not sent; new ones are."
)

// mentionText is a post that mentions an account on a server that does not
// exist, which no one can look up.
const mentionText = "Hello @friend@elsewhere.invalid, the lamp is lit."

// TestFederationRefusesPlainHTTP runs pisati settings set federation on in
// the image, beside a site whose base URL is plain http on localhost, as
// every container here has: it must exit 1, saying on stderr that the
// site's address must be https, with a host name and no port, and what
// that is for.
func TestFederationRefusesPlainHTTP(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()
	checks := harness.NewChecks(t)

	// The command needs the database a first start makes.
	state := stateMount(t, e)
	first, err := e.Serve(ctx, t, &harness.ServeSpec{Run: serving(image, state), AppPort: appPort})
	if err != nil {
		checks.True("the container serves", false, err.Error())
		return
	}
	if !stopped(ctx, t, checks, e, first) {
		return
	}
	res, err := besideAt(ctx, t, e, image, state, baseURL, "settings", "set", "federation", "on")
	if err != nil {
		checks.True("pisati settings set federation on exits", false, err.Error())
		return
	}
	harness.Equal(checks, "pisati settings set federation on exits 1", 1, res.Code)
	harness.Contains(t, "its stderr says the address must be https, and why", needsHTTPS, string(res.Stderr))
	checks.True("its stdout does not say federation is on", !strings.Contains(string(res.Stdout), "Federation is on"), "")
}

// TestFederationOffMakesNoRequest has a writer, in a container with the
// default settings, publish a post that mentions an account on another
// server, then serves the same state, under the contract, on a network
// with no route out. The image serves and stays healthy; its log holds no
// warning, no error and no sign of a connection that did not go out; and
// WebFinger, NodeInfo, the actors and both inboxes answer as routes that
// are not there.
func TestFederationOffMakesNoRequest(t *testing.T) {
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
	sc, _, ok := publishText(ctx, t, checks, s, "mia", modeMulti, mentionText)
	if !ok {
		return
	}
	// The writer's container had a way out, so its log is read too: a
	// lookup of the mention would have left a trace there.
	logs, err := s.C.Logs(ctx)
	if err != nil {
		checks.True("the writer's container's log can be read", false, err.Error())
		return
	}
	for _, word := range dialledIn(logs) {
		harness.Lacks(t, "the writer's log never says "+word, word, strings.ToLower(logs))
	}
	if !stopped(ctx, t, checks, e, s) {
		return
	}

	get, c, p, ok := offline(ctx, t, checks, e, image, state)
	if !ok {
		return
	}
	res, err := c.Exec(ctx, nil, healthCmd...)
	checks.True("the shipped health probe runs", err == nil, fmt.Sprint(err))
	if err == nil {
		harness.Equal(checks, "the shipped health probe exits 0", 0, res.Code)
	}
	asDocument := http.Header{"Accept": {activityType}}
	for _, path := range []string{
		"/.well-known/webfinger?resource=acct:" + sc.name + "@localhost:8080",
		"/.well-known/nodeinfo",
		"/nodeinfo/2.1",
		"/actor",
		"/users/" + sc.id,
		"/users/" + sc.id + "/outbox",
		"/users/" + sc.id + "/followers",
	} {
		resp, err := get(ctx, path, asDocument)
		harness.Answers(t, "GET "+path+", federation being off, answers 404", http.StatusNotFound, resp, err)
		if err == nil {
			harness.Lacks(t, "GET "+path+", federation being off, gives no document", `"@context"`, string(resp.Body))
		}
	}
	for _, path := range []string{"/inbox", "/users/" + sc.id + "/inbox"} {
		resp, err := p.HTTP(ctx, http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d%s", appPort, path),
			[]string{"Content-Type: " + activityType}, "{}")
		answersInside(checks, "POST "+path+", federation being off,", http.StatusNotFound, resp, err)
	}
	checkStayedIn(ctx, t, checks, c, p)
}

// federating is a site that federates: a container serving the image on
// a base URL of fedBase, over the state of a blog of the writer's, whose
// post a first container, at plain http, published.
type federating struct {
	e     harness.Engine
	image string
	s     *harness.Serving
	sc    scene
	state harness.Mount
}

// actor is the path of the blog's actor.
func (f *federating) actor() string { return "/users/" + f.sc.id }

// get sends GET path to the site as a request for the site's host, with
// header.
func (f *federating) get(ctx context.Context, path string, header http.Header) (harness.Response, error) {
	h := header.Clone()
	if h == nil {
		h = http.Header{}
	}
	h["Host"] = []string{fedHost}
	return f.s.Get(ctx, path, h)
}

// federate has a writer publish a post in a container at plain http, turns
// federation on in the image for the base URL of fedBase, and serves the
// same state there. It reports whether every step went as it should.
func federate(ctx context.Context, tb testing.TB, checks *harness.Checks, e harness.Engine, image string,
	state harness.Mount, name string,
) (*federating, bool) {
	tb.Helper()
	first, err := e.Serve(ctx, tb, &harness.ServeSpec{Run: serving(image, state), AppPort: appPort})
	if err != nil {
		checks.True("the container serves", false, err.Error())
		return nil, false
	}
	sc, _, ok := publishPost(ctx, tb, checks, first, name, modeMulti)
	if !ok || !stopped(ctx, tb, checks, e, first) {
		return nil, false
	}
	res, err := besideAt(ctx, tb, e, image, state, fedBase, "settings", "set", "federation", "on")
	if err != nil {
		checks.True("pisati settings set federation on exits", false, err.Error())
		return nil, false
	}
	harness.Equal(checks, "pisati settings set federation on exits 0", 0, res.Code)
	harness.Contains(tb, "pisati settings set federation on says federation is on", federationIsOn, string(res.Stdout))
	if res.Code != 0 {
		return nil, false
	}
	spec := serving(image, state)
	spec.Env = map[string]string{baseURLVar: fedBase}
	s, err := e.Serve(ctx, tb, &harness.ServeSpec{Run: spec, AppPort: appPort})
	if err != nil {
		checks.True("the container serves at the https address", false, err.Error())
		return nil, false
	}
	return &federating{e: e, image: image, s: s, sc: sc, state: state}, true
}

// besideAt runs pisati with args in a container of its own, on state, as
// beside does, but with the base URL base.
func besideAt(ctx context.Context, tb testing.TB, e harness.Engine, image string, state harness.Mount, base string,
	args ...string,
) (harness.Result, error) {
	tb.Helper()
	return runToExit(ctx, tb, e, &harness.RunSpec{
		Image: image, Network: "none", Confine: harness.Contract(tmpfsSize), Env: map[string]string{baseURLVar: base},
		Mounts: []harness.Mount{state}, Entrypoint: slices.Concat([]string{binary}, args),
	})
}

// newSigner returns a key that signs requests to the site, and the address
// it claims to be found at: a server that does not exist, whose key the
// site cannot fetch.
func newSigner(tb testing.TB) httpsig.Key {
	tb.Helper()
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		tb.Fatal(err)
	}
	return httpsig.Key{ID: "https://keys.invalid/actor#main-key", Private: private}
}

// signer signs a request with a key, as httpsig's two specifications do.
type signer func(r *http.Request, body []byte, k httpsig.Key, now time.Time) error

// signedHeader returns the header of a GET of path to the site, signed
// with k at now: by draft-cavage when cavage is true, and otherwise by
// RFC 9421.
func signedHeader(path string, k httpsig.Key, now time.Time, sign signer) (http.Header, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, fedBase+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", activityType)
	if err := sign(req, nil, k, now); err != nil {
		return nil, err
	}
	return req.Header, nil
}

// jrdOf is the part of a WebFinger answer these tests read.
type jrdOf struct {
	Subject string `json:"subject"`
	Links   []struct {
		Rel  string `json:"rel"`
		Type string `json:"type"`
		Href string `json:"href"`
	} `json:"links"`
}

// TestDocumentsInTheImage serves a public blog's post at an https address
// with federation on. WebFinger answers for the blog by its handle, with
// the link to its actor; the site's actor answers anyone; NodeInfo and
// its discovery answer. The blog's actor refuses an unsigned request with
// no document, as a blog that is missing does. A request signed by a key
// whose server the image cannot reach, by either specification, is
// answered as a key that cannot be fetched now is: 503 with a Retry-After
// and no document. The image cannot be given a key to fetch here, as it
// reaches no server of the suite, so a verified signature is covered by
// the interop scenarios, not by this suite.
func TestDocumentsInTheImage(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()
	checks := harness.NewChecks(t)
	f, ok := federate(ctx, t, checks, e, image, stateMount(t, e), "noor")
	if !ok {
		return
	}

	checkWebFinger(ctx, t, checks, f)
	checkSiteActor(ctx, t, checks, f)
	checkNodeInfo(ctx, t, checks, f)

	resp, err := f.get(ctx, f.actor(), http.Header{"Accept": {activityType}})
	harness.Answers(t, "GET the blog's actor, unsigned, answers 404", http.StatusNotFound, resp, err)
	if err == nil {
		harness.Equal(checks, "the unsigned answer holds no document", noDocument, string(resp.Body))
	}

	key := newSigner(t)
	for _, scheme := range []struct {
		name string
		sign signer
	}{{"draft-cavage", httpsig.SignCavage}, {"RFC 9421", httpsig.SignRFC9421}} {
		what := "GET the blog's actor, signed by " + scheme.name + " with a key that cannot be fetched,"
		header, err := signedHeader(f.actor(), key, time.Now(), scheme.sign)
		if err != nil {
			checks.True("the request is signed by "+scheme.name, false, err.Error())
			continue
		}
		header["Host"] = []string{fedHost}
		resp, err := f.s.Get(ctx, f.actor(), header)
		harness.Answers(t, what+" answers 503", http.StatusServiceUnavailable, resp, err)
		if err != nil {
			continue
		}
		checks.True(what+" sets a Retry-After", resp.Header.Get("Retry-After") != "", "")
		harness.Equal(checks, what+" gives no document", noDocument, string(resp.Body))
	}
}

// checkWebFinger checks WebFinger's answers at f: for the blog by its
// handle, with the link to its actor; for no blog of that name, 404.
func checkWebFinger(ctx context.Context, tb testing.TB, checks *harness.Checks, f *federating) {
	tb.Helper()
	handle := f.sc.name + "@" + fedHost
	resp, err := f.get(ctx, "/.well-known/webfinger?resource=acct:"+handle, nil)
	harness.Answers(tb, "WebFinger for the blog answers 200", http.StatusOK, resp, err)
	if err == nil && resp.Status == http.StatusOK {
		harness.Equal(checks, "WebFinger's answer is a JRD", jrdType, resp.Header.Get("Content-Type"))
		var doc jrdOf
		if err := json.Unmarshal(resp.Body, &doc); err != nil {
			checks.True("WebFinger's answer is JSON", false, err.Error())
		}
		harness.Equal(checks, "WebFinger's answer is for the blog's handle", "acct:"+handle, doc.Subject)
		found := false
		for _, l := range doc.Links {
			if l.Rel == "self" && l.Type == activityType && l.Href == fedBase+f.actor() {
				found = true
			}
		}
		checks.True("WebFinger's answer links the blog's actor", found, harness.Clip(string(resp.Body)))
	}
	resp, err = f.get(ctx, "/.well-known/webfinger?resource=acct:nobody@"+fedHost, nil)
	harness.Answers(tb, "WebFinger for a blog that is not there answers 404", http.StatusNotFound, resp, err)
}

// checkSiteActor checks that the site's own actor answers a request that
// is not signed, with a document that names the site's address.
func checkSiteActor(ctx context.Context, tb testing.TB, checks *harness.Checks, f *federating) {
	tb.Helper()
	resp, err := f.get(ctx, "/actor", http.Header{"Accept": {activityType}})
	harness.Answers(tb, "the site's actor answers 200", http.StatusOK, resp, err)
	if err != nil || resp.Status != http.StatusOK {
		return
	}
	harness.Contains(tb, "the site's actor is an ActivityPub document", activityType, resp.Header.Get("Content-Type"))
	var doc struct {
		ID        string `json:"id"`
		PublicKey struct {
			Owner string `json:"owner"`
		} `json:"publicKey"`
	}
	if err := json.Unmarshal(resp.Body, &doc); err != nil {
		checks.True("the site's actor is JSON", false, err.Error())
		return
	}
	harness.Equal(checks, "the site's actor has the site's address", fedBase+"/actor", doc.ID)
	harness.Equal(checks, "the site's key is owned by the site's actor", fedBase+"/actor", doc.PublicKey.Owner)
}

// nodeLink is a link of NodeInfo's discovery document.
type nodeLink struct {
	Rel  string `json:"rel"`
	Href string `json:"href"`
}

// checkNodeInfo checks NodeInfo's discovery document and NodeInfo's own.
func checkNodeInfo(ctx context.Context, tb testing.TB, checks *harness.Checks, f *federating) {
	tb.Helper()
	resp, err := f.get(ctx, "/.well-known/nodeinfo", nil)
	harness.Answers(tb, "NodeInfo's discovery answers 200", http.StatusOK, resp, err)
	if err == nil && resp.Status == http.StatusOK {
		var doc struct {
			Links []nodeLink `json:"links"`
		}
		if err := json.Unmarshal(resp.Body, &doc); err != nil {
			checks.True("NodeInfo's discovery is JSON", false, err.Error())
		}
		found := slices.ContainsFunc(doc.Links, func(l nodeLink) bool {
			return l.Rel == nodeInfoRel && l.Href == fedBase+"/nodeinfo/2.1"
		})
		checks.True("NodeInfo's discovery links NodeInfo 2.1", found, harness.Clip(string(resp.Body)))
	}
	resp, err = f.get(ctx, "/nodeinfo/2.1", nil)
	harness.Answers(tb, "NodeInfo answers 200", http.StatusOK, resp, err)
	if err != nil || resp.Status != http.StatusOK {
		return
	}
	var doc struct {
		Version  string `json:"version"`
		Software struct {
			Name string `json:"name"`
		} `json:"software"`
		Protocols []string `json:"protocols"`
	}
	if err := json.Unmarshal(resp.Body, &doc); err != nil {
		checks.True("NodeInfo is JSON", false, err.Error())
		return
	}
	harness.Equal(checks, "NodeInfo is version 2.1", "2.1", doc.Version)
	harness.Equal(checks, "NodeInfo names the software", "pisati", doc.Software.Name)
	checks.True("NodeInfo lists ActivityPub", slices.Contains(doc.Protocols, "activitypub"), fmt.Sprint(doc.Protocols))
}

// TestKeysNeverLogged makes the site's key and the blog's, replaces both,
// and has the site answer a request signed by a key it cannot fetch.
// What the container's log holds is then looked through for a key: no
// private key's header, no body of either public key's PEM, no sealed
// private key as the database holds it in any of its spellings, and no
// byte of the main key. None of it is shown.
func TestKeysNeverLogged(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()
	checks := harness.NewChecks(t)
	f, ok := federate(ctx, t, checks, e, image, stateMount(t, e), "kit")
	if !ok {
		return
	}

	resp, err := f.get(ctx, "/actor", http.Header{"Accept": {activityType}})
	harness.Answers(t, "the site's actor answers 200, which makes the site's key", http.StatusOK, resp, err)
	var told strings.Builder
	for _, target := range []string{"site", f.sc.name} {
		res, err := f.s.C.Exec(ctx, nil, binary, "federation", "rotate-key", target)
		if err != nil || res.Code != 0 {
			checks.True("pisati federation rotate-key "+target+" replaces the key", false, fmt.Sprintf("%v, exit %d", err, res.Code))
			return
		}
		told.Write(res.Stdout)
		told.Write(res.Stderr)
	}
	header, err := signedHeader(f.actor(), newSigner(t), time.Now(), httpsig.SignCavage)
	if err != nil {
		checks.True("the request is signed", false, err.Error())
		return
	}
	header["Host"] = []string{fedHost}
	resp, err = f.s.Get(ctx, f.actor(), header)
	harness.Answers(t, "GET the blog's actor, signed by a key that cannot be fetched, answers 503",
		http.StatusServiceUnavailable, resp, err)

	files, ok := stopAndCopy(ctx, t, checks, e, f.s.C, "the federating container")
	if !ok {
		return
	}
	logs, err := f.s.C.Logs(ctx)
	if err != nil {
		checks.True("the container's log can be read", false, err.Error())
		return
	}
	checks.True("the container logged something", logs != "", "")
	harness.Lacks(t, "serve's log holds no private key's header", "PRIVATE KEY", logs)
	harness.Lacks(t, "what the key commands told holds no private key's header", "PRIVATE KEY", told.String())

	secrets, ok := keysIn(ctx, t, checks, files)
	if !ok {
		return
	}
	for _, sec := range secrets {
		lacksSecret(checks, "serve's log never holds "+sec.what, sec.value, logs)
		lacksSecret(checks, "what the key commands told never holds "+sec.what, sec.value, told.String())
	}
}

// minSecret is the shortest text keysIn takes for a key's: a shorter one
// is no key, and would match by chance.
const minSecret = 16

// keysIn returns what a log must never hold of the keys in the state
// files: the body of each public key's PEM, each line of it, the sealed
// private key of each actor, and the main key, each in the spellings
// spelled returns. It reports whether it found the keys it looks for: the
// site's and the blog's, once each at least, and the main key.
func keysIn(ctx context.Context, tb testing.TB, checks *harness.Checks, files map[string]copied) ([]secret, bool) {
	tb.Helper()
	main, found := files[mainKey]
	checks.True("the state holds the main key", found && len(main.data) >= minSecret, "")
	secrets := spelled("the main key", main.data)

	file, found := files[database]
	if !found {
		checks.True("the state holds the database", false, "")
		return nil, false
	}
	db, err := openCopy(tb, "keys", file.data)
	if err != nil {
		checks.True("the database copy opens", false, err.Error())
		return nil, false
	}
	rows, err := db.QueryContext(ctx, `SELECT public_id, public_key, private_key FROM local_actors`)
	if err != nil {
		checks.True("the database's actors can be read", false, err.Error())
		return nil, false
	}
	defer func() {
		if err := rows.Close(); err != nil {
			tb.Errorf("close the actors: %v", err)
		}
	}()
	actors := 0
	for rows.Next() {
		var id string
		var public sql.NullString
		var sealed []byte
		if err := rows.Scan(&id, &public, &sealed); err != nil {
			checks.True("an actor's row can be read", false, err.Error())
			return nil, false
		}
		if !public.Valid || len(sealed) < minSecret {
			continue
		}
		actors++
		secrets = append(secrets, spelled("the sealed private key of actor "+id, sealed)...)
		var body []string
		for line := range strings.Lines(public.String) {
			if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "-----") {
				body = append(body, line)
			}
		}
		for i, line := range body {
			secrets = append(secrets, secret{fmt.Sprintf("line %d of the public key of actor %s", i+1, id), line})
		}
		secrets = append(secrets, secret{"the body of the public key of actor " + id, strings.Join(body, "")})
	}
	if err := rows.Err(); err != nil {
		checks.True("the database's actors can be read", false, err.Error())
		return nil, false
	}
	// The site's and the blog's.
	checks.True("the database holds a key for the site's actor and the blog's", actors >= 2, strconv.Itoa(actors))
	return secrets, actors >= 2 && len(main.data) >= minSecret
}

// spelled returns data, a secret named what, as text, when it is text,
// and in each encoding a log would write it in: base64, standard and URL,
// padded and not, and hex.
func spelled(what string, data []byte) []secret {
	var out []secret
	if text := strings.TrimSpace(string(data)); utf8.ValidString(text) && len(text) >= minSecret {
		out = append(out, secret{what + ", as text", text})
	}
	return append(out,
		secret{what + ", in base64", strings.TrimRight(base64.StdEncoding.EncodeToString(data), "=")},
		secret{what + ", in URL-safe base64", strings.TrimRight(base64.URLEncoding.EncodeToString(data), "=")},
		secret{what + ", in hex", hex.EncodeToString(data)},
	)
}
