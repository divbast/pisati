// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package msg

import (
	"strconv"
	"time"

	"golang.org/x/text/feature/plural"
	"golang.org/x/text/language"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/auth"
)

// english is the English catalogue: each message's text, as msg.go's
// function of the same name gives it.
type english struct{}

func (english) code() string     { return "en" }
func (english) siteName() string { return "Pisati" }

// tag is the language whose plural rules English's counts take.
func (english) tag() language.Tag { return language.English }

func (e english) pageTitle(page string) string { return page + " · " + e.siteName() }

func (english) skipToContent() string       { return "Skip to content" }
func (english) themeLabel() string          { return "Theme" }
func (english) themeLight() string          { return "Light" }
func (english) themeDark() string           { return "Dark" }
func (english) themeAuto() string           { return "Auto" }
func (english) homeBody() string            { return "Nothing has been published here yet." }
func (english) signInLink() string          { return "Sign in" }
func (english) signInTitle() string         { return "Sign in" }
func (english) usernameLabel() string       { return "Username" }
func (english) passwordLabel() string       { return "Password" }
func (english) signInButton() string        { return "Sign in" }
func (english) signInWrong() string         { return "The username or password is wrong." }
func (english) secondStepTitle() string     { return "Enter your code" }
func (english) codeLabel() string           { return "Code" }
func (english) startOverTitle() string      { return "Start again" }
func (english) proveTitle() string          { return "Confirm it's you" }
func (english) passkeySignInButton() string { return "Sign in with a passkey" }
func (english) notFoundTitle() string       { return "Page not found" }
func (english) notFoundBody() string        { return "There's no page at this address." }
func (english) forbiddenTitle() string      { return "Not allowed" }
func (english) forbiddenBody() string       { return "You don't have permission to do that." }
func (english) invalidTitle() string        { return "Check what you entered" }
func (english) conflictTitle() string       { return "Can't make that change" }
func (english) conflictBody() string        { return "It conflicts with something that already exists." }
func (english) tooManyTitle() string        { return "Too many requests" }
func (english) tooManyBody() string         { return "Wait a moment, then try again." }
func (english) serverErrorTitle() string    { return "Something went wrong" }
func (english) serverErrorBody() string {
	return "The server couldn't handle this request. Try again later."
}
func (english) backHome() string { return "Go to the home page" }

func (english) secondStepIntro() string {
	return "Enter the 6-digit code from your authenticator app, or one of your recovery codes."
}

func (english) startOverBody() string {
	return "This step timed out, or it was already used. Start again from the beginning."
}

func (e english) invalidReason(r app.Reason) string {
	switch r {
	case app.Required:
		return "Something required was left empty."
	case app.TooShort:
		return "Something you entered is too short."
	case app.TooLong:
		return "Something you entered is too long."
	case app.NotAllowed:
		return "Something you entered isn't allowed."
	case app.Malformed:
		return "Something you entered isn't in the right form."
	case app.Taken:
		return e.reasonTaken()
	case app.Wrong:
		return e.reasonWrong()
	case app.Expired:
		return e.reasonExpired()
	case app.Mismatch:
		return e.reasonMismatch()
	}
	return "Something you entered can't be used."
}

func (english) reasonTaken() string    { return "That username is taken. Choose another." }
func (english) reasonWrong() string    { return "That isn't right. Check it and try again." }
func (english) reasonExpired() string  { return "This has expired." }
func (english) reasonMismatch() string { return "That doesn't match." }

func (english) signOutButton() string { return "Sign out" }

func (english) totpQRLabel() string { return "QR code for your authenticator app" }

// dateTime is DateTime's form: 26 November 2026, 14:05 UTC.
func (english) dateTime(t time.Time) string { return t.UTC().Format("2 January 2006, 15:04 UTC") }

func (english) securityTitle() string   { return "Sign-in and security" }
func (english) sessionsHeading() string { return "Where you're signed in" }
func (english) unknownBrowser() string  { return "Unknown browser" }
func (english) unknownSystem() string   { return "an unknown system" }
func (english) sessionThis() string     { return "This browser" }

func (english) sessionAgent(browser, system string) string { return browser + " on " + system }
func (english) sessionSignedIn(date string) string         { return "Signed in " + date }
func (english) sessionLastUsed(date string) string         { return "Last used " + date }

// The browsers' and systems' names are proper names, the same in every
// language.
func (e english) browserName(b auth.Browser) string {
	switch b {
	case auth.BrowserFirefox:
		return "Firefox"
	case auth.BrowserChrome:
		return "Chrome"
	case auth.BrowserSafari:
		return "Safari"
	case auth.BrowserEdge:
		return "Edge"
	case auth.BrowserOpera:
		return "Opera"
	case auth.BrowserSamsung:
		return "Samsung Internet"
	case auth.BrowserOther:
	}
	return e.unknownBrowser()
}

func (e english) systemName(s auth.System) string {
	switch s {
	case auth.SystemWindows:
		return "Windows"
	case auth.SystemMacOS:
		return "macOS"
	case auth.SystemIOS:
		return "iOS"
	case auth.SystemAndroid:
		return "Android"
	case auth.SystemLinux:
		return "Linux"
	case auth.SystemChromeOS:
		return "ChromeOS"
	case auth.SystemOther:
	}
	return e.unknownSystem()
}

func (english) secondStepWrong(left int, f plural.Form) string {
	return "That code is wrong. You have " + strconv.Itoa(left) + " more " + tries(f) + "."
}

func (english) signInTryLater(seconds int, f plural.Form) string {
	return "Too many tries. Try again in " + strconv.Itoa(seconds) + " " + secondsWord(f) + "."
}

// secondsWord is "second" or "seconds", by the plural form f of its
// count, as tries picks its word.
func secondsWord(f plural.Form) string {
	switch f {
	case plural.One:
		return "second"
	case plural.Other, plural.Zero, plural.Two, plural.Few, plural.Many:
	}
	return "seconds"
}

// tries is "try" or "tries", by the plural form f of its count: English
// has one form for 1 and another for every other count.
func tries(f plural.Form) string {
	switch f {
	case plural.One:
		return "try"
	case plural.Other, plural.Zero, plural.Two, plural.Few, plural.Many:
	}
	return "tries"
}

func (english) noticeMethodChanged(date string) string {
	return "Your sign-in methods changed on " + date +
		". If this wasn't you, sign out everywhere else, then contact the site's admin."
}

func (english) noticeRecovery(date string) string {
	return "Someone signed in to your account with a recovery code on " + date +
		". If this wasn't you, sign out everywhere else, then contact the site's admin."
}

func (english) noticeSecondStepFailed(date, browser, system string) string {
	return "Someone gave your password on " + date + ", using " + browser + " on " + system +
		", but not the code. If this wasn't you, change your password."
}

func (english) noticeNewBrowser(date, browser, system string) string {
	return "New sign-in on " + date + ", using " + browser + " on " + system +
		". If this wasn't you, sign out everywhere and change your password."
}
