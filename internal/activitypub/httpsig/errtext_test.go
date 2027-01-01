// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpsig_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
)

// planted is text put into fields to see whether an error repeats it.
const planted = "plantedzq"

// errorTexts returns the text of err and of every error it wraps, so a
// caller that logs any of them is covered.
func errorTexts(err error) []string {
	if err == nil {
		return nil
	}
	out := []string{err.Error()}
	switch e := err.(type) { //nolint:errorlint // walks the wrapped errors one level at a time
	case interface{ Unwrap() error }:
		out = append(out, errorTexts(e.Unwrap())...)
	case interface{ Unwrap() []error }:
		for _, w := range e.Unwrap() {
			out = append(out, errorTexts(w)...)
		}
	}
	return out
}

// TestErrorsHoldNoDocumentText checks that no error Parse, Verify or a
// digest check returns, nor any error it wraps, repeats text from the
// request: its Signature, Signature-Input, Date, Digest or Content-Digest
// field, of either scheme. Callers
// log these errors, and what a request carries is the sender's, never fit
// for a log.
func TestErrorsHoldNoDocumentText(t *testing.T) {
	body := []byte(`{}`)
	parse := func(fields map[string]string) error {
		r, _ := newSigned(t, http.MethodPost, "https://b.example/inbox", body)
		for k, v := range fields {
			r.Header.Set(k, v)
		}
		return verify(t, received(r), body, clock, hour)
	}
	// rfc sets fields on a POST signed by SignRFC9421 and verifies it.
	rfc := func(fields map[string]string) error {
		r, _ := newSignedRFC(t, http.MethodPost, "https://b.example/inbox", body)
		for k, v := range fields {
			r.Header.Set(k, v)
		}
		return verify(t, received(r), body, clock, hour)
	}
	rfcInput := func(t *testing.T) string {
		r, _ := newSignedRFC(t, http.MethodPost, "https://b.example/inbox", body)
		return r.Header.Get("Signature-Input")
	}
	signed := func(t *testing.T) string {
		r, _ := newSigned(t, http.MethodPost, "https://b.example/inbox", body)
		return r.Header.Get("Signature")
	}
	for _, c := range []struct {
		name string
		want error
		err  error
	}{
		{"signature, no parameter", httpsig.ErrMalformed, parse(map[string]string{"Signature": planted})},
		{"signature, bad name", httpsig.ErrMalformed, parse(map[string]string{"Signature": planted + `!="x"`})},
		{"signature, open quote", httpsig.ErrMalformed, parse(map[string]string{"Signature": `keyId="` + planted})},
		{"signature, bad base64", httpsig.ErrMalformed, parse(map[string]string{"Signature": `keyId="` + planted + `",headers="date",signature="` + planted + `*"`})},
		{"signature, bad created", httpsig.ErrMalformed, parse(map[string]string{"Signature": signed(t) + `,created=` + planted})},
		{"signature, twice", httpsig.ErrMalformed, parse(map[string]string{"Signature": signed(t) + `,keyId="` + planted + `"`})},
		{"signature, algorithm", httpsig.ErrAlgorithm, parse(map[string]string{"Signature": strings.Replace(signed(t), "rsa-sha256", planted, 1)})},
		{"signature, headers", httpsig.ErrCoverage, parse(map[string]string{"Signature": strings.Replace(signed(t), "(request-target)", planted, 1)})},
		{"signature, too long", httpsig.ErrMalformed, parse(map[string]string{"Signature": signed(t) + `,x="` + strings.Repeat(planted, 2000) + `"`})},
		{"signature-input beside a draft-cavage signature", httpsig.ErrMalformed, parse(map[string]string{"Signature-Input": planted + `=("@method")`})},
		{"signature-input, not a dictionary", httpsig.ErrMalformed, rfc(map[string]string{"Signature-Input": planted + `=((`})},
		{"signature-input, another label", httpsig.ErrMalformed, rfc(map[string]string{"Signature-Input": strings.Replace(rfcInput(t), "sig1=", planted+"=", 1)})},
		{"signature-input, two labels", httpsig.ErrMalformed, rfc(map[string]string{"Signature-Input": rfcInput(t) + `, ` + planted + `=();created=1;keyid="k"`})},
		{"signature-input, component", httpsig.ErrMalformed, rfc(map[string]string{"Signature-Input": strings.Replace(rfcInput(t), `"@method"`, `"@`+planted+`"`, 1)})},
		{"signature-input, field name", httpsig.ErrMalformed, rfc(map[string]string{"Signature-Input": strings.Replace(rfcInput(t), `"@method"`, `"X-`+planted+`"`, 1)})},
		{"signature-input, component parameter", httpsig.ErrMalformed, rfc(map[string]string{"Signature-Input": strings.Replace(rfcInput(t), `"@method"`, `"@method";`+planted, 1)})},
		{"signature-input, keyid", httpsig.ErrMalformed, rfc(map[string]string{"Signature-Input": strings.Replace(rfcInput(t), `keyid="`, `keyid=`+planted+`;x="`, 1)})},
		{"signature-input, created", httpsig.ErrMalformed, rfc(map[string]string{"Signature-Input": strings.Replace(rfcInput(t), `;created=`, `;created="`+planted+`";x=`, 1)})},
		{"signature-input, alg", httpsig.ErrAlgorithm, rfc(map[string]string{"Signature-Input": rfcInput(t) + `;alg="` + planted + `"`})},
		{"signature-input, covered field missing", httpsig.ErrCoverage, rfc(map[string]string{"Signature-Input": strings.Replace(rfcInput(t), `"@method"`, `"@method" "x-`+planted+`"`, 1)})},
		{"signature-input, too long", httpsig.ErrMalformed, rfc(map[string]string{"Signature-Input": rfcInput(t) + `;x="` + strings.Repeat(planted, 2000) + `"`})},
		{"rfc 9421 signature, token", httpsig.ErrMalformed, rfc(map[string]string{"Signature": "sig1=" + planted})},
		{"rfc 9421 signature, bad base64", httpsig.ErrMalformed, rfc(map[string]string{"Signature": "sig1=:" + planted + "*:"})},
		{"rfc 9421 signature, another label", httpsig.ErrMalformed, rfc(map[string]string{"Signature": planted + "=:AAAA:"})},
		{"rfc 9421 signature, too long", httpsig.ErrMalformed, rfc(map[string]string{"Signature": "sig1=:AAAA:;x=\"" + strings.Repeat(planted, 2000) + "\""})},
		{"rfc 9421 content-digest", httpsig.ErrDigest, rfc(map[string]string{"Content-Digest": planted + `=:` + planted + `:`})},
		{"rfc 9421 content-digest, sha-256", httpsig.ErrDigest, rfc(map[string]string{"Content-Digest": `sha-256=:` + planted + `*:`})},
		{"date", httpsig.ErrDate, parse(map[string]string{"Date": planted})},
		{"digest", httpsig.ErrDigest, parse(map[string]string{"Digest": planted})},
		{"digest, value", httpsig.ErrDigest, parse(map[string]string{"Digest": "SHA-256=" + planted})},
		{"content-digest", httpsig.ErrDigest, httpsig.CheckContentDigest(planted+`=:`+planted+`:`, body)},
		{"content-digest, sha-256", httpsig.ErrDigest, httpsig.CheckContentDigest(`sha-256=:`+planted+`*:`, body)},
		{"content-digest, string", httpsig.ErrDigest, httpsig.CheckContentDigest(`sha-256="`+planted+`"`, body)},
		{"legacy digest", httpsig.ErrDigest, httpsig.CheckLegacyDigest(planted, body)},
		{"legacy digest, value", httpsig.ErrDigest, httpsig.CheckLegacyDigest("SHA-256="+planted+"*", body)},
	} {
		if !errors.Is(c.err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, c.err, c.want)
			continue
		}
		for _, s := range errorTexts(c.err) {
			if strings.Contains(s, planted) {
				t.Errorf("%s: error text %q repeats the request", c.name, s)
			}
		}
	}
}
