// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package outbound

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// ExemptHost is one host and port that a Client connects to whatever
// addresses its name has, private ones included, as Options.Exempt
// names it: a service the program was told by its operator to reach, on
// the operator's own network. Only a request to exactly that host and
// port is exempt, judged as each request, each redirect and each
// connection is made: another name, the same name on another port, and
// a redirect from the exempt host to anywhere else are each checked as
// any other request is. The zero ExemptHost exempts nothing.
type ExemptHost struct {
	// hostport is the host, in lower case, and the port, written as
	// net.JoinHostPort writes them.
	hostport string
}

// NewExemptHost returns the ExemptHost of u's host and port: the port
// the scheme gives by default, 80 for http and 443 for https, when u
// names none, and the host in lower case. It returns an error wrapping
// ErrInvalid for a nil u, a scheme other than http and https, no host,
// and a port that is not a number from 1 to 65535.
func NewExemptHost(u *url.URL) (ExemptHost, error) {
	const made = "outbound.NewExemptHost"
	if u == nil {
		return ExemptHost{}, newError(ErrInvalid, "%s was given no URL, %s", made, bug)
	}
	var port string
	switch strings.ToLower(u.Scheme) {
	case "http":
		port = "80"
	case "https":
		port = "443"
	default:
		return ExemptHost{}, newError(ErrInvalid, "%s was given a URL whose scheme is not http or https, %s", made, bug)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return ExemptHost{}, newError(ErrInvalid, "%s was given a URL with no host, %s", made, bug)
	}
	if p := u.Port(); p != "" {
		n, err := strconv.ParseUint(p, 10, 16)
		if err != nil || n == 0 {
			return ExemptHost{}, newError(ErrInvalid, "%s was given a URL whose port is not a number from 1 to 65535, %s",
				made, bug)
		}
		port = p
	}
	return ExemptHost{hostport: net.JoinHostPort(host, port)}, nil
}

// String returns the host and port, as in idp.example:443 or
// [::1]:8443; "" for the zero ExemptHost.
func (e ExemptHost) String() string {
	return e.hostport
}

// covers reports whether host and port, as net.SplitHostPort gives
// them, are e's: never for the zero ExemptHost.
func (e ExemptHost) covers(host, port string) bool {
	return e.hostport != "" && net.JoinHostPort(strings.ToLower(host), port) == e.hostport
}

// coversURL reports whether u's host and port, the scheme's default port
// when it names none, are e's.
func (e ExemptHost) coversURL(u *url.URL) bool {
	if e.hostport == "" || u == nil {
		return false
	}
	port := u.Port()
	if port == "" {
		switch strings.ToLower(u.Scheme) {
		case "http":
			port = "80"
		case "https":
			port = "443"
		default:
			return false
		}
	}
	return e.covers(u.Hostname(), port)
}

// HTTPClient returns an *http.Client that sends as Do does, for a library
// that takes one: the same checks of every URL and address, every
// redirect's among them, the same exempt host, the same Timeout and
// redirect limit, a response body that fails to read past
// Options.MaxBody with an error wrapping ErrTooLarge, and the same
// refusals, wrapping ErrInvalid, of a request that sets Accept-Encoding
// and of a body the transport did not decode. Its connections are c's
// own, which c.CloseIdleConnections closes. The zero Client's sends
// nothing: each request it is given is an error.
func (c *Client) HTTPClient() *http.Client {
	if c == nil || c.client == nil {
		return &http.Client{Transport: refuseAll{}}
	}
	return &http.Client{
		Transport:     &capped{client: c, next: c.client.Transport},
		Timeout:       c.client.Timeout,
		CheckRedirect: c.client.CheckRedirect,
	}
}

// capped is HTTPClient's transport: each request checked, and each
// response held, as Do does, around the transport of c's own client.
type capped struct {
	client *Client
	next   http.RoundTripper
}

// RoundTrip sends req, once its URL passes the check and it sets no
// Accept-Encoding, and returns the response with its body capped. A
// request refused has its body closed, as a RoundTripper must close it
// whether it sends it or not.
func (t *capped) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := t.client.admit(req); err != nil {
		return nil, errors.Join(err, closeBody(req))
	}
	resp, err := t.next.RoundTrip(req)
	if err != nil {
		return nil, t.client.sendError(err)
	}
	return t.client.hold(resp)
}

// refuseAll is the transport of the zero Client's HTTPClient. It closes
// the body of each request it refuses.
type refuseAll struct{}

func (refuseAll) RoundTrip(req *http.Request) (*http.Response, error) {
	return nil, errors.Join(
		errors.New("outbound.Client.HTTPClient was called on a client that outbound.New did not make, "+bug),
		closeBody(req))
}

// closeBody closes req's body, when it has one.
func closeBody(req *http.Request) error {
	if req.Body == nil {
		return nil
	}
	return req.Body.Close()
}
