// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieauth_test

import (
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	ia "github.com/pisati-platform/pisati/internal/indieauth"
)

func approved(t *testing.T, raw string) ia.ApprovedRedirect {
	t.Helper()
	r, ok := ia.Client{}.Approve(clientID(t, appURL), callback(t, raw))
	if !ok {
		t.Fatal("refused", raw)
	}
	return r
}

func TestRedirectsCarryIss(t *testing.T) {
	const back = "https://app.example/cb?x=a%20b&next=%2f&x=state"
	r := approved(t, back)
	state := request().Get("state")
	issuer := "https://issuer.example/"
	code := strings.Repeat("x", 8)
	for key, raw := range map[string]string{"code": ia.CodeRedirect(r, code, state, issuer), "error": ia.ErrorRedirect(r, ia.ErrAccessDenied, "The writer refused", state, issuer)} {
		if !strings.HasPrefix(raw, back+"&") {
			t.Error("changed callback query", key)
		}
		u, e := url.Parse(raw)
		if e != nil {
			t.Fatal("bad redirect")
		}
		q := u.Query()
		if q.Get("x") != "a b" || q.Get("iss") != issuer || q.Get("state") != state || q.Get(key) == "" {
			t.Error(key)
		}
	}
}

// TestNoStateGivesNone: an answer has no state when the request had none.
func TestNoStateGivesNone(t *testing.T) {
	r := approved(t, "https://app.example/cb")
	if got := ia.ErrorRedirect(r, ia.ErrInvalidRequest, "Wrong", "", "https://issuer.example/"); strings.Contains(got, "state") {
		t.Errorf("got %s", got)
	}
}

func TestMetadataJSON(t *testing.T) {
	b, err := (ia.Metadata{Issuer: "i", AuthorizationEndpoint: "a", TokenEndpoint: "t", RevocationEndpoint: "r", Scopes: []string{"create"}}).JSON()
	checkJSON(t, b, err, `{"issuer":"i","authorization_endpoint":"a","token_endpoint":"t","revocation_endpoint":"r","scopes_supported":["create"],"code_challenge_methods_supported":["S256"],"response_types_supported":["code"],"grant_types_supported":["authorization_code"],"authorization_response_iss_parameter_supported":true,"token_endpoint_auth_methods_supported":["none"],"revocation_endpoint_auth_methods_supported":["none"]}`)
}

func TestAnswers(t *testing.T) {
	p := &ia.Profile{Name: "blog", URL: "u"}
	token := strings.Repeat("x", 8)
	b, err := (ia.TokenAnswer{AccessToken: token, Scopes: []string{"profile", "read"}, ExpiresIn: time.Minute, Me: "u", Profile: p}).JSON()
	checkJSON(t, b, err, `{"access_token":"`+token+`","token_type":"Bearer","scope":"profile read","expires_in":60,"me":"u","profile":{"name":"blog","url":"u"}}`)
	b, err = (ia.ProfileAnswer{Me: "u"}).JSON()
	checkJSON(t, b, err, `{"me":"u"}`)
	b, err = (ia.EndpointError{Code: ia.ErrInvalidGrant, Description: "The code is not valid"}).JSON()
	checkJSON(t, b, err, `{"error":"invalid_grant","error_description":"The code is not valid"}`)
}

func checkJSON(t *testing.T, b []byte, err error, want string) {
	t.Helper()
	var got, expected map[string]json.RawMessage
	if err != nil || json.Unmarshal(b, &got) != nil || json.Unmarshal([]byte(want), &expected) != nil || !reflect.DeepEqual(got, expected) {
		t.Error("unexpected JSON")
	}
}
