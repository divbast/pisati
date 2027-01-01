// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpsig_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
)

// rfc9530Body is the body of RFC 9530's examples, Appendix B.1: 19 bytes,
// ending in a line feed.
const rfc9530Body = "{\"hello\": \"world\"}\n"

// The digests RFC 9530 gives for rfc9530Body: sha-256 in Figure 12,
// sha-512 in Section 2.
const (
	rfc9530SHA256 = "RK/0qy18MlBSVnWgjwz6lZEWjP/lF5HF9bvEF8FabDg="
	rfc9530SHA512 = "YMAam51Jz/jOATT6/zvHrLVgOYTGFy1d6GJiOHTohq4yP+pgk4vf2aCsyRZOtw8MjkM7iw7yZ/WkppmM44T3qg=="
	// emptySHA256 is the sha-256 of no bytes, RFC 9530 Figure 14.
	emptySHA256 = "47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU="
)

func TestDigestsTable(t *testing.T) {
	body := []byte(rfc9530Body)
	if got, want := httpsig.ContentDigest(body), "sha-256=:"+rfc9530SHA256+":"; got != want {
		t.Errorf("ContentDigest = %q, want %q", got, want)
	}
	if got, want := httpsig.LegacyDigest(body), "SHA-256="+rfc9530SHA256; got != want {
		t.Errorf("LegacyDigest = %q, want %q", got, want)
	}

	for _, c := range []struct {
		name  string
		field string
		want  error
	}{
		{"RFC 9530's sha-256", "sha-256=:" + rfc9530SHA256 + ":", nil},
		{"sha-256 beside sha-512", "sha-512=:" + rfc9530SHA512 + ":, sha-256=:" + rfc9530SHA256 + ":", nil},
		{"sha-256 beside an unknown algorithm", "md5=:AAAA:, sha-256=:" + rfc9530SHA256 + ":", nil},
		{"sha-512 alone", "sha-512=:" + rfc9530SHA512 + ":", httpsig.ErrDigest},
		{"a wrong value", "sha-256=:" + emptySHA256 + ":", httpsig.ErrDigest},
		{"base64 with bad padding", "sha-256=:" + strings.TrimSuffix(rfc9530SHA256, "=") + "==:", httpsig.ErrDigest},
		{"base64 without padding", "sha-256=:" + strings.TrimSuffix(rfc9530SHA256, "=") + ":", httpsig.ErrDigest},
		{"a string, not bytes", `sha-256="` + rfc9530SHA256 + `"`, httpsig.ErrDigest},
		{"not a dictionary", "sha-256", httpsig.ErrDigest},
		{"upper-case key", "SHA-256=:" + rfc9530SHA256 + ":", httpsig.ErrDigest},
		{"empty", "", httpsig.ErrDigest},
		{"past the size limit", strings.Repeat("a=1, ", httpsig.MaxField/5) + "sha-256=:" + rfc9530SHA256 + ":", httpsig.ErrDigest},
	} {
		if err := httpsig.CheckContentDigest(c.field, body); !errors.Is(err, c.want) || (c.want == nil) != (err == nil) {
			t.Errorf("CheckContentDigest, %s: %v, want %v", c.name, err, c.want)
		}
	}

	for _, c := range []struct {
		name  string
		field string
		want  error
	}{
		{"SHA-256", "SHA-256=" + rfc9530SHA256, nil},
		{"SHA-256 beside MD5", "SHA-256=" + rfc9530SHA256 + ", MD5=Sd/dVLAcvNLSq16eXua5uQ==", nil},
		{"MD5 first", "MD5=Sd/dVLAcvNLSq16eXua5uQ==,SHA-256=" + rfc9530SHA256, nil},
		{"sha-256 in lower case", "sha-256=" + rfc9530SHA256, nil},
		{"Sha-256 in mixed case", "Sha-256=" + rfc9530SHA256, nil},
		{"MD5 alone", "MD5=Sd/dVLAcvNLSq16eXua5uQ==", httpsig.ErrDigest},
		{"SHA-512 alone", "SHA-512=" + rfc9530SHA512, httpsig.ErrDigest},
		{"a wrong value", "SHA-256=" + emptySHA256, httpsig.ErrDigest},
		{"a wrong value beside a right one", "SHA-256=" + rfc9530SHA256 + ", SHA-256=" + emptySHA256, httpsig.ErrDigest},
		{"base64 with bad padding", "SHA-256=" + strings.TrimSuffix(rfc9530SHA256, "=") + "==", httpsig.ErrDigest},
		{"no value", "SHA-256", httpsig.ErrDigest},
		{"not a digest", "invalid", httpsig.ErrDigest},
		{"an empty entry", "SHA-256=" + rfc9530SHA256 + ",,", httpsig.ErrDigest},
		{"empty", "", httpsig.ErrDigest},
		{"past the size limit", "SHA-256=" + rfc9530SHA256 + "," + strings.Repeat(" ", httpsig.MaxField), httpsig.ErrDigest},
	} {
		if err := httpsig.CheckLegacyDigest(c.field, body); !errors.Is(err, c.want) || (c.want == nil) != (err == nil) {
			t.Errorf("CheckLegacyDigest, %s: %v, want %v", c.name, err, c.want)
		}
	}
}
