// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package auth_test

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/auth"
)

// rfcKey returns the key of RFC 4226 Appendix D and of RFC 6238 Appendix
// B's SHA-1 rows.
func rfcKey(t testing.TB) auth.TOTPKey {
	t.Helper()
	k, err := auth.NewTOTPKey([20]byte([]byte(rfcKeySeed)))
	if err != nil {
		t.Fatalf("NewTOTPKey: %v", err)
	}
	return k
}

func parseCode(t testing.TB, s string) auth.Code {
	t.Helper()
	c, err := auth.ParseCode(s)
	if err != nil {
		t.Fatalf("ParseCode(%q): %v", s, err)
	}
	return c
}

func TestHOTPRFC4226(t *testing.T) {
	k := rfcKey(t)
	for _, c := range []struct {
		counter uint64
		want    string
	}{
		{0, "755224"},
		{1, "287082"},
		{2, "359152"},
		{3, "969429"},
		{4, "338314"},
		{5, "254676"},
		{6, "287922"},
		{7, "162583"},
		{8, "399871"},
		{9, "520489"},
	} {
		if got := auth.HOTP(k, c.counter).Reveal(); got != c.want {
			t.Errorf("HOTP(RFC key, %d) = %s, want %s", c.counter, got, c.want)
		}
	}
}

// TestTOTPRFC6238SHA1 takes the last six digits of the eight that
// Appendix B's SHA-1 rows give, and their T, written there in hex.
func TestTOTPRFC6238SHA1(t *testing.T) {
	k := rfcKey(t)
	for _, c := range []struct {
		unix    int64
		step    auth.Step
		counter uint64
		want    string
	}{
		{59, 0x1, 0x1, "287082"},
		{1111111109, 0x23523EC, 0x23523EC, "081804"},
		{1111111111, 0x23523ED, 0x23523ED, "050471"},
		{1234567890, 0x273EF07, 0x273EF07, "005924"},
		{2000000000, 0x3F940AA, 0x3F940AA, "279037"},
		{20000000000, 0x27BC86AA, 0x27BC86AA, "353130"},
	} {
		at := time.Unix(c.unix, 0)
		if got := auth.StepOf(at); got != c.step {
			t.Errorf("StepOf(Unix %d) = %#x, want %#x", c.unix, got, c.step)
		}
		if got := auth.HOTP(k, c.counter).Reveal(); got != c.want {
			t.Errorf("HOTP(RFC key, %#x) = %s, want %s", c.counter, got, c.want)
		}
		if step, drift, ok := auth.CheckTOTP(k, parseCode(t, c.want), at, 0); !ok || step != c.step || drift != auth.DriftNone {
			t.Errorf("CheckTOTP(RFC key, %s, Unix %d, 0) = %#x, %d, %v; want %#x, no drift, true", c.want, c.unix, step,
				drift, ok, c.step)
		}
	}
}

// TestCheckTOTPWindow: a code is taken in its own step, with no drift,
// and in the step after it, as the code of the previous step, with a
// drift of one step behind; never before its step, as a code of the next
// step, nor two steps after it.
func TestCheckTOTPWindow(t *testing.T) {
	k := rfcKey(t)
	const s = 59_000_000 // a step in 2026
	code := auth.HOTP(k, s)
	for _, c := range []struct {
		name      string
		now, last auth.Step
		want      bool
		drift     auth.Drift
	}{
		{"now its own step", s, 0, true, auth.DriftNone},
		{"now one step after it: the previous step's code", s + 1, 0, true, auth.DriftBehind},
		{"now one step before it: the next step's code", s - 1, 0, false, auth.DriftNone},
		{"now two steps before it", s - 2, 0, false, auth.DriftNone},
		{"now two steps after it", s + 2, 0, false, auth.DriftNone},
		{"now its own step, already used", s, s, false, auth.DriftNone},
		{"now one step after it, already used", s + 1, s, false, auth.DriftNone},
		{"now one step after it, a later step used", s + 1, s + 1, false, auth.DriftNone},
		{"now its own step, the step before it used", s, s - 1, true, auth.DriftNone},
	} {
		// The first and the last second of the step.
		for _, at := range []time.Time{time.Unix(int64(c.now)*30, 0), time.Unix(int64(c.now)*30+29, 0)} {
			step, drift, ok := auth.CheckTOTP(k, code, at, c.last)
			if ok != c.want || drift != c.drift || (ok && step != s) || (!ok && step != 0) {
				t.Errorf("%s: CheckTOTP(code of step %d, %v, last %d) = %d, %d, %v; want %v, drift %d", c.name, s, at.Unix(),
					c.last, step, drift, ok, c.want, c.drift)
			}
		}
	}

	r := code.Reveal()
	wrong := parseCode(t, r[:5]+string("0123456789"[(strings.IndexByte("0123456789", r[5])+1)%10]))
	if step, _, ok := auth.CheckTOTP(k, wrong, time.Unix(s*30, 0), 0); ok {
		t.Errorf("CheckTOTP(%s, the step of %s) = %d, true; want false", wrong.Reveal(), r, step)
	}
	if step, _, ok := auth.CheckTOTP(k, auth.Code{}, time.Unix(s*30, 0), 0); ok {
		t.Errorf("CheckTOTP(the zero Code) = %d, true; want false", step)
	}
	if step, _, ok := auth.CheckTOTP(auth.TOTPKey{}, code, time.Unix(s*30, 0), 0); ok {
		t.Errorf("CheckTOTP(the zero TOTPKey) = %d, true; want false", step)
	}
	// Before 1970 the steps are negative, and HOTP has no counter for them:
	// in step 0, the step before is skipped.
	if step, drift, ok := auth.CheckTOTP(k, auth.HOTP(k, 0), time.Unix(0, 0), math.MinInt64); !ok || step != 0 ||
		drift != auth.DriftNone {
		t.Errorf("CheckTOTP(code of step 0, Unix 0) = %d, %d, %v; want 0, no drift, true", step, drift, ok)
	}
	if step, drift, ok := auth.CheckTOTP(k, auth.HOTP(k, 0), time.Unix(30, 0), math.MinInt64); !ok || step != 0 ||
		drift != auth.DriftBehind {
		t.Errorf("CheckTOTP(code of step 0, Unix 30) = %d, %d, %v; want 0, a step behind, true", step, drift, ok)
	}
}

// TestCheckTOTPTakesTheLatestStep: when a code is the code of both steps
// it may be for, CheckTOTP returns the later, now's, with no drift, so
// that once the caller stores it as last, the code is refused at both.
func TestCheckTOTPTakesTheLatestStep(t *testing.T) {
	k := rfcKey(t)
	// A search over the RFC key's steps from 59,000,000 found these: one
	// code for two steps in a row.
	const early, late = 59_061_240, 59_061_241
	code := auth.HOTP(k, early)
	if code.Reveal() != "963181" || auth.HOTP(k, late).Reveal() != "963181" || auth.HOTP(k, late+1).Reveal() == "963181" {
		t.Fatalf("HOTP of steps %d, %d and %d = %s, %s and %s; want 963181, 963181 and another code", early, late, late+1,
			code.Reveal(), auth.HOTP(k, late).Reveal(), auth.HOTP(k, late+1).Reveal())
	}
	at := time.Unix(late*30, 0)
	step, drift, ok := auth.CheckTOTP(k, code, at, 0)
	if !ok || step != late || drift != auth.DriftNone {
		t.Fatalf("CheckTOTP(963181, step %d) = %d, %d, %v; want %d, no drift, true", late, step, drift, ok, late)
	}
	if again, _, ok := auth.CheckTOTP(k, code, at, step); ok {
		t.Errorf("CheckTOTP(963181, step %d, last %d) = %d, true; want the code refused once used", late, step, again)
	}
}

func TestStepOf(t *testing.T) {
	sydney := time.FixedZone("AEDT", 11*60*60)
	for _, c := range []struct {
		unix int64
		want auth.Step
	}{
		{0, 0},
		{29, 0},
		{30, 1},
		{59, 1},
		{60, 2},
		// Before 1970, a step still starts at a multiple of 30 seconds.
		{-1, -1},
		{-30, -1},
		{-31, -2},
	} {
		if got := auth.StepOf(time.Unix(c.unix, 0)); got != c.want {
			t.Errorf("StepOf(Unix %d) = %d, want %d", c.unix, got, c.want)
		}
		if got := auth.StepOf(time.Unix(c.unix, 999_999_999).In(sydney)); got != c.want {
			t.Errorf("StepOf(Unix %d and 999,999,999 ns, in Sydney) = %d, want %d", c.unix, got, c.want)
		}
	}
}

func TestParseCode(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"123456", "123456"},
		{" 123 456 ", "123456"},
		{"1 2 3 4 5 6", "123456"},
		{"000000", "000000"},
	} {
		got, err := auth.ParseCode(c.in)
		if err != nil || got.Reveal() != c.want {
			t.Errorf("ParseCode(%q) = %q, %v; want %s", c.in, got.Reveal(), err, c.want)
		}
	}
	for _, in := range []string{
		"12345", "1234567", "12a456", "\uff11\uff12\uff13\uff14\uff15\uff16", "",
		"      ", "\t123456", "123456\n", "-123456", "12345\uff16", "+12345", "1234567 ",
	} {
		got, err := auth.ParseCode(in)
		if !errors.Is(err, auth.ErrCodeForm) || err.Error() != auth.ErrCodeForm.Error() || got.Reveal() != "" {
			t.Errorf("ParseCode(%q) = %q, %v; want the zero Code and ErrCodeForm", in, got.Reveal(), err)
		}
	}
	if got := (auth.Code{}).Reveal(); got != "" {
		t.Errorf("the zero Code reveals %q, want \"\"", got)
	}
}

func TestOTPAuthURI(t *testing.T) {
	k := rfcKey(t)
	const rfcBase32 = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	if got := k.Base32(); got != rfcBase32 {
		t.Fatalf("Base32() = %q, want %q", got, rfcBase32)
	}
	const tail = "&algorithm=SHA1&digits=6&period=30"
	for _, c := range []struct{ issuer, account, want string }{
		{"blog.example.org", "alice", "otpauth://totp/blog.example.org:alice?secret=" + rfcBase32 + "&issuer=blog.example.org" + tail},
		{"xn--bcher-kva.example", "a-b-9", "otpauth://totp/xn--bcher-kva.example:a-b-9?secret=" + rfcBase32 +
			"&issuer=xn--bcher-kva.example" + tail},
		{"Blog_~.", "_~.", "otpauth://totp/Blog_~.:_~.?secret=" + rfcBase32 + "&issuer=Blog_~." + tail},
		{"my blog", "a:b", "otpauth://totp/my%20blog:a%3Ab?secret=" + rfcBase32 + "&issuer=my%20blog" + tail},
		{"b\u00fccher.example", "\u00e9", "otpauth://totp/b%C3%BCcher.example:%C3%A9?secret=" + rfcBase32 +
			"&issuer=b%C3%BCcher.example" + tail},
		{"a&b=c", "d?e#f%g/h+i", "otpauth://totp/a%26b%3Dc:d%3Fe%23f%25g%2Fh%2Bi?secret=" + rfcBase32 + "&issuer=a%26b%3Dc" + tail},
	} {
		if got := auth.OTPAuthURI(k, c.issuer, c.account); got != c.want {
			t.Errorf("OTPAuthURI(%q, %q) =\n%s\nwant\n%s", c.issuer, c.account, got, c.want)
		}
	}
	if got := auth.OTPAuthURI(auth.TOTPKey{}, "blog.example.org", "alice"); got != "" {
		t.Errorf("OTPAuthURI(the zero TOTPKey) = %q, want \"\"", got)
	}
}

func TestTOTPKey(t *testing.T) {
	k := rfcKey(t)
	raw := k.Raw()
	if string(raw) != rfcKeySeed {
		t.Fatalf("Raw() = %q, want %q", raw, rfcKeySeed)
	}
	raw[0] ^= 0xff
	if string(k.Raw()) != rfcKeySeed {
		t.Errorf("changing what Raw returned changed the key to %q", k.Raw())
	}

	in := []byte(rfcKeySeed)
	parsed, err := auth.ParseTOTPKey(in)
	if err != nil {
		t.Fatalf("ParseTOTPKey(%q): %v", in, err)
	}
	in[0] ^= 0xff
	if string(parsed.Raw()) != rfcKeySeed || parsed.Base32() != k.Base32() {
		t.Errorf("ParseTOTPKey(%q) = %q after the caller changed its slice, want the bytes it was given", rfcKeySeed, parsed.Raw())
	}
	for _, c := range []struct {
		name string
		raw  []byte
	}{
		{"nil", nil},
		{"no bytes", []byte{}},
		{"19 bytes", []byte(rfcKeySeed)[:19]},
		{"21 bytes", []byte(rfcKeySeed + "1")},
		{"20 bytes that are all zero", make([]byte, 20)},
	} {
		if got, err := auth.ParseTOTPKey(c.raw); !errors.Is(err, auth.ErrInvalid) || got.Raw() != nil {
			t.Errorf("%s: ParseTOTPKey = %x, %v; want the zero TOTPKey and ErrInvalid", c.name, got.Raw(), err)
		}
	}

	var zero auth.TOTPKey
	if zero.Raw() != nil || zero.Base32() != "" || auth.HOTP(zero, 1).Reveal() != "" {
		t.Errorf("the zero TOTPKey has Raw %x, Base32 %q and HOTP %q; want nil, \"\" and the zero Code", zero.Raw(),
			zero.Base32(), auth.HOTP(zero, 1).Reveal())
	}
}

// FuzzParseCode checks ParseCode against its rule, six ASCII digits with
// any spaces among them, and that its one error is ErrCodeForm.
func FuzzParseCode(f *testing.F) {
	for _, s := range []string{"123456", " 123 456 ", "12345", "1234567", "12a456", "\uff11\uff12\uff13\uff14\uff15\uff16", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		c, err := auth.ParseCode(s)
		digits := strings.ReplaceAll(s, " ", "")
		if len(digits) == 6 && strings.Trim(digits, "0123456789") == "" {
			if err != nil || c.Reveal() != digits {
				t.Fatalf("ParseCode(%q) = %q, %v; want %s", s, c.Reveal(), err, digits)
			}
			return
		}
		if !errors.Is(err, auth.ErrCodeForm) || err.Error() != auth.ErrCodeForm.Error() || c.Reveal() != "" {
			t.Fatalf("ParseCode(%q) = %q, %v; want the zero Code and ErrCodeForm", s, c.Reveal(), err)
		}
	})
}

// FuzzHOTP checks that every key and counter give a code of six digits,
// the same each time, which ParseCode reads back.
func FuzzHOTP(f *testing.F) {
	f.Add([]byte(rfcKeySeed), uint64(0))
	f.Add([]byte(rfcKeySeed), uint64(math.MaxUint64))
	f.Add([]byte("\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff"), uint64(1<<63))
	f.Fuzz(func(t *testing.T, raw []byte, counter uint64) {
		k, err := auth.ParseTOTPKey(raw)
		if err != nil {
			return
		}
		code := auth.HOTP(k, counter).Reveal()
		if len(code) != 6 || strings.Trim(code, "0123456789") != "" {
			t.Fatalf("HOTP(%x, %d) = %q, want six digits", raw, counter, code)
		}
		if again := auth.HOTP(k, counter).Reveal(); again != code {
			t.Fatalf("HOTP(%x, %d) = %s, then %s", raw, counter, code, again)
		}
		if back, err := auth.ParseCode(code); err != nil || back.Reveal() != code {
			t.Fatalf("ParseCode(HOTP(%x, %d) = %s) = %q, %v", raw, counter, code, back.Reveal(), err)
		}
	})
}
