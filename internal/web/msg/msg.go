// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package msg is Pisati's message catalogue: every text a page shows a
// visitor, one function per message, each giving the message in the
// language it is asked for. Templates take their text from here alone,
// so that each message is written once, and a language that lacks one
// fails to build rather than show a page without it.
//
// English is the only language yet. A message that counts something
// takes the plural form its count takes in its language, by the Unicode
// CLDR's plural rules, which golang.org/x/text's plural package holds: a
// catalogue's method gets the count and its form, and picks its words
// by the form.
package msg

import (
	"math"
	"time"

	"golang.org/x/text/feature/plural"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/auth"
)

// Lang is a language Pisati's pages are written in.
type Lang uint8

// English is the language every message is written in first, and so the
// zero Lang: a page that names no language is in English.
const English Lang = 0

// text returns l's catalogue. English is the only one, so every Lang,
// English and any value no constant names alike, gets it.
func (Lang) text() english {
	return english{}
}

// Code returns l's language tag, as a page's lang attribute takes it: en
// for English.
func (l Lang) Code() string { return l.text().code() }

// form returns the plural form a count of n takes in l, by CLDR's
// cardinal rules, which judge a count by its absolute value. For the one
// count whose absolute value no int holds, math.MinInt, it gives that
// value modulo 10,000,000, as plural.Rules.MatchPlural takes an operand
// too large for an int.
func (l Lang) form(n int) plural.Form {
	switch {
	case n == math.MinInt:
		n = -(n % 10_000_000)
	case n < 0:
		n = -n
	}
	return plural.Cardinal.MatchPlural(l.text().tag(), n, 0, 0, 0, 0)
}

// SiteName is the site's name, as the header shows it and every page's
// title ends with it.
func SiteName(l Lang) string { return l.text().siteName() }

// PageTitle is a page's title: page, the page's own name, and the site's
// name after it.
func PageTitle(l Lang, page string) string { return l.text().pageTitle(page) }

// SkipToContent is the link a keyboard reaches first, which skips the
// header to the page's content.
func SkipToContent(l Lang) string { return l.text().skipToContent() }

// ThemeLabel names the form that switches the theme, for a screen reader.
func ThemeLabel(l Lang) string { return l.text().themeLabel() }

// ThemeLight is the button that picks the light theme.
func ThemeLight(l Lang) string { return l.text().themeLight() }

// ThemeDark is the button that picks the dark theme.
func ThemeDark(l Lang) string { return l.text().themeDark() }

// ThemeAuto is the button that has the theme follow the visitor's system.
func ThemeAuto(l Lang) string { return l.text().themeAuto() }

// HomeBody is what the home page says while nothing is published.
func HomeBody(l Lang) string { return l.text().homeBody() }

// SignInLink is the home page's link to the sign-in page.
func SignInLink(l Lang) string { return l.text().signInLink() }

// SignInTitle is the sign-in page's name and heading.
func SignInTitle(l Lang) string { return l.text().signInTitle() }

// UsernameLabel labels the sign-in form's username field.
func UsernameLabel(l Lang) string { return l.text().usernameLabel() }

// PasswordLabel labels the sign-in form's password field.
func PasswordLabel(l Lang) string { return l.text().passwordLabel() }

// SignInButton is the sign-in form's button.
func SignInButton(l Lang) string { return l.text().signInButton() }

// SignInWrong says the username or the password was wrong, and never
// which.
func SignInWrong(l Lang) string { return l.text().signInWrong() }

// SecondStepTitle is the name and heading of a sign-in's second step,
// which asks for a code.
func SecondStepTitle(l Lang) string { return l.text().secondStepTitle() }

// SecondStepIntro says which codes the second step takes.
func SecondStepIntro(l Lang) string { return l.text().secondStepIntro() }

// CodeLabel labels the second step's code field.
func CodeLabel(l Lang) string { return l.text().codeLabel() }

// StartOverTitle heads the page a step that has ended answers with.
func StartOverTitle(l Lang) string { return l.text().startOverTitle() }

// StartOverBody says why the step ended, and to start again.
func StartOverBody(l Lang) string { return l.text().startOverBody() }

// ProveTitle heads the page that asks a signed-in visitor, or one part
// way through a sign-in, to prove it is them.
func ProveTitle(l Lang) string { return l.text().proveTitle() }

// PasskeySignInButton is the button that signs in with a passkey.
func PasskeySignInButton(l Lang) string { return l.text().passkeySignInButton() }

// NotFoundTitle heads the page a 404 shows.
func NotFoundTitle(l Lang) string { return l.text().notFoundTitle() }

// NotFoundBody says there is no page where the visitor asked.
func NotFoundBody(l Lang) string { return l.text().notFoundBody() }

// ForbiddenTitle heads the page a 403 shows.
func ForbiddenTitle(l Lang) string { return l.text().forbiddenTitle() }

// ForbiddenBody says the visitor may not do what they asked.
func ForbiddenBody(l Lang) string { return l.text().forbiddenBody() }

// InvalidTitle heads the page a 400 shows, above the reason InvalidReason
// gives.
func InvalidTitle(l Lang) string { return l.text().invalidTitle() }

// InvalidReason says which rule an input broke, by r. It never names the
// input or repeats it: a Reason holds neither. The zero Reason, and any
// value no constant names, get a text of their own, which says only that
// an input could not be used.
func InvalidReason(l Lang, r app.Reason) string { return l.text().invalidReason(r) }

// ConflictTitle heads the page a 409 shows.
func ConflictTitle(l Lang) string { return l.text().conflictTitle() }

// ConflictBody says the change asked for clashes with what is there.
func ConflictBody(l Lang) string { return l.text().conflictBody() }

// TooManyTitle heads the page a 429 shows.
func TooManyTitle(l Lang) string { return l.text().tooManyTitle() }

// TooManyBody asks the visitor to wait before trying again.
func TooManyBody(l Lang) string { return l.text().tooManyBody() }

// ServerErrorTitle heads the page a 500 shows.
func ServerErrorTitle(l Lang) string { return l.text().serverErrorTitle() }

// ServerErrorBody says the server failed, and nothing of how.
func ServerErrorBody(l Lang) string { return l.text().serverErrorBody() }

// BackHome is every error page's link to the home page.
func BackHome(l Lang) string { return l.text().backHome() }

// TOTPQRLabel names the QR code that holds the authenticator app's key,
// for a screen reader.
func TOTPQRLabel(l Lang) string { return l.text().totpQRLabel() }

// SignOutButton is the button that signs the visitor out.
func SignOutButton(l Lang) string { return l.text().signOutButton() }

// DateTime is a moment as pages show it: its day, month and year, and its
// hours and minutes in UTC, as in 26 November 2026, 14:05 UTC, whatever
// time zone t is in.
func DateTime(l Lang, t time.Time) string { return l.text().dateTime(t) }

// SecurityTitle is the sign-in and security page's name and heading.
func SecurityTitle(l Lang) string { return l.text().securityTitle() }

// SessionsHeading heads the list of the browsers the account is signed in
// from.
func SessionsHeading(l Lang) string { return l.text().sessionsHeading() }

// SessionAgent names the browser and the system a session signed in
// from, by their names (BrowserName, SystemName).
func SessionAgent(l Lang, a auth.Agent) string {
	return l.text().sessionAgent(BrowserName(l, a.Browser), SystemName(l, a.System))
}

// BrowserName is the name of the browser b: its proper name, or
// UnknownBrowser for auth.BrowserOther and any value no constant names.
func BrowserName(l Lang, b auth.Browser) string { return l.text().browserName(b) }

// SystemName is the name of the operating system s: its proper name, or
// UnknownSystem for auth.SystemOther and any value no constant names.
func SystemName(l Lang, s auth.System) string { return l.text().systemName(s) }

// UnknownBrowser names a browser that the User-Agent's coarse reading
// does not tell apart.
func UnknownBrowser(l Lang) string { return l.text().unknownBrowser() }

// UnknownSystem names an operating system that the User-Agent's coarse
// reading does not tell apart, as it follows "on".
func UnknownSystem(l Lang) string { return l.text().unknownSystem() }

// SessionThis marks, in the list of sessions, the one the visitor is
// using.
func SessionThis(l Lang) string { return l.text().sessionThis() }

// SessionSignedIn says when a session signed in, at, as DateTime shows it.
func SessionSignedIn(l Lang, at time.Time) string { return l.text().sessionSignedIn(DateTime(l, at)) }

// SessionLastUsed says when a session was last used, at, as DateTime
// shows it.
func SessionLastUsed(l Lang, at time.Time) string { return l.text().sessionLastUsed(DateTime(l, at)) }

// SecondStepWrong says the code given at a sign-in's second step was
// wrong, and that left more tries are left, in the plural form left
// takes in l.
func SecondStepWrong(l Lang, left int) string { return l.text().secondStepWrong(left, l.form(left)) }

// SignInTryLater says a sign-in was held back for the failed tries before
// it, and to try again in seconds, in the plural form seconds takes in l.
func SignInTryLater(l Lang, seconds int) string {
	return l.text().signInTryLater(seconds, l.form(seconds))
}

// NoticeMethodChanged tells every session of an account that its sign-in
// methods changed at at, as DateTime shows it, and what to do if that
// was not its user.
func NoticeMethodChanged(l Lang, at time.Time) string {
	return l.text().noticeMethodChanged(DateTime(l, at))
}

// NoticeRecovery tells every session of an account that someone signed in
// to it with a recovery code at at, and what to do if that was not its
// user.
func NoticeRecovery(l Lang, at time.Time) string { return l.text().noticeRecovery(DateTime(l, at)) }

// NoticeSecondStepFailed tells every session of an account that someone
// gave its password at at, from the browser and system a, by their names,
// but not the code after it, and what to do if that was not its user.
func NoticeSecondStepFailed(l Lang, at time.Time, a auth.Agent) string {
	return l.text().noticeSecondStepFailed(DateTime(l, at), BrowserName(l, a.Browser), SystemName(l, a.System))
}

// NoticeNewBrowser tells every session of an account that it signed in at
// at from a browser it had not signed in from before, a's browser and
// system, by their names, and what to do if that was not its user.
func NoticeNewBrowser(l Lang, at time.Time, a auth.Agent) string {
	return l.text().noticeNewBrowser(DateTime(l, at), BrowserName(l, a.Browser), SystemName(l, a.System))
}
