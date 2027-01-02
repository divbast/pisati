// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/fedtest"
)

// pisatiBase is the address of the site whose requests the verifier
// checks.
const pisatiBase = "https://pisati.example"

// activityBody is the body of the POSTs the tests sign.
var activityBody = []byte(`{"type":"Follow"}`)

// verifying is a fetching world with a Verifier of the site at pisatiBase.
type verifying struct {
	*fetching
	v *app.Verifier
}

// newVerifying returns a verifier of a federation turned on, reaching a
// fediverse of hosts, whose clock is clock, or the test's when clock is
// nil.
func newVerifying(t *testing.T, clock func() time.Time, hosts ...string) *verifying {
	t.Helper()
	fx := newFetching(t, newFedWorldForFetch(t), fetchSetup{}, hosts...)
	if clock == nil {
		clock = time.Now
	}
	v, err := app.NewVerifier(app.VerifierDeps{
		Fetcher: fx.fetcher, Federation: fx.w.f, Base: baseURL(t, pisatiBase), Clock: clock,
	})
	if err != nil {
		t.Fatalf("NewVerifier: %v", err)
	}
	return &verifying{fetching: fx, v: v}
}

// verify parses r's signature and checks it with body.
func (vx *verifying) verify(t *testing.T, r *http.Request, body []byte) (app.Verified, error) {
	t.Helper()
	p, err := vx.v.Parse(t.Context(), r)
	if err != nil {
		return app.Verified{}, err
	}
	return p.Check(t.Context(), body)
}

// request returns a request of method for target, carrying body, as a
// server receives it.
func request(t *testing.T, method, target string, body []byte) *http.Request {
	t.Helper()
	return httptest.NewRequestWithContext(t.Context(), method, target, bytes.NewReader(body))
}

// signAs signs r, which carries body, with k in the scheme s at now.
func signAs(t *testing.T, r *http.Request, body []byte, k httpsig.Key, s httpsig.Scheme, now time.Time) {
	t.Helper()
	var err error
	switch s {
	case httpsig.Cavage:
		err = httpsig.SignCavage(r, body, k, now)
	case httpsig.RFC9421:
		err = httpsig.SignRFC9421(r, body, k, now)
	default:
		t.Fatalf("no scheme %d", s)
	}
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
}

// signed returns a request of method for target carrying body, signed by
// a in the scheme s now.
func signed(t *testing.T, a *fedtest.Account, s httpsig.Scheme, method, target string, body []byte) *http.Request {
	t.Helper()
	r := request(t, method, target, body)
	signAs(t, r, body, a.Key(), s, time.Now())
	return r
}

// wantBadSignature fails the test unless err is ErrBadSignature for the
// reason cause, and holds no account.
func wantBadSignature(t *testing.T, err, cause error) {
	t.Helper()
	wantErr(t, "verify", err, app.ErrBadSignature)
	if cause != nil && !errors.Is(err, cause) {
		t.Errorf("verify: %v, want it to wrap %v", err, cause)
	}
}

// TestVerifyAcceptsBothTargetsShapes: a request signed as Mastodon signs,
// with its key at its actor's fragment, and as GoToSocial does, with its
// key at its own address, verifies in both schemes, a GET and a POST, and
// names the account that owns the key.
func TestVerifyAcceptsBothTargetsShapes(t *testing.T) {
	t.Parallel()

	for _, shape := range []string{"mastodon", "gotosocial"} {
		for _, s := range []httpsig.Scheme{httpsig.Cavage, httpsig.RFC9421} {
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				t.Run(shape+" "+schemeName(s)+" "+method, func(t *testing.T) {
					t.Parallel()

					vx := newVerifying(t, nil, "social.example")
					alice := vx.fed.Account("social.example", "alice")
					if shape == "gotosocial" {
						alice.GoToSocialKey()
					}
					target, body := pisatiBase+"/users/someone?page=2", []byte(nil)
					if method == http.MethodPost {
						target, body = pisatiBase+"/inbox", activityBody
					}
					r := signed(t, alice, s, method, target, body)
					p, err := vx.v.Parse(t.Context(), r)
					if err != nil {
						t.Fatalf("Parse: %v", err)
					}
					if p.KeyHost() != "social.example" || p.KeyID().String() != alice.KeyID() {
						t.Errorf("Parse = key %q on %q, want alice's key on social.example", p.KeyID(), p.KeyHost())
					}
					got, err := p.Check(t.Context(), body)
					if err != nil {
						t.Fatalf("Check: %v", err)
					}
					if got.Scheme != s || got.Actor.IRI.String() != alice.ID() || got.Actor.Host != "social.example" || got.Actor.ID == 0 {
						t.Errorf("Check = %+v, want alice in scheme %d", got, s)
					}
				})
			}
		}
	}
}

// schemeName names s for a subtest.
func schemeName(s httpsig.Scheme) string {
	if s == httpsig.RFC9421 {
		return "rfc9421"
	}
	return "cavage"
}

// TestTargetIsTheBaseAndTheRequestURI: the target a signature is checked
// against is the site's base URL and the request's URI, whatever host the
// request or a proxy's fields name.
func TestTargetIsTheBaseAndTheRequestURI(t *testing.T) {
	t.Parallel()

	for _, s := range []httpsig.Scheme{httpsig.Cavage, httpsig.RFC9421} {
		t.Run(schemeName(s), func(t *testing.T) {
			t.Parallel()

			vx := newVerifying(t, nil, "social.example")
			alice := vx.fed.Account("social.example", "alice")
			signedFor := signed(t, alice, s, http.MethodGet, pisatiBase+"/users/someone?page=2", nil)
			r := request(t, http.MethodGet, "/users/someone?page=2", nil)
			r.Header = signedFor.Header.Clone()
			r.Host = "other.example"
			r.Header.Set("X-Forwarded-Host", "other.example")
			r.Header.Set("X-Forwarded-Proto", "http")
			r.Header.Set("Forwarded", "host=other.example;proto=http")
			if _, err := vx.verify(t, r, nil); err != nil {
				t.Errorf("a request signed for the site, received with other hosts named: %v, want it verified", err)
			}
		})
	}
}

// TestVerifyRefusesEachForgery: each forged, replayed or misattributed
// request is refused, for its own reason, with an error that names no
// account.
func TestVerifyRefusesEachForgery(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		// forge returns the request vx receives and the body it carries.
		forge func(t *testing.T, vx *verifying, alice, mallory *fedtest.Account) (*http.Request, []byte)
		// check checks the refusal; fetches is how many GETs alice's
		// server may receive; atParse says whether Parse refuses it,
		// before anything is fetched.
		check   func(t *testing.T, err error)
		fetches int
		atParse bool
	}{
		{
			name: "a signature by another account, naming alice's key",
			forge: func(t *testing.T, _ *verifying, alice, mallory *fedtest.Account) (*http.Request, []byte) {
				r := request(t, http.MethodPost, pisatiBase+"/inbox", activityBody)
				signAs(t, r, activityBody, httpsig.Key{ID: alice.KeyID(), Private: mallory.Key().Private}, httpsig.Cavage, time.Now())
				return r, activityBody
			},
			check:   func(t *testing.T, err error) { wantBadSignature(t, err, httpsig.ErrSignature) },
			fetches: 1,
		},
		{
			name: "a key its owner does not list back",
			forge: func(t *testing.T, _ *verifying, alice, _ *fedtest.Account) (*http.Request, []byte) {
				alice.NoKeyBackLink()
				return signed(t, alice, httpsig.Cavage, http.MethodPost, pisatiBase+"/inbox", activityBody), activityBody
			},
			check:   func(t *testing.T, err error) { wantBadSignature(t, err, app.ErrRemoteInvalid) },
			fetches: 1,
		},
		{
			name: "a GoToSocial key its owner does not list back",
			forge: func(t *testing.T, _ *verifying, alice, _ *fedtest.Account) (*http.Request, []byte) {
				alice.GoToSocialKey()
				alice.NoKeyBackLink()
				return signed(t, alice, httpsig.RFC9421, http.MethodPost, pisatiBase+"/inbox", activityBody), activityBody
			},
			check:   func(t *testing.T, err error) { wantBadSignature(t, err, app.ErrRemoteInvalid) },
			fetches: 2,
		},
		{
			name: "an actor that lists a key on another server",
			forge: func(t *testing.T, _ *verifying, alice, _ *fedtest.Account) (*http.Request, []byte) {
				alice.KeyElsewhere()
				return signed(t, alice, httpsig.Cavage, http.MethodGet, pisatiBase+"/users/someone", nil), nil
			},
			check:   func(t *testing.T, err error) { wantBadSignature(t, err, app.ErrRemoteInvalid) },
			fetches: 1,
		},
		{
			name: "another body than the one signed",
			forge: func(t *testing.T, _ *verifying, alice, _ *fedtest.Account) (*http.Request, []byte) {
				return signed(t, alice, httpsig.Cavage, http.MethodPost, pisatiBase+"/inbox", activityBody), []byte(`{"type":"Block"}`)
			},
			check:   func(t *testing.T, err error) { wantBadSignature(t, err, httpsig.ErrDigest) },
			fetches: 1,
		},
		{
			name: "another body than the one signed, RFC 9421",
			forge: func(t *testing.T, _ *verifying, alice, _ *fedtest.Account) (*http.Request, []byte) {
				return signed(t, alice, httpsig.RFC9421, http.MethodPost, pisatiBase+"/inbox", activityBody), []byte(`{"type":"Block"}`)
			},
			check:   func(t *testing.T, err error) { wantBadSignature(t, err, httpsig.ErrDigest) },
			fetches: 1,
		},
		{
			name: "a Digest changed to another body's",
			forge: func(t *testing.T, _ *verifying, alice, _ *fedtest.Account) (*http.Request, []byte) {
				other := []byte(`{"type":"Block"}`)
				r := signed(t, alice, httpsig.Cavage, http.MethodPost, pisatiBase+"/inbox", activityBody)
				r.Header.Set("Digest", httpsig.LegacyDigest(other))
				return r, other
			},
			check:   func(t *testing.T, err error) { wantBadSignature(t, err, httpsig.ErrSignature) },
			fetches: 1,
		},
		{
			name: "a Digest the signature does not cover",
			forge: func(t *testing.T, _ *verifying, alice, _ *fedtest.Account) (*http.Request, []byte) {
				return signedWithoutDigest(t, alice, activityBody), activityBody
			},
			check:   func(t *testing.T, err error) { wantBadSignature(t, err, httpsig.ErrCoverage) },
			fetches: 1,
		},
		{
			name: "a date 2 hours old",
			forge: func(t *testing.T, _ *verifying, alice, _ *fedtest.Account) (*http.Request, []byte) {
				r := request(t, http.MethodPost, pisatiBase+"/inbox", activityBody)
				signAs(t, r, activityBody, alice.Key(), httpsig.Cavage, time.Now().Add(-2*time.Hour))
				return r, activityBody
			},
			check:   func(t *testing.T, err error) { wantBadSignature(t, err, httpsig.ErrDate) },
			fetches: 1,
		},
		{
			name: "a created 2 hours old, RFC 9421",
			forge: func(t *testing.T, _ *verifying, alice, _ *fedtest.Account) (*http.Request, []byte) {
				r := request(t, http.MethodPost, pisatiBase+"/inbox", activityBody)
				signAs(t, r, activityBody, alice.Key(), httpsig.RFC9421, time.Now().Add(-2*time.Hour))
				return r, activityBody
			},
			check:   func(t *testing.T, err error) { wantBadSignature(t, err, httpsig.ErrDate) },
			fetches: 1,
		},
		{
			name: "a blocked host",
			forge: func(t *testing.T, vx *verifying, alice, _ *fedtest.Account) (*http.Request, []byte) {
				if _, err := vx.w.f.Block(t.Context(), app.ByOperator{}, domain(t, "social.example")); err != nil {
					t.Fatal(err)
				}
				return signed(t, alice, httpsig.Cavage, http.MethodPost, pisatiBase+"/inbox", activityBody), activityBody
			},
			check:   wantNotAdmitted,
			atParse: true,
		},
		{
			name: "a host not on the allow-list in that mode",
			forge: func(t *testing.T, vx *verifying, alice, _ *fedtest.Account) (*http.Request, []byte) {
				if _, err := vx.w.f.Allow(t.Context(), app.ByOperator{}, domain(t, "other.example")); err != nil {
					t.Fatal(err)
				}
				if _, err := vx.w.f.Change(t.Context(), func(s *federation.Settings) error {
					s.Mode = federation.ModeAllowList
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				return signed(t, alice, httpsig.RFC9421, http.MethodGet, pisatiBase+"/users/someone", nil), nil
			},
			check:   wantNotAdmitted,
			atParse: true,
		},
		{
			name: "a request signed for another server, received with that server named by a proxy's fields",
			forge: func(t *testing.T, _ *verifying, alice, _ *fedtest.Account) (*http.Request, []byte) {
				signedFor := signed(t, alice, httpsig.Cavage, http.MethodPost, "https://other.example/inbox", activityBody)
				r := request(t, http.MethodPost, "/inbox", activityBody)
				r.Header = signedFor.Header.Clone()
				r.Host = "other.example"
				r.Header.Set("X-Forwarded-Host", "other.example")
				r.Header.Set("X-Forwarded-Proto", "https")
				r.Header.Set("Forwarded", "host=other.example;proto=https")
				return r, activityBody
			},
			check:   func(t *testing.T, err error) { wantBadSignature(t, err, httpsig.ErrSignature) },
			fetches: 1,
		},
		{
			name: "a request signed for another server, RFC 9421",
			forge: func(t *testing.T, _ *verifying, alice, _ *fedtest.Account) (*http.Request, []byte) {
				signedFor := signed(t, alice, httpsig.RFC9421, http.MethodGet, "https://other.example/users/someone", nil)
				r := request(t, http.MethodGet, "/users/someone", nil)
				r.Header = signedFor.Header.Clone()
				r.Host = "other.example"
				r.Header.Set("X-Forwarded-Host", "other.example")
				return r, nil
			},
			check:   func(t *testing.T, err error) { wantBadSignature(t, err, httpsig.ErrSignature) },
			fetches: 1,
		},
		{
			name: "no signature",
			forge: func(t *testing.T, _ *verifying, _, _ *fedtest.Account) (*http.Request, []byte) {
				return request(t, http.MethodPost, pisatiBase+"/inbox", activityBody), activityBody
			},
			check:   func(t *testing.T, err error) { wantErr(t, "verify", err, app.ErrUnsigned) },
			atParse: true,
		},
		{
			name: "a signature that cannot be read",
			forge: func(t *testing.T, _ *verifying, _, _ *fedtest.Account) (*http.Request, []byte) {
				r := request(t, http.MethodPost, pisatiBase+"/inbox", activityBody)
				r.Header.Set("Signature", `keyId="https://social.example/users/alice#main-key",signature=`)
				return r, activityBody
			},
			check:   func(t *testing.T, err error) { wantBadSignature(t, err, httpsig.ErrMalformed) },
			atParse: true,
		},
		{
			name: "a key that is not at an https address",
			forge: func(t *testing.T, _ *verifying, alice, _ *fedtest.Account) (*http.Request, []byte) {
				r := request(t, http.MethodPost, pisatiBase+"/inbox", activityBody)
				signAs(t, r, activityBody, httpsig.Key{ID: "http://social.example/users/alice#main-key", Private: alice.Key().Private},
					httpsig.Cavage, time.Now())
				return r, activityBody
			},
			check:   func(t *testing.T, err error) { wantBadSignature(t, err, activitypub.ErrIRI) },
			atParse: true,
		},
		{
			name: "a signed request while federation is off",
			forge: func(t *testing.T, vx *verifying, alice, _ *fedtest.Account) (*http.Request, []byte) {
				turnOff(t, vx)
				return signed(t, alice, httpsig.Cavage, http.MethodPost, pisatiBase+"/inbox", activityBody), activityBody
			},
			check:   wantOff,
			atParse: true,
		},
		{
			name: "no signature while federation is off",
			forge: func(t *testing.T, vx *verifying, _, _ *fedtest.Account) (*http.Request, []byte) {
				turnOff(t, vx)
				return request(t, http.MethodPost, pisatiBase+"/inbox", activityBody), activityBody
			},
			check:   wantOff,
			atParse: true,
		},
		{
			name: "a signature that cannot be read while federation is off",
			forge: func(t *testing.T, vx *verifying, _, _ *fedtest.Account) (*http.Request, []byte) {
				turnOff(t, vx)
				r := request(t, http.MethodPost, pisatiBase+"/inbox", activityBody)
				r.Header.Set("Signature", `keyId="https://social.example/users/alice#main-key",signature=`)
				return r, activityBody
			},
			check:   wantOff,
			atParse: true,
		},
		{
			name: "a key that is not at an https address while federation is off",
			forge: func(t *testing.T, vx *verifying, alice, _ *fedtest.Account) (*http.Request, []byte) {
				turnOff(t, vx)
				r := request(t, http.MethodPost, pisatiBase+"/inbox", activityBody)
				signAs(t, r, activityBody, httpsig.Key{ID: "http://social.example/users/alice#main-key", Private: alice.Key().Private},
					httpsig.Cavage, time.Now())
				return r, activityBody
			},
			check:   wantOff,
			atParse: true,
		},
		{
			name: "a key on a server whose name is not a host name",
			forge: func(t *testing.T, _ *verifying, alice, _ *fedtest.Account) (*http.Request, []byte) {
				r := request(t, http.MethodPost, pisatiBase+"/inbox", activityBody)
				signAs(t, r, activityBody, httpsig.Key{ID: "https://" + plantedHost + "/users/alice#main-key", Private: alice.Key().Private},
					httpsig.Cavage, time.Now())
				return r, activityBody
			},
			check: func(t *testing.T, err error) {
				na, ok := errors.AsType[*app.NotAdmittedError](err)
				if !ok || na.Host != "" {
					t.Errorf("verify: %v, want NotAdmittedError naming no host", err)
				}
				for _, s := range []string{"planted", "<b>", "!$&"} {
					if strings.Contains(err.Error(), s) {
						t.Errorf("verify: the error %q holds the sender's text %q", err, s)
					}
				}
			},
			atParse: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			vx := newVerifying(t, nil, "social.example", "other.example")
			alice := vx.fed.Account("social.example", "alice")
			mallory := vx.fed.Account("other.example", "mallory")
			r, body := c.forge(t, vx, alice, mallory)
			if _, err := vx.v.Parse(t.Context(), r); (err != nil) != c.atParse {
				t.Errorf("Parse: %v, want a refusal %v", err, c.atParse)
			}
			got, err := vx.verify(t, r, body)
			if err == nil {
				t.Fatalf("verify = %+v, want a refusal", got)
			}
			if got != (app.Verified{}) {
				t.Errorf("verify = %+v with its refusal, want nothing", got)
			}
			c.check(t, err)
			if n := len(gets(alice.Requests())); n != c.fetches {
				t.Errorf("alice's server received %d GETs, want %d", n, c.fetches)
			}
			if rs := mallory.Requests(); len(rs) != 0 {
				t.Errorf("mallory's server received %+v, want nothing", rs)
			}
		})
	}
}

// plantedHost is the host of a key ID that url.Parse reads and that is
// not a well-formed host name: text the sender chose.
const plantedHost = "planted<b>!$&'()*+,;=.example"

// turnOff turns vx's federation off.
func turnOff(t *testing.T, vx *verifying) {
	t.Helper()
	if _, err := vx.w.f.Change(t.Context(), func(s *federation.Settings) error {
		s.Federation = site.Off
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// wantOff fails the test unless err is ErrFederationOff.
func wantOff(t *testing.T, err error) {
	t.Helper()
	wantErr(t, "verify", err, app.ErrFederationOff)
}

// wantNotAdmitted fails the test unless err is a NotAdmittedError naming
// social.example.
func wantNotAdmitted(t *testing.T, err error) {
	t.Helper()
	na, ok := errors.AsType[*app.NotAdmittedError](err)
	if !ok || na.Host != "social.example" {
		t.Errorf("verify: %v, want NotAdmittedError for social.example", err)
		return
	}
	wantNoSenderText(t, "verify", err)
}

// signedWithoutDigest returns a POST to the site's inbox carrying body, with
// a Digest field that matches it and a draft-cavage signature by a that
// covers the target, the host and the date, and leaves the digest out.
func signedWithoutDigest(t *testing.T, a *fedtest.Account, body []byte) *http.Request {
	t.Helper()
	r := request(t, http.MethodPost, pisatiBase+"/inbox", body)
	date := time.Now().UTC().Format(http.TimeFormat)
	r.Header.Set("Date", date)
	r.Header.Set("Digest", httpsig.LegacyDigest(body))
	sum := sha256.Sum256([]byte("(request-target): post /inbox\nhost: pisati.example\ndate: " + date))
	k := a.Key()
	sig, err := rsa.SignPKCS1v15(nil, k.Private, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Signature", `keyId="`+k.ID+`",algorithm="rsa-sha256",headers="(request-target) host date",signature="`+
		base64.StdEncoding.EncodeToString(sig)+`"`)
	return r
}

// TestSignatureDateWindow: a signature's date may be up to an hour before
// the site's clock or after it, and no further.
func TestSignatureDateWindow(t *testing.T) {
	t.Parallel()

	now := time.Now().Truncate(time.Second)
	cases := []struct {
		name string
		at   time.Time
		ok   bool
	}{
		{"an hour before", now.Add(-time.Hour), true},
		{"an hour after", now.Add(time.Hour), true},
		{"past an hour before", now.Add(-time.Hour - time.Second), false},
		{"past an hour after", now.Add(time.Hour + time.Second), false},
	}
	for _, c := range cases {
		for _, s := range []httpsig.Scheme{httpsig.Cavage, httpsig.RFC9421} {
			t.Run(c.name+" "+schemeName(s), func(t *testing.T) {
				t.Parallel()

				vx := newVerifying(t, func() time.Time { return now }, "social.example")
				alice := vx.fed.Account("social.example", "alice")
				r := request(t, http.MethodPost, pisatiBase+"/inbox", activityBody)
				signAs(t, r, activityBody, alice.Key(), s, c.at)
				_, err := vx.verify(t, r, activityBody)
				if c.ok && err != nil {
					t.Errorf("verify: %v, want it verified", err)
				}
				if !c.ok {
					wantBadSignature(t, err, httpsig.ErrDate)
				}
			})
		}
	}
}

// pemOf writes k as a PEM public key.
func pemOf(t *testing.T, k *rsa.PublicKey) string {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

// TestRotatedKeyIsFetchedAgainOnce: a signature that fails with a held key
// fetches the key once more and tries again, once; one that fails with a
// key just fetched, or for a reason a key does not change, fetches
// nothing more. An account whose signature fails is not stored.
func TestRotatedKeyIsFetchedAgainOnce(t *testing.T) {
	t.Parallel()

	vx := newVerifying(t, nil, "social.example", "other.example")
	alice := vx.fed.Account("social.example", "alice")
	mallory := vx.fed.Account("other.example", "mallory")
	post := func() *http.Request {
		return signed(t, alice, httpsig.Cavage, http.MethodPost, pisatiBase+"/inbox", activityBody)
	}
	wantGets := func(when string, n int) {
		t.Helper()
		if got := len(gets(alice.Requests())); got != n {
			t.Errorf("%s: alice's server received %d GETs, want %d", when, got, n)
		}
	}

	if _, err := vx.verify(t, post(), activityBody); err != nil {
		t.Fatalf("first: %v", err)
	}
	wantGets("first", 1)
	if _, err := vx.verify(t, post(), activityBody); err != nil {
		t.Fatalf("with the key held: %v", err)
	}
	wantGets("with the key held", 1)

	// alice's key changes after Pisati held it: Pisati holds another.
	exec(t, vx.w.s, `UPDATE remote_actors SET public_key = ?`, pemOf(t, mallory.PublicKey()))
	got, err := vx.verify(t, post(), activityBody)
	if err != nil || got.Actor.IRI.String() != alice.ID() {
		t.Fatalf("after alice's key changed: %+v, %v, want alice", got, err)
	}
	wantGets("after alice's key changed", 2)
	if _, err := vx.verify(t, post(), activityBody); err != nil {
		t.Fatalf("with the new key held: %v", err)
	}
	wantGets("with the new key held", 2)

	// A signature that fails with the key held fetches it once more.
	forged := request(t, http.MethodPost, pisatiBase+"/inbox", activityBody)
	signAs(t, forged, activityBody, httpsig.Key{ID: alice.KeyID(), Private: mallory.Key().Private}, httpsig.Cavage, time.Now())
	_, err = vx.verify(t, forged, activityBody)
	wantBadSignature(t, err, httpsig.ErrSignature)
	wantGets("a forged signature with the key held", 3)
	// The key is now just fetched, and held: the next forgery fetches it
	// once more, and no more than once.
	_, err = vx.verify(t, forged, activityBody)
	wantBadSignature(t, err, httpsig.ErrSignature)
	wantGets("a second forged signature", 4)

	// A failure no key could change fetches nothing.
	_, err = vx.verify(t, post(), []byte(`{"type":"Block"}`))
	wantBadSignature(t, err, httpsig.ErrDigest)
	wantGets("another body", 4)

	// A key not held is fetched once, even when the signature fails.
	bob := vx.fed.Account("social.example", "bob")
	forgedBob := request(t, http.MethodPost, pisatiBase+"/inbox", activityBody)
	signAs(t, forgedBob, activityBody, httpsig.Key{ID: bob.KeyID(), Private: mallory.Key().Private}, httpsig.Cavage, time.Now())
	_, err = vx.verify(t, forgedBob, activityBody)
	wantBadSignature(t, err, httpsig.ErrSignature)
	if n := len(gets(bob.Requests())); n != 1 {
		t.Errorf("bob's key, not held, was fetched %d times for a forged signature, want once", n)
	}
	if n := countOf(t, vx.w.s, `SELECT count(*) FROM remote_actors WHERE iri = ?`, bob.ID()); n != 0 {
		t.Error("the account a forged signature named was stored")
	}
}

// TestKeyGoneIsReported: a key whose address answers 410 is reported as
// gone, not as a failed signature, whether it was held or not; a key that
// cannot be fetched for a reason that may pass is reported as unavailable.
func TestKeyGoneIsReported(t *testing.T) {
	t.Parallel()

	t.Run("not held", func(t *testing.T) {
		t.Parallel()

		vx := newVerifying(t, nil, "social.example")
		alice := vx.fed.Account("social.example", "alice")
		alice.KeyGone()
		_, err := vx.verify(t, signed(t, alice, httpsig.Cavage, http.MethodPost, pisatiBase+"/inbox", activityBody), activityBody)
		wantErr(t, "verify", err, app.ErrKeyGone)
		if errors.Is(err, app.ErrBadSignature) {
			t.Errorf("verify: %v, want it not a failed signature", err)
		}
	})
	t.Run("a GoToSocial key", func(t *testing.T) {
		t.Parallel()

		vx := newVerifying(t, nil, "social.example")
		alice := vx.fed.Account("social.example", "alice")
		alice.GoToSocialKey()
		alice.KeyGone()
		_, err := vx.verify(t, signed(t, alice, httpsig.RFC9421, http.MethodGet, pisatiBase+"/users/someone", nil), nil)
		wantErr(t, "verify", err, app.ErrKeyGone)
	})
	t.Run("held, then gone", func(t *testing.T) {
		t.Parallel()

		vx := newVerifying(t, nil, "social.example", "other.example")
		alice := vx.fed.Account("social.example", "alice")
		mallory := vx.fed.Account("other.example", "mallory")
		if _, err := vx.verify(t, signed(t, alice, httpsig.Cavage, http.MethodPost, pisatiBase+"/inbox", activityBody), activityBody); err != nil {
			t.Fatal(err)
		}
		exec(t, vx.w.s, `UPDATE remote_actors SET public_key = ?`, pemOf(t, mallory.PublicKey()))
		alice.KeyGone()
		_, err := vx.verify(t, signed(t, alice, httpsig.Cavage, http.MethodPost, pisatiBase+"/inbox", activityBody), activityBody)
		wantErr(t, "verify", err, app.ErrKeyGone)
	})
	for _, code := range []int{http.StatusServiceUnavailable, http.StatusTooManyRequests} {
		t.Run("unavailable "+http.StatusText(code), func(t *testing.T) {
			t.Parallel()

			vx := newVerifying(t, nil, "social.example")
			alice := vx.fed.Account("social.example", "alice")
			alice.DocumentStatus(code)
			_, err := vx.verify(t, signed(t, alice, httpsig.Cavage, http.MethodPost, pisatiBase+"/inbox", activityBody), activityBody)
			wantErr(t, "verify", err, app.ErrKeyUnavailable)
			if errors.Is(err, app.ErrBadSignature) || errors.Is(err, app.ErrKeyGone) {
				t.Errorf("verify: %v, want it only unavailable", err)
			}
		})
	}
}

// TestNewVerifierNeedsEverything: NewVerifier names each dependency that
// is missing, and the zero Pending checks nothing.
func TestNewVerifierNeedsEverything(t *testing.T) {
	t.Parallel()

	_, err := app.NewVerifier(app.VerifierDeps{})
	if err == nil {
		t.Fatal("NewVerifier with nothing: nil error")
	}
	for _, want := range []string{"fetcher", "federation", "base URL", "clock"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("NewVerifier with nothing: %q does not name the %s", err, want)
		}
	}
	if _, err := (app.Pending{}).Check(t.Context(), nil); err == nil || errors.Is(err, app.ErrBadSignature) {
		t.Errorf("the zero Pending's Check: %v, want an error that is no refusal", err)
	}
	var v *app.Verifier
	if _, err := v.Parse(t.Context(), request(t, http.MethodGet, pisatiBase+"/", nil)); err == nil {
		t.Error("a nil Verifier's Parse: nil error")
	}
}
