// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package interop

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// randomHex returns n random bytes as 2n hex digits.
func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("reading random bytes: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// mastodonEnv returns the settings only this run's Mastodon holds: the
// secrets it signs and encrypts with, made new for every run, and the key
// pair of its web push.
func mastodonEnv() ([]byte, error) {
	var b strings.Builder
	for _, name := range []string{
		"SECRET_KEY_BASE", "OTP_SECRET",
		"ACTIVE_RECORD_ENCRYPTION_DETERMINISTIC_KEY", "ACTIVE_RECORD_ENCRYPTION_KEY_DERIVATION_SALT",
		"ACTIVE_RECORD_ENCRYPTION_PRIMARY_KEY",
	} {
		v, err := randomHex(32)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&b, "%s=%s\n", name, v)
	}
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("making the web push key: %w", err)
	}
	enc := base64.RawURLEncoding
	fmt.Fprintf(&b, "VAPID_PRIVATE_KEY=%s\nVAPID_PUBLIC_KEY=%s\n", enc.EncodeToString(key.Bytes()), enc.EncodeToString(key.PublicKey().Bytes()))
	return []byte(b.String()), nil
}

// Account is an account the lab made on a server, and the token of an
// application that acts as it through the server's API.
type Account struct {
	// Name is the account's name, and Handle its address on the server.
	Name, Handle string
	// Token is the bearer token of the server's API.
	Token string
}

// Account returns the account the lab made on the server named host.
func (l *Lab) Account(host string) (Account, bool) {
	a, ok := l.accounts[host]
	return a, ok
}

// accountName is the name of the account the lab makes on each server.
const accountName = "alice"

// tokenShape is what a token of either server looks like.
var tokenShape = regexp.MustCompile(`^[A-Za-z0-9_-]{20,}$`)

// makeAccounts makes the account the target's scenarios act as, with the
// server's own command line, and an API token for it.
func (l *Lab) makeAccounts(ctx context.Context) error {
	var (
		token string
		err   error
	)
	switch l.target {
	case Mastodon:
		token, err = l.mastodonToken(ctx)
	case GoToSocial:
		token, err = l.gotosocialToken(ctx)
	default:
		return fmt.Errorf("no accounts are made for %s", l.target)
	}
	if err != nil {
		return fmt.Errorf("making an account on %s: %w", l.target, err)
	}
	host := l.target.Host()
	l.accounts[host] = Account{Name: accountName, Handle: accountName + "@" + host, Token: token}
	return nil
}

// mastodonToken makes the account with tootctl, confirmed and approved, and
// then an application and a token for it, which Mastodon's command line
// has no way to make, in Mastodon's own console.
func (l *Lab) mastodonToken(ctx context.Context) (string, error) {
	email := accountName + "@" + MastodonHost
	if _, err := l.Exec(ctx, "mastodon-web", "bin/tootctl", "accounts", "create", accountName,
		"--email", email, "--confirmed", "--approve"); err != nil {
		return "", err
	}
	const script = `user = User.find_by!(email: ARGV[0])
app = Doorkeeper::Application.create!(name: "lab", redirect_uri: "urn:ietf:wg:oauth:2.0:oob", scopes: "read write follow")
puts "TOKEN=" + Doorkeeper::AccessToken.create!(application: app, resource_owner_id: user.id, scopes: "read write follow").token`
	out, err := l.Exec(ctx, "mastodon-web", "bin/rails", "runner", script, email)
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(out) {
		if token, ok := strings.CutPrefix(strings.TrimSpace(line), "TOKEN="); ok && tokenShape.MatchString(token) {
			return token, nil
		}
	}
	return "", errors.New("the console of Mastodon printed no token")
}

// gotosocialToken makes the account with GoToSocial's command line, and
// then an application and a token for it, through the OAuth flow a person
// follows: GoToSocial gives a token to no other grant.
func (l *Lab) gotosocialToken(ctx context.Context) (string, error) {
	password, err := randomHex(16)
	if err != nil {
		return "", err
	}
	email := accountName + "@" + GoToSocialHost
	cli := []string{"/gotosocial/gotosocial", "admin", "account"}
	if _, err := l.Exec(ctx, "gotosocial", slices.Concat(cli, []string{
		"create", "--username", accountName,
		"--email", email, "--password", password,
	})...); err != nil {
		return "", err
	}
	if _, err := l.Exec(ctx, "gotosocial", slices.Concat(cli, []string{"confirm", "--username", accountName})...); err != nil {
		return "", err
	}

	c := l.Client(GoToSocialHost)
	jar, err := cookiejar.New(nil)
	if err != nil {
		return "", fmt.Errorf("making a cookie jar: %w", err)
	}
	c.Jar = jar
	base := "https://" + GoToSocialHost
	const redirect, scope = "urn:ietf:wg:oauth:2.0:oob", "read write"

	var app struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	body, _, err := postForm(ctx, c, base+"/api/v1/apps", url.Values{"client_name": {"lab"}, "redirect_uris": {redirect}, "scopes": {scope}})
	if err != nil {
		return "", err
	}
	if err := json.Unmarshal(body, &app); err != nil || app.ClientID == "" {
		return "", fmt.Errorf("GoToSocial made no application: %w", err)
	}
	// The sign-in a person makes: ask to authorise, sign in, allow.
	authorize := base + "/oauth/authorize?" + url.Values{
		"client_id": {app.ClientID}, "redirect_uri": {redirect}, "response_type": {"code"}, "scope": {scope},
	}.Encode()
	if _, _, err := getURL(ctx, c, authorize); err != nil {
		return "", err
	}
	signIn := url.Values{"username": {email}}
	signIn.Set("password", password)
	if _, _, err := postForm(ctx, c, base+"/auth/sign_in", signIn); err != nil {
		return "", err
	}
	_, header, err := postForm(ctx, c, base+"/oauth/authorize", url.Values{})
	if err != nil {
		return "", err
	}
	_, code, ok := strings.Cut(header.Get("Location"), "code=")
	if !ok {
		return "", errors.New("GoToSocial gave no authorisation code")
	}
	body, _, err = postForm(ctx, c, base+"/oauth/token", url.Values{
		"grant_type": {"authorization_code"}, "client_id": {app.ClientID}, "client_secret": {app.ClientSecret},
		"redirect_uri": {redirect}, "code": {code},
	})
	if err != nil {
		return "", err
	}
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &tok); err != nil || !tokenShape.MatchString(tok.AccessToken) {
		return "", fmt.Errorf("GoToSocial gave no token: %w", err)
	}
	return tok.AccessToken, nil
}

// postForm POSTs form to u, and returns the answer's body and header. An
// answer that is neither a success nor a redirect is an error.
func postForm(ctx context.Context, c *http.Client, u string, form url.Values) ([]byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, nil, fmt.Errorf("POST %s: %w", u, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return send(c, req)
}

// getURL GETs u, and returns the answer's body and header.
func getURL(ctx context.Context, c *http.Client, u string) ([]byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return nil, nil, fmt.Errorf("GET %s: %w", u, err)
	}
	return send(c, req)
}

// send does req, and returns the answer's body, at most 1 MiB, and header.
func send(c *http.Client, req *http.Request) ([]byte, http.Header, error) {
	resp, err := c.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("%s %s: %w", req.Method, req.URL.Path, err)
	}
	defer resp.Body.Close() //nolint:errcheck // the body is read whole below
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, nil, fmt.Errorf("%s %s: reading the answer: %w", req.Method, req.URL.Path, err)
	}
	if resp.StatusCode >= http.StatusBadRequest {
		return nil, nil, fmt.Errorf("%s %s answered %d: %s", req.Method, req.URL.Path, resp.StatusCode, tail(string(body), 300))
	}
	return body, resp.Header, nil
}
