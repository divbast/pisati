// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpsig

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/dunglas/httpsfv"
)

// The components an RFC 9421 signature must cover, besides header fields
// named by their lower-case names.
const (
	compMethod        = "@method"
	compTargetURI     = "@target-uri"
	compAuthority     = "@authority"
	compScheme        = "@scheme"
	compRequestTarget = "@request-target"
	compPath          = "@path"
	compQuery         = "@query"
	compContentDigest = "content-digest"
)

// isDerived reports whether name is a derived component a signature may
// cover. Those of RFC 9421 left out (@query-param, @status and
// @signature-params) need a parameter, describe a response, or name the
// signature itself.
func isDerived(name string) bool {
	switch name {
	case compMethod, compTargetURI, compAuthority, compScheme, compRequestTarget, compPath, compQuery:
		return true
	default:
		return false
	}
}

// algRSAv15SHA256 is the one RFC 9421 alg parameter accepted:
// RSASSA-PKCS1-v1_5 with SHA-256.
const algRSAv15SHA256 = "rsa-v1_5-sha256"

// The label SignRFC9421 gives its signature.
const rfcLabel = "sig1"

// SignRFC9421 signs r with k at the time now, as an RFC 9421 signature,
// RSASSA-PKCS1-v1_5 with SHA-256, the profile Mastodon sends when a server
// refuses its draft-cavage signature. It sets r.Host from r.URL when
// r.Host is empty. On a POST, or a request with a body, it sets the
// Content-Digest field to body's SHA-256 (ContentDigest) and covers it.
// It then sets the Signature-Input field, labelled sig1, covering
// ("@method" "@target-uri" "content-digest") with created at now and
// keyid at k.ID, leaving content-digest out when there is no body, and
// the Signature field with the signature under the same label. It sets
// no alg parameter, as Mastodon does not. body must be the bytes r will
// send. On an error, r carries no signature.
func SignRFC9421(r *http.Request, body []byte, k Key, now time.Time) error {
	if k.Private == nil {
		return errNoKey
	}
	if k.ID == "" || !quotable(k.ID) {
		return errKeyID
	}
	if r.URL == nil {
		return errNoTarget
	}
	if r.Host == "" {
		r.Host = r.URL.Host
	}
	if r.Header == nil {
		r.Header = http.Header{}
	}
	method := r.Method
	if method == "" {
		method = http.MethodGet
	}
	components := []string{compMethod, compTargetURI}
	if needsDigest(method, body) {
		r.Header.Set("Content-Digest", ContentDigest(body))
		components = append(components, compContentDigest)
	}
	items := make([]httpsfv.Item, 0, len(components))
	for _, c := range components {
		items = append(items, httpsfv.NewItem(c))
	}
	params := httpsfv.NewParams()
	params.Add("created", now.Unix())
	params.Add("keyid", k.ID)
	list := httpsfv.InnerList{Items: items, Params: params}
	serialised, err := httpsfv.Marshal(list)
	if err != nil {
		return fmt.Errorf("httpsig: write the signature parameters: %w", err)
	}
	target := *r.URL
	target.Host = r.Host
	base, err := signatureBase(Request{Method: method, Target: &target, Header: r.Header}, Signature{scheme: RFC9421, headers: components, params: serialised})
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(base))
	// The random source is ignored for PKCS #1 v1.5, which is deterministic.
	sig, err := rsa.SignPKCS1v15(nil, k.Private, crypto.SHA256, sum[:])
	if err != nil {
		return fmt.Errorf("httpsig: sign: %w", err)
	}
	input := httpsfv.NewDictionary()
	input.Add(rfcLabel, list)
	signature := httpsfv.NewDictionary()
	signature.Add(rfcLabel, httpsfv.NewItem(sig))
	inputField, err := httpsfv.Marshal(input)
	if err != nil {
		return fmt.Errorf("httpsig: write Signature-Input: %w", err)
	}
	signatureField, err := httpsfv.Marshal(signature)
	if err != nil {
		return fmt.Errorf("httpsig: write Signature: %w", err)
	}
	r.Header.Set("Signature-Input", inputField)
	r.Header.Set("Signature", signatureField)
	return nil
}

// parseRFC9421 reads an RFC 9421 signature from the Signature-Input and
// Signature fields. The parser's errors are dropped, never wrapped: they
// may quote the field.
func parseRFC9421(inputs, signatures []string) (Signature, error) {
	if len(signatures) == 0 {
		return Signature{}, refuse(ErrMalformed, "Signature-Input without a Signature field")
	}
	if fieldLen(inputs) > maxField {
		return Signature{}, refuse(ErrMalformed, "Signature-Input field past the size limit")
	}
	if fieldLen(signatures) > maxField {
		return Signature{}, refuse(ErrMalformed, "Signature field past the size limit")
	}
	label, list, sigs, err := rfcInputList(inputs, signatures)
	if err != nil {
		return Signature{}, err
	}
	s := Signature{scheme: RFC9421}
	if s.headers, err = rfcComponents(list.Items); err != nil {
		return Signature{}, err
	}
	if s, err = s.withRFCParams(list.Params); err != nil {
		return Signature{}, err
	}
	if s.sig, err = rfcSignatureBytes(sigs, label); err != nil {
		return Signature{}, err
	}
	if s.params, err = httpsfv.Marshal(list); err != nil {
		return Signature{}, refuse(ErrMalformed, "signature parameters cannot be written")
	}
	return s, nil
}

// rfcInputList reads the one signature Signature-Input holds, which
// signatures must hold too: its label and its covered components and
// parameters as an inner list, and the Signature dictionary.
func rfcInputList(inputs, signatures []string) (string, httpsfv.InnerList, *httpsfv.Dictionary, error) {
	in, err := httpsfv.UnmarshalDictionary(inputs)
	if err != nil {
		return "", httpsfv.InnerList{}, nil, refuse(ErrMalformed, "Signature-Input is not a dictionary")
	}
	if len(in.Names()) != 1 {
		return "", httpsfv.InnerList{}, nil, refuse(ErrMalformed, "Signature-Input does not hold one signature")
	}
	label := in.Names()[0]
	sigs, err := httpsfv.UnmarshalDictionary(signatures)
	if err != nil {
		return "", httpsfv.InnerList{}, nil, refuse(ErrMalformed, "Signature is not a dictionary")
	}
	if len(sigs.Names()) != 1 || sigs.Names()[0] != label {
		return "", httpsfv.InnerList{}, nil, refuse(ErrMalformed, "Signature does not hold the one signature Signature-Input names")
	}
	m, _ := in.Get(label)
	list, ok := m.(httpsfv.InnerList)
	if !ok {
		return "", httpsfv.InnerList{}, nil, refuse(ErrMalformed, "Signature-Input member is not an inner list")
	}
	return label, list, sigs, nil
}

// rfcSignatureBytes reads the signature sigs holds under label: a
// byte sequence that is not empty.
func rfcSignatureBytes(sigs *httpsfv.Dictionary, label string) ([]byte, error) {
	m, _ := sigs.Get(label)
	item, ok := m.(httpsfv.Item)
	if !ok {
		return nil, refuse(ErrMalformed, "Signature member is not an item")
	}
	sig, ok := item.Value.([]byte)
	if !ok || len(sig) == 0 {
		return nil, refuse(ErrMalformed, "Signature member is not a byte sequence")
	}
	return sig, nil
}

// fieldLen is the length of a field's lines joined as one.
func fieldLen(lines []string) int {
	n := 0
	for _, l := range lines {
		n += len(l) + len(", ")
	}
	return n - len(", ")
}

// rfcComponents reads the covered components: strings without
// parameters, each a derived component of the profile or a lower-case
// field name, each named once.
func rfcComponents(items []httpsfv.Item) ([]string, error) {
	out := make([]string, 0, len(items))
	for _, item := range items {
		name, ok := item.Value.(string)
		if !ok {
			return nil, refuse(ErrMalformed, "a component is not a string")
		}
		if item.Params != nil && len(item.Params.Names()) > 0 {
			return nil, refuse(ErrMalformed, "a component has a parameter")
		}
		if !isDerived(name) && !isFieldName(name) {
			return nil, refuse(ErrMalformed, "a component is not one the profile reads")
		}
		if slices.Contains(out, name) {
			return nil, refuse(ErrMalformed, "a component named twice")
		}
		out = append(out, name)
	}
	return out, nil
}

// isFieldName reports whether s is a field name in lower case: one or
// more of RFC 9110's token characters, without upper-case letters.
func isFieldName(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0 {
			continue
		}
		return false
	}
	return true
}

// withRFCParams returns s with keyid and created, which are required,
// and expires and alg, when given. Other parameters, such as nonce and
// tag, are kept in the signature base and otherwise ignored.
func (s Signature) withRFCParams(p *httpsfv.Params) (Signature, error) {
	if p == nil {
		return Signature{}, refuse(ErrMalformed, "no signature parameters")
	}
	keyID, _ := p.Get("keyid")
	id, ok := keyID.(string)
	if !ok || id == "" {
		return Signature{}, refuse(ErrMalformed, "no keyid, or not a string")
	}
	s.keyID = id
	created, ok := p.Get("created")
	if !ok {
		return Signature{}, refuse(ErrMalformed, "no created")
	}
	var err error
	if s.created, err = rfcTime(created); err != nil {
		return Signature{}, err
	}
	if expires, ok := p.Get("expires"); ok {
		if s.expires, err = rfcTime(expires); err != nil {
			return Signature{}, err
		}
	}
	if alg, ok := p.Get("alg"); ok {
		if s.algorithm, ok = alg.(string); !ok {
			return Signature{}, refuse(ErrMalformed, "alg is not a string")
		}
	}
	return s, nil
}

// rfcTime reads created or expires: an integer of Unix seconds.
func rfcTime(v any) (optionalTime, error) {
	n, ok := v.(int64)
	if !ok || n < 0 {
		return optionalTime{}, refuse(ErrMalformed, "created or expires is not a time")
	}
	return optionalTime{unix: n, set: true}, nil
}

// checkRFCCovered returns an error unless s covers the method, the
// target URI and, for a request with a body, the content digest.
func (s Signature) checkRFCCovered(method string, body []byte) error {
	required := []string{compMethod, compTargetURI}
	if needsDigest(method, body) {
		required = append(required, compContentDigest)
	}
	for _, c := range required {
		if !slices.Contains(s.headers, c) {
			return refuse(ErrCoverage, "a required component is not covered")
		}
	}
	return nil
}

// checkRFCTimes returns an error unless s was created inside the window
// w around now and has not expired.
func (s Signature) checkRFCTimes(now time.Time, w Window) error {
	if !within(time.Unix(s.created.unix, 0), now, w) {
		return refuse(ErrDate, "created outside the window")
	}
	if s.expires.set && !time.Unix(s.expires.unix, 0).After(now) {
		return refuse(ErrDate, "signature expired")
	}
	return nil
}

// checkRFCDigest checks the Content-Digest field against body when s
// covers it.
func (s Signature) checkRFCDigest(r Request, body []byte) error {
	if !slices.Contains(s.headers, compContentDigest) {
		return nil
	}
	fields := r.Header.Values("Content-Digest")
	if len(fields) == 0 {
		return refuse(ErrDigest, "content-digest covered, no Content-Digest field")
	}
	return CheckContentDigest(strings.Join(fields, ", "), body)
}

func (s Signature) verifyRFC9421(r Request, body []byte, key *rsa.PublicKey, now time.Time, w Window) error {
	if s.algorithm != "" && s.algorithm != algRSAv15SHA256 {
		return refuse(ErrAlgorithm, "alg is not rsa-v1_5-sha256")
	}
	if r.Target == nil {
		return refuse(ErrCoverage, "request has no target")
	}
	if err := s.checkRFCCovered(r.Method, body); err != nil {
		return err
	}
	if err := s.checkRFCTimes(now, w); err != nil {
		return err
	}
	if err := s.checkRFCDigest(r, body); err != nil {
		return err
	}
	base, err := signatureBase(r, s)
	if err != nil {
		return err
	}
	if key == nil {
		return refuse(ErrSignature, "no key given")
	}
	sum := sha256.Sum256([]byte(base))
	if rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], s.sig) != nil {
		return refuse(ErrSignature, "RSA check failed")
	}
	return nil
}
