// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package msg

import (
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/feature/plural"
	"golang.org/x/text/language"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// english is the English catalogue: each message's text, as msg.go's
// function of the same name gives it.
type english struct{}

func (english) code() string     { return "en" }
func (english) siteName() string { return "Pisati" }

// tag is the language whose plural rules English's counts take.
func (english) tag() language.Tag { return language.English }

func (english) pageTitle(page, site string) string { return page + " · " + site }

func (english) skipToContent() string       { return "Skip to content" }
func (english) themeLabel() string          { return "Theme" }
func (english) themeLight() string          { return "Light" }
func (english) themeDark() string           { return "Dark" }
func (english) themeAuto() string           { return "Auto" }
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

func (english) enrolTitle() string            { return "Set up how you sign in" }
func (english) enrolPasskeyButton() string    { return "Create a passkey" }
func (english) enrolPasswordChoice() string   { return "Use a password and an authenticator app" }
func (english) newPasswordLabel() string      { return "New password" }
func (english) newPasswordAgainLabel() string { return "Type the new password again" }
func (english) passwordsDiffer() string       { return "The two passwords are different." }
func (english) passwordTooShort() string      { return "Use at least 15 characters." }
func (english) passwordTooLong() string       { return "That password is too long." }
func (english) savePasswordButton() string    { return "Save password" }
func (english) totpTitle() string             { return "Set up an authenticator app" }
func (english) totpKeyLabel() string          { return "Key" }
func (english) confirmButton() string         { return "Confirm" }
func (english) recoveryTitle() string         { return "Save your recovery codes" }
func (english) recoverySavedLabel() string    { return "I have saved these codes" }
func (english) finishButton() string          { return "Finish" }
func (english) recoverTitle() string          { return "Set up a new second step" }
func (english) waitingTitle() string          { return "Your application is waiting" }
func (english) continueButton() string        { return "Continue" }
func (english) deadLinkTitle() string         { return "This link doesn't work" }
func (english) linkResetTitle() string        { return "Reset your password" }

func (english) linkTitle(username string) string { return "Set up sign-in for " + username }

func (english) linkIntro() string { return "This link works once. Continue to set up how you sign in." }

func (english) linkDead() string {
	return "This link doesn't work any more. It has expired or been used. Ask the site's admin for a new one."
}

func (english) setupTitle() string       { return "Set up this site" }
func (english) setupTokenLabel() string  { return "Setup token" }
func (english) setupWrongToken() string  { return "That setup token is wrong." }
func (english) setupDone() string        { return "This site is already set up." }
func (english) notSetUpTitle() string    { return "This site isn't set up yet" }
func (english) usernameReserved() string { return "That username is reserved. Choose another." }

func (english) setupIntro() string {
	return "Enter the setup token the site's operator gave you, and choose the owner's username."
}

func (english) notSetUpBody() string {
	return "Its owner hasn't finished setting it up. Try again later."
}

func (english) usernameHint() string {
	return "2 to 30 characters: lowercase letters a to z, digits, and single hyphens, not at the start or end."
}

func (english) enrolIntro() string {
	return "Choose how you'll sign in. A passkey is the simplest and safest."
}

func (english) newPasswordHint() string {
	return "At least 15 characters. Spaces are fine. Your password manager can make one."
}

func (english) passwordContextWord() string {
	return "Don't use your username or the site's name in your password."
}

// passwordStrength is "Strength: " and the level, by zxcvbn's score, and
// false for a Strength no constant names.
func (english) passwordStrength(s Strength) (string, bool) {
	var level string
	switch s {
	case StrengthVeryWeak:
		level = "very weak"
	case StrengthWeak:
		level = "weak"
	case StrengthFair:
		level = "fair"
	case StrengthStrong:
		level = "strong"
	case StrengthVeryStrong:
		level = "very strong"
	default:
		return "", false
	}
	return "Strength: " + level, true
}

func (english) confirmWrong() string       { return "That password or code is wrong." }
func (english) confirmWithPasskey() string { return "Or confirm it's you with a passkey" }
func (english) stepUpAfterRecovery(date string) string {
	return "This was set up during a recovery, so it can confirm it's you only from " + date +
		". Until then, use a way to sign in you had before."
}

func (english) totpIntro() string {
	return "Scan this code with your authenticator app, or type the key into it. Then enter the 6-digit code it shows."
}

func (english) totpWrong() string {
	return "That code is wrong. Check that your phone's clock is right, and try the newest code."
}

func (english) recoveryIntro() string {
	return "If you lose your authenticator app, your password and one of these codes get you back in. Each code " +
		"works once. Keep them somewhere safe, such as your password manager. They are shown only until you finish."
}

func (english) recoverySavedRequired() string { return "Tick the box to say you've saved the codes." }

func (english) proveIntro() string { return "Enter the code from your authenticator app to finish." }

func (english) proveThenPasskeyIntro() string {
	return "Enter the code from your authenticator app. Then you add a passkey."
}

func (english) recoverIntro() string {
	return "You signed in with a recovery code. Set up a new authenticator app or add a passkey before you do " +
		"anything else."
}

func (english) waitingBody() string {
	return "An admin will look at it. Sign in again later to see whether it has been approved."
}

// dateTime is DateTime's form: 26 November 2026, 14:05 UTC.
func (english) dateTime(t time.Time) string { return t.UTC().Format("2 January 2006, 15:04 UTC") }

func (english) writingHeading() string  { return "Writing" }
func (english) editorLegend() string    { return "Editor" }
func (english) editorPadLabel() string  { return "Plain editor: you write Markdown as text" }
func (english) editorRichLabel() string { return "Rich editor: you see the formatting while you write" }

func (english) editorHelp() string {
	return "Posts are stored as Markdown with either editor. " +
		"You can open any post in the other editor from the writing page."
}
func (english) openRich() string { return "Open in the rich editor" }
func (english) openPad() string  { return "Open in the plain editor" }
func (english) richCodeFont() string {
	return "Posts in the Code font are always written in the plain editor."
}

func (english) richSaveRefused() string {
	return "The rich editor's changes couldn't be saved, because this post's earlier text can't be kept in its history. Your text is still on this page. To save it, choose \"Open in the plain editor\"."
}

func (english) richDifferent() string {
	return "This post has Markdown the rich editor can't keep exactly, so it is open in the plain editor."
}

func (english) richFailed() string {
	return "The rich editor couldn't open this post just now, so it is open in the plain editor. Load the page again to try once more."
}

func (english) richHint() string {
	return "To leave the text with the keyboard, press Escape, then Tab."
}

func (english) richFiles() string {
	return "Files can't be pasted or dropped here. Add an image by its address, with the Image button."
}

func (english) richReadBack() string {
	return "Some formatting here can't be saved exactly as shown. Open the post in the plain editor to see the saved text."
}

func (english) richSwitchRefused() string {
	return "Save the post first. Switching editors now would lose your changes to the address, date, kind, menu place or blog."
}

func (english) richTyped() string {
	return "The plain editor stays open because you started writing. Load the page again to use the rich editor."
}

func (english) richOneLine() string {
	return "A formula inside the text must be on one line. Use a maths block for a formula with several lines."
}

func (english) richCodeStale() string {
	return "The code colours are out of date."
}

func (english) richStopped() string {
	return "The editor has stopped saving your changes. Copy your text, then load the page again."
}
func (english) richFormatting() string   { return "Formatting" }
func (english) richBold() string         { return "Bold" }
func (english) richItalic() string       { return "Italic" }
func (english) richStrike() string       { return "Strikethrough" }
func (english) richHeading() string      { return "Heading" }
func (english) richHeadingOne() string   { return "Heading 1" }
func (english) richHeadingTwo() string   { return "Heading 2" }
func (english) richHeadingThree() string { return "Heading 3" }
func (english) richHeadingFour() string  { return "Heading 4" }
func (english) richHeadingFive() string  { return "Heading 5" }
func (english) richHeadingSix() string   { return "Heading 6" }
func (english) richBulletList() string   { return "Bulleted list" }
func (english) richOrderedList() string  { return "Numbered list" }
func (english) richTaskList() string     { return "Task list" }
func (english) richQuote() string        { return "Quote" }
func (english) richCode() string         { return "Code" }
func (english) richMaths() string        { return "Maths" }
func (english) richLink() string         { return "Link" }
func (english) richImage() string        { return "Image" }
func (english) richTable() string        { return "Table" }
func (english) richFootnote() string     { return "Footnote" }
func (english) richRule() string         { return "Horizontal line" }
func (english) richMore() string         { return "More" }
func (english) richUndo() string         { return "Undo" }
func (english) richRedo() string         { return "Redo" }
func (english) richCodeBlock() string    { return "Code block" }
func (english) richMathsBlock() string   { return "Maths block" }
func (english) richHTMLBlock() string    { return "HTML block" }
func (english) richMoreLine() string     { return "Read-more line" }
func (english) richNoSignature() string  { return "No signature under this post" }
func (english) richEmailSignUp() string  { return "Email sign-up form" }
func (english) richAddress() string      { return "Address" }
func (english) richTitle() string        { return "Title (optional)" }
func (english) richRemove() string       { return "Remove link" }
func (english) richCancel() string       { return "Cancel" }
func (english) richImageAddress() string { return "Image address (https)" }
func (english) richLinkProblem() string {
	return "Use a relative address or an HTTP, HTTPS, mailto, Gopher, or Gemini link."
}
func (english) richImageProblem() string { return "Enter an HTTPS image address." }
func (english) richDescription() string  { return "Description" }
func (english) richInsert() string       { return "Insert" }
func (english) richColumns() string      { return "Columns" }
func (english) richRows() string         { return "Rows" }
func (english) richAddRow() string       { return "Add a row" }
func (english) richAddColumn() string    { return "Add a column" }
func (english) richDeleteRow() string    { return "Delete this row" }
func (english) richDeleteColumn() string { return "Delete this column" }
func (english) richAlign() string        { return "Align this column" }
func (english) richLeft() string         { return "Left" }
func (english) richCentre() string       { return "Centre" }
func (english) richRight() string        { return "Right" }
func (english) richNone() string         { return "Not set" }
func (english) richDeleteTable() string  { return "Delete the table" }
func (english) richTeX() string          { return "TeX" }
func (english) richOwnLine() string      { return "Show on its own line" }
func (english) richStale() string        { return "This drawing is out of date." }
func (english) richPlain() string        { return "This TeX can't be drawn." }
func (english) richNotOne() string {
	return "This must be one expression. Remove the lone $ or the blank line."
}

func (english) richInTable() string {
	return "In a table, a formula can't hold \"|\". Write \\vert in its place."
}

func (english) richMathsSelection() string {
	return "The Maths button can't use this selection. Select only text, in one paragraph, with no $ and no space at its start or end."
}
func (english) richMathsOff() string        { return "Maths is turned off for this blog." }
func (english) richLanguage() string        { return "Language" }
func (english) richHTML() string            { return "HTML, shown as source" }
func (english) richKept() string            { return "Markdown, kept as written" }
func (english) richFootnoteLabel() string   { return "Footnote {label}" }
func (english) richFootnoteUnused() string  { return "No mark in the post points to this footnote." }
func (english) richFootnoteMissing() string { return "This footnote mark has no text." }
func (english) richMarkerMore() string      { return "Read-more line: the excerpt ends here" }
func (english) editorSaved() string         { return "Your editor choice is saved." }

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

func (english) confirmTitle() string         { return "Confirm it's you" }
func (english) confirmIntro() string         { return "For your safety, sign in again before you do this." }
func (english) passwordHeading() string      { return "Password" }
func (english) noPassword() string           { return "You don't have a password." }
func (english) changePasswordButton() string { return "Change password" }
func (english) removePasswordButton() string { return "Remove password" }
func (english) totpHeading() string          { return "Authenticator app" }
func (english) totpOn() string               { return "On" }
func (english) totpOff() string              { return "Not set up" }
func (english) setUpButton() string          { return "Set up" }
func (english) removeButton() string         { return "Remove" }
func (english) passkeyFailed() string {
	return "The passkey didn't work. Try again, or sign in another way."
}

func (english) passkeyUnsupported() string {
	return "This browser can't use passkeys. Sign in another way."
}
func (english) passwordSignInHeading() string { return "Or use your username and password" }
func (english) passkeysHeading() string       { return "Passkeys" }
func (english) passkeyAdded(date string) string {
	return "Added " + date
}

func (english) passkeyLastUsed(date string) string {
	return "Last used " + date
}
func (english) passkeyNeverUsed() string { return "Not used yet" }
func (english) nameLabel() string        { return "Name" }
func (english) renameButton() string     { return "Rename" }
func (english) addPasskeyButton() string { return "Add a passkey" }
func (english) secondPasskeyPrompt() string {
	return "You have one passkey. Add another, so you can still sign in if you lose this device."
}
func (english) recoveryHeading() string     { return "Recovery codes" }
func (english) newCodesButton() string      { return "Make new codes" }
func (english) newCodesWarning() string     { return "Making new codes cancels your old ones." }
func (english) signOutOthersButton() string { return "Sign out everywhere else" }

func (english) lastMethodCannotGo() string {
	return "This is your only way to sign in, so it can't be removed."
}

func (english) removeRefused() string {
	return "You can't remove this. Without it, your account wouldn't meet this site's sign-in rules."
}

func (english) recoveryLow() string { return "You're running low on recovery codes. Make a new set." }

func (english) signOutOthersOffer() string {
	return "Your sign-in methods changed. Sign out everywhere else too?"
}

func (english) recoveryLeft(n int, f plural.Form) string {
	return strconv.Itoa(n) + " " + codesWord(f) + " left"
}

// codesWord is "code" or "codes", by the plural form f of its count, as
// tries picks its word.
func codesWord(f plural.Form) string {
	switch f {
	case plural.One:
		return "code"
	case plural.Other, plural.Zero, plural.Two, plural.Few, plural.Many:
	}
	return "codes"
}

func (english) signUpLink() string  { return "Don't have an account? Sign up" }
func (english) signupTitle() string { return "Create an account" }
func (english) signupClosed() string {
	return "This site isn't taking new accounts. You need an invite."
}

func (english) signupApprovalIntro() string {
	return "An admin looks at each application. Tell them a little about yourself."
}

func (english) noteLabel() string    { return "Why do you want to join?" }
func (english) noteHint() string     { return "Up to 500 characters." }
func (english) applyButton() string  { return "Apply" }
func (english) inviteTitle() string  { return "You're invited" }
func (english) inviteIntro() string  { return "Choose a username to create your account." }
func (english) invitesTitle() string { return "Invites" }

func (english) inviteDead() string {
	return "This invite doesn't work any more. It has expired, been used up or been withdrawn."
}

func (english) makeInviteButton() string    { return "Make an invite" }
func (english) expiresLabel() string        { return "Expires after" }
func (english) expiry1Day() string          { return "1 day" }
func (english) expiry7Days() string         { return "7 days" }
func (english) expiry30Days() string        { return "30 days" }
func (english) usesLabel() string           { return "How many accounts it can make" }
func (english) inviteLinkShownOnce() string { return "Copy this link now. It won't be shown again." }
func (english) inviteEnded() string         { return "No longer works" }
func (english) withdrawButton() string      { return "Withdraw" }

func (english) inviteExpires(date string) string { return "Expires " + date }

func (english) invitesFull(n int) string {
	return "You have " + strconv.Itoa(n) + " invites that still work, which is the most you can have. Withdraw one, or " +
		"wait until one expires."
}

func (english) inviteMade(n int, f plural.Form) string {
	return strconv.Itoa(n) + " " + accountsWord(f) + " made"
}

// accountsWord is "account" or "accounts", by the plural form f of its
// count, as codesWord picks its word.
func accountsWord(f plural.Form) string {
	switch f {
	case plural.One:
		return "account"
	case plural.Other, plural.Zero, plural.Two, plural.Few, plural.Many:
	}
	return "accounts"
}

func (english) logHeading() string { return "Security log" }

func (english) eventSignedIn(m auth.Method, provider string) string {
	switch m {
	case auth.MethodPasskey:
		return "Signed in with a passkey"
	case auth.MethodPasswordTOTP:
		return "Signed in with a password and a code"
	case auth.MethodPassword:
		return "Signed in with a password"
	case auth.MethodPasswordRecovery:
		return "Signed in with a password and a recovery code"
	case auth.MethodProviderMFA, auth.MethodProvider:
		return "Signed in with " + provider
	case auth.MethodProviderTOTP:
		return "Signed in with " + provider + " and a code"
	case auth.MethodRecovered, auth.MethodEnrolment:
	}
	return ""
}

// factorName names the factor f, as an event of it starts; "" for none.
func (english) factorName(f auth.Factor) string {
	switch f {
	case auth.FactorPasskey:
		return "Passkey"
	case auth.FactorPassword:
		return "Password"
	case auth.FactorTOTP:
		return "Authenticator app"
	}
	return ""
}

func (e english) eventMethodAdded(f auth.Factor) string {
	if name := e.factorName(f); name != "" {
		return name + " added"
	}
	return ""
}

func (e english) eventMethodRemoved(f auth.Factor) string {
	if name := e.factorName(f); name != "" {
		return name + " removed"
	}
	return ""
}

func (english) eventProviderLinked(name string) string   { return name + " linked" }
func (english) eventProviderUnlinked(name string) string { return name + " unlinked" }
func (english) eventPasswordChanged() string             { return "Password changed" }
func (english) eventCodesMade() string                   { return "New recovery codes made" }
func (english) eventCodeUsed() string                    { return "Recovery code used" }
func (english) eventRecovered() string                   { return "New second step set up after a recovery" }
func (english) eventSessionRevoked() string              { return "A session was signed out" }
func (english) eventOthersRevoked() string               { return "Signed out everywhere else" }
func (english) eventSignedOutEverywhere() string         { return "Signed out everywhere" }
func (english) eventExported() string                    { return "Data exported" }

func (english) eventRoleChanged(r account.Role) string {
	switch r {
	case account.RoleOwner, account.RoleAdmin, account.RoleTrusted, account.RoleUser:
		return "Role changed to " + r.String()
	}
	return ""
}

func (english) eventDisabled() string { return "Account turned off" }
func (english) eventEnabled() string  { return "Account turned on" }

func (english) eventReset(k app.ResetKind) string {
	switch k {
	case app.ResetPassword:
		return "Password reset"
	case app.ResetMethods:
		return "Every sign-in method removed"
	}
	return ""
}

func (english) eventBecameOwner() string    { return "Became the site's owner" }
func (english) eventGaveOwnership() string  { return "Gave the site's ownership away" }
func (english) eventApproved() string       { return "Application approved" }
func (english) eventShareMade() string      { return "Share link made for a draft" }
func (english) eventShareWithdrawn() string { return "Share link withdrawn" }
func (english) eventCreated() string        { return "Account created" }
func (english) byYou() string               { return "by you" }
func (english) byOperator() string          { return "by the site's operator, with the command line" }
func (english) byAdmin() string             { return "by an admin of the site" }
func (english) dismissButton() string       { return "Dismiss" }

func (english) providerSignInButton(name string) string { return "Sign in with " + name }
func (english) providerLinked(name string) string       { return "Linked to " + name }
func (english) linkButton() string                      { return "Link" }
func (english) unlinkButton() string                    { return "Unlink" }
func (english) chooseUsernameTitle() string             { return "Choose a username" }
func (english) chooseUsernameIntro(name string) string {
	return "Your " + name + " account has no username that can be used here. Choose one."
}

func (english) providerFailed(name string) string {
	return "Signing in with " + name + " didn't work. Try again."
}

func (english) providerUnreachable(name string) string {
	return name + " can't be reached right now. Try again later."
}

func (english) providerInUse(name string) string {
	return "That " + name + " account is already linked to another account here."
}

func (english) exportLink() string        { return "Export your data" }
func (english) deleteLink() string        { return "Delete your account" }
func (english) exportTitle() string       { return "Export your data" }
func (english) downloadButton() string    { return "Download" }
func (english) deleteTitle() string       { return "Delete your account" }
func (english) deleteExportFirst() string { return "Export your data first" }
func (english) deleteConfirmLabel() string {
	return "Type your username to confirm"
}
func (english) deleteButton() string   { return "Delete my account" }
func (english) deleteMismatch() string { return "That isn't your username." }
func (english) deletedTitle() string   { return "Your account is deleted" }
func (english) deletedBody() string    { return "Everything in it is gone." }

func (english) exportIntro() string {
	return "Download a file with your account's details, sessions, security log, blogs and posts. It holds no " +
		"passwords, codes or keys."
}

func (english) exportReadme() string {
	return "This export holds account.json, this README and a folder, blogs. account.json has your account's " +
		"username, public ID, role and state, when it was made, the note you wrote when you applied, the names and " +
		"dates of your passkeys, the provider you sign in with and when you linked it, the invites you made that are " +
		"still open, your sessions, the blogs you subscribe to by email, and your security log, with the sign-in " +
		"method each change was about. " +
		"editor: the editor you chose for writing, pad for the plain editor or rich for the rich editor. " +
		"deleted_blogs has the names of the blogs you deleted. These names stay reserved, and no one can use them again. " +
		"security_log_intact says whether your security log is still as Pisati wrote it. If the log was changed " +
		"outside Pisati and the site's operator has confirmed this, security_log_proven_from says from when the log " +
		"is proven again. Each entry before that time has unproven: true. It holds no passwords, " +
		"codes or keys. blogs has a folder for each of your blogs. In it, blog.json has the blog's settings, without " +
		"its password, and style.css its custom CSS. Its posts are in posts and its pages in pages, one Markdown " +
		"file each, in every state: draft, scheduled and published. Each file starts with a block between two --- " +
		"lines, which gives its title, address, kind, state, date, when it was first published, tags, language, " +
		"direction and font. Old versions and share links aren't included. When a post has changes you haven't " +
		"published, the published text is in a second file ending .published.md (or .scheduled.md). " +
		"account.json holds your email address, if you added one. subscribers.csv holds each blog's confirmed " +
		"subscribers: you are responsible for them under your country's law. Times are in UTC."
}

func (english) deleteIntro() string {
	return "This deletes your account and everything in it, at once. It can't be undone. Your username stays " +
		"reserved, and no one can use it again."
}

func (english) deleteOwner() string {
	return "You own this site, so you can't delete your account until ownership moves to another account."
}

func (english) previewDraft() string { return "This is a preview. Only you can see it." }
func (english) previewChanges() string {
	return "This is a preview of your latest changes. Readers still see the published version."
}

func (english) previewShared() string {
	return "This is a draft, shared with you before it's published."
}
func (english) backToEditing() string { return "Back to editing" }

func (english) mathsFailed(n int, f plural.Form) string {
	word := "expressions"
	if f == plural.One {
		word = "expression"
	}
	return strconv.Itoa(n) + " maths " + word + " couldn't be drawn. They're shown as TeX."
}

func (english) shareDeadBody() string { return "Ask the person who gave it to you for a new one." }
func (english) untitled() string      { return "Untitled" }

func (english) blogsLink() string      { return "Your blogs" }
func (english) blogsTitle() string     { return "Your blogs" }
func (english) noBlogs() string        { return "You don't have a blog yet." }
func (english) newBlogHeading() string { return "Make a new blog" }
func (english) blogNameLabel() string  { return "Blog name" }
func (english) blogNameFixed() string {
	return "The name is part of the blog's address. It can't be changed later."
}
func (english) blogNameTaken() string        { return "That name is taken. Choose another." }
func (english) blogNameReserved() string     { return "That name is reserved. Choose another." }
func (english) makeBlogButton() string       { return "Make the blog" }
func (english) settingsLink() string         { return "Settings" }
func (english) postsLink() string            { return "Posts" }
func (english) blogTitleLabel() string       { return "Title" }
func (english) blogTitleLength() string      { return "Use 1 to 100 characters." }
func (english) blogTitleForm() string        { return "The title must be one line of plain text." }
func (english) blogDescriptionLabel() string { return "Description" }
func (english) blogDescriptionHint() string {
	return "A line or two about the blog. Markdown works for links and emphasis."
}

func (english) descriptionTooLong() string { return "The description can be at most 300 characters." }
func (english) visibilityLabel() string    { return "Who can read it" }
func (english) visibilityPublic() string {
	return "Public: anyone can read it, and it's listed on this site."
}

func (english) visibilityUnlisted() string {
	return "Unlisted: anyone with the link, and the site's admins, can read it. It isn't listed, and search engines are " +
		"asked not to index it."
}
func (english) visibilityPrivate() string { return "Private: only you, when you're signed in." }
func (english) visibilityPassword() string {
	return "Password: anyone with the password, and the site's admins, can read it. Readers type a password you choose."
}

func (english) feedContentLabel() string   { return "What feeds hold" }
func (english) feedContentFull() string    { return "Whole posts" }
func (english) feedContentExcerpt() string { return "Each post up to its \u201cRead more\u201d mark" }
func (english) feedContentHint() string    { return "A post with no mark is sent whole." }
func (english) blogPasswordLabel() string  { return "Blog password" }
func (english) blogPasswordHint() string {
	return "At least 15 characters. Give it only to the people you want to read the blog."
}
func (english) blogPasswordKept() string { return "Leave this empty to keep the current password." }
func (english) blogPasswordRequired() string {
	return "A blog that asks for a password needs one. Choose it here."
}
func (english) formatLabel() string       { return "Layout" }
func (english) formatBlog() string        { return "Blog: newest posts first, with dates" }
func (english) formatNovel() string       { return "Novel: oldest posts first, without dates" }
func (english) formatNotebook() string    { return "Notebook: newest posts first, without dates" }
func (english) postLanguageLabel() string { return "Language of new posts" }
func (english) languageHint() string      { return "A language tag, such as en, fa or pt-BR." }
func (english) languageMalformed() string { return "Use a language tag, such as en, fa or pt-BR." }
func (english) directionLabel() string    { return "Writing direction" }
func (english) dirAuto() string           { return "Automatic" }
func (english) dirLTR() string            { return "Left to right" }
func (english) dirRTL() string            { return "Right to left" }
func (english) timeZoneLabel() string     { return "Time zone" }
func (english) timeZoneHint() string {
	return "Scheduled posts use it. For example: Australia/Sydney, Europe/Zagreb or UTC."
}

func (english) timeZoneUnknown() string {
	return "That isn't a time zone this site knows. Use a name such as Europe/Zagreb."
}
func (english) mathsLabel() string     { return "Draw maths written as $…$ and $$…$$" }
func (english) mathsHint() string      { return `When this is on, write \$ for a dollar sign.` }
func (english) signatureLabel() string { return "Signature" }
func (english) signatureHint() string {
	return "Shown under each post, but not on pages. Markdown works here. Put <!--nosig--> in a post " +
		"to leave it out there."
}

func (english) signatureTooLong() string  { return "The signature can be at most 2,000 characters." }
func (english) lookHeading() string       { return "How it looks" }
func (english) accentLabel() string       { return "Accent colour" }
func (english) accentHint() string        { return "A hue from 0 to 359. 250 is blue." }
func (english) accentOutOfRange() string  { return "Use a whole number from 0 to 359." }
func (english) widthLabel() string        { return "Text width" }
func (english) widthNarrow() string       { return "Narrow" }
func (english) widthMedium() string       { return "Medium" }
func (english) widthWide() string         { return "Wide" }
func (english) schemeLabel() string       { return "Colours" }
func (english) schemeSystem() string      { return "Follow the reader's device" }
func (english) schemeLight() string       { return "Light" }
func (english) schemeDark() string        { return "Dark" }
func (english) verificationLabel() string { return "Verification link" }
func (english) verificationHint() string {
	return "The https address of a profile of yours that links back to this blog, such as a Mastodon " +
		"profile."
}

func (english) verificationMalformed() string {
	return "Use an https address, such as https://mastodon.example/@you."
}
func (english) saveSettingsButton() string { return "Save settings" }
func (english) saved() string              { return "Saved." }
func (english) cssHeading() string         { return "Custom CSS" }
func (english) cssHintSafe() string {
	return "It styles this blog's pages only. url(), @import and @property are taken out."
}

func (english) cssHintRich() string {
	return "It styles this blog's pages only. url() may load https addresses. @import and @property " +
		"are taken out."
}

func (english) cssTooLong() string             { return "The CSS is too long. It can be at most 64 KB." }
func (english) saveCSSButton() string          { return "Save CSS" }
func (english) deleteBlogLink() string         { return "Delete this blog" }
func (english) deleteBlogConfirmLabel() string { return "Type the blog's name to confirm" }
func (english) deleteBlogButton() string       { return "Delete this blog" }
func (english) deleteBlogMismatch() string     { return "That isn't this blog's name." }
func (english) accountBlogStays() string {
	return "This blog has your username, so it goes only when your account is deleted."
}
func (english) newPostButton() string    { return "New post" }
func (english) draftsHeading() string    { return "Drafts" }
func (english) scheduledHeading() string { return "Scheduled" }
func (english) publishedHeading() string { return "Published" }
func (english) pagesHeading() string     { return "Pages" }
func (english) nothingHere() string      { return "Nothing here yet." }
func (english) postHasChanges() string   { return "Has changes that aren't published" }
func (english) editLink() string         { return "Edit" }
func (english) previewLink() string      { return "Preview" }

// dateTimeIn is DateTimeIn's form: 26 November 2026, 14:05
// (Australia/Sydney), in t's own zone.
func (english) dateTimeIn(t time.Time) string {
	return t.Format("2 January 2006, 15:04") + " (" + t.Location().String() + ")"
}

func (english) blogPostCount(n int, f plural.Form) string {
	word := "posts"
	if f == plural.One {
		word = "post"
	}
	return strconv.Itoa(n) + " " + word
}

func (english) blogLimit(n int, f plural.Form) string {
	word := "blogs"
	if f == plural.One {
		word = "blog"
	}
	return "You have " + strconv.Itoa(n) + " " + word + ", as many as this site allows."
}

func (english) blogSettingsTitle(title string) string { return "Settings for " + title }

func (english) cssUnreadable(line int) string {
	return "The CSS can't be read at line " + strconv.Itoa(line) + ". Fix it and save again."
}

func (english) deleteBlogTitle(name string) string { return "Delete the blog " + name }

func (english) deleteBlogIntro(n int, f plural.Form) string {
	words := "posts and pages"
	if f == plural.One {
		words = "post or page"
	}
	return "This deletes the blog and its " + strconv.Itoa(n) + " " + words + ", at once. It can't be undone. " +
		"Its name stays reserved, and no one can use it again."
}

func (english) blogDeletedTitle(name string) string { return "The blog " + name + " is deleted" }
func (english) postSavedOn(date string) string      { return "Last saved " + date }
func (english) postPublishedOn(date string) string  { return "Published " + date }
func (english) postScheduledFor(date string) string { return "Scheduled for " + date }

func (english) postOverdue(date string) string {
	return "Its time, " + date + ", passed while your account was turned off. Publish it, or set a new time."
}

func (english) padNewTitle() string              { return "New post" }
func (english) padEditTitle(title string) string { return "Edit " + title }
func (english) titleLabel() string               { return "Title" }
func (english) titleHint() string                { return "Optional." }
func (english) postTitleTooLong() string {
	return "The title can be at most 200 characters, on one line."
}
func (english) textLabel() string           { return "Text" }
func (english) textHint() string            { return "Markdown works here." }
func (english) postTextTooLong() string     { return "The text is too long. It can be at most 256 KB." }
func (english) postSettingsHeading() string { return "Post settings" }
func (english) blogLabel() string           { return "Blog" }
func (english) kindLabel() string           { return "Kind" }
func (english) kindPost() string            { return "Post: shown in the blog's stream" }
func (english) kindPage() string            { return "Page: shown in the blog's menu" }
func (english) menuPlaceLabel() string      { return "Place in the menu" }
func (english) menuPlaceRange() string      { return "Use a whole number from 1 to 50." }
func (english) fontLabel() string           { return "Font" }
func (english) fontSerif() string           { return "Serif" }
func (english) fontSans() string            { return "Sans serif" }
func (english) fontMono() string            { return "Monospace" }
func (english) fontWrap() string            { return "Monospace, wrapped" }
func (english) fontCode() string            { return "Code" }
func (english) languageLabel() string       { return "Language" }
func (english) slugLabel() string           { return "Address" }

func (english) slugHint(base string) string {
	return "The end of the post's address, after " + base + ". Leave it empty to make one from the title."
}

func (english) slugTaken() string {
	return "Another post in this blog uses that address. Choose another."
}
func (english) slugReserved() string { return "The blog itself uses that address. Choose another." }
func (english) slugEmpty() string    { return "That address has no letters or digits." }
func (english) dateLabel() string    { return "Date" }

func (english) dateHint(zone string) string {
	return "Optional, in " + zone + ". A future date schedules the post; a past one backdates it."
}
func (english) dateMalformed() string { return "Use a date and time, such as 2026-12-24 18:30." }

func (english) timeSkipped(zone string) string {
	return "That time doesn't exist in " + zone + ", because the clocks change then. Choose another."
}

func (english) pagesLimit(n int, f plural.Form) string {
	word := "pages"
	if f == plural.One {
		word = "page"
	}
	return "A blog can have at most " + grouped(n) + " " + word + "."
}

func (english) postsLimit(n int, f plural.Form) string {
	words := "posts and pages"
	if f == plural.One {
		words = "post or page"
	}
	return "A blog can have at most " + grouped(n) + " " + words + "."
}

// grouped is n in digits, its thousands set apart by commas, as in 10,000.
func grouped(n int) string {
	s := strconv.Itoa(n)
	sign := ""
	if s[0] == '-' {
		sign, s = "-", s[1:]
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return sign + s
}

func (english) saveButton() string             { return "Save" }
func (english) previewButton() string          { return "Preview" }
func (english) publishButton() string          { return "Publish" }
func (english) scheduleButton() string         { return "Schedule" }
func (english) updateButton() string           { return "Update" }
func (english) unpublishButton() string        { return "Unpublish" }
func (english) unscheduleButton() string       { return "Cancel the schedule" }
func (english) historyLink() string            { return "History" }
func (english) shareLinkLink() string          { return "Share link" }
func (english) deletePostLink() string         { return "Delete" }
func (english) savedAt(date string) string     { return "Saved " + date }
func (english) twoVersionsTitle() string       { return "Two versions of this post" }
func (english) conflictTheirs(d string) string { return "Saved elsewhere, " + d }
func (english) conflictYours() string          { return "Yours, from this page" }
func (english) keepMineButton() string         { return "Keep mine" }
func (english) keepTheirsButton() string       { return "Keep the other one" }

func (english) twoVersionsIntro() string {
	return "It was saved somewhere else after you started editing here. Choose which text to keep."
}

func (english) deletePostTitle(title string) string { return "Delete " + title }

func (english) deletePostIntro() string {
	return "This deletes the post, its history and its share link, at once. It can't be undone."
}
func (english) deletePostButton() string { return "Delete" }
func (english) postDeleted() string      { return "The post is deleted." }
func (english) shareTitle() string       { return "Share this draft" }

func (english) shareIntro(n int, f plural.Form) string {
	word := "days"
	if f == plural.One {
		word = "day"
	}
	return "Anyone with the link can read this draft, without signing in, for " + strconv.Itoa(n) + " " + word +
		", or until you withdraw it or publish the post."
}
func (english) makeShareButton() string        { return "Make a link" }
func (english) shareReplaces() string          { return "Making a new link stops the old one working." }
func (english) shareActive(date string) string { return "A link works until " + date + "." }
func (english) shareNone() string              { return "There's no link." }
func (english) shareOnlyDrafts() string        { return "Only a draft can be shared." }

func (english) pageScheduled() string {
	return "A page can't be scheduled. Leave its date empty or in the past."
}

func (english) slugsExhausted() string {
	return "Too many posts in this blog use that address. Choose another."
}

func (english) tooDeep() string {
	return "The text nests too deeply to show. Use fewer quotes, lists or HTML elements inside each other."
}

func (english) saving() string { return "Saving…" }

func (english) keptOffline() string {
	return "You're offline. Your text is kept in this browser until you sign out, and is sent when you're back online."
}

func (english) otherTab() string {
	return "This post is open in another tab too. Saving in both can lead to two versions."
}

func (english) newerElsewhere() string {
	return "A newer version was saved in another tab or on another device."
}

// pluralForms are the plural forms English counts take: one and other.
func (english) pluralForms() []plural.Form { return []plural.Form{plural.One, plural.Other} }

// wordCount is WordCount's text, number being the count as it is shown.
func (english) wordCount(number string, f plural.Form) string {
	if f == plural.One {
		return number + " word"
	}
	return number + " words"
}

// number is a count as English shows it: in digits, grouped by commas.
func (english) number(n int) string { return grouped(n) }

func (english) notSavedYet() string {
	return "Your text couldn't be saved just now. It's kept in this browser until you sign out, and saving will be tried again."
}

func (english) newPostKept() string { return "This browser kept a new post you hadn't saved." }

func (english) useItButton() string { return "Use it" }

func (english) discardItButton() string { return "Discard it" }

func (english) historyTitle(title string) string { return "History of " + title }

func (english) historyKept(n string, f plural.Form) string {
	if f == plural.One {
		return "The newest " + n + " saved version is kept, and the published one."
	}
	return "The newest " + n + " saved versions are kept, and the published one."
}

func (english) revisionSaved(d string) string     { return "Saved " + d }
func (english) revisionPublished(d string) string { return "Published " + d }
func (english) revisionScheduled(d string) string { return "Scheduled " + d }
func (english) compareLink() string               { return "Compare with now" }
func (english) compareTitle(d string) string      { return "Changes since " + d }
func (english) diffRemoved() string               { return "Removed" }
func (english) diffAdded() string                 { return "Added" }
func (english) onlySpacingChanged() string {
	return "Only blank lines or line endings are different. The words are the same."
}

func (english) noChanges() string     { return "This version is the same as the current text." }
func (english) restoreButton() string { return "Restore this version" }

func (english) restoreHint() string {
	return "Restoring puts this text in the editor. Nothing changes for readers until you publish."
}

func (english) poweredFooter(site string) string { return "Published on " + site }
func (english) landingSignIn() string            { return "Sign in" }
func (english) landingSignUp() string            { return "Sign up" }
func (english) landingReader() string            { return "Read what people here publish" }
func (english) readerTitle() string              { return "Reader" }
func (english) sitePageAbout() string            { return "About" }
func (english) sitePagePrivacy() string          { return "Privacy" }
func (english) readerEmpty() string              { return "No one has published anything yet." }
func (english) readerIn(blog string) string      { return "in " + blog }
func (english) readerBy(username string) string  { return "by " + username }
func (english) readerTagHeading(tag string) string {
	return "Posts tagged #" + tag
}
func (english) feedReadTheRest() string            { return "Read the rest" }
func (english) readerFeedTitle(site string) string { return site + ": new posts" }
func (english) siteBarAccount() string             { return "Your account" }
func (english) siteBarLabel() string               { return "Site" }

func (english) readMore() string                   { return "Read more" }
func (english) readMoreOf(title string) string     { return "Read more of “" + title + "”" }
func (english) pagingLabel() string                { return "Pages" }
func (english) newerPosts() string                 { return "Newer posts" }
func (english) olderPosts() string                 { return "Older posts" }
func (english) pageNumber(n int) string            { return "Page " + strconv.Itoa(n) }
func (english) noPostsYet() string                 { return "Nothing has been published here yet." }
func (english) tagHeading(tag string) string       { return "Posts tagged #" + tag }
func (english) archiveLink() string                { return "Archive" }
func (english) archiveHeading() string             { return "Archive" }
func (english) previousInNovel() string            { return "Previous" }
func (english) nextInNovel() string                { return "Next" }
func (english) postNavLabel() string               { return "Previous and next" }
func (english) editThisPost() string               { return "Edit this post" }
func (english) openPostsList() string              { return "Posts" }
func (english) feedLinkAtom(blog string) string    { return blog + " (Atom)" }
func (english) feedLinkRSS(blog string) string     { return blog + " (RSS)" }
func (english) busyTitle() string                  { return "Try again in a moment" }
func (english) busyBody() string                   { return "This page is being prepared. Reload it in a few seconds." }
func (english) searchLabel() string                { return "Search" }
func (english) searchButton() string               { return "Search" }
func (english) searchBlogTitle(blog string) string { return "Search " + blog }
func (english) searchSiteTitle(site string) string { return "Search " + site }
func (english) searchOwnTitle() string             { return "Search your posts" }
func (english) searchPrompt() string {
	return `Type one or more words. Put a phrase in "double quotes".`
}

func (english) searchNone(query string) Framed {
	return Framed{Before: "Nothing matches “", Value: query, After: "”."}
}

func (english) searchTooLong() string {
	return "That search is too long. Use at most 10 words and 200 characters."
}

func (english) searchTooSlow() string { return "That search took too long. Try fewer or longer words." }

func (english) searchResultsHeading(query string) Framed {
	return Framed{Before: "Results for “", Value: query, After: "”"}
}
func (english) searchKindPage() string         { return "Page" }
func (english) searchStateDraft() string       { return "Draft" }
func (english) searchStateScheduled() string   { return "Scheduled" }
func (english) searchStatePublished() string   { return "Published" }
func (english) postsSearchLabel() string       { return "Search your posts" }
func (english) postsNewer() string             { return "Newer" }
func (english) postsOlder() string             { return "Older" }
func (english) unlockTitle(blog string) string { return blog + " is protected" }
func (english) unlockBody() string             { return "This blog asks for a password." }
func (english) unlockPasswordLabel() string    { return "Password" }
func (english) unlockButton() string           { return "Open the blog" }
func (english) unlockWrong() string            { return "That password is not right." }
func (english) unlockWait(seconds int, f plural.Form) string {
	return "Too many tries. Try again in " + strconv.Itoa(seconds) + " " + secondsWord(f) + "."
}

func (english) followersTitle(title string) string { return "Followers of " + title }

func (english) followersCount(n int, f plural.Form) string {
	word := "followers"
	if f == plural.One {
		word = "follower"
	}
	return strconv.Itoa(n) + " " + word + " on the fediverse"
}

func (english) followersEmpty() string  { return "No one follows this blog yet." }
func (english) followerAccount() string { return "Account" }
func (english) followerServer() string  { return "Server" }
func (english) followerActions() string { return "Actions" }
func (english) followerRemove() string  { return "Remove" }
func (english) followerRemoveLabel(handle string) string {
	return "Remove " + handle + " from followers"
}
func (english) followerBlock() string                     { return "Block" }
func (english) followerBlockLabel(handle string) string   { return "Block " + handle }
func (english) blockedHeading() string                    { return "Blocked accounts" }
func (english) blockedEmpty() string                      { return "This blog blocks no one." }
func (english) followerUnblock() string                   { return "Unblock" }
func (english) followerUnblockLabel(handle string) string { return "Unblock " + handle }

func (english) followerRemoved(handle string) string {
	return handle + " no longer follows this blog. They can follow it again."
}

func (english) followerBlocked(handle string) string {
	return handle + " is blocked. They can't follow this blog, and their likes and boosts are gone."
}

func (english) followerUnblocked(handle string) string { return handle + " is no longer blocked." }

func (english) blocksFull() string {
	return "This blog already blocks 1,000 accounts. Unblock one first."
}

func (english) followersNewer() string   { return "Newer" }
func (english) followersOlder() string   { return "Older" }
func (english) fediverseHeading() string { return "Fediverse" }

func (english) gopherHeading() string { return "Gopher" }
func (english) gopherLabel() string   { return "Offer this blog over Gopher" }

func (english) gopherHint() string {
	return "Gopher is an older, text-only way to read. It is not encrypted."
}

func (english) gopherAddress(address string) string { return "Gopher address: " + address }

func (english) gopherNotSetUp() string {
	return "Gopher is not set up on this site, so this has no effect yet."
}

func (english) gopherNotServed() string {
	return "This blog is not available over Gopher, because not everyone may read it."
}

func (english) gopherVisitWeb() string      { return "Visit this site on the web" }
func (english) gopherSearchAll() string     { return "Search all blogs" }
func (english) gopherBlogs() string         { return "Blogs" }
func (english) gopherMoreBlogs() string     { return "More blogs" }
func (english) gopherPreviousBlogs() string { return "Previous blogs" }
func (english) gopherNoBlogs() string       { return "No blogs are listed here yet." }
func (english) gopherNoBlogYet() string     { return "There is no blog here yet." }
func (english) gopherTags() string          { return "Tags" }
func (english) gopherSearchBlog() string    { return "Search this blog" }
func (english) gopherReadOnWeb() string     { return "Read this blog on the web" }

func (english) gopherTagCount(tag string, posts int) string {
	return tag + " (" + strconv.Itoa(posts) + ")"
}

func (english) gopherMoreTags() string             { return "More tags" }
func (english) gopherPreviousTags() string         { return "Previous tags" }
func (english) gopherNoTags() string               { return "This blog has no tags yet." }
func (english) gopherTagHeading(tag string) string { return "Posts tagged " + tag }
func (english) gopherNoResults() string            { return "No posts match your search." }
func (english) gopherNotFound() string             { return "There is nothing at this address." }

func (english) gopherBusy() string { return "The server is busy. Try again in a minute." }

func (english) gopherFault() string { return "Something went wrong. Try again later." }

func (english) gopherMovedPlain() string  { return "This post has moved. Its new address is:" }
func (english) gopherMoved() string       { return "This post has moved." }
func (english) gopherUnknownView() string { return "This item is not available in that form." }

func (english) gopherData() string { return "This server does not accept data." }

func (english) gopherMalformed() string                 { return "The server did not understand the request." }
func (english) gopherWebLinkTitle() string              { return "Web link" }
func (english) gopherWebLinkLead() string               { return "This link leads to a web page:" }
func (english) gopherImage() string                     { return "Image" }
func (english) gopherImageOf(description string) string { return "Image: " + description }
func (english) gopherVideo() string                     { return "Video" }
func (english) gopherAudio() string                     { return "Audio" }
func (english) gopherEmbed() string                     { return "Embedded page" }

// gopherDate is GopherDate's form: 14 December 2026.
func (english) gopherDate(t time.Time) string { return t.Format("2 January 2006") }

func (english) gopherMoreResults() string {
	return "There are more results. Add a word to narrow the search."
}

func (english) gopherMembersOnly() string {
	return "This site is for members only. It is not available over Gopher."
}

func (english) fediverseAddress(handle string) string {
	return "This blog's fediverse address is " + handle + ". People can follow it from Mastodon and other servers."
}

func (english) fediverseOffSite() string {
	return "This blog is not on the fediverse: federation is off on this site."
}

func (english) fediverseOffVisibility() string {
	return "This blog is not on the fediverse: only public blogs are."
}

func (english) blogSuspended() string {
	return "An admin of the site has suspended this blog. Nobody else can see it, and it sends nothing. " +
		"You can still read, export and delete its posts, or delete the blog."
}

func (english) fediverseHidden() string {
	return "It keeps its followers. They get what it publishes once it is on the fediverse again."
}

func (english) followersLink(n int) string { return "Followers (" + strconv.Itoa(n) + ")" }

func (english) fediverseHandle(handle string) string { return "On the fediverse: " + handle }
func (english) followLabel() string                  { return "Your fediverse address" }
func (english) followHint() string {
	return "Such as @you@your.server. Your server will ask you to confirm."
}
func (english) followButton() string { return "Follow" }
func (english) followInvalid() string {
	return "Type your address as @name@server, such as @you@your.server."
}

func (english) followNotFound() string {
	return "Your server could not be found, or did not answer. Check the address and try again."
}

func (english) followTooMany(seconds int, f plural.Form) string {
	return "Too many tries. Try again in " + strconv.Itoa(seconds) + " " + secondsWord(f) + "."
}
func (english) followManualTitle(blog string) string { return "Follow " + blog + " from your app" }
func (english) followManualBody(handle string) string {
	return "Your server does not say where to follow from. Search for " + handle + " in your app, then follow it there."
}
func (english) followManualBack() string { return "Back to the blog" }
func (english) reactionsLabel() string   { return "On the fediverse" }

func (english) likesCount(n int, f plural.Form) string {
	word := "likes"
	if f == plural.One {
		word = "like"
	}
	return strconv.Itoa(n) + " " + word
}

func (english) boostsCount(n int, f plural.Form) string {
	word := "boosts"
	if f == plural.One {
		word = "boost"
	}
	return strconv.Itoa(n) + " " + word
}

func (english) followContinue() string { return "Continue to your server" }

func (english) mailRelayTestSubject() string { return "Pisati test message" }

func (english) mailRelayTestBody(site string) string {
	return "This message was sent by pisati mail test, to check that " + site +
		" can send mail through its relay. You can delete it."
}

func (english) dir() string { return "ltr" }

// mailTime writes the moment t as mail text names it, in UTC, with no
// zone: each message says UTC itself.
func mailTime(t time.Time) string { return t.UTC().Format("2 January 2006, 15:04") }

func (english) mailMethodChangedSubject(site string) string {
	return site + ": a sign-in method on your account changed"
}

func (english) mailMethodChangedBody(username string, at time.Time, base string) string {
	return "A sign-in method on your account " + username + " changed at " + mailTime(at) + " (UTC).\n\n" +
		"If you did this, there is nothing to do. If not, sign in and check your account's security page now:\n" +
		base + "/account\n\nIf you can't sign in, ask the site's admins for help."
}

func (english) mailRecoveryUsedSubject(site string) string {
	return site + ": a recovery code was used"
}

func (english) mailRecoveryUsedBody(username string, at time.Time, left int, f plural.Form, base string) string {
	word := "codes"
	if f == plural.One {
		word = "code"
	}
	return "A recovery code for " + username + " was used to sign in at " + mailTime(at) + " (UTC). You have " +
		strconv.Itoa(left) + " " + word + " left.\n\n" +
		"If this wasn't you, sign in and check your security page:\n" + base + "/account"
}

func (english) mailSecondStepFailedSubject(site string) string {
	return site + ": someone has your password"
}

func (english) mailSecondStepFailedBody(username string, at time.Time, browser, system, base string) string {
	return "Someone typed the right password for " + username + " at " + mailTime(at) + " (UTC), from " +
		browser + " on " + system + ", but not the second step.\n\n" +
		"If this wasn't you, change your password now:\n" + base + "/account/password"
}

func (english) mailNewBrowserSubject(site, browser, system string) string {
	return site + ": new sign-in from " + browser + " on " + system
}

func (english) mailNewBrowserBody(username, browser, system string, at time.Time, base string) string {
	return "Your account " + username + " was signed in to from a browser we had not seen before:\n\n" +
		browser + " on " + system + ", at " + mailTime(at) + " (UTC).\n\n" +
		"If this was you, there is nothing to do. If not, sign out everywhere and change your password:\n" +
		base + "/account\n\nYour security log:\n" + base + "/account"
}

func (english) mailAdminResetSubject(site string) string {
	return site + ": an admin reset your sign-in"
}

func (english) mailAdminResetBody(site, what, username string, at time.Time) string {
	return "An admin of " + site + " reset " + what + " for " + username + " at " + mailTime(at) +
		" (UTC), and signed you out everywhere. They will send you a link to set it up again.\n\n" +
		"If you didn't ask for this, contact the site's admins."
}

func (english) mailAdminResetWhat(k app.ResetKind) string {
	switch k {
	case app.ResetPassword:
		return "your password"
	case app.ResetMethods:
	}
	return "your sign-in methods"
}

func (english) mailResetSubject(site string) string { return site + ": reset your password" }

func (english) mailResetBody(username, link string) string {
	return "Someone asked to reset the password of " + username +
		". To choose a new one, open this link within 30 minutes:\n\n" + link +
		"\n\nYou will also need your authenticator app, a recovery code or a passkey.\n\n" +
		"If you didn't ask, ignore this message. Your password has not changed."
}

func (english) mailAddressConfirmSubject(site string) string {
	return site + ": confirm your email address"
}

func (english) mailAddressConfirmBody(username, link string) string {
	return "Confirm that this address belongs to the account " + username +
		". Open this link within 24 hours:\n\n" + link + "\n\nIf you didn't ask for this, ignore this message."
}

func (english) mailAddressChangingSubject(site string) string {
	return site + ": your email address is changing"
}

func (english) mailAddressChangingBody(username string, at time.Time, link string) string {
	return "Someone asked to change the email address of " + username + " away from this address, at " +
		mailTime(at) + " (UTC). Nothing else is needed from you if it was you.\n\n" +
		"If it wasn't you, report it within 7 days. We will undo the change, sign every session out and " +
		"tell the site's admins:\n\n" + link
}

func (english) mailAddressRemovedSubject(site string) string {
	return site + ": this address was removed from your account"
}

func (english) mailAddressRemovedBody(username string, at time.Time, link string) string {
	return "This address is no longer the email address of " + username + " (since " + mailTime(at) +
		", UTC).\n\nIf you didn't do this, report it:\n\n" + link
}

func (english) mailAddressTakenSubject(site string) string {
	return site + ": someone tried to add this address"
}

func (english) mailAddressTakenBody(site string, at time.Time) string {
	return "Someone tried to add this address to another account on " + site + ", at " + mailTime(at) +
		" (UTC). It stays with your account, and nothing has changed.\n\nYou don't need to do anything."
}

func (english) mailAddressReportedSubject(site string) string {
	return site + ": a user reported an email change"
}

func (english) mailAddressReportedBody(username string) string {
	return "The account " + username + " reported a change of its email address that it says it did not " +
		"make. The change is undone, and the account was signed out everywhere.\n\n" +
		"To look at the account, run: pisati user show " + username
}

// The digest leaves out a count of 0, but for both: it is never sent with
// nothing waiting.
func (english) mailAdminDigestSubject(name string, signups int, sf plural.Form, reports int, rf plural.Form) string {
	switch {
	case reports == 0 && signups != 0:
		return "Waiting on " + name + ": " + signupsCount(signups, sf)
	case signups == 0 && reports != 0:
		return "Waiting on " + name + ": " + reportsCount(reports, rf)
	}
	return "Waiting on " + name + ": " + signupsCount(signups, sf) + ", " + reportsCount(reports, rf)
}

func (english) mailAdminDigestBody(signups int, sf plural.Form, reports int, rf plural.Form, base string) string {
	line := signupsCount(signups, sf) + " and " + reportsCount(reports, rf) + " are waiting."
	switch {
	case reports == 0 && signups != 0:
		line = signupsCount(signups, sf) + waitingVerb(sf)
	case signups == 0 && reports != 0:
		line = reportsCount(reports, rf) + waitingVerb(rf)
	}
	return line + "\n\n" + base + "/admin\n\n" + "You can turn this email off on your email page."
}

// waitingVerb ends the digest's line of one count, by its plural form f.
func waitingVerb(f plural.Form) string {
	if f == plural.One {
		return " is waiting."
	}
	return " are waiting."
}

// signupsCount is a count of sign-ups, as "1 sign-up" or "2 sign-ups", by
// the plural form f of the count n, as accountsWord picks its word.
func signupsCount(n int, f plural.Form) string {
	if f == plural.One {
		return strconv.Itoa(n) + " sign-up"
	}
	return strconv.Itoa(n) + " sign-ups"
}

// reportsCount is a count of reports, as signupsCount spells sign-ups.
func reportsCount(n int, f plural.Form) string {
	if f == plural.One {
		return strconv.Itoa(n) + " report"
	}
	return strconv.Itoa(n) + " reports"
}

func (english) blogHiddenNote() string {
	return "An admin of the site has hidden this blog from the site's lists and search engines. Its address, " +
		"feeds and followers keep working."
}

func (english) blogSuspendedNote() string {
	return "An admin of the site has suspended this blog. Nobody else can see it, and it sends nothing. You can " +
		"still read, export and delete its posts, or delete the blog."
}

func (english) blogLiftedNote(at time.Time) string {
	return "An admin of the site made this blog normal again on " + at.UTC().Format("2 January") + "."
}

func (english) standingReason(reason string) string { return "Reason: " + reason }

func (english) mailBlogStandingSubject(name string, s blog.Standing) string {
	switch s {
	case blog.StandingHidden:
		return "Your blog " + name + " was hidden"
	case blog.StandingSuspended:
		return "Your blog " + name + " was suspended"
	case blog.StandingNormal:
		return "Your blog " + name + " is normal again"
	}
	return ""
}

func (e english) mailBlogStandingBody(s blog.Standing, reason string, at time.Time, base string) string {
	var line string
	switch s {
	case blog.StandingHidden:
		line = e.blogHiddenNote()
	case blog.StandingSuspended:
		line = e.blogSuspendedNote()
	case blog.StandingNormal:
		return e.blogLiftedNote(at) + "\n\n" + base + "/blogs"
	default:
		return ""
	}
	if reason != "" {
		line += "\n\n" + e.standingReason(reason)
	}
	return line + "\n\n" + base + "/blogs"
}

func (english) mailTokenMadeSubject(site string) string { return "A new token was made on " + site }

func (e english) mailTokenMadeBody(t app.TokenInfo, base string) string {
	reach := "all your blogs"
	if !t.AllBlogs {
		reach = e.tokenBlogNames(t.Blogs)
	}
	return "A token named \"" + t.Name.String() + "\" was made on your account. It may: " + e.tokenScopes(t.Scopes) +
		". It reaches: " + reach + ". It ends on " + e.adminDate(t.Ends) + ".\n\n" +
		"If this wasn't you, revoke it and change your password:\n" + base + "/account/tokens"
}

// tokenScopes names what a token may do, as the token pages and the mail
// list it: read, create.
func (english) tokenScopes(s apitoken.Scopes) string {
	names := make([]string, 0, 4)
	for _, sc := range s.List() {
		names = append(names, tokenScope(sc))
	}
	return strings.Join(names, ", ")
}

// tokenBlogNames names the blogs a token limited to some reaches, or says
// that none of them is left.
func (english) tokenBlogNames(blogs []app.TokenBlog) string {
	if len(blogs) == 0 {
		return "no blogs: its blogs were deleted"
	}
	names := make([]string, 0, len(blogs))
	for _, b := range blogs {
		names = append(names, b.Name.String())
	}
	return strings.Join(names, ", ")
}

// tokenScope names the scope sc as the token pages do.
func tokenScope(sc apitoken.Scope) string {
	switch sc {
	case apitoken.ScopeRead:
		return "read"
	case apitoken.ScopeCreate:
		return "create"
	case apitoken.ScopeUpdate:
		return "update"
	case apitoken.ScopeDelete:
		return "delete"
	case apitoken.ScopeDraft:
		return "draft"
	}
	return ""
}

func (english) mailSignature(site, base string) string { return "-- \n" + site + "\n" + base }

func (english) mailSubscribeConfirmSubject(blog string) string {
	return "Confirm your subscription to " + blog
}

func (english) mailSubscribeConfirmBody(blog, link string) string {
	return "Someone asked to get new posts from " + blog +
		" at this address. To confirm, open this link within 3 days:\n\n" + link +
		"\n\nIf it wasn't you, ignore this message: nothing will be sent."
}

func (english) mailReplyToConfirmSubject(blog string) string {
	return "Confirm the reply-to address of " + blog
}

func (english) mailReplyToConfirmBody(owner, blog, link string) string {
	return owner + " asked for replies to " + blog +
		"'s newsletter to come to this address. To agree, open this link within 3 days:\n\n" + link +
		"\n\nIf you don't know about this, ignore this message."
}

func (english) mailNewsletterUntitled(blog string) string { return "New post on " + blog }
func (english) mailTestSubject(subject string) string     { return "[Test] " + subject }
func (english) mailReadFullPost() string                  { return "Read the full post" }

func (e english) mailReadFullPostText(postURL string) string {
	return e.mailReadFullPost() + ": " + postURL
}

func (english) mailNewsletterWhy(blog, blogURL string) Framed {
	return Framed{Before: "You're getting this because you subscribed to " + blog + " at ", Value: blogURL, After: "."}
}

func (english) mailUnsubscribe() string { return "Unsubscribe" }

func (e english) mailUnsubscribeText(url string) string { return e.mailUnsubscribe() + ": " + url }

func (e english) mailNewsletterFooter(blog, blogURL, unsubscribeURL, postal string) string {
	footer := "—\n" + e.mailNewsletterWhy(blog, blogURL).String() + "\n" + e.mailUnsubscribeText(unsubscribeURL)
	if postal != "" {
		footer += "\n" + postal
	}
	return footer
}

func (english) mailAdminFooter(site string) string {
	return "—\nThis is a service message from the admins of " + site + " to every account with an email " +
		"address. It is not marketing, and you can't turn it off while you have an address here."
}

func (english) noticeAddressChanged(date string) string {
	return "Your email address changed on " + date +
		". If this wasn't you, sign out everywhere else, then contact the site's admin."
}

func (english) eventAddressAdded() string    { return "Email address added" }
func (english) eventAddressChanged() string  { return "Email address changed" }
func (english) eventAddressRemoved() string  { return "Email address removed" }
func (english) eventAddressReported() string { return "Email change reported as not yours, and undone" }
func (english) eventPasswordReset() string   { return "Password reset with an emailed link" }
func (english) eventNewBlogsAllowed() string { return "New blogs allowed again" }

func (english) eventUnproven() string { return "Not proven" }

func (english) eventProviderReplaced(name string) string {
	return "Link to the site's old sign-in provider removed, because the site now uses " + name
}

func (english) eventLogAcknowledged() string {
	return "This log was changed outside Pisati. Entries before this one are not proven"
}

func (english) eventAppApproved(name string) string { return `Approved the app "` + name + `"` }

func (english) eventAppSignedIn(name string) string {
	return `Let the app "` + name + `" know that you own a blog`
}

func (english) eventTokenCodeReused(name string) string {
	return `The token of the app "` + name + `" was ended, because its sign-in code was used twice`
}

func (english) eventTokenMade(name string) string    { return "Made the token \"" + name + "\"" }
func (english) eventTokenRevoked(name string) string { return "Revoked the token \"" + name + "\"" }
func (english) eventTokensEnded() string {
	return "Every token was ended, because the account was recovered or reset"
}

func (english) eventTokenRefused(name string) string {
	return "The token \"" + name + "\" was used after it ended"
}

func (english) tokensTitle() string { return "Tokens" }
func (english) tokensIntro() string {
	return "A token lets a program or a writing app read your blogs and write your posts. It can't change your " +
		"account, and it never signs anyone in."
}
func (english) tokensNone() string              { return "You have no tokens." }
func (english) tokenAllBlogs() string           { return "all blogs" }
func (english) tokenMade(date string) string    { return "made " + date }
func (english) tokenNeverUsed() string          { return "never used" }
func (english) tokenEnds(date string) string    { return "ends " + date }
func (english) tokenRevoked(date string) string { return "revoked " + date }
func (english) tokenExpired(date string) string { return "ended " + date }
func (english) revokeButton() string            { return "Revoke" }
func (english) newTokenTitle() string           { return "New token" }
func (english) tokenMayLegend() string          { return "May" }
func (english) tokenBlogsLegend() string        { return "Blogs" }
func (english) tokenAllMyBlogs() string         { return "all my blogs, now and later" }
func (english) tokenOnlyThese() string          { return "only these:" }
func (english) tokenLifeLegend() string         { return "Ends in" }
func (english) makeTokenButton() string         { return "Make token" }
func (english) tokenShownTitle() string         { return "Your new token" }
func (english) tokenShownOnce() string          { return "Copy it now. It won't be shown again." }
func (english) backToTokens() string            { return "Back to tokens" }
func (english) tokenNoScope() string            { return "Tick at least one thing the token may do." }

func (english) tokenNoBlog() string               { return "Choose at least one blog, or all blogs." }
func (e english) tokenEndsOn(at time.Time) string { return "Ends on " + e.adminDate(at) + "." }
func (english) tokenEndedByReset(date string) string {
	return "ended " + date + ", when the account was recovered or reset"
}

func (english) tokenLastUsedMinutes(n int, f plural.Form) string {
	return "last used " + strconv.Itoa(n) + " " + countedWord(f, "minute", "minutes") + " ago"
}

func (english) tokenLastUsedHours(n int, f plural.Form) string {
	return "last used " + strconv.Itoa(n) + " " + countedWord(f, "hour", "hours") + " ago"
}

func (english) tokenLastUsedDays(n int, f plural.Form) string {
	return "last used " + strconv.Itoa(n) + " " + countedWord(f, "day", "days") + " ago"
}

// countedWord is one, for the plural form f of one, or other, for every
// other form.
func countedWord(f plural.Form, one, other string) string {
	switch f {
	case plural.One:
		return one
	case plural.Other, plural.Zero, plural.Two, plural.Few, plural.Many:
	}
	return other
}

func (english) tokenBadName(most int) string {
	return "Give the token a name of up to " + strconv.Itoa(most) + " characters."
}

func (english) tokenTooMany(n int) string {
	return "You have " + strconv.Itoa(n) + " tokens. Revoke one before making another."
}

func (english) tokenMadeAlready() string {
	return "This form already made a token, so it didn't make another. That token can't be shown again. " +
		"If you didn't copy it, revoke it below and make a new one."
}

func (english) tokensOff() string {
	return "The API and writing apps are turned off on this site, so new tokens can't be made. You can still revoke the ones below."
}

// tokenScopeHint says what a token with the scope sc may do.
func (english) tokenScopeHint(sc apitoken.Scope) string {
	switch sc {
	case apitoken.ScopeRead:
		return "list and read blogs, posts, pages and drafts"
	case apitoken.ScopeCreate:
		return "make new posts and pages, published or not"
	case apitoken.ScopeUpdate:
		return "change, publish and unpublish posts and pages"
	case apitoken.ScopeDelete:
		return "delete posts and pages"
	case apitoken.ScopeDraft:
		return "make new posts and pages as drafts only"
	}
	return ""
}

// tokenLife names the life l as the form offers it.
func (english) tokenLife(l apitoken.Life) string {
	switch l {
	case apitoken.Life30Days:
		return "30 days"
	case apitoken.Life90Days:
		return "90 days"
	case apitoken.Life1Year:
		return "1 year"
	}
	return ""
}

func (english) emailHeading() string { return "Email" }
func (english) emailNone() string {
	return "No email address. Add one to get security notices and to reset your password by email."
}

func (english) emailCurrent(address string) string { return "Your email address is " + address + "." }

func (english) emailPending(address string) string {
	return "We sent a link to " + address + ". Your address changes when you open it."
}
func (english) emailLabel() string { return "Email address" }
func (english) emailHint() string {
	return "We send a link to confirm it. Only you and the site's admins see it."
}
func (english) emailCodeLabel() string   { return "Code from your app, or a recovery code" }
func (english) emailPasskeyHint() string { return "Confirm with one of your passkeys." }
func (english) emailSave() string        { return "Add address" }
func (english) emailChange() string      { return "Change address" }
func (english) emailRemove() string      { return "Remove address" }
func (english) emailRemoveHint() string {
	return "You will no longer get security notices or reset links by email."
}

func (english) emailSent() string {
	return "Check your inbox. If the address can be used, a link to confirm it is on its way."
}
func (english) emailRemoved() string   { return "Your email address is removed." }
func (english) emailInvalid() string   { return "Type an address such as you@example.org." }
func (english) emailWrongCode() string { return "That code is not right. Try again." }
func (english) emailTooMany() string {
	return "You have asked for 5 confirmation links today. Try again tomorrow."
}
func (english) emailConfirmTitle() string { return "Confirm your email address" }
func (english) emailConfirmBody(address string) string {
	return "Use " + address + " for this account?"
}
func (english) emailConfirmButton() string { return "Confirm" }
func (english) emailConfirmed(address string) string {
	return "Done. " + address + " is now your email address."
}
func (english) linkGoneTitle() string { return "This link no longer works" }
func (english) linkGoneBody() string  { return "It may have expired, or been used already." }
func (english) reportTitle() string   { return "Report an email change" }
func (english) reportBody() string {
	return "If you did not change your email address, report it. We will undo the change, sign you out " +
		"everywhere and tell the site's admins."
}
func (english) reportButton() string { return "Report it" }
func (english) reported() string {
	return "Thank you. The change is undone and every session is signed out. Sign in again, and check your " +
		"account's security page."
}

func (english) forgotLink() string     { return "Forgot your password?" }
func (english) resetTitle() string     { return "Reset your password" }
func (english) resetLabel() string     { return "Username or email address" }
func (english) resetButton() string    { return "Send me a link" }
func (english) resetFormTitle() string { return "Choose a new password" }
func (english) resetSent() string {
	return "If an account matches and has a confirmed email address, we've sent a link to it. It works for 30 minutes."
}
func (english) resetNoMail() string        { return "No email? An admin can reset your sign-in." }
func (english) resetPasswordLabel() string { return "New password" }
func (english) resetCodeLabel() string     { return "Code from your app, or a recovery code" }
func (english) resetPasskeyHint() string   { return "Then confirm with one of your passkeys." }
func (english) resetPasskeyNoScript() string {
	return "Confirming with a passkey needs JavaScript. Turn it on, or ask an admin to reset your sign-in."
}
func (english) resetSave() string { return "Save new password" }
func (english) resetDone() string {
	return "Your password is changed and every session is signed out. Sign in with your new password."
}
func (english) resetWrong() string { return "That code or passkey was not right. Try again." }
func (english) resetTooMany(seconds int, f plural.Form) string {
	return "Too many tries. Try again in " + strconv.Itoa(seconds) + " " + secondsWord(f) + "."
}

func (english) newsletterHeading() string { return "Email newsletter" }
func (english) newsletterLink() string    { return "Email newsletter" }
func (english) newsletterOn() string      { return "Let readers subscribe by email" }
func (english) newsletterOnHint() string {
	return "Each new public post is emailed to subscribers once. You will see their addresses."
}
func (english) newsletterFormat() string     { return "Format" }
func (english) newsletterFormatHTML() string { return "Simple HTML" }
func (english) newsletterFormatHTMLHint() string {
	return "Readable in every mail app, with a plain text copy."
}
func (english) newsletterFormatText() string     { return "Plain text only" }
func (english) newsletterFormatTextHint() string { return "No styling at all." }
func (english) newsletterContent() string        { return "What to send" }
func (english) newsletterFull() string           { return "The whole post" }
func (english) newsletterExcerpt() string        { return "The start, with a link to the rest" }
func (english) newsletterHold() string           { return "Wait before sending (minutes)" }
func (english) newsletterHoldHint() string {
	return "Time to fix a mistake. 0 sends at once; up to 1,440."
}
func (english) newsletterReplyTo() string { return "Reply-to address" }
func (english) newsletterReplyToHint() string {
	return "Replies to the newsletter go here, once you confirm it. Leave empty for none."
}
func (english) newsletterPostal() string { return "Postal address (optional)" }
func (english) newsletterPostalHint() string {
	return "Shown at the end of each newsletter, if your country's law asks for one."
}
func (english) newsletterSave() string  { return "Save" }
func (english) newsletterSaved() string { return "Saved." }
func (english) newsletterPausedSite() string {
	return "Paused: the site's admins have turned email subscriptions off. Your subscribers are kept."
}

func (english) newsletterPausedVisibility() string {
	return "Paused: only public blogs can send newsletters. Your subscribers are kept."
}

func (english) newsletterPausedOff() string {
	return "Paused: subscriptions are off. Your subscribers are kept, and get the next post if you turn them on again."
}
func (english) newsletterHoldInvalid() string { return "Type a number of minutes from 0 to 1,440." }
func (english) newsletterPostalInvalid() string {
	return "Use at most 300 characters on at most 5 lines."
}

func (english) newsletterReplyToASCII() string {
	return "Use an address whose part before the @ has no letters outside English: it appears in every newsletter's headers."
}

func (english) newsletterMembersOnly() string {
	return "This site is for members only, so only its members can subscribe, each with their own account's address."
}
func (english) replyToConfirmTitle() string  { return "Confirm a reply-to address" }
func (english) replyToConfirmButton() string { return "Confirm" }
func (english) newsletterReplyToPending(address string) string {
	return "Waiting for " + address + " to be confirmed."
}

func (english) newsletterCount(n int, f plural.Form) string {
	word := "subscribers"
	if f == plural.One {
		word = "subscriber"
	}
	return strconv.Itoa(n) + " " + word + " will receive the next post."
}

func (english) replyToConfirmBody(address, blog string) string {
	return "Use " + address + " as the reply-to address of " + blog + "'s newsletter?"
}

func (english) replyToConfirmed(address string) string {
	return "Done. Replies will go to " + address + "."
}

func (english) subscribeHeading() string { return "Get new posts by email" }
func (english) subscribeLabel() string   { return "Your email address" }
func (english) subscribeHint(owner string) string {
	return "We send a link to confirm. " + owner + " will see your address. Unsubscribe any time."
}
func (english) subscribeButton() string  { return "Subscribe" }
func (english) subscribeInvalid() string { return "Type an address such as you@example.org." }
func (english) subscribeTooMany(seconds int, f plural.Form) string {
	return "Too many tries. Try again in " + strconv.Itoa(seconds) + " " + secondsWord(f) + "."
}
func (english) subscribeSentTitle() string { return "Check your inbox" }
func (english) subscribeSentBody(blog string) string {
	return "If this address can subscribe to " + blog + ", a link to confirm is on its way. Nothing is sent until you open it."
}
func (english) subscribeBack(blog string) string            { return "Back to " + blog }
func (english) subscriptionConfirmTitle(blog string) string { return "Subscribe to " + blog + "?" }
func (english) subscriptionConfirmBody(address string) string {
	return "New posts will be emailed to " + address + "."
}
func (english) subscriptionConfirmButton() string { return "Confirm subscription" }
func (english) subscriptionConfirmed(blog string) string {
	return "You're subscribed to " + blog + ". Every email has a link to unsubscribe."
}
func (english) subscribeAsMember() string { return "Subscribe with your account's address" }
func (english) subscribedAsMember() string {
	return "You're subscribed. Each new post will reach your account's email address."
}

func (english) subscribeNeedsAddress() string {
	return "To subscribe, add an email address to your account first."
}

func (english) subscribeMemberFull() string {
	return "This blog can't take more subscribers right now."
}

func (english) subscribersTitle(blog string) string { return "Subscribers of " + blog }
func (english) subscribersCount(n int, f plural.Form) string {
	word := "subscribers"
	if f == plural.One {
		word = "subscriber"
	}
	return strconv.Itoa(n) + " confirmed " + word
}
func (english) subscribersEmpty() string                    { return "No one subscribes yet." }
func (english) subscriberColumn() string                    { return "Subscriber" }
func (english) subscribersLink() string                     { return "Subscribers" }
func (english) subscriberSince() string                     { return "Subscribed" }
func (english) subscriberActions() string                   { return "Actions" }
func (english) subscriberRemove() string                    { return "Remove" }
func (english) subscriberRemoveLabel(address string) string { return "Remove " + address }
func (english) subscriberRemoved() string {
	return "The subscriber is removed. They get no more posts."
}
func (english) subscribersExport() string { return "Download as CSV" }
func (english) subscribersNewer() string  { return "Newer" }
func (english) subscribersOlder() string  { return "Older" }
func (english) unsubscribeTitle() string  { return "Unsubscribe" }
func (english) unsubscribeBody() string   { return "Stop getting new posts by email?" }
func (english) unsubscribeButton() string { return "Unsubscribe" }
func (english) unsubscribed() string {
	return "You're unsubscribed. You will get no more posts from this blog."
}

func (english) postEmailLink() string             { return "Email" }
func (english) postEmailTitle(post string) string { return "Email: " + post }
func (english) postEmailWaiting(at string) string { return "Goes out to subscribers at " + at + "." }

func (english) postEmailSending(sent, total int) string {
	return "Sending: " + strconv.Itoa(sent) + " of " + strconv.Itoa(total) + "."
}

func (english) postEmailSent(n int, f plural.Form) string {
	return "Emailed to " + strconv.Itoa(n) + " " + subscriberWord(f) + "."
}

func (english) postEmailPartly(sent, total int, reason string) string {
	return strings.TrimSpace("Partly emailed: " + strconv.Itoa(sent) + " of " + strconv.Itoa(total) + ". " + reason)
}

func (english) postEmailNot(reason string) string { return strings.TrimSpace("Not emailed. " + reason) }

func (english) postEmailNotYet() string { return "Emailed to subscribers when it is first published." }

func (english) postEmailNever() string {
	return "Not emailed: it was published before this blog had a newsletter."
}
func (english) postEmailSkip() string     { return "Don't email this post" }
func (english) postEmailSkipSave() string { return "Save" }
func (english) postEmailTest() string     { return "Send me a test" }
func (english) postEmailTestSent(address string) string {
	return "A test is on its way to " + address + "."
}

func (english) postEmailTestNoAddress() string {
	return "Add an email address to your account to send yourself a test."
}

func (english) postEmailTestTooMany() string {
	return "You have sent 5 tests this hour. Try again later."
}
func (english) dropMailOff() string { return "Mail was off when it was due." }
func (english) dropSiteOff() string {
	return "Email subscriptions were off on this site when it was due."
}
func (english) dropBlogOff() string   { return "The newsletter was off when it was due." }
func (english) dropNotPublic() string { return "The post or the blog was not public when it was due." }
func (english) dropWriterOff() string { return "Your account was turned off when it was due." }
func (english) dropSkipped() string   { return "You chose not to email it." }
func (english) dropRelayFailing() string {
	return "The mail server kept failing for a day, so the rest was not sent."
}

func (english) dropNoSMTPUTF8(n int, f plural.Form) string {
	return "The mail server can't take addresses with letters outside English, so " + strconv.Itoa(n) + " " +
		subscriberWord(f) + " got nothing."
}

// subscriberWord returns subscriber in the plural form f.
func subscriberWord(f plural.Form) string {
	if f == plural.One {
		return "subscriber"
	}
	return "subscribers"
}

func (english) adminLink() string     { return "Admin" }
func (english) adminOverview() string { return "Overview" }
func (english) adminNavSignups(n int) string {
	if n == 0 {
		return "Sign-ups"
	}
	return "Sign-ups (" + grouped(n) + ")"
}
func (english) adminAccounts() string  { return "Accounts" }
func (english) adminWaiting() string   { return "Waiting for you" }
func (english) adminAttention() string { return "Needs attention" }
func (english) adminThisSite() string  { return "This site" }

func (english) adminSignupsWaiting(n int, f plural.Form) string {
	if f == plural.One {
		return grouped(n) + " sign-up to review"
	}
	return grouped(n) + " sign-ups to review"
}

func (english) adminReportsOpen(n int, f plural.Form) string {
	if f == plural.One {
		return grouped(n) + " open report"
	}
	return grouped(n) + " open reports"
}
func (english) adminNothingWaiting() string { return "Nothing is waiting." }

func (english) adminServersFailing(n int, f plural.Form, since time.Time) string {
	day := since.UTC().Format("2 January")
	if f == plural.One {
		return grouped(n) + " server hasn't accepted deliveries since " + day
	}
	return grouped(n) + " servers haven't accepted deliveries since " + day
}
func (english) adminNothingNeedsAttention() string { return "Nothing needs attention." }

func (english) adminSiteCounts(accounts int, af plural.Form, blogs int, bf plural.Form, published int, pf plural.Form,
	version string,
) string {
	accountsWord, blogsWord, postsWord := "accounts", "blogs", "published posts"
	if af == plural.One {
		accountsWord = "account"
	}
	if bf == plural.One {
		blogsWord = "blog"
	}
	if pf == plural.One {
		postsWord = "published post"
	}
	// A release's version is its number, as 0.9.0, which reads as v0.9.0;
	// a build's own name, as dev, is shown as it is.
	if version != "" && version[0] >= '0' && version[0] <= '9' {
		version = "v" + version
	}
	return grouped(accounts) + " " + accountsWord + " · " + grouped(blogs) + " " + blogsWord + " · " +
		grouped(published) + " " + postsWord + " · Pisati " + version
}
func (english) adminOwnership() string { return "Move the site's ownership" }
func (english) adminOwnershipIntro() string {
	return "Type the username of the new owner. You'll become an admin."
}
func (english) adminOwnershipButton() string { return "Move ownership" }
func (english) adminSignups() string         { return "Sign-ups" }
func (english) adminNoSignups() string       { return "No one is waiting for approval." }
func (english) adminSignupsMore(n int) string {
	return "Only the oldest " + grouped(n) + " are shown."
}
func (english) adminApplied(date string) string { return "Applied " + date }
func (english) adminApprove() string            { return "Approve" }
func (english) adminDecline() string            { return "Decline" }
func (english) roleLabel() string               { return "Role" }
func (english) stateLabel() string              { return "State" }
func (english) madeLabel() string               { return "Made" }

func (english) roleName(r account.Role) string {
	switch r {
	case account.RoleOwner:
		return "Owner"
	case account.RoleAdmin:
		return "Admin"
	case account.RoleTrusted:
		return "Trusted"
	case account.RoleUser:
		return "User"
	}
	return ""
}

func (english) stateName(st account.State) string {
	switch st {
	case account.StatePending:
		return "Waiting for approval"
	case account.StateActive:
		return "Active"
	case account.StateDisabled:
		return "Turned off"
	}
	return ""
}
func (english) anyChoice() string                { return "Any" }
func (english) filterButton() string             { return "Show" }
func (english) nextPage() string                 { return "Next page" }
func (english) adminNoAccounts() string          { return "No account matches." }
func (english) adminDate(at time.Time) string    { return at.UTC().Format("2 January 2006") }
func (english) adminNoAddress() string           { return "No email address" }
func (english) adminBlogsHeading() string        { return "Blogs" }
func (english) adminAllowBlogs() string          { return "Allow new blogs again" }
func (english) adminChangeRole() string          { return "Change role" }
func (english) adminTurnOff() string             { return "Turn off" }
func (english) adminTurnOn() string              { return "Turn on" }
func (english) adminSignOut() string             { return "Sign out everywhere" }
func (english) adminDeleteAccount() string       { return "Delete this account" }
func (english) adminInvitesNone() string         { return "There are no invites." }
func (english) adminDeleteTitle(u string) string { return "Delete the account " + u }

func (english) adminAddress(address string) string { return "Email: " + address }
func (english) adminAddressUnconfirmed(address string) string {
	return "Email: " + address + " (not confirmed)"
}

func (english) adminMadeBy(date string, o app.Origin, provider string) string {
	how := ""
	switch o {
	case app.OriginCLI:
		how = "with the command line"
	case app.OriginSetup:
		how = "with the setup page"
	case app.OriginSignup:
		how = "by signing up"
	case app.OriginInvite:
		how = "with an invite"
	case app.OriginProvider:
		how = "by signing in with " + provider
	}
	if how == "" {
		return "Made " + date
	}
	return "Made " + date + ", " + how
}

func (english) adminWays(ways []app.SignInWay, provider string) string {
	if len(ways) == 0 {
		return "It hasn't set up how it signs in."
	}
	names := make([]string, 0, len(ways))
	for _, w := range ways {
		switch w {
		case app.WayPasskey:
			names = append(names, "a passkey")
		case app.WayPassword:
			names = append(names, "a password")
		case app.WayAuthenticator:
			names = append(names, "an authenticator app")
		case app.WayProvider:
			names = append(names, provider)
		}
	}
	return "Signs in with " + strings.Join(names, ", ")
}

func (english) adminNoReset() string {
	return "Sign-ins can't be reset here. The person can reset a forgotten password from the sign-in page, by " +
		"email. If they lost their second factor, the server's operator can run pisati user reset."
}

func (english) visibilityName(v blog.Visibility) string {
	switch v {
	case blog.VisibilityPublic:
		return "Public"
	case blog.VisibilityUnlisted:
		return "Unlisted"
	case blog.VisibilityPrivate:
		return "Private"
	case blog.VisibilityPassword:
		return "Password"
	}
	return ""
}

func (english) standingName(st blog.Standing) string {
	switch st {
	case blog.StandingNormal:
		return "Normal"
	case blog.StandingHidden:
		return "Hidden"
	case blog.StandingSuspended:
		return "Suspended"
	}
	return ""
}

func (english) adminPrivateCounts(posts int, pf plural.Form, drafts int, df plural.Form) string {
	return "Private: " + countOf(posts, pf, "post", "posts") + ", " + countOf(drafts, df, "draft", "drafts") +
		". Only its writer can read them."
}

func (english) adminHiddenCounts(drafts int, df plural.Form, scheduled int, sf plural.Form) string {
	var parts []string
	if drafts > 0 {
		parts = append(parts, countOf(drafts, df, "draft", "drafts"))
	}
	if scheduled > 0 {
		parts = append(parts, countOf(scheduled, sf, "scheduled post", "scheduled posts"))
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, " and ") + ". Only its writer can read them."
}

// countOf is n, grouped, then one when f is the plural form one, else
// other.
func countOf(n int, f plural.Form, one, other string) string {
	if f == plural.One {
		return grouped(n) + " " + one
	}
	return grouped(n) + " " + other
}

func (english) adminBlogsHeld() string {
	return "This account can't make new blogs, because one of its blogs was deleted while suspended."
}

func (english) adminDeleteIntro() string {
	return "Type the username to delete this account, its blogs and everything in them. This can't be undone."
}

func (english) adminInviteMaker(maker string) string {
	if maker == "" {
		return "Made with the command line"
	}
	return "Made by " + maker
}
func (english) adminDoneRole() string      { return "The account's role was changed." }
func (english) adminDoneOff() string       { return "The account was turned off." }
func (english) adminDoneOn() string        { return "The account was turned on." }
func (english) adminDoneSignedOut() string { return "The account was signed out everywhere." }
func (english) adminDoneBlogs() string     { return "The account can make new blogs again." }
func (english) adminDoneDeleted() string   { return "The account was deleted." }
func (english) adminDoneOwnership() string {
	return "The site's ownership moved. You're an admin now."
}
func (english) adminDoneApproved() string  { return "The sign-up was approved." }
func (english) adminDoneDeclined() string  { return "The sign-up was declined." }
func (english) adminDoneWithdrawn() string { return "The invite was withdrawn." }

func (english) adminHideText() string {
	return "Hide from the reader, site-wide search, Gopher's list and search engines. Its address, feeds and followers keep working."
}

func (english) adminSuspendText() string {
	return "Suspend: the blog answers \"not found\" everywhere and sends nothing. Its writer can still read, export and delete it."
}
func (english) adminLift() string        { return "Make normal again" }
func (english) adminReasonLabel() string { return "Reason for the writer (optional)" }
func (english) adminReasonTooLong(most int) string {
	return "The reason can be at most " + grouped(most) + " characters."
}
func (english) adminHideButton() string                { return "Hide the blog" }
func (english) adminSuspendButton() string             { return "Suspend the blog" }
func (english) adminReportSays(host string) string     { return host + " says:" }
func (english) adminReportNoReason(host string) string { return host + " gave no reason." }
func (english) adminReportPosts() string               { return "Posts it names:" }
func (english) adminReportUnreadable() string          { return "a post you can't read" }
func (english) adminBlockButton(host string) string    { return "Block " + host }
func (english) adminReportClose() string               { return "Close" }
func (english) adminReportReopen() string              { return "Open again" }
func (english) adminNoReports() string                 { return "There are no open reports." }
func (english) adminSearchNav() string                 { return "Search" }
func (english) adminSearchHintAccounts() string {
	return "Part of a username, or a whole email address"
}
func (english) adminSearchHintBlogs() string { return "Part of a blog's name or title" }
func (english) adminSearchHintPosts() string { return "Words from published posts" }
func (english) adminNothingMatches() string  { return "Nothing matches." }
func (english) adminSearchCut(n int) string {
	return "Only the first " + grouped(n) + " are shown. Type more of the name to narrow the search."
}
func (english) adminReportsTitle() string                { return "Reports" }
func (english) adminReportsClosedLink() string           { return "Closed reports" }
func (english) adminReportsOpenLink() string             { return "Open reports" }
func (english) adminNoClosedReports() string             { return "There are no closed reports." }
func (english) adminReportLine(host, blog string) string { return host + " reported the blog " + blog }
func (english) adminBlogLabel() string                   { return "Blog" }
func (english) adminArrivedLabel() string                { return "Arrived" }
func (english) adminStandingLabel() string               { return "Standing" }
func (english) adminWriterLabel() string                 { return "Writer" }
func (english) adminNoBlogs() string                     { return "There are no blogs." }
func (english) adminNoPublished() string                 { return "No post is published." }
func (english) adminBackToBlog(name string) string       { return "Back to the blog " + name }
func (english) adminSearchTextLabel() string             { return "Search for" }
func (english) adminSearchKindLegend() string            { return "Search among" }
func (english) adminDoneStanding() string                { return "The blog's standing was changed." }
func (english) adminDoneReportClosed() string            { return "The report was closed." }
func (english) adminDoneReportReopened() string          { return "The report was opened again." }

func (english) adminNavReports(n int) string {
	if n == 0 {
		return "Reports"
	}
	return "Reports (" + grouped(n) + ")"
}

func (english) adminStateOpen() string   { return "Open" }
func (english) adminStateClosed() string { return "Closed" }

func (english) editingRefused() string { return "This blog is suspended, so it can't be changed." }
func (english) newBlogRefused() string {
	return "You can't make a new blog while one of your blogs is suspended, or after one was deleted while suspended. An admin of the site can allow it again."
}

func (english) emailDigestSwitch() string {
	return "Send me a daily email when sign-ups or reports are waiting"
}
func (english) emailDigestSaved() string { return "Your choice is saved." }
func (english) adminStaleForm() string {
	return "It's been more than 10 minutes since you confirmed it's you. Your text is kept below. Confirm it's you, then send it again."
}
func (english) adminStaleLink() string     { return "Confirm it's you (opens a new tab)" }
func (english) adminNavFederation() string { return "Federation" }
func (english) adminNavSettings() string   { return "Settings" }
func (english) adminNavMessages() string   { return "Messages" }
func (english) adminNavHistory() string    { return "History" }
func (english) adminNavPages() string      { return "Site pages" }
func (english) adminPreviewButton() string { return "Preview" }
func (english) adminSendToEvery() string   { return "Send to every account" }
func (english) adminPageAbout() string     { return "About" }
func (english) adminPagePrivacy() string   { return "Privacy" }
func (english) adminPageConflict() string {
	return "Someone else saved this page while you were editing. Their text and yours are both below."
}
func (english) adminSettingsSaved() string { return "The settings were saved." }
func (english) adminEmbedHosts() string    { return "Embed hosts" }
func (english) adminEmbedLabel() string    { return "Embed host" }
func (english) adminEmbedHint() string {
	return "A host name such as player.example.org, with no scheme, port or path."
}
func (english) adminEmbedAdd() string  { return "Add the host" }
func (english) adminEmbedNone() string { return "No host is listed." }
func (english) adminDoneEmbedAdded() string {
	return "The host was added. Posts are drawn again with the new list."
}

func (english) adminDoneEmbedRemoved() string {
	return "The host was removed. Posts are drawn again with the new list."
}

func (english) adminDoneEmbedHeld() string {
	return "Nothing changed: the list already holds that host."
}

func (english) adminDoneEmbedNotHeld() string {
	return "Nothing changed: the list doesn't hold that host."
}

func (english) adminEmbedFull() string {
	return "The list holds as many hosts as it may. Remove one, then add this one."
}

func (english) adminRuleSingleMode() string {
	return "The reader and Chorus stay off while the site is in single mode: they list many blogs."
}

func (english) adminRuleChorusNeedsReader() string {
	return "Chorus needs the reader. Turn the reader on first, or Chorus off."
}

func (english) adminRuleMembersOnly() string {
	return "Members-only stays off while federation is on. Turn federation off first."
}

func (english) adminRuleFederation() string {
	return "Federation stays off while the site is for members only. Turn members-only off first."
}

func (english) adminRuleAddress() string {
	return "Federation stays off: the site's address must be https, with a host name and no port. Other servers find blogs as name@host."
}
func (english) adminFedOn() string             { return "Federation is on." }
func (english) adminFedOff() string            { return "Federation is off." }
func (english) adminFedBlogsLabel() string     { return "Blogs on the fediverse" }
func (english) adminFedFollowersLabel() string { return "Followers" }
func (english) adminFedServersLabel() string   { return "Servers of the followers" }
func (english) adminFedFailing() string        { return "Servers that haven't accepted deliveries" }
func (english) adminFedBlocked() string        { return "Blocked servers" }
func (english) adminFedAllowed() string        { return "Allowed servers" }
func (english) adminFedNoneBlocked() string    { return "No server is blocked." }
func (english) adminFedNoneAllowed() string    { return "No server is allowed." }
func (english) adminFedServerLabel() string    { return "Server" }
func (english) adminFedServerHint() string     { return "A name such as example.social." }
func (english) adminFedBlockLegend() string    { return "Block a server" }
func (english) adminFedAllowLegend() string    { return "Allow a server" }
func (english) adminFedContinue() string       { return "Continue" }
func (english) adminFedAllow() string          { return "Allow" }
func (english) adminFedFull() string {
	return "The block and allow lists are full. Remove a server from one first."
}
func (english) adminDoneBlocked() string    { return "The server was blocked." }
func (english) adminDoneUnblocked() string  { return "The server's block was lifted." }
func (english) adminDoneAllowed() string    { return "The server was allowed." }
func (english) adminDoneDisallowed() string { return "The server was taken off the allowed servers." }

func (english) adminMessagesOff() string {
	return "This site sends no email, so it can't send messages."
}
func (english) adminMessageToLegend() string { return "Send to" }
func (english) adminMessageEvery() string    { return "Every account" }
func (english) adminMessageOne() string      { return "One account" }
func (english) adminMessageUsername() string { return "Username, for one account" }
func (english) adminMessageSubject() string  { return "Subject" }
func (english) adminMessageBody() string     { return "Message" }
func (english) adminMessagePreview() string  { return "This is what will be sent." }
func (english) adminMessageNoRecipient() string {
	return "That account is not active, or has no confirmed address."
}

func (english) adminMessageNobody() string   { return "No account can receive it, so nothing was sent." }
func (english) adminMessageNeedsOne() string { return "Type the username of the one account." }
func (english) adminDoneMessage() string     { return "The message was queued." }
func (english) adminHistoryNone() string     { return "Nothing has been changed yet." }
func (english) adminPageTheirs() string      { return "Their text" }
func (english) adminPageYours() string       { return "Your text" }
func (english) adminDonePage() string        { return "The page was saved." }

func (english) adminBlockConfirm(host string, n int, f plural.Form) string {
	return "Blocking " + host + " removes its " + countOf(n, f, "follower", "followers") + " from every blog here. Block it?"
}

func (english) adminSendTo(username string) string { return "Send to " + username }

func (english) adminPageHint(path string) string {
	return "Shown at " + path + ". Leave empty to have no page."
}

// settingText is what the settings page shows of a setting of the site:
// its label, then its choices, or the hint of what to type in.
type settingText struct {
	label   string
	choices []SettingChoice
	hint    string
}

// settingTexts returns the settingText of the site's setting named name,
// and false for a name none is written for. Each choice sends the value
// the setting's own type spells.
func settingTexts(name string) (settingText, bool) {
	onOff := []SettingChoice{{site.On.String(), "On"}, {site.Off.String(), "Off"}}
	texts := map[string]settingText{
		"signup-mode": {label: "Who can sign up", choices: []SettingChoice{
			{account.SignupClosed.String(), "No one"},
			{account.SignupApproval.String(), "Anyone, once an admin approves"},
			{account.SignupOpen.String(), "Anyone"},
		}},
		"invites": {label: "Who can make invites", choices: []SettingChoice{
			{account.InvitesByAdmins.String(), "Admins only"}, {account.InvitesByEveryone.String(), "Every account"},
		}},
		"blogs-per-account": {label: "Blogs per account", hint: "A whole number from 1 to " + strconv.Itoa(blog.MaxPerAccount) + "."},
		"default-visibility": {label: "Who can read a new blog", choices: []SettingChoice{
			{blog.VisibilityPublic.String(), "Anyone"},
			{blog.VisibilityUnlisted.String(), "Anyone with the link"},
			{blog.VisibilityPrivate.String(), "Only its writer"},
		}},
		"site-name": {label: "Site name", hint: "One line, " + strconv.Itoa(site.MinNameChars) + " to " +
			strconv.Itoa(site.MaxNameChars) + " characters."},
		"site-description": {label: "Site description", hint: "One line, at most " +
			strconv.Itoa(site.MaxDescriptionChars) + " characters."},
		"reader":        {label: "The reader: a page of the site's newest posts", choices: onOff},
		"chorus":        {label: "Chorus: the reader as the site's front page", choices: onOff},
		"members-only":  {label: "Only people with an account can read the site", choices: onOff},
		"subscriptions": {label: "Readers can subscribe to blogs by email", choices: onOff},
		"apps":          {label: "Writers can approve writing apps", choices: onOff},
		"api":           {label: "Programs can use the API with a token", choices: onOff},
		"federation":    {label: "Blogs can be followed from the fediverse", choices: onOff},
		"federation-mode": {label: "Which servers may connect", choices: []SettingChoice{
			{federation.ModeOpen.String(), "Any server not blocked"},
			{federation.ModeAllowList.String(), "Only the allowed servers"},
		}},
		"nodeinfo-usage": {label: "Tell other servers how many accounts and posts the site has", choices: onOff},
	}
	t, ok := texts[name]
	return t, ok
}

func (english) adminSettingLabel(name string) string {
	if t, ok := settingTexts(name); ok {
		return t.label
	}
	return name
}

func (english) adminSettingChoices(name string) []SettingChoice {
	t, _ := settingTexts(name)
	return t.choices
}

func (english) adminSettingTextHint(name string) string {
	t, _ := settingTexts(name)
	return t.hint
}

func (english) adminFedFailingSince(host string, since time.Time) string {
	return host + ", since " + english{}.adminDate(since)
}
func (english) adminFedUnblock(host string) string  { return "Unblock " + host }
func (english) adminFedDisallow(host string) string { return "Stop allowing " + host }
func (english) adminEmbedRemove(host string) string { return "Remove " + host }
func (english) adminMessageSubjectProblem(n int) string {
	return "The subject needs 1 to " + grouped(n) + " characters."
}

func (english) adminMessageBodyProblem(kib int) string {
	return "The message needs some text, and at most " + grouped(kib) + " KiB."
}

// shortID returns the start of a public ID, as the history names an
// account or blog that is gone.
func shortID(id string) string {
	const shown = 6
	if len(id) <= shown {
		return id
	}
	return id[:shown] + "…"
}

func (english) adminHistoryWho(e app.Entry) string {
	switch {
	case e.By.CommandLine:
		return "the command line"
	case e.By.Username.String() != "":
		return e.By.Username.String()
	}
	return "the account " + shortID(e.By.PublicID.String())
}

// adminHistoryPhrase returns what a change of the kind k says its admin
// did, before what it did it to.
func adminHistoryPhrase(k admin.Kind) string {
	// An array indexed by kind, which holds no allocation to build.
	phrases := [...]string{
		admin.KindAccountCreated:    "created the account",
		admin.KindAccountReset:      "reset the sign-in of the account",
		admin.KindEveryoneSignedOut: "signed everyone out",
		admin.KindRoleChanged:       "changed the role of the account",
		admin.KindAccountDisabled:   "turned off the account",
		admin.KindAccountEnabled:    "turned on the account",
		admin.KindSignedOut:         "signed out the account",
		admin.KindAccountDeleted:    "deleted the account",
		admin.KindOwnershipMoved:    "moved the ownership of the site to the account",
		admin.KindBlogsAllowed:      "allowed new blogs again for the account",
		admin.KindSignupApproved:    "approved the sign-up of the account",
		admin.KindSignupDeclined:    "declined the sign-up of the account",
		admin.KindInviteWithdrawn:   "withdrew the invite",
		admin.KindReportClosed:      "closed the report",
		admin.KindReportReopened:    "opened the report again",
		admin.KindSettingChanged:    "changed",
		admin.KindEmbedHostAdded:    "added the embed host",
		admin.KindEmbedHostRemoved:  "removed the embed host",
		admin.KindServerBlocked:     "blocked the server",
		admin.KindServerUnblocked:   "lifted the block on the server",
		admin.KindServerAllowed:     "allowed the server",
		// The rest of the line follows the server's name: see adminHistoryDetail.
		admin.KindServerDisallowed: "took",
		admin.KindPageSaved:        "changed the page",
	}
	if k > 0 && int(k) < len(phrases) && phrases[k] != "" {
		return phrases[k]
	}
	return "changed"
}

func (english) adminHistoryDid(e app.Entry) string {
	switch {
	case e.Kind == admin.KindBlogStanding && e.New == blog.StandingHidden.String():
		return "hid the blog"
	case e.Kind == admin.KindBlogStanding && e.New == blog.StandingSuspended.String():
		return "suspended the blog"
	case e.Kind == admin.KindBlogStanding:
		return "made the blog normal again"
	case e.Kind == admin.KindMessageSent && e.Target.Name != "":
		return "sent a message to the account"
	case e.Kind == admin.KindMessageSent:
		return "sent a message"
	}
	return adminHistoryPhrase(e.Kind)
}

func (english) adminHistoryTarget(e app.Entry) string {
	switch {
	case e.Kind == admin.KindEveryoneSignedOut, e.Kind == admin.KindMessageSent && e.Target.Name == "":
		return ""
	case e.Target.Kind == app.TargetPage && e.Target.Name == app.PageAbout.String():
		return english{}.adminPageAbout()
	case e.Target.Kind == app.TargetPage && e.Target.Name == app.PagePrivacy.String():
		return english{}.adminPagePrivacy()
	case e.Target.Name != "":
		return e.Target.Name
	case e.Target.PublicID != "":
		return shortID(e.Target.PublicID)
	}
	return ""
}

func (english) adminHistoryDetail(e app.Entry) string {
	detail := ""
	if e.Kind == admin.KindServerDisallowed {
		detail = " off the allowed servers"
	}
	// A page's versions say nothing to the reader of the history.
	if e.Kind == admin.KindSettingChanged || e.Kind == admin.KindRoleChanged {
		detail = ` from "` + e.Old + `" to "` + e.New + `"`
		if e.Old == "" {
			detail = ` to "` + e.New + `"`
		}
	}
	if e.Reason != "" {
		detail += `: "` + e.Reason + `"`
	}
	return detail
}

func (english) adminSettingRefused(name, value string) string {
	const shown = 40
	if r := []rune(value); len(r) > shown {
		value = string(r[:shown]) + "\u2026"
	}
	t, ok := settingTexts(name)
	if !ok {
		t.label = name
	}
	if t.hint != "" {
		return "\u201c" + value + "\u201d is not allowed for " + t.label + ". " + t.hint
	}
	return "\u201c" + value + "\u201d is not one of the choices for " + t.label + "."
}

func (english) problemInvalid() string {
	return "The request is not valid"
}

func (english) problemUnauthenticated() string {
	return "A valid token is needed"
}

func (english) problemForbidden() string {
	return "This token may not do that"
}

func (english) problemCrossSite() string {
	return "Requests from other sites are refused"
}

func (english) problemNotFound() string {
	return "Not found"
}

func (english) problemMethod() string {
	return "Method not allowed"
}

func (english) problemStale() string {
	return "The post has changed since that version"
}

func (english) problemPostsLimit() string {
	return "This blog has as many posts as it may have"
}

func (english) problemPagesLimit() string {
	return "This blog has as many pages as it may have"
}

func (english) problemSuspended() string {
	return "This blog is suspended, so it can't be changed"
}

func (english) problemDraftAlready() string {
	return "The post is a draft already"
}

func (english) problemTooLarge() string {
	return "The request is too large"
}

func (english) problemNotJSON() string {
	return "The body must be JSON"
}

func (english) problemRefused() string {
	return "Some values were refused"
}

func (english) problemTooMany() string {
	return "Too many requests"
}

func (english) problemServer() string {
	return "Something went wrong on the server"
}

func (english) importFilesLink() string        { return "Import files" }
func (english) importTitle(blog string) string { return "Import into \"" + blog + "\"" }
func (english) importFilesLabel() string       { return "Files" }
func (english) importDraftsOnly() string       { return "Each file becomes a draft. Nothing is published." }

func (english) importTimeLimit(seconds int, f plural.Form) string {
	return "Sending the files can take at most " + strconv.Itoa(seconds) + " " + secondsWord(f) + ". If it takes longer, " +
		"nothing is imported. On a slow connection, send fewer files at a time."
}
func (english) importButton() string     { return "Import" }
func (english) importMade() string       { return "made" }
func (english) importRefused() string    { return "refused" }
func (english) importEditDraft() string  { return "Edit draft" }
func (english) importEditPage() string   { return "Edit draft (a page)" }
func (english) importNotText() string    { return "This file is not text." }
func (english) importTooLarge() string   { return "This file is too large." }
func (english) importPostsLimit() string { return "This blog has as many posts as it may have." }

func (english) importPagesLimit() string                   { return "This blog has as many pages as it may have." }
func (english) importNoFile() string                       { return "Choose at least one file." }
func (english) importValueRefused(key, line string) string { return key + ": " + line }

func (english) importFilesHint(most int) string {
	return ".md, .markdown or .txt. Up to " + strconv.Itoa(most) + " files."
}

func (english) importResultTitle(blog string, made, refused int) string {
	return "Import into \"" + blog + "\": " + strconv.Itoa(made) + " made, " + strconv.Itoa(refused) + " refused"
}

func (english) importKeysNotUsed(keys []string) string {
	return "Not used: " + strings.Join(keys, ", ") + "."
}

func (english) importTagsLeftOut(tags []string) string {
	return "Tags left out: " + strings.Join(tags, ", ") + "."
}

func (english) importFrontMatterUnread() string {
	return "Its front matter couldn't be read, so it is part of the text."
}

func (english) importEnding() string { return "Only .md, .markdown and .txt files can be imported." }

func (english) importExtraCopy() string {
	return "This is an export's extra copy of a published or scheduled text. Import the file without " +
		"\".published\" or \".scheduled\" in its name."
}

func (english) importTooMuch(files, mb int) string {
	return "Too many files, or too much at once. Send up to " + strconv.Itoa(files) + " files and " +
		strconv.Itoa(mb) + " MB."
}

func (english) mailAppSubject(site string) string { return "An app was approved on " + site }

func (e english) mailAppBody(t app.TokenInfo, host, base string) string {
	label := "at " + host
	if t.App.Name != "" {
		label = "\"" + t.App.Name + "\" (" + host + ")"
	}
	reach := e.tokenBlogNames(t.Blogs)
	if len(t.Blogs) == 1 {
		reach = "your blog \"" + reach + "\""
	}
	return "The app " + label + " was approved to use " + reach + ". It may: " + e.tokenScopes(t.Scopes) +
		". Its token ends on " + e.adminDate(t.Ends) + ".\n\nIf this wasn't you, revoke it and change your password:\n" + base + "/account/tokens"
}
func (english) consentTitle() string      { return "Approve an app" }
func (english) consentErrorTitle() string { return "This app can't be approved" }
func (english) consentUnnamed() string {
	return "This app doesn't publish its name, so only its address is shown."
}
func (english) consentLoopback() string { return "This app runs on your own computer." }
func (english) consentLegend() string   { return "Allow it to" }
func (english) consentAllow() string    { return "Allow" }
func (english) consentRefuse() string   { return "Refuse" }
func (english) consentIdentity() string {
	return "This app asks only to learn that you own this blog. It can't read or change anything."
}
func (english) consentProfile() string  { return "It also learns the blog's title and address." }
func (english) consentIdentify() string { return "Let it know this is my blog" }
func (english) consentReturn(address string) string {
	return "After this, it will return you to " + address
}

func (english) consentElsewhere(home, host string) string {
	return "This app says its home page is at " + home + ", which is not where the app is. Approve it only if you trust " + host + "."
}

func (english) consentLimit(n int) string {
	return "You have " + strconv.Itoa(n) + " tokens. Revoke one before approving this app."
}

func (english) consentUnknown(names []string) string {
	return "It also asked for these, which this site doesn't give: " + strings.Join(names, ", ") + "."
}

func (english) consentHeading(c app.Consent) string {
	who := `"` + c.App.Name + `"`
	if c.App.Unnamed {
		who = "The app at " + c.App.Host
	}
	if len(c.Blogs) == 1 {
		return who + ` wants to use your blog "` + c.Blogs[0].Name.String() + `"`
	}
	return who + " wants to use one of your blogs"
}

func (english) consentProblem(why app.ConsentFault) string {
	switch why {
	case app.AppFaultMissing:
		return "The app's request doesn't say which app it is, or where to return you."
	case app.AppFaultClientID:
		return "The app's address isn't one this site accepts."
	case app.AppFaultRedirect:
		return "The address the app wants to return you to isn't one it has shown to be its own."
	case app.AppFaultTooLong:
		return "The app's request is too long."
	case app.AppFaultNoBlog:
		return "None of your blogs can be used with apps. A blog can't be when it is private, behind a password, or on a site that only members can read."
	case app.AppFaultSuspended:
		return "This blog is suspended, so no app can be approved for it."
	case app.AppFaultEnded:
		return "This request has ended. Go back to the app and start again."
	default:
		panic("unknown consent fault")
	}
}

func (english) appTokenName(name, host string) string {
	if name == "" {
		return host + ", an app"
	}
	return name + " (" + host + "), an app"
}

func (english) tokenAppsOff() string {
	return "Writing apps are turned off on this site, so this app's token doesn't work now."
}

func (english) cardRead() string        { return "Read post" }
func (english) cardUnavailable() string { return "This post isn't available." }
