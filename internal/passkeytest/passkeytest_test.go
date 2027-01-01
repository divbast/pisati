// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package passkeytest_test

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"testing"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/pisati-platform/pisati/internal/passkeytest"
)

// origin is the page the relying party and the authenticator run on.
const origin = "https://blog.example"

// user is an account as go-webauthn's relying party knows it.
type user struct {
	handle []byte
	creds  []webauthn.Credential
}

func (u *user) WebAuthnID() []byte                         { return u.handle }
func (*user) WebAuthnName() string                         { return "alice" }
func (*user) WebAuthnDisplayName() string                  { return "alice" }
func (u *user) WebAuthnCredentials() []webauthn.Credential { return u.creds }

// relyingParty returns go-webauthn set up as Pisati's passkeys set it
// up, for origin.
func relyingParty(t *testing.T) *webauthn.WebAuthn {
	t.Helper()
	wa, err := webauthn.New(&webauthn.Config{
		RPID:                  "blog.example",
		RPDisplayName:         "blog.example",
		RPOrigins:             []string{origin},
		AttestationPreference: protocol.PreferNoAttestation,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			RequireResidentKey: protocol.ResidentKeyRequired(),
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			UserVerification:   protocol.VerificationRequired,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return wa
}

// register makes a passkey for u on a with wa's options, and stores the
// credential wa makes of it in u.
func register(t *testing.T, wa *webauthn.WebAuthn, a *passkeytest.Authenticator, u *user) {
	t.Helper()
	creation, data, err := wa.BeginRegistration(u)
	if err != nil {
		t.Fatal(err)
	}
	opts, err := json.Marshal(creation.Response)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := a.Create(opts, passkeytest.Answer{})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	parsed, err := protocol.ParseCredentialCreationResponseBody(bytes.NewReader(resp))
	if err != nil {
		t.Fatalf("the response Create made does not parse: %v", err)
	}
	cred, err := wa.CreateCredential(u, *data, parsed)
	if err != nil {
		t.Fatalf("the relying party refuses the passkey Create made: %v", err)
	}
	u.creds = append(u.creds, *cred)
}

// discover runs a sign-in with no credential named, answered by a with
// ans, and returns the error go-webauthn's check of it returns.
func discover(t *testing.T, wa *webauthn.WebAuthn, a *passkeytest.Authenticator, u *user, ans passkeytest.Answer) error {
	t.Helper()
	assertion, data, err := wa.BeginDiscoverableLogin()
	if err != nil {
		t.Fatal(err)
	}
	opts, err := json.Marshal(assertion.Response)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := a.Get(opts, nil, ans)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	parsed, err := protocol.ParseCredentialRequestResponseBody(bytes.NewReader(resp))
	if err != nil {
		t.Fatalf("the response Get made does not parse: %v", err)
	}
	found := func(_, handle []byte) (webauthn.User, error) {
		if !bytes.Equal(handle, u.handle) {
			t.Errorf("the response names the user handle %x, want %x", handle, u.handle)
		}
		return u, nil
	}
	_, _, err = wa.ValidatePasskeyLogin(found, *data, parsed)
	return err
}

// TestAuthenticatorAnswersARelyingParty: the passkey Create makes is one
// go-webauthn's relying party accepts, set up as Pisati's is, and Get's
// assertion with it signs in, discovered by its user handle; an
// assertion of an unverified user, of another origin's page, or with no
// user handle, is refused.
func TestAuthenticatorAnswersARelyingParty(t *testing.T) {
	wa := relyingParty(t)
	a := passkeytest.New(origin, rand.Reader)
	u := &user{handle: []byte("a user handle of 32 random bytes")}
	register(t, wa, a, u)
	if err := discover(t, wa, a, u, passkeytest.Answer{}); err != nil {
		t.Errorf("the relying party refuses Get's assertion: %v", err)
	}
	for _, c := range []struct {
		name string
		ans  passkeytest.Answer
	}{
		{"an unverified user", passkeytest.Answer{Unverified: true}},
		{"another site's page", passkeytest.Answer{Origin: "https://elsewhere.example"}},
		{"no user handle", passkeytest.Answer{NoUserHandle: true}},
	} {
		if err := discover(t, wa, a, u, c.ans); err == nil {
			t.Errorf("an assertion of %s: accepted, want refused", c.name)
		}
	}
}

// TestGetChoosesItsPasskey: Get signs with the passkey it is given the ID
// of; with none, with the one the options allow that it made last, or,
// for options that allow any, the one it made last; and with none it
// holds, it returns an error.
func TestGetChoosesItsPasskey(t *testing.T) {
	wa := relyingParty(t)
	a := passkeytest.New(origin, rand.Reader)
	u := &user{handle: []byte("a user handle of 32 random bytes")}
	register(t, wa, a, u)
	register(t, wa, a, u)
	keys := a.Passkeys()
	if len(keys) != 2 || bytes.Equal(keys[0].ID, keys[1].ID) {
		t.Fatalf("the authenticator holds %d passkeys, want 2 of their own IDs", len(keys))
	}
	signer := func(opts, id []byte) []byte {
		t.Helper()
		resp, err := a.Get(opts, id, passkeytest.Answer{})
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		var got struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(resp, &got); err != nil {
			t.Fatal(err)
		}
		return []byte(got.ID)
	}
	b64 := func(b []byte) []byte {
		t.Helper()
		s, err := json.Marshal(protocol.URLEncodedBase64(b))
		if err != nil {
			t.Fatal(err)
		}
		return bytes.Trim(s, `"`)
	}
	anyOf := []byte(`{"challenge":"Y2hhbGxlbmdl","rpId":"blog.example"}`)
	if got := signer(anyOf, nil); !bytes.Equal(got, b64(keys[1].ID)) {
		t.Errorf("options that allow any: signed with %s, want the last made", got)
	}
	if got := signer(anyOf, keys[0].ID); !bytes.Equal(got, b64(keys[0].ID)) {
		t.Errorf("the first passkey asked for: signed with %s", got)
	}
	first := []byte(`{"challenge":"Y2hhbGxlbmdl","rpId":"blog.example","allowCredentials":[{"type":"public-key","id":"` +
		string(b64(keys[0].ID)) + `"}]}`)
	if got := signer(first, nil); !bytes.Equal(got, b64(keys[0].ID)) {
		t.Errorf("options that allow the first alone: signed with %s", got)
	}
	none := []byte(`{"challenge":"Y2hhbGxlbmdl","rpId":"blog.example","allowCredentials":[{"type":"public-key","id":"AAAA"}]}`)
	if _, err := a.Get(none, nil, passkeytest.Answer{}); err == nil {
		t.Error("options that allow none it holds: no error")
	}
	if _, err := a.Get(anyOf, []byte("no such passkey"), passkeytest.Answer{}); err == nil {
		t.Error("an ID it holds no passkey of: no error")
	}
	if _, err := passkeytest.New(origin, rand.Reader).Get(anyOf, nil, passkeytest.Answer{}); err == nil {
		t.Error("an authenticator with no passkey: no error")
	}
}

// TestRefusesWhatItCannotRead: options that are not JSON of their form,
// or a user ID that is not base64url, are an error, and make nothing.
func TestRefusesWhatItCannotRead(t *testing.T) {
	a := passkeytest.New(origin, rand.Reader)
	for _, opts := range []string{`not JSON`, `{"challenge":"c","rp":{"id":"blog.example"},"user":{"id":"not base64url!"}}`} {
		if _, err := a.Create([]byte(opts), passkeytest.Answer{}); err == nil {
			t.Errorf("Create of %q: no error", opts)
		}
	}
	if _, err := a.Get([]byte(`not JSON`), nil, passkeytest.Answer{}); err == nil {
		t.Error("Get of options that are not JSON: no error")
	}
	if n := len(a.Passkeys()); n != 0 {
		t.Errorf("the authenticator holds %d passkeys, want none", n)
	}
}

// TestPasskeysIsACopy: the passkeys Passkeys returns are a copy, which
// changes nothing the authenticator holds.
func TestPasskeysIsACopy(t *testing.T) {
	wa := relyingParty(t)
	a := passkeytest.New(origin, rand.Reader)
	register(t, wa, a, &user{handle: []byte("a user handle of 32 random bytes")})
	keys := a.Passkeys()
	keys[0] = passkeytest.Passkey{}
	if got := a.Passkeys(); len(got[0].ID) == 0 {
		t.Error("changing what Passkeys returned changed the authenticator's passkeys")
	}
}
