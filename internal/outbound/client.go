// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package outbound

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ErrAddressRefused is a request the Client will not send: its
// URL's scheme, or a redirect's, is not http or https, or its host has
// no address but ones the client refuses. Do's error for one wraps it.
var ErrAddressRefused = errors.New("address refused")

// ErrTooLarge is a response larger than the Client takes: a body
// longer than Options.MaxBody, which fails to read past the limit
// with an error wrapping it, or a header over 64 KiB, for which Do's
// error wraps it.
var ErrTooLarge = errors.New("response too large")

// ErrTooManyRedirects is a request that is redirected more often than
// Options.MaxRedirects allows. Do's error for one wraps it.
var ErrTooManyRedirects = errors.New("too many redirects")

// Options are how a Client sends. New refuses options with any field
// outside its range, the zero Options included. DefaultOptions returns
// the values a program sends with unless it knows better.
type Options struct {
	// Timeout bounds a whole exchange: looking up the host, connecting,
	// the request, every redirect, and reading the response's body.
	// Positive.
	Timeout time.Duration
	// MaxBody is how many bytes of a response's body may be read.
	// Positive.
	MaxBody ByteLimit
	// MaxRedirects is how many redirects a request follows: 0 follows
	// none. Not negative.
	MaxRedirects int
	// Lookup returns the addresses of a host name, in the order they are
	// to be tried. Nil, the default, asks the system's resolver. Tests set
	// it, so that no name is looked up on the network.
	Lookup func(ctx context.Context, host string) ([]netip.Addr, error)
	// Connect opens a connection to an address the client's check has
	// passed, or to an address of the exempt host: an IP address and
	// port, never a name. ctx bounds the connecting alone. Nil, the
	// default, dials with a net.Dialer whose Control checks the address
	// again, on the socket about to connect, and the exempt host's with
	// one that has no Control. Tests set it, to reach a server on
	// loopback, or none, without leaving the machine.
	Connect func(ctx context.Context, network string, to netip.AddrPort) (net.Conn, error)
	// Exempt is the one host and port the client connects to whatever
	// addresses its name has, as ExemptHost says. The zero ExemptHost,
	// the default, exempts nothing.
	Exempt ExemptHost
	// RootCAs are the certificate authorities an https server's
	// certificate must chain to. Nil, the default, trusts the system's
	// roots. Tests set it, to trust a server of their own.
	RootCAs *x509.CertPool
	// Redirect, when not nil, is called for each redirect the client's own
	// checks pass, before anything is sent to it, with the request about
	// to be sent and the ones sent before it, oldest first, as
	// http.Client's CheckRedirect is. A change it makes to the request is
	// sent; an error it returns stops the redirect, and Do's error wraps
	// it. Nil, the default, follows every redirect the checks pass.
	Redirect func(req *http.Request, via []*http.Request) error
}

// DefaultOptions returns the default Options: a
// 10 s timeout, 1 MiB of response body, and up to 3 redirects.
func DefaultOptions() Options {
	return Options{Timeout: 10 * time.Second, MaxBody: 1 << 20, MaxRedirects: 3}
}

// problems returns an error for each field of o outside its range.
func (o Options) problems() []error {
	var errs []error
	const made = "outbound.New"
	if o.Timeout <= 0 {
		errs = append(errs, badOptions(made, "Timeout is %v, but it must be longer than 0", o.Timeout))
	}
	if o.MaxBody <= 0 {
		errs = append(errs, badOptions(made, "MaxBody is %d, but it must be at least 1", o.MaxBody))
	}
	if o.MaxRedirects < 0 {
		errs = append(errs, badOptions(made, "MaxRedirects is %d, but it must be 0 or more", o.MaxRedirects))
	}
	return errs
}

// Client is a client for outbound requests, which refuses private and
// reserved addresses. Make one with New; it is safe for concurrent use.
// The zero Client sends nothing: its Do returns an error. A Client:
//   - sends only http and https URLs;
//   - connects only to addresses outside the ranges below: a host's
//     addresses are looked up as each connection is made, the refused
//     ones skipped, and the rest tried in turn, each given Timeout divided
//     by how many are left, so that one that never answers leaves time for
//     the others, and a name whose answer changes between lookups is
//     checked on every connection it makes;
//   - reads an IPv4-mapped address (::ffff:0:0/96), the way a dual-stack
//     socket spells IPv4, as the IPv4 address it maps;
//   - checks each redirect as a request, then asks Options.Redirect, and
//     follows one as net/http does: a 301, 302 or 303 sends the next
//     request as a GET with no body, and a 307 or 308 with the method and
//     the body of the one before;
//   - checks a request to Options.Exempt's host and port for its scheme
//     alone, and connects it to any of its addresses; checks a redirect
//     from that host to any other as any request; and refuses a redirect
//     onto it from any other host, as only a request that begins there is
//     exempt;
//   - bounds how long an exchange takes and how much of an answer it
//     reads, and takes a response's header of up to 64 KiB;
//   - uses no proxy, whatever the environment says.
//
// The ranges it refuses, each whole, with the few globally reachable
// service addresses some hold, none of which serves the web: every range
// IANA's two special-purpose registries list, the deprecated ones
// included, and four globally reachable ones that serve only the AS112
// DNS sink and AMT multicast tunnelling:
//
//   - IPv4: 0.0.0.0/8, which holds the unspecified address, 10.0.0.0/8,
//     100.64.0.0/10, 127.0.0.0/8, 169.254.0.0/16, 172.16.0.0/12,
//     192.0.0.0/24, 192.0.2.0/24, 192.31.196.0/24, 192.52.193.0/24,
//     192.88.99.0/24, 192.168.0.0/16, 192.175.48.0/24, 198.18.0.0/15,
//     198.51.100.0/24, 203.0.113.0/24, 224.0.0.0/4 and 240.0.0.0/4;
//   - IPv6: every address outside 2000::/3, the global unicast space,
//     but NAT64's, and within it 2001::/23, which holds Teredo and
//     2001:2::/48, 2001:db8::/32, 2620:4f:8000::/48 and 3fff::/20.
//     Outside 2000::/3 lie, among others, the unspecified, loopback,
//     IPv4-compatible and IPv4-translated addresses, the unique local,
//     link-local, site-local and multicast ranges, 100::/64,
//     100:0:0:1::/64, 5f00::/16, and 64:ff9b:1::/48, the local-use
//     translation prefix, which embeds an IPv4 address wherever the local
//     network chooses;
//   - a NAT64 address (64:ff9b::/96), whose last 32 bits are the IPv4
//     address it reaches, or a 6to4 address (2002::/16), when the IPv4
//     address it embeds is refused above. A NAT64 address that embeds a
//     public IPv4 address is allowed, so that an IPv6-only network can
//     reach IPv4 hosts through its translator.
type Client struct {
	client *http.Client
	check  addressCheck
	exempt ExemptHost
	lookup func(ctx context.Context, host string) ([]netip.Addr, error)
	// connect connects to an address the check has passed, and
	// connectExempt to an address of the exempt host, which no check
	// judges.
	connect, connectExempt func(ctx context.Context, network string, to netip.AddrPort) (net.Conn, error)
	timeout                time.Duration
	maxBody                int64
}

// New returns a Client that sends within o's bounds.
// It returns an error wrapping ErrInvalid, naming every problem at once,
// when o has a field outside its range.
func New(o Options) (*Client, error) {
	if err := errors.Join(o.problems()...); err != nil {
		return nil, err
	}
	c := &Client{
		check:         newAddressCheck(),
		exempt:        o.Exempt,
		lookup:        o.Lookup,
		connect:       o.Connect,
		connectExempt: o.Connect,
		timeout:       o.Timeout,
		maxBody:       int64(o.MaxBody),
	}
	if c.lookup == nil {
		c.lookup = systemLookup
	}
	if c.connect == nil {
		d := &net.Dialer{Control: c.check.control}
		c.connect = func(ctx context.Context, network string, to netip.AddrPort) (net.Conn, error) {
			return d.DialContext(ctx, network, to.String())
		}
		// The exempt host's addresses may be private, so its dialer has
		// no Control to refuse them; dial uses it for that host alone.
		var exempt net.Dialer
		c.connectExempt = func(ctx context.Context, network string, to netip.AddrPort) (net.Conn, error) {
			return exempt.DialContext(ctx, network, to.String())
		}
	}
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	protocols.SetHTTP2(true)
	maxRedirects, hook := o.MaxRedirects, o.Redirect
	c.client = &http.Client{
		Transport: &http.Transport{
			// Never http.ProxyFromEnvironment: the environment is main's
			// to read, and a proxy would connect where the check cannot
			// see.
			Proxy:       nil,
			DialContext: c.dial,
			// Nil RootCAs trusts the system's roots, as a nil config does;
			// the minimum version is the client's default.
			TLSClientConfig: &tls.Config{RootCAs: o.RootCAs, MinVersion: tls.VersionTLS12},
			// The transport bounds a handshake only when told to.
			TLSHandshakeTimeout:    o.Timeout,
			MaxResponseHeaderBytes: maxResponseHeader,
			// The rest are http.DefaultTransport's.
			MaxIdleConns:          100,
			IdleConnTimeout:       90 * time.Second,
			ExpectContinueTimeout: time.Second,
			Protocols:             &protocols,
		},
		Timeout: o.Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				return newError(ErrTooManyRedirects, "the request was redirected more than %s: each answer "+
					"told the guard to ask another URL instead, and the guard follows no more than %s",
					count(int64(maxRedirects), "time", "times"),
					count(int64(maxRedirects), "such answer", "such answers"))
			}
			// Only a request that begins at the exempt host is exempt: a
			// redirect onto it from another host is refused, so that no
			// other host can send a request through to it.
			if c.exempt.coversURL(req.URL) && !c.exempt.coversURL(via[0].URL) {
				return newError(ErrAddressRefused, "the request was redirected onto the host exempt from the address "+
					"check from another host, and only a request that begins at that host is exempt")
			}
			if err := c.checkURL(req.URL); err != nil {
				return err
			}
			if hook != nil {
				return hook(req, via)
			}
			return nil
		},
	}
	return c, nil
}

// checkURL refuses u as the address check does, but that the exempt
// host's URL is checked for its scheme alone.
func (c *Client) checkURL(u *url.URL) error {
	if c.exempt.coversURL(u) {
		return addressCheck{}.scheme(u)
	}
	return c.check.url(u)
}

// Do sends req, with ctx in place of its own context, and returns the
// response, as http.Client's Do does. Before anything is looked up, it
// refuses, with an error wrapping ErrAddressRefused, a URL whose scheme
// is not http or https, or whose host is an address the client refuses.
//
// The response's body fails to read past Options.MaxBody bytes,
// with an error wrapping ErrTooLarge, and closing it still works as
// ever. The caller closes it. The bytes counted are the ones the caller
// reads: a body the server gzips, which the transport asks for and
// decodes itself, counts once decoded. So that no caller is left to
// decode a body past the limit, Do refuses, with an error wrapping
// ErrInvalid, a request that sets Accept-Encoding.
func (c *Client) Do(ctx context.Context, req *http.Request) (*http.Response, error) {
	if c == nil || c.client == nil {
		return nil, errors.New("outbound.Client.Do was called on a client that outbound.New did not " +
			"make, " + bug)
	}
	if req == nil || req.URL == nil {
		return nil, errors.New("outbound.Client.Do was given a request with no URL, " + bug)
	}
	if err := c.admit(req); err != nil {
		return nil, err
	}
	resp, err := c.client.Do(req.WithContext(ctx)) //nolint:gosec // G704: this is the address-checked client; admit, CheckRedirect and dial check every URL and address
	if err != nil {
		return nil, c.sendError(err)
	}
	return c.hold(resp)
}

// admit refuses req, before anything is looked up, as Do says: a request
// that sets Accept-Encoding, and a URL the check refuses.
func (c *Client) admit(req *http.Request) error {
	for key := range req.Header {
		// Under any key the transport would send: a caller may write to
		// the map without canonicalising.
		if strings.EqualFold(key, "Accept-Encoding") {
			return newError(ErrInvalid, "outbound.Client.Do was given a request that sets Accept-Encoding, "+
				"%s: only a body that the transport decodes itself is held to MaxBody as it is read", bug)
		}
	}
	return c.checkURL(req.URL)
}

// sendError returns err, the transport's for a request it could not
// send, as Do returns it: one for a header over the limit wraps
// ErrTooLarge.
func (c *Client) sendError(err error) error {
	if headerTooLarge(err) {
		return newError(errors.Join(ErrTooLarge, err), "the server's answer has a header of more than %s, "+
			"which is more than the guard reads", byteCount(maxResponseHeader))
	}
	return err
}

// hold returns resp with its body held to MaxBody, or, closing it, an
// error wrapping ErrInvalid for a body the transport did not decode.
func (c *Client) hold(resp *http.Response) (*http.Response, error) {
	if !resp.Uncompressed && mayHaveBody(resp) && encoded(resp.Header) {
		return nil, errors.Join(newError(ErrInvalid, "the server sent its answer encoded as %q, which the guard does "+
			"not decode, so the guard does not read it", strings.Join(resp.Header.Values("Content-Encoding"), ", ")),
			resp.Body.Close())
	}
	resp.Body = &cappedBody{body: resp.Body, left: c.maxBody, limit: c.maxBody}
	return resp, nil
}

// headerTooLarge reports whether err is the transport's for a response
// header over its MaxResponseHeaderBytes. net/http has no error type or
// value for that, so this reads its message, HTTP/1's or HTTP/2's; the
// test of the cap fails should the message change.
func headerTooLarge(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "net/http: server response headers exceeded ") ||
		strings.Contains(msg, "http2: response header list larger than advertised limit")
}

// mayHaveBody reports whether resp can carry a body: it does not answer
// a HEAD, and its status is not one that has none. http.Client wraps
// even an empty body, so the body itself cannot tell.
func mayHaveBody(resp *http.Response) bool {
	switch {
	case resp.Request != nil && resp.Request.Method == http.MethodHead:
		return false
	case resp.StatusCode < http.StatusOK, resp.StatusCode == http.StatusNoContent, resp.StatusCode == http.StatusNotModified:
		return false
	}
	return resp.ContentLength != 0
}

// encoded reports whether h gives the body a content coding other than
// identity.
func encoded(h http.Header) bool {
	for _, v := range h.Values("Content-Encoding") {
		for coding := range strings.SplitSeq(v, ",") {
			if coding = strings.TrimSpace(coding); coding != "" && !strings.EqualFold(coding, "identity") {
				return true
			}
		}
	}
	return false
}

// CloseIdleConnections closes the connections c keeps open between
// requests, which ends the goroutines that serve them. Call it when
// the program shuts down. The zero Client has none.
func (c *Client) CloseIdleConnections() {
	if c == nil || c.client == nil {
		return
	}
	c.client.CloseIdleConnections()
}

// dial connects to address, a host and port, for the transport: to the
// first of the host's addresses the check passes that answers.
func (c *Client) dial(ctx context.Context, network, address string) (net.Conn, error) {
	// The transport dials on past the request it dials for, without the
	// request's deadline.
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return nil, wrapError(err, "the guard cannot connect to %q, which is not written as host:port", address)
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		return nil, newError(nil, "the guard cannot connect to %q, whose port is not a number from 0 to 65535", address)
	}
	addrs, err := c.addresses(ctx, host)
	if err != nil {
		return nil, err
	}
	connect, exempt := c.connect, c.exempt.covers(host, portText)
	if exempt {
		connect = c.connectExempt
	}
	var allowed []netip.AddrPort
	for _, a := range addrs {
		if a = plain(a); exempt || c.check.allows(a) {
			allowed = append(allowed, netip.AddrPortFrom(a, uint16(port)))
		}
	}
	if len(allowed) == 0 {
		return nil, newError(ErrAddressRefused, "the guard does not connect to %s, because each of its addresses, %v, is "+
			"private or reserved", host, addrs)
	}
	errs := make([]error, 0, len(allowed))
	for i, to := range allowed {
		attempt, stop := context.WithTimeout(ctx, c.timeout/time.Duration(len(allowed)-i))
		conn, err := connect(attempt, network, to)
		stop()
		if err == nil {
			return conn, nil
		}
		errs = append(errs, wrapError(err, "the guard cannot connect to %v, an address of %s", to, host))
	}
	return nil, errors.Join(errs...)
}

// addresses returns the addresses of host: itself when it is an address,
// and otherwise what a lookup returns.
func (c *Client) addresses(ctx context.Context, host string) ([]netip.Addr, error) {
	if a, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{a}, nil
	}
	addrs, err := c.lookup(ctx, host)
	if err != nil {
		return nil, wrapError(err, "the guard cannot look up the addresses of %s", host)
	}
	if len(addrs) == 0 {
		return nil, newError(nil, "the guard looked up %s, and found no address for it", host)
	}
	return addrs, nil
}

// systemLookup returns host's addresses from the system's resolver.
func systemLookup(ctx context.Context, host string) ([]netip.Addr, error) {
	var r net.Resolver
	return r.LookupNetIP(ctx, "ip", host)
}

// maxResponseHeader bounds a response's header: 64 KiB, as much
// as an HTTP server commonly takes of a request's.
const maxResponseHeader = 64 << 10

// addressCheck says which addresses a Client may connect to.
type addressCheck struct {
	// refused4 is refused outright. Of IPv6, only global6 may be
	// connected to, less refused6, and NAT64's addresses.
	refused4, refused6 []netip.Prefix
	global6            netip.Prefix
	// nat64 and sixToFour embed an IPv4 address, which is checked in
	// turn.
	nat64, sixToFour netip.Prefix
}

// newAddressCheck returns the check Client's doc describes.
func newAddressCheck() addressCheck {
	parse := func(prefixes ...string) []netip.Prefix {
		out := make([]netip.Prefix, 0, len(prefixes))
		for _, p := range prefixes {
			out = append(out, netip.MustParsePrefix(p))
		}
		return out
	}
	return addressCheck{
		refused4: parse(
			"0.0.0.0/8",       // this network, with the unspecified address (RFC 791)
			"10.0.0.0/8",      // private (RFC 1918)
			"100.64.0.0/10",   // shared address space (RFC 6598)
			"127.0.0.0/8",     // loopback (RFC 1122)
			"169.254.0.0/16",  // link-local (RFC 3927)
			"172.16.0.0/12",   // private (RFC 1918)
			"192.0.0.0/24",    // IETF protocol assignments (RFC 6890)
			"192.0.2.0/24",    // documentation, TEST-NET-1 (RFC 5737)
			"192.31.196.0/24", // AS112 DNS sink (RFC 7535)
			"192.52.193.0/24", // AMT multicast tunnelling (RFC 7450)
			"192.88.99.0/24",  // deprecated 6to4 relay anycast (RFC 7526)
			"192.168.0.0/16",  // private (RFC 1918)
			"192.175.48.0/24", // direct delegation AS112 service (RFC 7534)
			"198.18.0.0/15",   // benchmarking (RFC 2544)
			"198.51.100.0/24", // documentation, TEST-NET-2 (RFC 5737)
			"203.0.113.0/24",  // documentation, TEST-NET-3 (RFC 5737)
			"224.0.0.0/4",     // multicast (RFC 5771)
			"240.0.0.0/4",     // reserved, with the broadcast address (RFC 1112, RFC 919)
		),
		// The special-purpose ranges inside 2000::/3: every other one,
		// IPv4-mapped addresses aside, lies outside it.
		refused6: parse(
			"2001::/23",         // IETF protocol assignments, with Teredo and benchmarking (RFC 2928)
			"2001:db8::/32",     // documentation (RFC 3849)
			"2620:4f:8000::/48", // direct delegation AS112 service (RFC 7534)
			"3fff::/20",         // documentation (RFC 9637)
		),
		global6:   netip.MustParsePrefix("2000::/3"),     // global unicast (RFC 4291)
		nat64:     netip.MustParsePrefix("64:ff9b::/96"), // the NAT64 well-known prefix (RFC 6052)
		sixToFour: netip.MustParsePrefix("2002::/16"),    // 6to4 (RFC 3056)
	}
}

// allows reports whether a Client may connect to a.
func (k addressCheck) allows(a netip.Addr) bool {
	// Unmapping checks an IPv4-mapped address as the IPv4 address it is.
	a = plain(a)
	if a.Is6() {
		b := a.As16()
		switch {
		// Ahead of the rule on 2000::/3, which NAT64's prefix lies outside.
		case k.nat64.Contains(a):
			a = netip.AddrFrom4([4]byte(b[12:16]))
		case !k.global6.Contains(a), slices.ContainsFunc(k.refused6, func(p netip.Prefix) bool { return p.Contains(a) }):
			return false
		case k.sixToFour.Contains(a):
			a = netip.AddrFrom4([4]byte(b[2:6]))
		default:
			return true
		}
	}
	return a.Is4() && !slices.ContainsFunc(k.refused4, func(p netip.Prefix) bool { return p.Contains(a) })
}

// url refuses u when its scheme is not http or https, or its host is an
// address the check refuses. A host name is checked as it is connected
// to.
func (k addressCheck) url(u *url.URL) error {
	if err := k.scheme(u); err != nil {
		return err
	}
	if a, err := netip.ParseAddr(u.Hostname()); err == nil && !k.allows(a) {
		return newError(ErrAddressRefused, "the guard does not send requests to %v, because it is a private or reserved "+
			"address", plain(a))
	}
	return nil
}

// scheme refuses u when its scheme is not http or https. It reads no
// field of k.
func (addressCheck) scheme(u *url.URL) error {
	switch {
	case u.Scheme == "":
		return newError(ErrAddressRefused, "the guard sends requests only to http and https URLs, and this URL does "+
			"not start with http:// or https://")
	case u.Scheme != "http" && u.Scheme != "https":
		return newError(ErrAddressRefused, "the guard sends requests only to http and https URLs, and not to one that "+
			"starts with %q", u.Scheme+":")
	}
	return nil
}

// control is the net.Dialer's Control: it refuses to connect a socket to
// an address the check refuses. The dialer calls it with the address
// about to be connected to. dial has already checked that address, so
// control never refuses one today, and no test can make it: it is a
// second guard on the socket itself, should a change to dial ever hand
// the dialer an address unchecked.
func (k addressCheck) control(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return newError(ErrAddressRefused, "the guard does not connect to %q, which is not an address and a port", address)
	}
	if !k.allows(ap.Addr()) {
		return newError(ErrAddressRefused, "the guard does not connect to %v, because it is a private or reserved address",
			plain(ap.Addr()))
	}
	return nil
}

// cappedBody is a response body that fails to read, with an error
// wrapping ErrTooLarge, once more than limit bytes of it would be read.
type cappedBody struct {
	body io.ReadCloser
	// left is how many more bytes may be read.
	left, limit int64
	// err, once the limit is passed, is what every Read returns.
	err error
}

func (b *cappedBody) Read(p []byte) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	if len(p) == 0 {
		return 0, nil
	}
	// One byte more than may be read tells a body of exactly the limit
	// from a longer one. The comparison subtracts from len(p), which is
	// positive here, as adding to a b.left of math.MaxInt64 would wrap.
	if int64(len(p))-1 > b.left {
		p = p[:b.left+1]
	}
	n, err := b.body.Read(p)
	if int64(n) <= b.left {
		b.left -= int64(n)
		return n, err
	}
	n = int(b.left)
	b.left = 0
	b.err = newError(ErrTooLarge, "the server's answer has a body of more than %s, which is more than the guard "+
		"reads", byteCount(b.limit))
	return n, b.err
}

// Close closes the body.
func (b *cappedBody) Close() error {
	return b.body.Close()
}

// plain returns a without its zone, and unmapped from IPv6 when it is an
// IPv4 address.
func plain(a netip.Addr) netip.Addr {
	return a.WithZone("").Unmap()
}
