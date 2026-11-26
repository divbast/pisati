// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package account

// Settings are the site's settings that an admin changes with the CLI,
// and the database keeps. The zero Settings are the defaults: sign-up
// closed, invites made by admins, and MFA required.
type Settings struct {
	Signup  SignupMode
	Invites InviteMakers
	MFA     MFARule
}

// MFARule is how much a sign-in must prove. The zero MFARule is
// MFARequired, the default; String spells each as the database holds it,
// and ParseMFARule reads that spelling back.
type MFARule uint8

// The MFA rules.
const (
	// MFARequired is the default: a sign-in is a passkey, or a password
	// or the OIDC provider with a second factor.
	MFARequired MFARule = iota
	// MFARelaxed lets users and trusted users keep a password alone, and
	// sign in with the OIDC provider alone when its token asserts no
	// second factor. It never reaches the owner or admins.
	MFARelaxed
)

// String returns r as the database spells it, as in relaxed; "" for any
// value that is not one of the constants.
func (r MFARule) String() string {
	switch r {
	case MFARequired:
		return "required"
	case MFARelaxed:
		return "relaxed"
	}
	return ""
}

// ParseMFARule returns the MFARule that String spells as s, or
// MFARequired and an error wrapping ErrInvalid for any other s, ""
// included. Its errors never repeat s.
func ParseMFARule(s string) (MFARule, error) {
	return parse(s, MFARequired, "the MFA rule")
}

// SignupMode is how someone without an invite may get an account. The
// zero SignupMode is SignupClosed, the default; String spells each as the
// database holds it, and ParseSignupMode reads that spelling back.
type SignupMode uint8

// The sign-up modes. An invite makes an active account in each of them.
const (
	// SignupClosed is the default: accounts come only from invites and
	// the CLI.
	SignupClosed SignupMode = iota
	// SignupApproval lets anyone apply: the account starts pending, until
	// an admin approves it.
	SignupApproval
	// SignupOpen gives anyone an active account at once.
	SignupOpen
)

// String returns m as the database spells it, as in approval; "" for any
// value that is not one of the constants.
func (m SignupMode) String() string {
	switch m {
	case SignupClosed:
		return "closed"
	case SignupApproval:
		return "approval"
	case SignupOpen:
		return "open"
	}
	return ""
}

// ParseSignupMode returns the SignupMode that String spells as s, or
// SignupClosed and an error wrapping ErrInvalid for any other s, ""
// included. Its errors never repeat s.
func ParseSignupMode(s string) (SignupMode, error) {
	return parse(s, SignupClosed, "the sign-up mode")
}

// InviteMakers is who may make invites. The zero InviteMakers is
// InvitesByAdmins, the default; String spells each as the database holds
// it, and ParseInviteMakers reads that spelling back.
type InviteMakers uint8

// Who may make invites.
const (
	// InvitesByAdmins is the default: the owner and admins.
	InvitesByAdmins InviteMakers = iota
	// InvitesByEveryone is every account, whatever its role.
	InvitesByEveryone
)

// String returns w as the database spells it, as in everyone; "" for any
// value that is not one of the constants.
func (w InviteMakers) String() string {
	switch w {
	case InvitesByAdmins:
		return "admins"
	case InvitesByEveryone:
		return "everyone"
	}
	return ""
}

// ParseInviteMakers returns the InviteMakers that String spells as s, or
// InvitesByAdmins and an error wrapping ErrInvalid for any other s, ""
// included. Its errors never repeat s.
func ParseInviteMakers(s string) (InviteMakers, error) {
	return parse(s, InvitesByAdmins, "the invites setting")
}
