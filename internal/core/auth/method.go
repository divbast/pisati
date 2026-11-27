// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package auth

// Method is how a session was signed in, as the session and the security
// log record it. The zero Method is no method; String spells each other
// as the database holds it, and ParseMethod reads that spelling back.
type Method uint8

// The sign-in methods.
const (
	// MethodPasskey is a passkey alone.
	MethodPasskey Method = iota + 1
	// MethodPasswordTOTP is a password, then a TOTP code.
	MethodPasswordTOTP
	// MethodPassword is a password alone, for an account with no second
	// factor, which then signs in to set one up.
	MethodPassword
	// MethodPasswordRecovery is a password, then a recovery code: it signs
	// in a recovered session.
	MethodPasswordRecovery
	// MethodRecovered is a session signed in with a password and a
	// recovery code that has since set up a new second factor.
	MethodRecovered
	// MethodProviderMFA is the OIDC provider, whose token says it asked
	// for a second factor itself.
	MethodProviderMFA
	// MethodProviderTOTP is the OIDC provider, then a TOTP code.
	MethodProviderTOTP
	// MethodProvider is the OIDC provider alone.
	MethodProvider
	// MethodEnrolment is a session that may do nothing but set up the
	// account's sign-in methods, as a new account's does.
	MethodEnrolment
)

// String returns m as the database spells it, as in password+totp; "" for
// the zero Method and for any value that is not one of the constants.
func (m Method) String() string {
	switch m {
	case MethodPasskey:
		return "passkey"
	case MethodPasswordTOTP:
		return "password+totp"
	case MethodPassword:
		return "password"
	case MethodPasswordRecovery:
		return "password+recovery"
	case MethodRecovered:
		return "recovered"
	case MethodProviderMFA:
		return "provider+mfa"
	case MethodProviderTOTP:
		return "provider+totp"
	case MethodProvider:
		return "provider"
	case MethodEnrolment:
		return "enrolment"
	}
	return ""
}

// ParseMethod returns the Method that String spells as s, or an error
// wrapping ErrInvalid for any other s, "" included. Its errors never
// repeat s.
func ParseMethod(s string) (Method, error) {
	// The constants are consecutive and String spells each, so the first
	// value it does not spell is past the last, however many are added.
	for m := MethodPasskey; m.String() != ""; m++ {
		if m.String() == s {
			return m, nil
		}
	}
	return 0, refuse("a stored sign-in method is not one that Pisati records")
}

// Factor is one kind of sign-in method an account holds, as the security
// log records it when one is added or removed. The zero Factor is no
// factor; String spells each other as the database holds it, and
// ParseFactor reads that spelling back.
type Factor uint8

// The factors.
const (
	// FactorPasskey is a passkey.
	FactorPasskey Factor = iota + 1
	// FactorPassword is a password.
	FactorPassword
	// FactorTOTP is a TOTP key, in an authenticator app.
	FactorTOTP
)

// String returns f as the database spells it, as in totp; "" for the zero
// Factor and for any value that is not one of the constants.
func (f Factor) String() string {
	switch f {
	case FactorPasskey:
		return "passkey"
	case FactorPassword:
		return "password"
	case FactorTOTP:
		return "totp"
	}
	return ""
}

// ParseFactor returns the Factor that String spells as s, or an error
// wrapping ErrInvalid for any other s, "" included. Its errors never
// repeat s.
func ParseFactor(s string) (Factor, error) {
	// The constants are consecutive and String spells each, so the first
	// value it does not spell is past the last, however many are added.
	for f := FactorPasskey; f.String() != ""; f++ {
		if f.String() == s {
			return f, nil
		}
	}
	return 0, refuse("a stored sign-in factor is not one that Pisati records")
}
