// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/ci/harness"
)

// Where Gopher is, in the image, when it is on: the port Pisati listens on,
// the settings that turn it on, and the contact address it gives out.
const (
	gopherPort    = 7070
	gopherContact = "me@example.org"
	// gopherHost is the host name a reader that is not a container here
	// is told to connect to.
	gopherHost = "gopher.example.org"

	gopherListenVar  = "PISATI_GOPHER_LISTEN"
	gopherHostVar    = "PISATI_GOPHER_HOST"
	gopherPortVar    = "PISATI_GOPHER_PORT"
	gopherContactVar = "PISATI_GOPHER_CONTACT"
)

// gopherEnv returns the environment of a serving container with Gopher
// on, which tells readers to connect to host.
func gopherEnv(host string) map[string]string {
	env := maps.Clone(pisatiEnv())
	env[gopherListenVar] = ":" + strconv.Itoa(gopherPort)
	env[gopherHostVar] = host
	env[gopherPortVar] = strconv.Itoa(gopherPort)
	env[gopherContactVar] = gopherContact
	return env
}

// What the Gopher tests' one blog holds: its post's text, which has a
// letter with an accent, a Han character and a tag, and the word a search
// finds it by.
const (
	gopherPostText = "Café lights on the 海 shore. The keeper writes letters home. #harbour"
	gopherWord     = "keeper"
	gopherTag      = "harbour"
	gopherWriter   = "gia"
)

// gopherSeed serves image on state with Gopher off, as an operator's site
// is before the switch: its writer, who is the blog's, publishes the
// post, offers the blog over Gopher and turns the reader on, which the
// top menu's list needs. It stops the container, and returns the blog.
func gopherSeed(ctx context.Context, tb testing.TB, checks *harness.Checks, e harness.Engine, image string, state harness.Mount,
) (scene, bool) {
	tb.Helper()
	s, err := e.Serve(ctx, tb, &harness.ServeSpec{Run: serving(image, state), AppPort: appPort})
	if err != nil {
		checks.True("the container serves", false, err.Error())
		return scene{}, false
	}
	sc, v, ok := publishText(ctx, tb, checks, s, gopherWriter, modeMulti, gopherPostText)
	if !ok {
		return sc, false
	}
	form := settingsForm(sc.name, "public", "")
	form.Set("gopher", "on")
	resp, err := v.post(ctx, "/blogs/"+sc.id+"/settings", form)
	if !shown(tb, checks, "the settings of "+sc.name+", sent with the Gopher box ticked,", resp, err) {
		return sc, false
	}
	res, err := s.C.Exec(ctx, nil, binary, "settings", "set", "reader", "on")
	if err != nil || res.Code != 0 {
		checks.True("pisati settings set reader on turns the reader on", false, fmt.Sprintf("%v, exit %d", err, res.Code))
		return sc, false
	}
	return sc, stopped(ctx, tb, checks, e, s)
}

// gopherAsk sends the line request to a Gopher server at addr, as a plain
// client does, and returns what it answers up to the end of the
// connection.
func gopherAsk(ctx context.Context, addr, request string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return "", err
	}
	defer conn.Close() //nolint:errcheck // the answer is read already
	if dl, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(dl); err != nil {
			return "", err
		}
	}
	if _, err := conn.Write([]byte(request + "\r\n")); err != nil {
		return "", err
	}
	b, err := io.ReadAll(conn)
	return string(b), err
}

// TestGopherOffInTheImage serves the default settings, which have no
// gopher section: the container listens on its two ports and no others,
// and a connection to 7070 inside it is refused. pisati settings show
// says Gopher is off.
func TestGopherOffInTheImage(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()

	s, err := e.Serve(ctx, t, &harness.ServeSpec{Run: serving(image, stateMount(t, e)), AppPort: appPort})
	checks := harness.NewChecks(t)
	if err != nil {
		checks.True("the container serves", false, err.Error())
		return
	}
	records, err := s.Probe.Run(ctx, "assert-listeners", strconv.Itoa(appPort), strconv.Itoa(healthPort))
	if err != nil {
		checks.True("the probe reads the container's sockets", false, err.Error())
		return
	}
	checks.Records(records)
	_, err = s.Probe.HTTP(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", gopherPort), nil, "")
	checks.True("a connection to port "+strconv.Itoa(gopherPort)+" inside the container is refused", err != nil, "")

	show, err := s.C.Exec(ctx, nil, binary, "settings", "show")
	if err != nil {
		checks.True("pisati settings show runs", false, err.Error())
		return
	}
	harness.Equal(checks, "pisati settings show exits 0", 0, show.Code)
	harness.Contains(t, "pisati settings show says Gopher is off", "gopher: off (no gopher section)", string(show.Stdout))
}

// TestRefusesHalfAGopherSection starts serve with gopher.listen set and
// the other three gopher settings missing: serve must exit 1 before it
// serves, naming each missing setting.
func TestRefusesHalfAGopherSection(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	spec := serving(image, stateMount(t, e))
	spec.Network = "none"
	spec.Env = maps.Clone(pisatiEnv())
	spec.Env[gopherListenVar] = ":" + strconv.Itoa(gopherPort)
	stderr := refuses(t, e, &spec, "gopher.host")
	for _, key := range []string{"gopher.host", "gopher.port", "gopher.contact"} {
		harness.Contains(t, "serve's stderr names the missing "+key, key+" ", stderr)
	}
	harness.Contains(t, "serve's stderr says what to do",
		"Set all four gopher settings to turn Gopher on, or remove them all", stderr)
}

// gopherPublished starts the image on a state that gopherSeed filled,
// with Gopher on, and its Gopher port published on the host's loopback,
// and returns the address that reaches it.
func gopherPublished(ctx context.Context, tb testing.TB, checks *harness.Checks, e harness.Engine, image string, state harness.Mount,
) (string, bool) {
	tb.Helper()
	spec := serving(image, state)
	spec.Env = gopherEnv(gopherHost)
	spec.Publish = []string{"127.0.0.1::" + strconv.Itoa(gopherPort)}
	spec.Extra = logDriver(e)
	c, err := e.Start(ctx, tb, &spec)
	if err != nil {
		checks.True("the container with Gopher on starts", false, err.Error())
		return "", false
	}
	ins, err := c.Inspect(ctx)
	if err != nil {
		checks.True("the engine reports the container's ports", false, err.Error())
		return "", false
	}
	addr, ok := ins.Ports[strconv.Itoa(gopherPort)+"/tcp"]
	checks.True("the Gopher port is published", ok, fmt.Sprint(ins.Ports))
	return addr, ok
}

// TestGopherInTheImage has the image serve Gopher, on a site whose writer
// published a post, and asks the port as a plain client does: the top
// menu lists the blog, the blog's menu lists the post, the post is the
// text with its accented and Han letters, and a search finds it. Strict
// reading of the answers is the unit tests' and the Minnesota client's.
func TestGopherInTheImage(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()
	state := stateMount(t, e)
	checks := harness.NewChecks(t)

	sc, ok := gopherSeed(ctx, t, checks, e, image, state)
	if !ok {
		return
	}
	addr, ok := gopherPublished(ctx, t, checks, e, image, state)
	if !ok {
		return
	}
	var top string
	err := harness.Poll(ctx, harness.ServeWithin, time.Second, func(ctx context.Context) error {
		var err error
		top, err = gopherAsk(ctx, addr, "")
		if err == nil && top == "" {
			// The engine's proxy takes the connection before Pisati listens.
			err = errors.New("the connection was closed with no answer")
		}
		return harness.NotYet(err)
	})
	if err != nil {
		checks.True("the Gopher port answers", false, err.Error())
		return
	}
	harness.Contains(t, "the top menu lists the blog", sc.name, top)
	harness.Contains(t, "the top menu ends as a menu does", "\r\n.\r\n", top)
	for _, tc := range []struct{ what, request, want string }{
		{"the blog's menu lists the post", "/" + sc.name, postTitle},
		{"the post's text keeps its accent", "/" + sc.name + "/" + postSlug, "Café"},
		{"the post's text keeps its Han character", "/" + sc.name + "/" + postSlug, "海"},
		{"the tags menu lists the tag", "/" + sc.name + "/tags", gopherTag},
		{"a search finds the post", "/" + sc.name + "/search\t" + gopherWord, postTitle},
		{"an address with nothing at it says so", "/" + sc.name + "/no-such-post", "There is nothing at this address."},
	} {
		got, err := gopherAsk(ctx, addr, tc.request)
		if err != nil {
			checks.True(tc.what, false, err.Error())
			continue
		}
		harness.Contains(t, tc.what, tc.want, got)
	}
}

// buildClient builds the Minnesota client's image from test/gopherclient
// with the engine, and returns its name; tb's cleanup removes it.
func buildClient(ctx context.Context, tb testing.TB, e harness.Engine) (string, error) {
	tb.Helper()
	var id [6]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	name := "localhost/pisati-gopherclient:" + hex.EncodeToString(id[:])
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, e.Name(), "build", "--tag", name, "--file", "../gopherclient/Containerfile", "../gopherclient").CombinedOutput() //nolint:gosec // G204: the engine is the harness's own, and the rest constants
	if err != nil {
		return "", fmt.Errorf("%s build of the Gopher client: %w: %s", e.Name(), err, harness.Clip(string(out)))
	}
	tb.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		if out, err := exec.CommandContext(ctx, e.Name(), "rmi", "--force", name).CombinedOutput(); err != nil { //nolint:gosec // G204: as above
			tb.Logf("%s rmi %s: %v: %s", e.Name(), name, err, bytes.TrimSpace(out))
		}
	})
	return name, nil
}

// clientWithin bounds the Minnesota client's walk through the site.
const clientWithin = 10 * time.Minute

// TestMinnesotaClient has the University of Minnesota's Gopher client,
// in a container of its own, read the site as a person does, on a
// network it shares with the image and that has no route out: it opens
// the top menu, a blog, a post whose text holds an accented letter and a
// Han character, the blog's tags and a search, shows an item's
// attributes, which give the contact, and opens an address with nothing
// at it. The client's script, drive.py, exits 1 naming the step that
// failed.
func TestMinnesotaClient(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()
	state := stateMount(t, e)
	checks := harness.NewChecks(t)

	sc, ok := gopherSeed(ctx, t, checks, e, image, state)
	if !ok {
		return
	}
	client, err := buildClient(ctx, t, e)
	if err != nil {
		checks.True("the Gopher client's image is built", false, err.Error())
		return
	}
	network, err := e.Network(ctx, t, "", "", true)
	if err != nil {
		checks.True("a network with no route out is made", false, err.Error())
		return
	}

	// The host name readers are told to connect to is the image's own name
	// on the network.
	name := "pisati-gopher-" + strings.TrimPrefix(network, "harness-")
	spec := serving(image, state)
	spec.Name = name
	spec.Network = network
	spec.Env = gopherEnv(name)
	spec.Probe = &harness.ProbeSpec{}
	spec.Extra = logDriver(e)
	c, err := e.Start(ctx, t, &spec)
	if err != nil {
		checks.True("the container with Gopher on starts", false, err.Error())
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
	records, err := p.Run(ctx, "assert-listeners", strconv.Itoa(appPort), strconv.Itoa(healthPort), strconv.Itoa(gopherPort))
	if err != nil {
		checks.True("the probe reads the container's sockets", false, err.Error())
		return
	}
	checks.Records(records)

	runCtx, cancel := context.WithTimeout(ctx, clientWithin)
	defer cancel()
	res, err := e.Run(runCtx, t, &harness.RunSpec{
		Image: client, Network: network, Confine: harness.Contract(tmpfsSize),
		Env:        map[string]string{"HOME": "/tmp"},
		Entrypoint: []string{"python3", "-I", "/usr/local/bin/drive.py"},
		Args:       []string{name, strconv.Itoa(gopherPort), sc.name, gopherContact},
		Extra:      logDriver(e),
	})
	if err != nil {
		checks.True("the Gopher client runs", false, err.Error())
		return
	}
	t.Logf("the client's output:\n%s%s", res.Stdout, res.Stderr)
	harness.Equal(checks, "the client's script exits 0", 0, res.Code)
}
