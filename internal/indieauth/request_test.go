// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieauth_test

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/url"
	"reflect"
	"strings"
	"testing"

	ia "github.com/pisati-platform/pisati/internal/indieauth"
)

func request() url.Values {
	return url.Values{
		"client_id":             {"https://app.example/"},
		"redirect_uri":          {"https://app.example/cb"},
		"state":                 {"a +&%#"},
		"response_type":         {"code"},
		"code_challenge":        {strings.Repeat("a", 43)},
		"code_challenge_method": {"S256"},
		"scope":                 {"profile create"},
		"me":                    {"https://blog.example/"},
	}
}

func TestAuthRequest(t *testing.T) {
	q := request()
	a, err := ia.ParseAuthRequest(q)
	if err != nil || a.State != q.Get("state") || a.Me != q.Get("me") || a.Challenge != q.Get("code_challenge") || strings.Join(a.Scopes, " ") != "profile create" {
		t.Fatal("authorization parameters changed")
	}
	q.Set("state", "")
	q.Del("me")
	q.Del("scope")
	a, err = ia.ParseAuthRequest(q)
	if err != nil || len(a.Scopes) != 0 || a.Me != "" || a.State != "" {
		t.Fatal("sign-in without scopes")
	}
}

func TestRepeatedParameters(t *testing.T) {
	for key := range request() {
		q := request()
		q.Add(key, q.Get(key))
		_, err := ia.ParseAuthRequest(q)
		if key == "client_id" || key == "redirect_uri" {
			if _, ok := errors.AsType[*ia.PageError](err); !ok {
				t.Error(key, err)
			}
		} else if _, ok := errors.AsType[*ia.RedirectError](err); !ok {
			t.Error(key, err)
		}
	}
}

func TestAuthRequestFaults(t *testing.T) {
	for key, want := range map[string]ia.PageFault{"client_id": ia.FaultClientID, "redirect_uri": ia.FaultRedirect} {
		q := request()
		q.Set(key, "bad")
		if fault, ok := errors.AsType[*ia.PageError](addressError(q)); !ok || fault.Why != want {
			t.Error(key)
		}
		q.Del(key)
		if fault, ok := errors.AsType[*ia.PageError](addressError(q)); !ok || fault.Why != ia.FaultMissing {
			t.Error(key)
		}
	}
	for _, tc := range []struct {
		key, value string
		code       ia.ErrorCode
	}{
		{"response_type", "token", ia.ErrUnsupportedResponseType},
		{"code_challenge", "", ia.ErrInvalidRequest},
		{"code_challenge_method", "plain", ia.ErrInvalidRequest},
		{"code_challenge", strings.Repeat("!", 43), ia.ErrInvalidRequest},
		{"scope", strings.Repeat("a ", 20) + "b", ia.ErrInvalidScope},
		{"scope", "a  b", ia.ErrInvalidScope},
		{"scope", "a\"b", ia.ErrInvalidScope},
		{"scope", strings.Repeat("a", 65), ia.ErrInvalidScope},
		{"state", "", ia.ErrInvalidRequest},
	} {
		q := request()
		if tc.value == "" {
			q.Del(tc.key)
		} else {
			q.Set(tc.key, tc.value)
		}
		_, err := ia.ParseAuthRequest(q)
		if fault, ok := errors.AsType[*ia.RedirectError](err); !ok || fault.Code != tc.code {
			t.Error(tc.key, err)
		}
	}
}

func addressError(q url.Values) error { _, _, err := ia.ParseAddresses(q); return err }

func FuzzAuthRequest(f *testing.F) {
	f.Add(request().Encode())
	f.Fuzz(func(t *testing.T, raw string) {
		q, err := url.ParseQuery(raw)
		if err != nil {
			return
		}
		a, err := ia.ParseAuthRequest(q)
		if err != nil {
			return
		}
		printed := url.Values{
			"client_id":             {a.ClientID.String()},
			"redirect_uri":          {a.Redirect.String()},
			"state":                 {a.State},
			"response_type":         {"code"},
			"code_challenge":        {a.Challenge},
			"code_challenge_method": {"S256"},
			"scope":                 {strings.Join(a.Scopes, " ")},
			"me":                    {a.Me},
		}
		again, e := ia.ParseAuthRequest(printed)
		if e != nil || !reflect.DeepEqual(again, a) {
			t.Fatal("request did not round trip")
		}
	})
}

func TestVerifyS256(t *testing.T) {
	octets := []byte{116, 24, 223, 180, 151, 153, 224, 37, 79, 250, 96, 125, 216, 173, 187, 186, 22, 212, 37, 77, 105, 214, 191, 240, 91, 88, 5, 88, 83, 132, 141, 121}
	v := base64.RawURLEncoding.EncodeToString(octets)
	const challenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	if !ia.VerifyS256(challenge, v) || ia.VerifyS256(challenge, v[1:]) || ia.VerifyS256(challenge, v[1:]+"a") {
		t.Error("RFC 7636 Appendix B")
	}
	for _, bad := range []string{v[:42], v + "!", strings.Repeat("a", 129)} {
		sum := sha256.Sum256([]byte(bad))
		if ia.VerifyS256(base64.RawURLEncoding.EncodeToString(sum[:]), bad) {
			t.Error("invalid verifier accepted")
		}
	}
}

func TestParseCodeRequest(t *testing.T) {
	q := url.Values{
		"grant_type":   {"authorization_code"},
		"code":         {strings.Repeat("x", 8)},
		"client_id":    {"https://app.example/"},
		"redirect_uri": {"https://app.example/cb"},
	}
	a, err := ia.ParseCodeRequest(q)
	if err != nil || a.Code != q.Get("code") || a.Verifier != "" || a.ClientID != q.Get("client_id") || a.RedirectURI != q.Get("redirect_uri") {
		t.Error("missing verifier must reach redemption")
	}
	q.Set("code_verifier", strings.Repeat("z", 43))
	a, err = ia.ParseCodeRequest(q)
	if err != nil || a.Verifier != q.Get("code_verifier") {
		t.Error("lost verifier")
	}
	q.Add("code", q.Get("code"))
	checkCodeError(t, q, ia.ErrInvalidRequest)
	q.Del("code")
	checkCodeError(t, q, ia.ErrInvalidRequest)
	q.Set("grant_type", "refresh_token")
	checkCodeError(t, q, ia.ErrUnsupportedGrantType)
}

func checkCodeError(t *testing.T, q url.Values, want ia.ErrorCode) {
	t.Helper()
	_, err := ia.ParseCodeRequest(q)
	if fault, ok := errors.AsType[ia.EndpointError](err); !ok || fault.Code != want {
		t.Error(err)
	}
}

func TestRevocation(t *testing.T) {
	q := url.Values{"token": {strings.Repeat("x", 8)}}
	if got, err := ia.ParseRevocation(q); err != nil || got != q.Get("token") {
		t.Error("revocation failed")
	}
	q.Add("token", "")
	if _, err := ia.ParseRevocation(q); err == nil {
		t.Error("accepted repeated token")
	}
}

func TestCallbackResponseFields(t *testing.T) {
	for _, name := range []string{"state", "iss", "code", "error", "error_description", "error_uri", "%73tate", "i%73s", "co%64e", "%65rror"} {
		q := request()
		callback := "https://app.example/cb?x=a%20b&" + name + "="
		q.Set("redirect_uri", callback)
		if fault, ok := errors.AsType[*ia.PageError](addressError(q)); !ok || fault.Why != ia.FaultRedirect {
			t.Errorf("accepted callback field %q", name)
		}
		if _, err := ia.ParseClientID(callback); err != nil {
			t.Errorf("client query with %q rejected", name)
		}
	}
}
