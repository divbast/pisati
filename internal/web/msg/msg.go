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
	"errors"
	"fmt"
	"math"
	"time"

	"golang.org/x/text/feature/plural"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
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

// SiteName is the name a site has until its settings give it another.
func SiteName(l Lang) string { return l.text().siteName() }

// PageTitle is a page's title: page, the page's own name, and site, the
// site's name, after it.
func PageTitle(l Lang, page, site string) string { return l.text().pageTitle(page, site) }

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

// EnrolTitle is the name and heading of the page where a session sets up
// how its account signs in.
func EnrolTitle(l Lang) string { return l.text().enrolTitle() }

// EnrolIntro says the enrolment page offers more than one way, and which
// is the simplest.
func EnrolIntro(l Lang) string { return l.text().enrolIntro() }

// EnrolPasskeyButton is the button that creates a passkey.
func EnrolPasskeyButton(l Lang) string { return l.text().enrolPasskeyButton() }

// EnrolPasswordChoice heads the way of a password and an authenticator
// app.
func EnrolPasswordChoice(l Lang) string { return l.text().enrolPasswordChoice() }

// NewPasswordLabel labels the field of a new password.
func NewPasswordLabel(l Lang) string { return l.text().newPasswordLabel() }

// NewPasswordHint says what a new password needs.
func NewPasswordHint(l Lang) string { return l.text().newPasswordHint() }

// NewPasswordAgainLabel labels the field the new password is typed in a
// second time.
func NewPasswordAgainLabel(l Lang) string { return l.text().newPasswordAgainLabel() }

// PasswordsDiffer says the new password was typed differently the second
// time.
func PasswordsDiffer(l Lang) string { return l.text().passwordsDiffer() }

// PasswordTooShort says the new password is too short.
func PasswordTooShort(l Lang) string { return l.text().passwordTooShort() }

// PasswordTooLong says the new password is too long.
func PasswordTooLong(l Lang) string { return l.text().passwordTooLong() }

// PasswordContextWord says the new password holds the username or the
// site's name.
func PasswordContextWord(l Lang) string { return l.text().passwordContextWord() }

// SavePasswordButton is the button that saves a new password.
func SavePasswordButton(l Lang) string { return l.text().savePasswordButton() }

// Strength is how strong a new password is, as the strength meter judges
// it as it is typed: zxcvbn's score, from StrengthVeryWeak, 0, to
// StrengthVeryStrong, 4. The zero Strength is the weakest.
type Strength uint8

// The strengths, weakest first.
const (
	StrengthVeryWeak Strength = iota
	StrengthWeak
	StrengthFair
	StrengthStrong
	StrengthVeryStrong
)

// Strengths returns every Strength, weakest first, in a new slice.
func Strengths() []Strength {
	return []Strength{StrengthVeryWeak, StrengthWeak, StrengthFair, StrengthStrong, StrengthVeryStrong}
}

// PasswordStrength says how strong the new password typed is, s, as the
// line under its field does. A Strength no constant names is a bug, and
// an error.
func PasswordStrength(l Lang, s Strength) (string, error) {
	text, ok := l.text().passwordStrength(s)
	if !ok {
		return "", fmt.Errorf("msg.PasswordStrength was given the strength %d, which is none of zxcvbn's scores, 0 to 4, "+
			"which is a bug in Pisati", s)
	}
	return text, nil
}

// ConfirmWrong says the password or the code given to confirm it is the
// account's own user was wrong, and never which.
func ConfirmWrong(l Lang) string { return l.text().confirmWrong() }

// StepUpAfterRecovery says that the factor a step-up was given was set
// up during a recovery, so that it confirms who its user is only from at,
// and to use a way to sign in the account had before until then.
func StepUpAfterRecovery(l Lang, at time.Time) string {
	return l.text().stepUpAfterRecovery(DateTime(l, at))
}

// ConfirmWithPasskey offers one of the account's passkeys in place of its
// app's code, beside the code field of a form that asks for the current
// credential of an account with an app and a passkey, and no password.
func ConfirmWithPasskey(l Lang) string { return l.text().confirmWithPasskey() }

// TOTPTitle is the name and heading of the page that sets up an
// authenticator app.
func TOTPTitle(l Lang) string { return l.text().totpTitle() }

// TOTPIntro says how to set the authenticator app up.
func TOTPIntro(l Lang) string { return l.text().totpIntro() }

// TOTPKeyLabel names the authenticator app's key, shown as text.
func TOTPKeyLabel(l Lang) string { return l.text().totpKeyLabel() }

// ConfirmButton is the button that sends a code that confirms.
func ConfirmButton(l Lang) string { return l.text().confirmButton() }

// TOTPWrong says the code that was to confirm the authenticator app was
// wrong, and what to check.
func TOTPWrong(l Lang) string { return l.text().totpWrong() }

// RecoveryTitle is the name and heading of the page of the recovery
// codes.
func RecoveryTitle(l Lang) string { return l.text().recoveryTitle() }

// RecoveryIntro says what the recovery codes are for, and to save them.
func RecoveryIntro(l Lang) string { return l.text().recoveryIntro() }

// RecoverySavedLabel labels the box ticked to say the codes are saved.
func RecoverySavedLabel(l Lang) string { return l.text().recoverySavedLabel() }

// RecoverySavedRequired says the box was not ticked.
func RecoverySavedRequired(l Lang) string { return l.text().recoverySavedRequired() }

// FinishButton is the button that finishes setting up how the account
// signs in.
func FinishButton(l Lang) string { return l.text().finishButton() }

// ProveIntro asks for the authenticator app's code, to finish.
func ProveIntro(l Lang) string { return l.text().proveIntro() }

// ProveThenPasskeyIntro asks for the authenticator app's code, and says
// that a passkey comes next.
func ProveThenPasskeyIntro(l Lang) string { return l.text().proveThenPasskeyIntro() }

// RecoverTitle is the name and heading of the page of a session signed
// in with a recovery code.
func RecoverTitle(l Lang) string { return l.text().recoverTitle() }

// RecoverIntro says why that session must set up a new second step.
func RecoverIntro(l Lang) string { return l.text().recoverIntro() }

// ContinueButton is the button that goes on to the next step.
func ContinueButton(l Lang) string { return l.text().continueButton() }

// DeadLinkTitle heads the page of a link that does not work.
func DeadLinkTitle(l Lang) string { return l.text().deadLinkTitle() }

// LinkTitle heads the page of a one-time link that sets up how the
// account named u signs in.
func LinkTitle(l Lang, u account.Username) string { return l.text().linkTitle(u.String()) }

// LinkResetTitle heads the page of a one-time link that resets a
// password.
func LinkResetTitle(l Lang) string { return l.text().linkResetTitle() }

// LinkIntro says a one-time link works once, and what its button does.
func LinkIntro(l Lang) string { return l.text().linkIntro() }

// LinkDead says a one-time link does not work any more, why it may not,
// and whom to ask for another.
func LinkDead(l Lang) string { return l.text().linkDead() }

// SetupTitle heads the setup page, where the site's first owner is made.
func SetupTitle(l Lang) string { return l.text().setupTitle() }

// SetupIntro says what the setup page asks for.
func SetupIntro(l Lang) string { return l.text().setupIntro() }

// SetupTokenLabel labels the setup token's field.
func SetupTokenLabel(l Lang) string { return l.text().setupTokenLabel() }

// SetupWrongToken says the setup token typed is not the site's.
func SetupWrongToken(l Lang) string { return l.text().setupWrongToken() }

// SetupDone says the site has an owner already, to a setup that came
// after it.
func SetupDone(l Lang) string { return l.text().setupDone() }

// NotSetUpTitle heads the page every page of a site not set up answers
// with.
func NotSetUpTitle(l Lang) string { return l.text().notSetUpTitle() }

// NotSetUpBody says why the site is not set up, and to come back later.
func NotSetUpBody(l Lang) string { return l.text().notSetUpBody() }

// UsernameHint says what a new username may hold, under its field.
func UsernameHint(l Lang) string { return l.text().usernameHint() }

// UsernameReserved says the username typed is one no account may have.
func UsernameReserved(l Lang) string { return l.text().usernameReserved() }

// WaitingTitle heads the page that says an application waits for an
// admin.
func WaitingTitle(l Lang) string { return l.text().waitingTitle() }

// WaitingBody says what happens to the application next.
func WaitingBody(l Lang) string { return l.text().waitingBody() }

// SignUpLink is the sign-in page's link to the sign-up page, while anyone
// may sign up or apply.
func SignUpLink(l Lang) string { return l.text().signUpLink() }

// SignupTitle is the sign-up page's name and heading.
func SignupTitle(l Lang) string { return l.text().signupTitle() }

// SignupClosed says the site takes no new accounts but by invite.
func SignupClosed(l Lang) string { return l.text().signupClosed() }

// SignupApprovalIntro says an admin looks at each application, and asks
// for the note.
func SignupApprovalIntro(l Lang) string { return l.text().signupApprovalIntro() }

// NoteLabel names the application's note.
func NoteLabel(l Lang) string { return l.text().noteLabel() }

// NoteHint says how long the note may be.
func NoteHint(l Lang) string { return l.text().noteHint() }

// ApplyButton is the button that sends an application.
func ApplyButton(l Lang) string { return l.text().applyButton() }

// InviteTitle is an invite's page's name and heading.
func InviteTitle(l Lang) string { return l.text().inviteTitle() }

// InviteIntro says what an invite's page asks for.
func InviteIntro(l Lang) string { return l.text().inviteIntro() }

// InviteDead says an invite no longer works, and why it may not.
func InviteDead(l Lang) string { return l.text().inviteDead() }

// InvitesTitle is the invites page's name and heading.
func InvitesTitle(l Lang) string { return l.text().invitesTitle() }

// MakeInviteButton is the button that makes an invite.
func MakeInviteButton(l Lang) string { return l.text().makeInviteButton() }

// ExpiresLabel names how long a new invite works.
func ExpiresLabel(l Lang) string { return l.text().expiresLabel() }

// Expiry1Day is the shortest a new invite may work: a day.
func Expiry1Day(l Lang) string { return l.text().expiry1Day() }

// Expiry7Days is how long a new invite works unless its maker chooses
// otherwise: 7 days.
func Expiry7Days(l Lang) string { return l.text().expiry7Days() }

// Expiry30Days is the longest a new invite may work: 30 days.
func Expiry30Days(l Lang) string { return l.text().expiry30Days() }

// UsesLabel names how many accounts a new invite may make.
func UsesLabel(l Lang) string { return l.text().usesLabel() }

// InviteLinkShownOnce says to copy a new invite's link now.
func InviteLinkShownOnce(l Lang) string { return l.text().inviteLinkShownOnce() }

// InvitesFull says that an account has n invites that still work, the
// most it may have, and what makes room for another.
func InvitesFull(l Lang, n int) string { return l.text().invitesFull(n) }

// InviteMade says how many accounts an invite has made, n, in the plural
// form n takes.
func InviteMade(l Lang, n int) string { return l.text().inviteMade(n, l.form(n)) }

// InviteExpires says when an invite stops working, at.
func InviteExpires(l Lang, at time.Time) string { return l.text().inviteExpires(DateTime(l, at)) }

// InviteEnded says an invite no longer works.
func InviteEnded(l Lang) string { return l.text().inviteEnded() }

// WithdrawButton is the button that withdraws an invite.
func WithdrawButton(l Lang) string { return l.text().withdrawButton() }

// TOTPQRLabel names the QR code that holds the authenticator app's key,
// for a screen reader.
func TOTPQRLabel(l Lang) string { return l.text().totpQRLabel() }

// SignOutButton is the button that signs the visitor out.
func SignOutButton(l Lang) string { return l.text().signOutButton() }

// DateTime is a moment as pages show it: its day, month and year, and its
// hours and minutes in UTC, as in 26 November 2026, 14:05 UTC, whatever
// time zone t is in.
func DateTime(l Lang, t time.Time) string { return l.text().dateTime(t) }

// WritingHeading names the account's writing preferences.
func WritingHeading(l Lang) string { return l.text().writingHeading() }

// EditorLegend names the editor choices.
func EditorLegend(l Lang) string { return l.text().editorLegend() }

// EditorPadLabel describes the plain editor.
func EditorPadLabel(l Lang) string { return l.text().editorPadLabel() }

// EditorRichLabel describes the rich editor.
func EditorRichLabel(l Lang) string { return l.text().editorRichLabel() }

// EditorHelp explains how the editors share posts.
func EditorHelp(l Lang) string { return l.text().editorHelp() }

// OpenRich labels the switch to the rich editor.
func OpenRich(l Lang) string { return l.text().openRich() }

// OpenPad labels the switch to the plain editor.
func OpenPad(l Lang) string { return l.text().openPad() }

// RichCodeFont explains why Code posts open in the pad.
func RichCodeFont(l Lang) string { return l.text().richCodeFont() }

// RichSaveRefused explains how to save when the earlier copy cannot be kept.
func RichSaveRefused(l Lang) string { return l.text().richSaveRefused() }

// RichDifferent explains why the original Markdown opened in the plain editor.
func RichDifferent(l Lang) string { return l.text().richDifferent() }

// RichFailed explains how to retry opening the editor.
func RichFailed(l Lang) string { return l.text().richFailed() }

// RichHint describes how to leave the text with the keyboard.
func RichHint(l Lang) string { return l.text().richHint() }

// RichFiles explains how to insert an image in place of a dropped file.
func RichFiles(l Lang) string { return l.text().richFiles() }

// RichReadBack warns that the saved Markdown reads back as other formatting than the editor shows.
func RichReadBack(l Lang) string { return l.text().richReadBack() }

// RichSwitchRefused refuses a switch of editor that would lose settings not yet saved.
func RichSwitchRefused(l Lang) string { return l.text().richSwitchRefused() }

// RichTyped says why the plain editor stayed when the writer typed while the post was opening.
func RichTyped(l Lang) string { return l.text().richTyped() }

// RichOneLine refuses a line break in a formula inside the text.
func RichOneLine(l Lang) string { return l.text().richOneLine() }

// RichCodeStale marks a code block whose colours are older than its text.
func RichCodeStale(l Lang) string { return l.text().richCodeStale() }

// RichStopped says that the rich editor can no longer write the post's text.
func RichStopped(l Lang) string { return l.text().richStopped() }

// RichFormatting names the toolbar.
func RichFormatting(l Lang) string { return l.text().richFormatting() }

// RichBold labels the bold control.
func RichBold(l Lang) string { return l.text().richBold() }

// RichItalic labels the italic control.
func RichItalic(l Lang) string { return l.text().richItalic() }

// RichStrike labels the strike control.
func RichStrike(l Lang) string { return l.text().richStrike() }

// RichHeading names the heading menu.
func RichHeading(l Lang) string { return l.text().richHeading() }

// RichHeadingOne labels the heading one control.
func RichHeadingOne(l Lang) string { return l.text().richHeadingOne() }

// RichHeadingTwo labels the heading two control.
func RichHeadingTwo(l Lang) string { return l.text().richHeadingTwo() }

// RichHeadingThree labels the heading three control.
func RichHeadingThree(l Lang) string { return l.text().richHeadingThree() }

// RichHeadingFour labels the heading four control.
func RichHeadingFour(l Lang) string { return l.text().richHeadingFour() }

// RichHeadingFive labels the heading five control.
func RichHeadingFive(l Lang) string { return l.text().richHeadingFive() }

// RichHeadingSix labels the heading six control.
func RichHeadingSix(l Lang) string { return l.text().richHeadingSix() }

// RichBulletList labels the bullet list control.
func RichBulletList(l Lang) string { return l.text().richBulletList() }

// RichOrderedList labels the ordered list control.
func RichOrderedList(l Lang) string { return l.text().richOrderedList() }

// RichTaskList labels the task list control.
func RichTaskList(l Lang) string { return l.text().richTaskList() }

// RichQuote labels the quote control.
func RichQuote(l Lang) string { return l.text().richQuote() }

// RichCode labels the code control.
func RichCode(l Lang) string { return l.text().richCode() }

// RichMaths labels the maths control.
func RichMaths(l Lang) string { return l.text().richMaths() }

// RichLink labels the link control.
func RichLink(l Lang) string { return l.text().richLink() }

// RichImage labels the image control.
func RichImage(l Lang) string { return l.text().richImage() }

// RichTable labels the table control.
func RichTable(l Lang) string { return l.text().richTable() }

// RichFootnote labels the footnote control.
func RichFootnote(l Lang) string { return l.text().richFootnote() }

// RichRule labels the rule control.
func RichRule(l Lang) string { return l.text().richRule() }

// RichMore names the menu of additional blocks.
func RichMore(l Lang) string { return l.text().richMore() }

// RichUndo labels the undo control.
func RichUndo(l Lang) string { return l.text().richUndo() }

// RichRedo labels the redo control.
func RichRedo(l Lang) string { return l.text().richRedo() }

// RichCodeBlock labels the code block control.
func RichCodeBlock(l Lang) string { return l.text().richCodeBlock() }

// RichMathsBlock labels the maths block control.
func RichMathsBlock(l Lang) string { return l.text().richMathsBlock() }

// RichHTMLBlock labels the HTML block control.
func RichHTMLBlock(l Lang) string { return l.text().richHTMLBlock() }

// RichMoreLine labels the read-more line control.
func RichMoreLine(l Lang) string { return l.text().richMoreLine() }

// RichNoSignature labels the no signature control.
func RichNoSignature(l Lang) string { return l.text().richNoSignature() }

// RichEmailSignUp labels the email sign-up control.
func RichEmailSignUp(l Lang) string { return l.text().richEmailSignUp() }

// RichAddress labels the destination of a link.
func RichAddress(l Lang) string { return l.text().richAddress() }

// RichTitle labels the optional title of a link or image.
func RichTitle(l Lang) string { return l.text().richTitle() }

// RichRemove labels the button that removes a link.
func RichRemove(l Lang) string { return l.text().richRemove() }

// RichCancel labels the cancel control.
func RichCancel(l Lang) string { return l.text().richCancel() }

// RichImageAddress labels the HTTPS address of an image.
func RichImageAddress(l Lang) string { return l.text().richImageAddress() }

// RichLinkProblem describes the addresses allowed for links.
func RichLinkProblem(l Lang) string { return l.text().richLinkProblem() }

// RichImageProblem explains how to correct an image address.
func RichImageProblem(l Lang) string { return l.text().richImageProblem() }

// RichDescription labels an image's alternative text.
func RichDescription(l Lang) string { return l.text().richDescription() }

// RichInsert labels the insert control.
func RichInsert(l Lang) string { return l.text().richInsert() }

// RichColumns labels the column count for a new table.
func RichColumns(l Lang) string { return l.text().richColumns() }

// RichRows labels the row count for a new table.
func RichRows(l Lang) string { return l.text().richRows() }

// RichAddRow labels the add row control.
func RichAddRow(l Lang) string { return l.text().richAddRow() }

// RichAddColumn labels the add column control.
func RichAddColumn(l Lang) string { return l.text().richAddColumn() }

// RichDeleteRow labels the delete row control.
func RichDeleteRow(l Lang) string { return l.text().richDeleteRow() }

// RichDeleteColumn labels the delete column control.
func RichDeleteColumn(l Lang) string { return l.text().richDeleteColumn() }

// RichAlign names the column alignment controls.
func RichAlign(l Lang) string { return l.text().richAlign() }

// RichLeft labels the left control.
func RichLeft(l Lang) string { return l.text().richLeft() }

// RichCentre labels the centre control.
func RichCentre(l Lang) string { return l.text().richCentre() }

// RichRight labels the right control.
func RichRight(l Lang) string { return l.text().richRight() }

// RichNone labels the option to clear column alignment.
func RichNone(l Lang) string { return l.text().richNone() }

// RichDeleteTable labels the delete table control.
func RichDeleteTable(l Lang) string { return l.text().richDeleteTable() }

// RichTeX labels a formula's source.
func RichTeX(l Lang) string { return l.text().richTeX() }

// RichOwnLine labels the option to display a formula on its own line.
func RichOwnLine(l Lang) string { return l.text().richOwnLine() }

// RichStale marks a formula drawing that needs refreshing.
func RichStale(l Lang) string { return l.text().richStale() }

// RichPlain explains that a formula cannot be drawn.
func RichPlain(l Lang) string { return l.text().richPlain() }

// RichNotOne explains how to enter a single expression.
func RichNotOne(l Lang) string { return l.text().richNotOne() }

// RichInTable explains how to write a vertical bar in a table formula.
func RichInTable(l Lang) string { return l.text().richInTable() }

// RichMathsSelection says why the maths button did nothing with the
// selection.
func RichMathsSelection(l Lang) string { return l.text().richMathsSelection() }

// RichMathsOff explains why a blog has no maths button available.
func RichMathsOff(l Lang) string { return l.text().richMathsOff() }

// RichLanguage labels the language of a code block.
func RichLanguage(l Lang) string { return l.text().richLanguage() }

// RichHTML identifies HTML shown as source.
func RichHTML(l Lang) string { return l.text().richHTML() }

// RichKept identifies Markdown kept as written.
func RichKept(l Lang) string { return l.text().richKept() }

// RichFootnoteLabel names a footnote with a placeholder for its label.
func RichFootnoteLabel(l Lang) string { return l.text().richFootnoteLabel() }

// RichFootnoteUnused describes a footnote without a matching mark.
func RichFootnoteUnused(l Lang) string { return l.text().richFootnoteUnused() }

// RichFootnoteMissing describes a mark without a matching footnote.
func RichFootnoteMissing(l Lang) string { return l.text().richFootnoteMissing() }

// RichMarkerMore explains where the excerpt ends.
func RichMarkerMore(l Lang) string { return l.text().richMarkerMore() }

// EditorSaved confirms the editor preference was saved.
func EditorSaved(l Lang) string { return l.text().editorSaved() }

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

// ConfirmTitle is the name and heading of the page where a signed-in
// visitor confirms it is them before a sensitive change.
func ConfirmTitle(l Lang) string { return l.text().confirmTitle() }

// ConfirmIntro says why that page asks the visitor to sign in again.
func ConfirmIntro(l Lang) string { return l.text().confirmIntro() }

// PasswordHeading heads the password's part of the sign-in and security
// page.
func PasswordHeading(l Lang) string { return l.text().passwordHeading() }

// NoPassword says the account has no password.
func NoPassword(l Lang) string { return l.text().noPassword() }

// ChangePasswordButton is the button that changes the password.
func ChangePasswordButton(l Lang) string { return l.text().changePasswordButton() }

// RemovePasswordButton is the button that removes the password.
func RemovePasswordButton(l Lang) string { return l.text().removePasswordButton() }

// TOTPHeading heads the authenticator app's part of the page.
func TOTPHeading(l Lang) string { return l.text().totpHeading() }

// TOTPOn says the account has an authenticator app.
func TOTPOn(l Lang) string { return l.text().totpOn() }

// TOTPOff says the account has no authenticator app.
func TOTPOff(l Lang) string { return l.text().totpOff() }

// SetUpButton is the button that sets an authenticator app up.
func SetUpButton(l Lang) string { return l.text().setUpButton() }

// RemoveButton is the button that removes a sign-in method.
func RemoveButton(l Lang) string { return l.text().removeButton() }

// PasskeyFailed says a passkey ceremony did not sign in, or did not do
// what it was for, and offers the other ways.
func PasskeyFailed(l Lang) string { return l.text().passkeyFailed() }

// PasskeyUnsupported says the browser cannot run a passkey ceremony.
func PasskeyUnsupported(l Lang) string { return l.text().passkeyUnsupported() }

// PasswordSignInHeading heads the sign-in page's username and password,
// below its passkey.
func PasswordSignInHeading(l Lang) string { return l.text().passwordSignInHeading() }

// PasskeysHeading heads the sign-in and security page's passkeys.
func PasskeysHeading(l Lang) string { return l.text().passkeysHeading() }

// PasskeyAdded says when a passkey was added, at, as DateTime shows it.
func PasskeyAdded(l Lang, at time.Time) string { return l.text().passkeyAdded(DateTime(l, at)) }

// PasskeyLastUsed says when a passkey was last used, at, as DateTime
// shows it.
func PasskeyLastUsed(l Lang, at time.Time) string { return l.text().passkeyLastUsed(DateTime(l, at)) }

// PasskeyNeverUsed says a passkey has not been used yet.
func PasskeyNeverUsed(l Lang) string { return l.text().passkeyNeverUsed() }

// NameLabel labels a passkey's name field.
func NameLabel(l Lang) string { return l.text().nameLabel() }

// RenameButton is the button that renames a passkey.
func RenameButton(l Lang) string { return l.text().renameButton() }

// AddPasskeyButton is the button that adds a passkey, and the page that
// runs its ceremony's name and heading.
func AddPasskeyButton(l Lang) string { return l.text().addPasskeyButton() }

// SecondPasskeyPrompt asks an account whose one strong way to sign in is
// a single passkey to add another.
func SecondPasskeyPrompt(l Lang) string { return l.text().secondPasskeyPrompt() }

// LastMethodCannotGo says a sign-in method is the account's only way to
// sign in, so it is not removed.
func LastMethodCannotGo(l Lang) string { return l.text().lastMethodCannotGo() }

// RemoveRefused says a sign-in method is not removed, as the account
// would no longer meet the site's sign-in rules without it.
func RemoveRefused(l Lang) string { return l.text().removeRefused() }

// RecoveryHeading heads the recovery codes' part of the page.
func RecoveryHeading(l Lang) string { return l.text().recoveryHeading() }

// RecoveryLeft says how many recovery codes are left, n, in the plural
// form n takes in l.
func RecoveryLeft(l Lang, n int) string { return l.text().recoveryLeft(n, l.form(n)) }

// NewCodesButton is the button that makes a new set of recovery codes.
func NewCodesButton(l Lang) string { return l.text().newCodesButton() }

// NewCodesWarning says that a new set cancels the old one.
func NewCodesWarning(l Lang) string { return l.text().newCodesWarning() }

// RecoveryLow asks for a new set when few recovery codes are left.
func RecoveryLow(l Lang) string { return l.text().recoveryLow() }

// SignOutOthersButton is the button that signs out every other session of
// the account.
func SignOutOthersButton(l Lang) string { return l.text().signOutOthersButton() }

// SignOutOthersOffer offers, once the account's sign-in methods changed,
// to sign out everywhere else.
func SignOutOthersOffer(l Lang) string { return l.text().signOutOthersOffer() }

// LogHeading heads the security page's log of what happened to the
// account.
func LogHeading(l Lang) string { return l.text().logHeading() }

// ProviderSignInButton is the button that signs in with the OIDC
// provider name, and the link on the page that sends the browser there.
func ProviderSignInButton(l Lang, name string) string { return l.text().providerSignInButton(name) }

// ProviderLinked says the account is linked to the OIDC provider name.
func ProviderLinked(l Lang, name string) string { return l.text().providerLinked(name) }

// LinkButton is the button that links the OIDC provider's account.
func LinkButton(l Lang) string { return l.text().linkButton() }

// UnlinkButton is the button that unlinks it.
func UnlinkButton(l Lang) string { return l.text().unlinkButton() }

// ChooseUsernameTitle heads the page where a first sign-in with the OIDC
// provider chooses a username.
func ChooseUsernameTitle(l Lang) string { return l.text().chooseUsernameTitle() }

// ChooseUsernameIntro says why the OIDC provider name's account needs a
// username chosen.
func ChooseUsernameIntro(l Lang, name string) string { return l.text().chooseUsernameIntro(name) }

// ProviderFailed says a sign-in with the OIDC provider name did not work.
func ProviderFailed(l Lang, name string) string { return l.text().providerFailed(name) }

// ProviderUnreachable says the OIDC provider name cannot be reached.
func ProviderUnreachable(l Lang, name string) string { return l.text().providerUnreachable(name) }

// ProviderInUse says the OIDC provider name's account is linked to
// another account of the site.
func ProviderInUse(l Lang, name string) string { return l.text().providerInUse(name) }

// EventSignedIn tells of a sign-in with the method m; provider is the name
// of the OIDC provider, which a provider's methods name. It is "" for a
// method that is no sign-in, which the log never holds.
func EventSignedIn(l Lang, m auth.Method, provider string) string {
	return l.text().eventSignedIn(m, provider)
}

// EventMethodAdded tells of the factor f set up; "" for no factor.
func EventMethodAdded(l Lang, f auth.Factor) string { return l.text().eventMethodAdded(f) }

// EventMethodRemoved tells of the factor f removed; "" for no factor.
func EventMethodRemoved(l Lang, f auth.Factor) string { return l.text().eventMethodRemoved(f) }

// EventProviderLinked tells of an account of the OIDC provider name linked.
func EventProviderLinked(l Lang, name string) string { return l.text().eventProviderLinked(name) }

// EventProviderUnlinked tells of an account of the OIDC provider name
// unlinked.
func EventProviderUnlinked(l Lang, name string) string { return l.text().eventProviderUnlinked(name) }

// EventPasswordChanged tells of the password replaced by another.
func EventPasswordChanged(l Lang) string { return l.text().eventPasswordChanged() }

// EventCodesMade tells of a new set of recovery codes.
func EventCodesMade(l Lang) string { return l.text().eventCodesMade() }

// EventCodeUsed tells of a sign-in with a recovery code.
func EventCodeUsed(l Lang) string { return l.text().eventCodeUsed() }

// EventRecovered tells of a new second factor set up after a recovery.
func EventRecovered(l Lang) string { return l.text().eventRecovered() }

// EventSessionRevoked tells of one session signed out.
func EventSessionRevoked(l Lang) string { return l.text().eventSessionRevoked() }

// EventOthersRevoked tells of every other session signed out.
func EventOthersRevoked(l Lang) string { return l.text().eventOthersRevoked() }

// EventSignedOutEverywhere tells of every session signed out.
func EventSignedOutEverywhere(l Lang) string { return l.text().eventSignedOutEverywhere() }

// EventExported tells of the account's data exported.
func EventExported(l Lang) string { return l.text().eventExported() }

// EventRoleChanged tells of the role r given; "" for no role.
func EventRoleChanged(l Lang, r account.Role) string { return l.text().eventRoleChanged(r) }

// EventDisabled tells of the account turned off.
func EventDisabled(l Lang) string { return l.text().eventDisabled() }

// EventEnabled tells of the account turned on again.
func EventEnabled(l Lang) string { return l.text().eventEnabled() }

// EventReset tells of the operator's reset of kind k; "" for no kind.
func EventReset(l Lang, k app.ResetKind) string { return l.text().eventReset(k) }

// EventBecameOwner tells of the account made the site's owner.
func EventBecameOwner(l Lang) string { return l.text().eventBecameOwner() }

// EventGaveOwnership tells of the site's ownership moved to another
// account.
func EventGaveOwnership(l Lang) string { return l.text().eventGaveOwnership() }

// EventApproved tells of the account's application approved.
func EventApproved(l Lang) string { return l.text().eventApproved() }

// EventShareMade tells of a share link made for one of the account's
// drafts.
func EventShareMade(l Lang) string { return l.text().eventShareMade() }

// EventShareWithdrawn tells of a share link withdrawn.
func EventShareWithdrawn(l Lang) string { return l.text().eventShareWithdrawn() }

// EventCreated tells of the account made.
func EventCreated(l Lang) string { return l.text().eventCreated() }

// ByYou says the account itself did what an event tells of.
func ByYou(l Lang) string { return l.text().byYou() }

// ByOperator says the site's operator did what an event tells of, with
// the command line.
func ByOperator(l Lang) string { return l.text().byOperator() }

// ByAdmin says an admin of the site did what an event tells of, in the
// admin panel.
func ByAdmin(l Lang) string { return l.text().byAdmin() }

// DismissButton is the button that stops a notice showing in this
// session.
func DismissButton(l Lang) string { return l.text().dismissButton() }

// ExportLink is the security page's link to the page that exports the
// account's data.
func ExportLink(l Lang) string { return l.text().exportLink() }

// DeleteLink is the security page's link to the page that deletes the
// account.
func DeleteLink(l Lang) string { return l.text().deleteLink() }

// ExportTitle is the export page's name and heading.
func ExportTitle(l Lang) string { return l.text().exportTitle() }

// ExportIntro says what the export holds, and what it never holds.
func ExportIntro(l Lang) string { return l.text().exportIntro() }

// DownloadButton is the export page's button, which downloads the export.
func DownloadButton(l Lang) string { return l.text().downloadButton() }

// ExportReadme is the README.md of the export: what its files hold.
func ExportReadme(l Lang) string { return l.text().exportReadme() }

// DeleteTitle is the delete page's name and heading.
func DeleteTitle(l Lang) string { return l.text().deleteTitle() }

// DeleteIntro says what deleting the account does, and that it cannot be
// undone.
func DeleteIntro(l Lang) string { return l.text().deleteIntro() }

// DeleteExportFirst is the delete page's link to the export page, which
// it offers before its form.
func DeleteExportFirst(l Lang) string { return l.text().deleteExportFirst() }

// DeleteConfirmLabel labels the field the account's username is typed in,
// to confirm the deletion.
func DeleteConfirmLabel(l Lang) string { return l.text().deleteConfirmLabel() }

// DeleteButton is the delete page's button, which deletes the account.
func DeleteButton(l Lang) string { return l.text().deleteButton() }

// DeleteMismatch says the name typed is not the account's username.
func DeleteMismatch(l Lang) string { return l.text().deleteMismatch() }

// DeleteOwner says the site's owner cannot delete their account until
// ownership moves to another account.
func DeleteOwner(l Lang) string { return l.text().deleteOwner() }

// DeletedTitle is the name and heading of the page a deletion answers
// with.
func DeletedTitle(l Lang) string { return l.text().deletedTitle() }

// DeletedBody says everything in the account is gone.
func DeletedBody(l Lang) string { return l.text().deletedBody() }

// PreviewDraft is the bar above the writer's preview of a post its readers
// do not see.
func PreviewDraft(l Lang) string { return l.text().previewDraft() }

// PreviewChanges is the bar above the writer's preview of a published
// post's working copy.
func PreviewChanges(l Lang) string { return l.text().previewChanges() }

// PreviewShared is the bar above a draft shown through its share link.
func PreviewShared(l Lang) string { return l.text().previewShared() }

// BackToEditing is the preview bar's link back to the post's pad.
func BackToEditing(l Lang) string { return l.text().backToEditing() }

// MathsFailed says how many maths expressions of a post, n, could not be
// drawn, in the plural form n takes, and that they are shown as TeX.
func MathsFailed(l Lang, n int) string { return l.text().mathsFailed(n, l.form(n)) }

// ShareDeadBody tells the visitor of a share link that does not work to
// ask for a new one.
func ShareDeadBody(l Lang) string { return l.text().shareDeadBody() }

// Untitled stands for the title of a post or page that has none.
func Untitled(l Lang) string { return l.text().untitled() }

// BlogsLink is the account page's link to the list of the account's blogs.
func BlogsLink(l Lang) string { return l.text().blogsLink() }

// BlogsTitle is the name and heading of the list of the account's blogs.
func BlogsTitle(l Lang) string { return l.text().blogsTitle() }

// NoBlogs says the account has no blog.
func NoBlogs(l Lang) string { return l.text().noBlogs() }

// NewBlogHeading heads the form that makes a blog.
func NewBlogHeading(l Lang) string { return l.text().newBlogHeading() }

// BlogNameLabel labels the field a new blog's name is typed in.
func BlogNameLabel(l Lang) string { return l.text().blogNameLabel() }

// BlogNameFixed says a blog's name is part of its address, and stays.
func BlogNameFixed(l Lang) string { return l.text().blogNameFixed() }

// BlogNameTaken says the name typed for a new blog is taken.
func BlogNameTaken(l Lang) string { return l.text().blogNameTaken() }

// BlogNameReserved says the name typed for a new blog is reserved.
func BlogNameReserved(l Lang) string { return l.text().blogNameReserved() }

// MakeBlogButton is the button that makes a blog.
func MakeBlogButton(l Lang) string { return l.text().makeBlogButton() }

// SettingsLink is a blog's link to its settings page.
func SettingsLink(l Lang) string { return l.text().settingsLink() }

// PostsLink is a blog's link to the list of its posts.
func PostsLink(l Lang) string { return l.text().postsLink() }

// BlogTitleLabel labels a blog's title field.
func BlogTitleLabel(l Lang) string { return l.text().blogTitleLabel() }

// BlogTitleLength says how long a blog's title may be: its hint, and its
// refusal.
func BlogTitleLength(l Lang) string { return l.text().blogTitleLength() }

// BlogTitleForm says a blog's title must be one line of plain text.
func BlogTitleForm(l Lang) string { return l.text().blogTitleForm() }

// BlogDescriptionLabel labels a blog's description field.
func BlogDescriptionLabel(l Lang) string { return l.text().blogDescriptionLabel() }

// BlogDescriptionHint says what a blog's description is, and that Markdown
// works in it.
func BlogDescriptionHint(l Lang) string { return l.text().blogDescriptionHint() }

// DescriptionTooLong says a blog's description is too long.
func DescriptionTooLong(l Lang) string { return l.text().descriptionTooLong() }

// VisibilityLabel names the choice of who can read a blog.
func VisibilityLabel(l Lang) string { return l.text().visibilityLabel() }

// VisibilityPublic is the choice of a public blog.
func VisibilityPublic(l Lang) string { return l.text().visibilityPublic() }

// VisibilityUnlisted is the choice of an unlisted blog.
func VisibilityUnlisted(l Lang) string { return l.text().visibilityUnlisted() }

// VisibilityPrivate is the choice of a private blog.
func VisibilityPrivate(l Lang) string { return l.text().visibilityPrivate() }

// VisibilityPassword is the choice of a blog its readers type a password
// for.
func VisibilityPassword(l Lang) string { return l.text().visibilityPassword() }

// FeedContentLabel names the choice of what a blog's feeds hold of each
// post.
func FeedContentLabel(l Lang) string { return l.text().feedContentLabel() }

// FeedContentFull is the choice of feeds that hold each post whole.
func FeedContentFull(l Lang) string { return l.text().feedContentFull() }

// FeedContentExcerpt is the choice of feeds that hold each post up to
// its "Read more" mark.
func FeedContentExcerpt(l Lang) string { return l.text().feedContentExcerpt() }

// FeedContentHint says a post with no "Read more" mark is sent whole.
func FeedContentHint(l Lang) string { return l.text().feedContentHint() }

// BlogPasswordLabel labels the field of the password a blog's readers
// type.
func BlogPasswordLabel(l Lang) string { return l.text().blogPasswordLabel() }

// BlogPasswordHint says how long a blog's password must be, and whom to
// give it.
func BlogPasswordHint(l Lang) string { return l.text().blogPasswordHint() }

// BlogPasswordKept says an empty password field keeps the blog's password.
func BlogPasswordKept(l Lang) string { return l.text().blogPasswordKept() }

// BlogPasswordRequired says a blog that asks for a password needs one.
func BlogPasswordRequired(l Lang) string { return l.text().blogPasswordRequired() }

// FormatLabel names the choice of a blog's layout.
func FormatLabel(l Lang) string { return l.text().formatLabel() }

// FormatBlog is the blog layout.
func FormatBlog(l Lang) string { return l.text().formatBlog() }

// FormatNovel is the novel layout.
func FormatNovel(l Lang) string { return l.text().formatNovel() }

// FormatNotebook is the notebook layout.
func FormatNotebook(l Lang) string { return l.text().formatNotebook() }

// PostLanguageLabel labels the field of the language a blog's new posts
// are in.
func PostLanguageLabel(l Lang) string { return l.text().postLanguageLabel() }

// LanguageHint says what a language tag looks like.
func LanguageHint(l Lang) string { return l.text().languageHint() }

// LanguageMalformed says the language typed is not a language tag.
func LanguageMalformed(l Lang) string { return l.text().languageMalformed() }

// DirectionLabel names the choice of a blog's writing direction.
func DirectionLabel(l Lang) string { return l.text().directionLabel() }

// DirAuto is the automatic writing direction.
func DirAuto(l Lang) string { return l.text().dirAuto() }

// DirLTR is the left-to-right writing direction.
func DirLTR(l Lang) string { return l.text().dirLTR() }

// DirRTL is the right-to-left writing direction.
func DirRTL(l Lang) string { return l.text().dirRTL() }

// TimeZoneLabel labels a blog's time zone field.
func TimeZoneLabel(l Lang) string { return l.text().timeZoneLabel() }

// TimeZoneHint says what a blog's time zone is for, with examples.
func TimeZoneHint(l Lang) string { return l.text().timeZoneHint() }

// TimeZoneUnknown says the time zone typed is not one the site knows.
func TimeZoneUnknown(l Lang) string { return l.text().timeZoneUnknown() }

// MathsLabel labels the box that has a blog draw maths.
func MathsLabel(l Lang) string { return l.text().mathsLabel() }

// MathsHint says how to write a dollar sign while maths is drawn.
func MathsHint(l Lang) string { return l.text().mathsHint() }

// SignatureLabel labels a blog's signature field.
func SignatureLabel(l Lang) string { return l.text().signatureLabel() }

// SignatureHint says where a blog's signature is shown, and how a post
// leaves it out.
func SignatureHint(l Lang) string { return l.text().signatureHint() }

// SignatureTooLong says a blog's signature is too long.
func SignatureTooLong(l Lang) string { return l.text().signatureTooLong() }

// LookHeading heads the settings of how a blog looks.
func LookHeading(l Lang) string { return l.text().lookHeading() }

// AccentLabel labels the field of a blog's accent hue.
func AccentLabel(l Lang) string { return l.text().accentLabel() }

// AccentHint says what a blog's accent hue is.
func AccentHint(l Lang) string { return l.text().accentHint() }

// AccentOutOfRange says the hue typed is not a whole number from 0 to 359.
func AccentOutOfRange(l Lang) string { return l.text().accentOutOfRange() }

// WidthLabel names the choice of how wide a blog's text runs.
func WidthLabel(l Lang) string { return l.text().widthLabel() }

// WidthNarrow is the narrow text width.
func WidthNarrow(l Lang) string { return l.text().widthNarrow() }

// WidthMedium is the medium text width.
func WidthMedium(l Lang) string { return l.text().widthMedium() }

// WidthWide is the wide text width.
func WidthWide(l Lang) string { return l.text().widthWide() }

// SchemeLabel names the choice of a blog's colours.
func SchemeLabel(l Lang) string { return l.text().schemeLabel() }

// SchemeSystem is the colours of the reader's device.
func SchemeSystem(l Lang) string { return l.text().schemeSystem() }

// SchemeLight is the light colours.
func SchemeLight(l Lang) string { return l.text().schemeLight() }

// SchemeDark is the dark colours.
func SchemeDark(l Lang) string { return l.text().schemeDark() }

// VerificationLabel labels a blog's verification link field.
func VerificationLabel(l Lang) string { return l.text().verificationLabel() }

// VerificationHint says what a blog's verification link is.
func VerificationHint(l Lang) string { return l.text().verificationHint() }

// VerificationMalformed says the verification link typed is not an https
// address.
func VerificationMalformed(l Lang) string { return l.text().verificationMalformed() }

// SaveSettingsButton is the button that saves a blog's settings.
func SaveSettingsButton(l Lang) string { return l.text().saveSettingsButton() }

// Saved says a blog's settings, or its CSS, are saved.
func Saved(l Lang) string { return l.text().saved() }

// CSSHeading heads a blog's custom CSS.
func CSSHeading(l Lang) string { return l.text().cssHeading() }

// CSSHintSafe says what a blog's CSS styles, and what is taken out of it,
// for a writer of the safe set.
func CSSHintSafe(l Lang) string { return l.text().cssHintSafe() }

// CSSHintRich says what a blog's CSS styles, and what is taken out of it,
// for a trusted writer.
func CSSHintRich(l Lang) string { return l.text().cssHintRich() }

// CSSTooLong says a blog's CSS is too long.
func CSSTooLong(l Lang) string { return l.text().cssTooLong() }

// SaveCSSButton is the button that saves a blog's CSS.
func SaveCSSButton(l Lang) string { return l.text().saveCSSButton() }

// DeleteBlogLink is a blog's link to the page that deletes it.
func DeleteBlogLink(l Lang) string { return l.text().deleteBlogLink() }

// DeleteBlogConfirmLabel labels the field a blog's name is typed in, to
// confirm its deletion.
func DeleteBlogConfirmLabel(l Lang) string { return l.text().deleteBlogConfirmLabel() }

// DeleteBlogButton is the button that deletes a blog.
func DeleteBlogButton(l Lang) string { return l.text().deleteBlogButton() }

// DeleteBlogMismatch says the name typed is not the blog's.
func DeleteBlogMismatch(l Lang) string { return l.text().deleteBlogMismatch() }

// AccountBlogStays says the blog named after the account goes only with
// the account.
func AccountBlogStays(l Lang) string { return l.text().accountBlogStays() }

// NewPostButton is a blog's link to the pad of a new post.
func NewPostButton(l Lang) string { return l.text().newPostButton() }

// DraftsHeading heads a blog's draft posts.
func DraftsHeading(l Lang) string { return l.text().draftsHeading() }

// ScheduledHeading heads a blog's scheduled posts.
func ScheduledHeading(l Lang) string { return l.text().scheduledHeading() }

// PublishedHeading heads a blog's published posts.
func PublishedHeading(l Lang) string { return l.text().publishedHeading() }

// PagesHeading heads a blog's pages.
func PagesHeading(l Lang) string { return l.text().pagesHeading() }

// NothingHere says a list of posts is empty.
func NothingHere(l Lang) string { return l.text().nothingHere() }

// PostHasChanges says a post has changes its readers do not see.
func PostHasChanges(l Lang) string { return l.text().postHasChanges() }

// EditLink is a post's link to its pad.
func EditLink(l Lang) string { return l.text().editLink() }

// PreviewLink is a post's link to its preview.
func PreviewLink(l Lang) string { return l.text().previewLink() }

// DateTimeIn is a moment as pages show a scheduled time: its day, month
// and year, and its hours and minutes, in the time zone t carries, which
// is its blog's, named, as in 26 November 2026, 14:05 (Australia/Sydney).
func DateTimeIn(l Lang, t time.Time) string { return l.text().dateTimeIn(t) }

// BlogPostCount says how many posts a blog has, n, in the plural form n
// takes.
func BlogPostCount(l Lang, n int) string { return l.text().blogPostCount(n, l.form(n)) }

// BlogLimit says the account has n blogs, as many as the site allows, in
// the plural form n takes.
func BlogLimit(l Lang, n int) string { return l.text().blogLimit(n, l.form(n)) }

// BlogSettingsTitle is the name and heading of the settings page of the
// blog titled title.
func BlogSettingsTitle(l Lang, title string) string { return l.text().blogSettingsTitle(title) }

// CSSUnreadable says a blog's CSS can't be read at line, and to fix it.
func CSSUnreadable(l Lang, line int) string { return l.text().cssUnreadable(line) }

// DeleteBlogTitle is the name and heading of the page that deletes the
// blog named name.
func DeleteBlogTitle(l Lang, name string) string { return l.text().deleteBlogTitle(name) }

// DeleteBlogIntro says what deleting a blog with n posts and pages does,
// in the plural form n takes, and that it cannot be undone.
func DeleteBlogIntro(l Lang, n int) string { return l.text().deleteBlogIntro(n, l.form(n)) }

// BlogDeletedTitle is the name and heading of the page a blog's deletion
// answers with, the blog named name.
func BlogDeletedTitle(l Lang, name string) string { return l.text().blogDeletedTitle(name) }

// PostSavedOn says when a post was last saved, date, as DateTime gives it.
func PostSavedOn(l Lang, date string) string { return l.text().postSavedOn(date) }

// PostPublishedOn says when a post was published, date, as DateTime gives
// it.
func PostPublishedOn(l Lang, date string) string { return l.text().postPublishedOn(date) }

// PostScheduledFor says when a post is to be published, date, as
// DateTimeIn gives it.
func PostScheduledFor(l Lang, date string) string { return l.text().postScheduledFor(date) }

// PostOverdue says a scheduled post's time, date, as DateTimeIn gives it,
// passed while the account was turned off, and what to do.
func PostOverdue(l Lang, date string) string { return l.text().postOverdue(date) }

// PadNewTitle is the name and heading of the pad of a new post.
func PadNewTitle(l Lang) string { return l.text().padNewTitle() }

// PadEditTitle is the name and heading of the pad of the post titled
// title.
func PadEditTitle(l Lang, title string) string { return l.text().padEditTitle(title) }

// TitleLabel labels a post's title field.
func TitleLabel(l Lang) string { return l.text().titleLabel() }

// TitleHint says a post's title is optional.
func TitleHint(l Lang) string { return l.text().titleHint() }

// PostTitleTooLong says a post's title is too long, or more than one line.
func PostTitleTooLong(l Lang) string { return l.text().postTitleTooLong() }

// TextLabel labels a post's text.
func TextLabel(l Lang) string { return l.text().textLabel() }

// TextHint says Markdown works in a post's text.
func TextHint(l Lang) string { return l.text().textHint() }

// PostTextTooLong says a post's text is too long.
func PostTextTooLong(l Lang) string { return l.text().postTextTooLong() }

// PostSettingsHeading heads a post's settings on the pad.
func PostSettingsHeading(l Lang) string { return l.text().postSettingsHeading() }

// BlogLabel names the choice of the blog a post is in.
func BlogLabel(l Lang) string { return l.text().blogLabel() }

// KindLabel names the choice of a post's kind.
func KindLabel(l Lang) string { return l.text().kindLabel() }

// KindPost is the choice of a post in the blog's stream.
func KindPost(l Lang) string { return l.text().kindPost() }

// KindPage is the choice of a page in the blog's menu.
func KindPage(l Lang) string { return l.text().kindPage() }

// MenuPlaceLabel labels a page's place in its blog's menu.
func MenuPlaceLabel(l Lang) string { return l.text().menuPlaceLabel() }

// MenuPlaceRange says what a page's place in the menu may be: its hint,
// and its refusal.
func MenuPlaceRange(l Lang) string { return l.text().menuPlaceRange() }

// FontLabel names the choice of a post's font.
func FontLabel(l Lang) string { return l.text().fontLabel() }

// FontSerif is the serif font.
func FontSerif(l Lang) string { return l.text().fontSerif() }

// FontSans is the sans-serif font.
func FontSans(l Lang) string { return l.text().fontSans() }

// FontMono is the monospaced font.
func FontMono(l Lang) string { return l.text().fontMono() }

// FontWrap is the monospaced font whose lines wrap.
func FontWrap(l Lang) string { return l.text().fontWrap() }

// FontCode is the font of a post shown as one block of code.
func FontCode(l Lang) string { return l.text().fontCode() }

// LanguageLabel labels a post's language field.
func LanguageLabel(l Lang) string { return l.text().languageLabel() }

// SlugLabel labels the end of a post's address.
func SlugLabel(l Lang) string { return l.text().slugLabel() }

// SlugHint says the address field is the end of the post's address, after
// base, and that an empty one is made from the title.
func SlugHint(l Lang, base string) string { return l.text().slugHint(base) }

// SlugTaken says another post in the blog uses the address typed.
func SlugTaken(l Lang) string { return l.text().slugTaken() }

// SlugReserved says the blog itself uses the address typed.
func SlugReserved(l Lang) string { return l.text().slugReserved() }

// SlugEmpty says the address typed has no letters or digits.
func SlugEmpty(l Lang) string { return l.text().slugEmpty() }

// DateLabel labels a post's date field.
func DateLabel(l Lang) string { return l.text().dateLabel() }

// DateHint says a post's date is optional, read in the time zone named
// zone, and what a future or past date does.
func DateHint(l Lang, zone string) string { return l.text().dateHint(zone) }

// DateMalformed says the date typed is not a date and time.
func DateMalformed(l Lang) string { return l.text().dateMalformed() }

// TimeSkipped says the time typed does not exist in the time zone named
// zone, as the clocks change then.
func TimeSkipped(l Lang, zone string) string { return l.text().timeSkipped(zone) }

// PagesLimit says a blog can have at most n pages, in the plural form n
// takes.
func PagesLimit(l Lang, n int) string { return l.text().pagesLimit(n, l.form(n)) }

// PostsLimit says a blog can have at most n posts and pages, in the plural
// form n takes.
func PostsLimit(l Lang, n int) string { return l.text().postsLimit(n, l.form(n)) }

// SaveButton is the pad's button that saves.
func SaveButton(l Lang) string { return l.text().saveButton() }

// PreviewButton is the pad's button that saves the working copy and shows
// its preview.
func PreviewButton(l Lang) string { return l.text().previewButton() }

// PublishButton is the pad's button that publishes a post.
func PublishButton(l Lang) string { return l.text().publishButton() }

// ScheduleButton is the pad's button that publishes a post dated in the
// future, which schedules it.
func ScheduleButton(l Lang) string { return l.text().scheduleButton() }

// UpdateButton is the pad's button that publishes a published post's
// changes.
func UpdateButton(l Lang) string { return l.text().updateButton() }

// UnpublishButton is the pad's button that makes a published post a
// draft.
func UnpublishButton(l Lang) string { return l.text().unpublishButton() }

// UnscheduleButton is the pad's button that makes a scheduled post a
// draft.
func UnscheduleButton(l Lang) string { return l.text().unscheduleButton() }

// HistoryLink is the pad's link to the post's history.
func HistoryLink(l Lang) string { return l.text().historyLink() }

// ShareLinkLink is the pad's link to the post's share link.
func ShareLinkLink(l Lang) string { return l.text().shareLinkLink() }

// DeletePostLink is the pad's link to the page that deletes the post.
func DeletePostLink(l Lang) string { return l.text().deletePostLink() }

// SavedAt says when the working copy was last saved, date.
func SavedAt(l Lang, date string) string { return l.text().savedAt(date) }

// Saving says the pad's script is saving the text.
func Saving(l Lang) string { return l.text().saving() }

// KeptOffline says the browser is offline, so the pad's text is kept in
// the browser until it can be sent.
func KeptOffline(l Lang) string { return l.text().keptOffline() }

// OtherTab warns that the post is open in another tab of the same
// browser too.
func OtherTab(l Lang) string { return l.text().otherTab() }

// NewerElsewhere warns that a newer version of the post was saved in
// another tab or on another device.
func NewerElsewhere(l Lang) string { return l.text().newerElsewhere() }

// NotSavedYet says a save of the pad's text failed for a reason other
// than being offline, that the text is kept in the browser, and that
// saving goes on being tried.
func NotSavedYet(l Lang) string { return l.text().notSavedYet() }

// NewPostKept says, on a new post's pad, that this browser kept the text
// of a new post the account had not saved.
func NewPostKept(l Lang) string { return l.text().newPostKept() }

// UseItButton labels the button that puts a kept new post's text in the
// pad.
func UseItButton(l Lang) string { return l.text().useItButton() }

// DiscardItButton labels the button that deletes a kept new post's text.
func DiscardItButton(l Lang) string { return l.text().discardItButton() }

// WordCount says a text has n words, in the plural form n takes.
func WordCount(l Lang, n int) string { return l.text().wordCount(l.text().number(n), l.form(n)) }

// WordCountForms returns WordCount's text for each plural form l has, by
// the form's CLDR name (one, other and the rest), with number in the
// count's place: so a script that counts words in the browser picks the
// form for its count, as Intl.PluralRules names it, and puts the count in.
func WordCountForms(l Lang, number string) map[string]string {
	forms := l.text().pluralForms()
	out := make(map[string]string, len(forms))
	for _, f := range forms {
		out[pluralName(f)] = l.text().wordCount(number, f)
	}
	return out
}

// pluralName returns f's name in CLDR, as Intl.PluralRules gives it.
func pluralName(f plural.Form) string {
	switch f {
	case plural.Zero:
		return "zero"
	case plural.One:
		return "one"
	case plural.Two:
		return "two"
	case plural.Few:
		return "few"
	case plural.Many:
		return "many"
	case plural.Other:
	}
	return "other"
}

// TwoVersionsTitle is the name and heading of the page that shows two
// versions of a post.
func TwoVersionsTitle(l Lang) string { return l.text().twoVersionsTitle() }

// TwoVersionsIntro says the post was saved elsewhere meanwhile, and to
// choose which text to keep.
func TwoVersionsIntro(l Lang) string { return l.text().twoVersionsIntro() }

// ConflictTheirs labels the text saved elsewhere, at date.
func ConflictTheirs(l Lang, date string) string { return l.text().conflictTheirs(date) }

// ConflictYours labels the writer's own text, from the page they sent.
func ConflictYours(l Lang) string { return l.text().conflictYours() }

// KeepMineButton is the button that keeps the writer's own text.
func KeepMineButton(l Lang) string { return l.text().keepMineButton() }

// KeepTheirsButton is the link that keeps the text saved elsewhere.
func KeepTheirsButton(l Lang) string { return l.text().keepTheirsButton() }

// DeletePostTitle is the name and heading of the page that deletes the
// post titled title.
func DeletePostTitle(l Lang, title string) string { return l.text().deletePostTitle(title) }

// DeletePostIntro says what deleting a post does, and that it cannot be
// undone.
func DeletePostIntro(l Lang) string { return l.text().deletePostIntro() }

// DeletePostButton is the button that deletes a post.
func DeletePostButton(l Lang) string { return l.text().deletePostButton() }

// PostDeleted says a post is deleted.
func PostDeleted(l Lang) string { return l.text().postDeleted() }

// ShareTitle is the name and heading of a post's share page.
func ShareTitle(l Lang) string { return l.text().shareTitle() }

// ShareIntro says who can read a draft through its link, and for how many
// days, n, in the plural form n takes.
func ShareIntro(l Lang, n int) string { return l.text().shareIntro(n, l.form(n)) }

// MakeShareButton is the button that makes a share link.
func MakeShareButton(l Lang) string { return l.text().makeShareButton() }

// ShareReplaces says a new link stops the old one working.
func ShareReplaces(l Lang) string { return l.text().shareReplaces() }

// ShareActive says until when, date, a post's link works.
func ShareActive(l Lang, date string) string { return l.text().shareActive(date) }

// ShareNone says a post has no link that works.
func ShareNone(l Lang) string { return l.text().shareNone() }

// ShareOnlyDrafts says only a draft can be shared.
func ShareOnlyDrafts(l Lang) string { return l.text().shareOnlyDrafts() }

// PageScheduled says a page can't be scheduled.
func PageScheduled(l Lang) string { return l.text().pageScheduled() }

// SlugsExhausted says too many posts in the blog use the address typed.
func SlugsExhausted(l Lang) string { return l.text().slugsExhausted() }

// TooDeep says a post's text nests too deeply to show.
func TooDeep(l Lang) string { return l.text().tooDeep() }

// postRefusal is a field of a post and the rule it breaks, as an
// *app.InvalidError names them.
type postRefusal struct {
	field  app.Field
	reason app.Reason
}

// PadProblem returns what the editor says beside the field of a post that
// inv refuses, one of the refusals err joins, its date read in the time
// zone named zone, and false for a refusal the approved text has no line
// for, as of a text that is not UTF-8, which no browser sends. Where two
// lines share inv's field and reason, the core's reason tells them apart:
// app wraps it beside inv, and a field is refused once, so err holds it
// only for that field. The pad and the API both say it.
func PadProblem(l Lang, err error, inv *app.InvalidError, zone string) (string, bool) {
	switch {
	case inv.Field == app.FieldText && inv.Reason == app.Malformed && errors.Is(err, render.ErrTooDeep):
		return TooDeep(l), true
	case inv.Field == app.FieldDate && inv.Reason == app.NotAllowed && errors.Is(err, post.ErrTimeSkipped):
		return TimeSkipped(l, zone), true
	case inv.Field == app.FieldDate && inv.Reason == app.NotAllowed && errors.Is(err, post.ErrPageScheduled):
		return PageScheduled(l), true
	case inv.Field == app.FieldSlug && inv.Reason == app.Taken && errors.Is(err, post.ErrSlugsExhausted):
		return SlugsExhausted(l), true
	}
	line, ok := map[postRefusal]func(Lang) string{
		{app.FieldPostTitle, app.TooLong}:   PostTitleTooLong,
		{app.FieldPostTitle, app.Malformed}: PostTitleTooLong,
		{app.FieldText, app.TooLong}:        PostTextTooLong,
		{app.FieldDate, app.Malformed}:      DateMalformed,
		{app.FieldSlug, app.Required}:       SlugEmpty,
		{app.FieldSlug, app.NotAllowed}:     SlugReserved,
		{app.FieldSlug, app.Taken}:          SlugTaken,
		{app.FieldLang, app.Malformed}:      LanguageMalformed,
		{app.FieldMenu, app.Malformed}:      MenuPlaceRange,
	}[postRefusal{inv.Field, inv.Reason}]
	if !ok {
		return "", false
	}
	return line(l), true
}

// The titles of the problems the API answers a refusal with, one for each
// case: what a program's writer reads.

// ProblemInvalid is the title of a request the API's document refuses:
// 400.
func ProblemInvalid(l Lang) string { return l.text().problemInvalid() }

// ProblemUnauthenticated is the title of a call with no token that works:
// 401.
func ProblemUnauthenticated(l Lang) string { return l.text().problemUnauthenticated() }

// ProblemForbidden is the title of a call whose token lacks the scope it
// needs: 403.
func ProblemForbidden(l Lang) string { return l.text().problemForbidden() }

// ProblemCrossSite is the title of a call another site's page made, which
// the site refuses before the API sees it: 403.
func ProblemCrossSite(l Lang) string { return l.text().problemCrossSite() }

// ProblemNotFound is the title of a call for nothing the token reaches:
// 404.
func ProblemNotFound(l Lang) string { return l.text().problemNotFound() }

// ProblemMethod is the title of a call with a method its address does not
// take: 405.
func ProblemMethod(l Lang) string { return l.text().problemMethod() }

// ProblemStale is the title of a save on a version that is not the post's:
// 409.
func ProblemStale(l Lang) string { return l.text().problemStale() }

// ProblemPostsLimit is the title of a post a blog at its limit of posts
// cannot take: 409.
func ProblemPostsLimit(l Lang) string { return l.text().problemPostsLimit() }

// ProblemPagesLimit is the title of a page a blog at its limit of pages
// cannot take: 409.
func ProblemPagesLimit(l Lang) string { return l.text().problemPagesLimit() }

// ProblemSuspended is the title of a change to a suspended blog: 409.
func ProblemSuspended(l Lang) string { return l.text().problemSuspended() }

// ProblemDraftAlready is the title of an unpublish of a post that is a
// draft already: 409.
func ProblemDraftAlready(l Lang) string { return l.text().problemDraftAlready() }

// ProblemTooLarge is the title of a body past the API's limit: 413.
func ProblemTooLarge(l Lang) string { return l.text().problemTooLarge() }

// ProblemNotJSON is the title of a body that is not JSON: 415.
func ProblemNotJSON(l Lang) string { return l.text().problemNotJSON() }

// ProblemRefused is the title of values the use case refuses, each named
// beside the editor's line for it: 422.
func ProblemRefused(l Lang) string { return l.text().problemRefused() }

// ProblemTooMany is the title of a call past a limit: 429.
func ProblemTooMany(l Lang) string { return l.text().problemTooMany() }

// ProblemServer is the title of a call the server failed: 500.
func ProblemServer(l Lang) string { return l.text().problemServer() }

// HistoryTitle is the name and heading of the history of the post titled
// title.
func HistoryTitle(l Lang, title string) string { return l.text().historyTitle(title) }

// HistoryKept says how many of a post's saved versions are kept, n, the
// newest, in the plural form n takes, and that its published one is too.
func HistoryKept(l Lang, n int) string { return l.text().historyKept(l.text().number(n), l.form(n)) }

// RevisionSaved names a version the writer saved, at date.
func RevisionSaved(l Lang, date string) string { return l.text().revisionSaved(date) }

// RevisionPublished names the version the post's readers see, kept at
// date.
func RevisionPublished(l Lang, date string) string { return l.text().revisionPublished(date) }

// RevisionScheduled names the version a scheduled post publishes, kept at
// date.
func RevisionScheduled(l Lang, date string) string { return l.text().revisionScheduled(date) }

// CompareLink is a version's link to its comparison with the current
// text.
func CompareLink(l Lang) string { return l.text().compareLink() }

// CompareTitle is the name and heading of the comparison of the current
// text with the version kept at date.
func CompareTitle(l Lang, date string) string { return l.text().compareTitle(date) }

// DiffRemoved names text the current text no longer holds, for a screen
// reader.
func DiffRemoved(l Lang) string { return l.text().diffRemoved() }

// DiffAdded names text the current text holds that the version did not,
// for a screen reader.
func DiffAdded(l Lang) string { return l.text().diffAdded() }

// OnlySpacingChanged says a version's text differs from the current text
// in blank lines or line endings alone.
func OnlySpacingChanged(l Lang) string { return l.text().onlySpacingChanged() }

// NoChanges says a version's text is the current text.
func NoChanges(l Lang) string { return l.text().noChanges() }

// RestoreButton is the button that puts a version's text in the editor.
func RestoreButton(l Lang) string { return l.text().restoreButton() }

// RestoreHint says restoring puts the text in the editor, and that the
// post's readers see no change until it is published.
func RestoreHint(l Lang) string { return l.text().restoreHint() }

// PoweredFooter is the footer of a reading page, which names the site,
// site, and links to its home.
func PoweredFooter(l Lang, site string) string { return l.text().poweredFooter(site) }

// LandingSignIn is the link to the sign-in page from the site's own
// parts: the landing page and the site bar.
func LandingSignIn(l Lang) string { return l.text().landingSignIn() }

// LandingSignUp is the link to the sign-up page from the landing page,
// shown while sign-up is not closed.
func LandingSignUp(l Lang) string { return l.text().landingSignUp() }

// LandingReader is the landing page's link to the reader.
func LandingReader(l Lang) string { return l.text().landingReader() }

// SitePageAbout names the site's About page: its title, and its link in
// the footer of the site's own pages.
func SitePageAbout(l Lang) string { return l.text().sitePageAbout() }

// SitePagePrivacy names the site's Privacy page, as SitePageAbout names
// the About page.
func SitePagePrivacy(l Lang) string { return l.text().sitePagePrivacy() }

// ReaderTitle is the reader's heading, and its page's title.
func ReaderTitle(l Lang) string { return l.text().readerTitle() }

// ReaderEmpty is the reader while no listed blog has published a post.
func ReaderEmpty(l Lang) string { return l.text().readerEmpty() }

// ReaderIn names the blog an entry of the reader is in, as in the blog's
// title.
func ReaderIn(l Lang, blog string) string { return l.text().readerIn(blog) }

// ReaderBy names the writer of an entry of the reader, by username, in
// Chorus.
func ReaderBy(l Lang, username string) string { return l.text().readerBy(username) }

// ReaderTagHeading is the heading of the reader's page of the posts
// tagged tag.
func ReaderTagHeading(l Lang, tag string) string { return l.text().readerTagHeading(tag) }

// FeedReadTheRest names the link, in a feed, from an excerpt to the rest of
// its post.
func FeedReadTheRest(l Lang) string { return l.text().feedReadTheRest() }

// ReaderFeedTitle is the title of the reader's feeds, of the site named
// site.
func ReaderFeedTitle(l Lang, site string) string { return l.text().readerFeedTitle(site) }

// SiteBarAccount is the site bar's link to the account's page, for a
// visitor who is signed in.
func SiteBarAccount(l Lang) string { return l.text().siteBarAccount() }

// SiteBarLabel names the site bar, for a screen reader.
func SiteBarLabel(l Lang) string { return l.text().siteBarLabel() }

// ReadMore is the link from a post cut at its "Read more" mark, in a
// list, to the whole post.
func ReadMore(l Lang) string { return l.text().readMore() }

// ReadMoreOf names the ReadMore link of the post titled title for a
// screen reader, so that each such link on a page says where it goes.
func ReadMoreOf(l Lang, title string) string { return l.text().readMoreOf(title) }

// PagingLabel names the links to a list's newer and older pages, for a
// screen reader.
func PagingLabel(l Lang) string { return l.text().pagingLabel() }

// NewerPosts is the link to the page of a list that holds newer posts.
func NewerPosts(l Lang) string { return l.text().newerPosts() }

// OlderPosts is the link to the page of a list that holds older posts.
func OlderPosts(l Lang) string { return l.text().olderPosts() }

// PageNumber names the page n of a list, in its title.
func PageNumber(l Lang, n int) string { return l.text().pageNumber(n) }

// NoPostsYet is a blog's home while the blog has published nothing.
func NoPostsYet(l Lang) string { return l.text().noPostsYet() }

// TagHeading is the heading of a blog's page of the posts tagged tag.
func TagHeading(l Lang, tag string) string { return l.text().tagHeading(tag) }

// ArchiveLink is a blog's link to its archive.
func ArchiveLink(l Lang) string { return l.text().archiveLink() }

// ArchiveHeading is the heading of a blog's archive.
func ArchiveHeading(l Lang) string { return l.text().archiveHeading() }

// PreviousInNovel is the link from a post in a novel to the one before
// it.
func PreviousInNovel(l Lang) string { return l.text().previousInNovel() }

// NextInNovel is the link from a post in a novel to the one after it.
func NextInNovel(l Lang) string { return l.text().nextInNovel() }

// PostNavLabel names the links to the posts before and after one in a
// novel, for a screen reader.
func PostNavLabel(l Lang) string { return l.text().postNavLabel() }

// EditThisPost is the link, for a post's writer alone, from the post's
// page to its editor.
func EditThisPost(l Lang) string { return l.text().editThisPost() }

// OpenPostsList is the link, for a blog's writer alone, from any of its
// pages to the list of its posts.
func OpenPostsList(l Lang) string { return l.text().openPostsList() }

// FeedLinkAtom names the Atom feed of the blog titled blog, for a feed
// reader.
func FeedLinkAtom(l Lang, blog string) string { return l.text().feedLinkAtom(blog) }

// FeedLinkRSS names the RSS feed of the blog titled blog, for a feed
// reader.
func FeedLinkRSS(l Lang, blog string) string { return l.text().feedLinkRSS(blog) }

// BusyTitle is the title of the page that answers a request whose posts
// are still being drawn.
func BusyTitle(l Lang) string { return l.text().busyTitle() }

// BusyBody says a page is being prepared, and to reload it soon.
func BusyBody(l Lang) string { return l.text().busyBody() }

// SearchLabel names a search box.
func SearchLabel(l Lang) string { return l.text().searchLabel() }

// SearchButton is the button that runs a search.
func SearchButton(l Lang) string { return l.text().searchButton() }

// Framed is a line that names a value a visitor typed, as the words
// before it, the value and the words after it, so that a page can set the
// value apart, in a bdi element, whose direction then cannot reorder the
// line around it.
type Framed struct {
	Before, Value, After string
}

// String returns the line whole.
func (f Framed) String() string { return f.Before + f.Value + f.After }

// SearchBlogTitle is the heading of the search of the blog titled blog.
func SearchBlogTitle(l Lang, blog string) string { return l.text().searchBlogTitle(blog) }

// SearchSiteTitle is the heading of the search across the blogs of the
// site named site.
func SearchSiteTitle(l Lang, site string) string { return l.text().searchSiteTitle(site) }

// SearchOwnTitle is the heading of a writer's search of their own posts.
func SearchOwnTitle(l Lang) string { return l.text().searchOwnTitle() }

// SearchPrompt says what a search may hold, on a search page with no
// query.
func SearchPrompt(l Lang) string { return l.text().searchPrompt() }

// SearchNone says nothing matches query.
func SearchNone(l Lang, query string) Framed { return l.text().searchNone(query) }

// SearchTooLong says a search is too long, and how long one may be.
func SearchTooLong(l Lang) string { return l.text().searchTooLong() }

// SearchTooSlow says a search took too long, and how to narrow it.
func SearchTooSlow(l Lang) string { return l.text().searchTooSlow() }

// SearchResultsHeading is the heading of the results of query.
func SearchResultsHeading(l Lang, query string) Framed { return l.text().searchResultsHeading(query) }

// SearchKindPage says a result of a writer's search is a page.
func SearchKindPage(l Lang) string { return l.text().searchKindPage() }

// SearchStateDraft says a result of a writer's search is a draft.
func SearchStateDraft(l Lang) string { return l.text().searchStateDraft() }

// SearchStateScheduled says a result of a writer's search is scheduled.
func SearchStateScheduled(l Lang) string { return l.text().searchStateScheduled() }

// SearchStatePublished says a result of a writer's search is published.
func SearchStatePublished(l Lang) string { return l.text().searchStatePublished() }

// PostsSearchLabel names the box of a writer's search of their own
// posts, on their blog list and each posts list.
func PostsSearchLabel(l Lang) string { return l.text().postsSearchLabel() }

// PostsNewer is the link from a page of a group of the posts list to the
// page before it.
func PostsNewer(l Lang) string { return l.text().postsNewer() }

// PostsOlder is the link from a page of a group of the posts list to the
// page after it.
func PostsOlder(l Lang) string { return l.text().postsOlder() }

// UnlockTitle is the heading of a password blog's unlock form: it names
// the blog, by its name, the one thing of it the form shows.
func UnlockTitle(l Lang, blog string) string { return l.text().unlockTitle(blog) }

// UnlockBody says a blog asks for a password.
func UnlockBody(l Lang) string { return l.text().unlockBody() }

// UnlockPasswordLabel names the unlock form's password field.
func UnlockPasswordLabel(l Lang) string { return l.text().unlockPasswordLabel() }

// UnlockButton is the button that sends the unlock form.
func UnlockButton(l Lang) string { return l.text().unlockButton() }

// UnlockWrong says the password typed is not the blog's, whatever was
// wrong with it.
func UnlockWrong(l Lang) string { return l.text().unlockWrong() }

// UnlockWait says the blog's failed tries hold back a new one, and to
// try again in seconds, in the plural form seconds takes in l.
func UnlockWait(l Lang, seconds int) string {
	return l.text().unlockWait(seconds, l.form(seconds))
}

// FollowersTitle is the name and heading of the followers page of the blog
// titled title.
func FollowersTitle(l Lang, title string) string { return l.text().followersTitle(title) }

// FollowersCount says how many accounts follow a blog on the fediverse, n,
// in the plural form n takes.
func FollowersCount(l Lang, n int) string { return l.text().followersCount(n, l.form(n)) }

// FollowersEmpty says no one follows the blog yet.
func FollowersEmpty(l Lang) string { return l.text().followersEmpty() }

// FollowerAccount is the heading of the column of followers' accounts.
func FollowerAccount(l Lang) string { return l.text().followerAccount() }

// FollowerServer is the heading of the column of followers' servers.
func FollowerServer(l Lang) string { return l.text().followerServer() }

// FollowerActions is the heading of the column of each follower's buttons.
func FollowerActions(l Lang) string { return l.text().followerActions() }

// FollowerRemove is the button that removes a follower.
func FollowerRemove(l Lang) string { return l.text().followerRemove() }

// FollowerRemoveLabel names, for a screen reader, the button that removes
// the follower whose handle is handle.
func FollowerRemoveLabel(l Lang, handle string) string { return l.text().followerRemoveLabel(handle) }

// FollowerBlock is the button that blocks a follower.
func FollowerBlock(l Lang) string { return l.text().followerBlock() }

// FollowerBlockLabel names, for a screen reader, the button that blocks
// the follower whose handle is handle.
func FollowerBlockLabel(l Lang, handle string) string { return l.text().followerBlockLabel(handle) }

// BlockedHeading is the heading of the accounts a blog blocks.
func BlockedHeading(l Lang) string { return l.text().blockedHeading() }

// BlockedEmpty says the blog blocks no one.
func BlockedEmpty(l Lang) string { return l.text().blockedEmpty() }

// FollowerUnblock is the button that lifts a block.
func FollowerUnblock(l Lang) string { return l.text().followerUnblock() }

// FollowerUnblockLabel names, for a screen reader, the button that lifts
// the block of the account whose handle is handle.
func FollowerUnblockLabel(l Lang, handle string) string { return l.text().followerUnblockLabel(handle) }

// FollowerRemoved tells the writer that the account whose handle is
// handle no longer follows the blog.
func FollowerRemoved(l Lang, handle string) string { return l.text().followerRemoved(handle) }

// FollowerBlocked tells the writer that the account whose handle is handle
// is blocked, and what that took away.
func FollowerBlocked(l Lang, handle string) string { return l.text().followerBlocked(handle) }

// FollowerUnblocked tells the writer that the account whose handle is
// handle is no longer blocked.
func FollowerUnblocked(l Lang, handle string) string { return l.text().followerUnblocked(handle) }

// BlocksFull says the blog blocks as many accounts as it may.
func BlocksFull(l Lang) string { return l.text().blocksFull() }

// FollowersNewer is the link from a page of followers to the page before
// it.
func FollowersNewer(l Lang) string { return l.text().followersNewer() }

// FollowersOlder is the link from a page of followers to the page after
// it.
func FollowersOlder(l Lang) string { return l.text().followersOlder() }

// GopherHeading is the heading of a blog's settings about Gopher.
func GopherHeading(l Lang) string { return l.text().gopherHeading() }

// GopherLabel labels the box that offers a blog over Gopher.
func GopherLabel(l Lang) string { return l.text().gopherLabel() }

// GopherHint says what Gopher is, and that it is not encrypted.
func GopherHint(l Lang) string { return l.text().gopherHint() }

// GopherAddress gives the blog's Gopher address, address.
func GopherAddress(l Lang, address string) string { return l.text().gopherAddress(address) }

// GopherNotSetUp says the operator has not set Gopher up, so the box has
// no effect yet.
func GopherNotSetUp(l Lang) string { return l.text().gopherNotSetUp() }

// GopherNotServed says Gopher does not serve the blog, as not everyone
// may read it.
func GopherNotServed(l Lang) string { return l.text().gopherNotServed() }

// GopherVisitWeb is the line of Gopher's top menu that leads to the site
// on the web.
func GopherVisitWeb(l Lang) string { return l.text().gopherVisitWeb() }

// GopherSearchAll is the line of Gopher's top menu that searches every
// blog it lists.
func GopherSearchAll(l Lang) string { return l.text().gopherSearchAll() }

// GopherBlogs heads the blogs Gopher's top menu lists.
func GopherBlogs(l Lang) string { return l.text().gopherBlogs() }

// GopherMoreBlogs leads to the next page of Gopher's top menu.
func GopherMoreBlogs(l Lang) string { return l.text().gopherMoreBlogs() }

// GopherPreviousBlogs leads to the page of Gopher's top menu before.
func GopherPreviousBlogs(l Lang) string { return l.text().gopherPreviousBlogs() }

// GopherNoBlogs is Gopher's top menu while the site's reader is on and
// it lists no blog.
func GopherNoBlogs(l Lang) string { return l.text().gopherNoBlogs() }

// GopherNoBlogYet is Gopher's top menu of a single-user site before its
// blog exists.
func GopherNoBlogYet(l Lang) string { return l.text().gopherNoBlogYet() }

// GopherTags is the line of a blog's Gopher menu that leads to its tags,
// and the heading of that menu.
func GopherTags(l Lang) string { return l.text().gopherTags() }

// GopherSearchBlog is the line of a blog's Gopher menu that searches it.
func GopherSearchBlog(l Lang) string { return l.text().gopherSearchBlog() }

// GopherReadOnWeb is the line of a blog's Gopher menu that leads to the
// blog on the web.
func GopherReadOnWeb(l Lang) string { return l.text().gopherReadOnWeb() }

// GopherTagCount is a tag's line in a blog's Gopher tags menu: the tag
// as written, and how many posts have it.
func GopherTagCount(l Lang, tag string, posts int) string { return l.text().gopherTagCount(tag, posts) }

// GopherMoreTags leads to the next page of a blog's Gopher tags menu.
func GopherMoreTags(l Lang) string { return l.text().gopherMoreTags() }

// GopherPreviousTags leads to the page of a blog's Gopher tags menu
// before.
func GopherPreviousTags(l Lang) string { return l.text().gopherPreviousTags() }

// GopherNoTags is a blog's Gopher tags menu while no published post has
// a tag.
func GopherNoTags(l Lang) string { return l.text().gopherNoTags() }

// GopherTagHeading heads the Gopher menu of a blog's posts tagged tag.
func GopherTagHeading(l Lang, tag string) string { return l.text().gopherTagHeading(tag) }

// GopherNoResults is a Gopher search that found nothing.
func GopherNoResults(l Lang) string { return l.text().gopherNoResults() }

// GopherMoreResults ends a Gopher search's results when it found more
// than they show.
func GopherMoreResults(l Lang) string { return l.text().gopherMoreResults() }

// GopherNotFound answers a Gopher request for something that does not
// exist, or that Gopher does not serve.
func GopherNotFound(l Lang) string { return l.text().gopherNotFound() }

// GopherMembersOnly answers every Gopher request on a site for members
// only.
func GopherMembersOnly(l Lang) string { return l.text().gopherMembersOnly() }

// GopherBusy answers a Gopher request the server has no room for now.
func GopherBusy(l Lang) string { return l.text().gopherBusy() }

// GopherFault answers a Gopher request the server failed to answer.
func GopherFault(l Lang) string { return l.text().gopherFault() }

// GopherMovedPlain starts the text a plain Gopher request for a post's
// old address gets, before the post's new gopher:// address.
func GopherMovedPlain(l Lang) string { return l.text().gopherMovedPlain() }

// GopherMoved is the Gopher+ error a request for a post's old address
// gets, beside the post's new item.
func GopherMoved(l Lang) string { return l.text().gopherMoved() }

// GopherUnknownView answers a Gopher+ request for a view the item does
// not have.
func GopherUnknownView(l Lang) string { return l.text().gopherUnknownView() }

// GopherData answers a Gopher+ request that sends data.
func GopherData(l Lang) string { return l.text().gopherData() }

// GopherMalformed answers a Gopher request the server cannot read.
func GopherMalformed(l Lang) string { return l.text().gopherMalformed() }

// GopherWebLinkTitle is the title of the page a Gopher URL: selector
// answers with.
func GopherWebLinkTitle(l Lang) string { return l.text().gopherWebLinkTitle() }

// GopherWebLinkLead is the sentence before the address on the page a
// Gopher URL: selector answers with.
func GopherWebLinkLead(l Lang) string { return l.text().gopherWebLinkLead() }

// GopherImage stands, in brackets, for a picture with no description in
// a post's plain text.
func GopherImage(l Lang) string { return l.text().gopherImage() }

// GopherImageOf stands, in brackets, for a picture whose description is
// description in a post's plain text.
func GopherImageOf(l Lang, description string) string { return l.text().gopherImageOf(description) }

// GopherVideo stands, in brackets, for a video in a post's plain text.
func GopherVideo(l Lang) string { return l.text().gopherVideo() }

// GopherAudio stands, in brackets, for a sound in a post's plain text.
func GopherAudio(l Lang) string { return l.text().gopherAudio() }

// GopherEmbed stands, in brackets, for an embedded page in a post's
// plain text.
func GopherEmbed(l Lang) string { return l.text().gopherEmbed() }

// GopherDate is a post's date as its plain text gives it: the day, in
// t's own zone.
func GopherDate(l Lang, t time.Time) string { return l.text().gopherDate(t) }

// FediverseHeading is the heading of a blog's settings about the
// fediverse.
func FediverseHeading(l Lang) string { return l.text().fediverseHeading() }

// FediverseAddress tells the writer the blog's fediverse address, handle.
func FediverseAddress(l Lang, handle string) string { return l.text().fediverseAddress(handle) }

// FediverseOffSite says the blog is not on the fediverse because the site
// has federation off.
func FediverseOffSite(l Lang) string { return l.text().fediverseOffSite() }

// FediverseOffVisibility says the blog is not on the fediverse because it
// is not public.
func FediverseOffVisibility(l Lang) string { return l.text().fediverseOffVisibility() }

// FediverseHidden says a blog that is not on the fediverse keeps its
// followers.
func FediverseHidden(l Lang) string { return l.text().fediverseHidden() }

// BlogSuspended tells the writer that an admin of the site suspended the
// blog: what that stops, and what they can still do. It is why a
// suspended blog is off the fediverse and its newsletter paused.
func BlogSuspended(l Lang) string { return l.text().blogSuspended() }

// FollowersLink is a blog's link to its followers page, with n, how many
// follow it.
func FollowersLink(l Lang, n int) string { return l.text().followersLink(n) }

// FediverseHandle tells a reader the blog's handle on the fediverse.
func FediverseHandle(l Lang, handle string) string { return l.text().fediverseHandle(handle) }

// FollowLabel names the Follow form's field, for the reader's own address.
func FollowLabel(l Lang) string { return l.text().followLabel() }

// FollowHint says what to type in the Follow form's field, and that the
// reader's server asks them to confirm.
func FollowHint(l Lang) string { return l.text().followHint() }

// FollowButton is the button that sends the Follow form.
func FollowButton(l Lang) string { return l.text().followButton() }

// FollowInvalid says the text typed in the Follow form is not an address.
func FollowInvalid(l Lang) string { return l.text().followInvalid() }

// FollowNotFound says the reader's server could not be found or did not
// answer, whatever the reason.
func FollowNotFound(l Lang) string { return l.text().followNotFound() }

// FollowTooMany says the Follow form holds back a new try, and to try
// again in seconds, in the plural form seconds takes in l.
func FollowTooMany(l Lang, seconds int) string {
	return l.text().followTooMany(seconds, l.form(seconds))
}

// FollowManualTitle is the heading of the page for a reader whose server
// does not say where to follow from, naming the blog.
func FollowManualTitle(l Lang, blog string) string { return l.text().followManualTitle(blog) }

// FollowManualBody tells that reader to search for handle in their app.
func FollowManualBody(l Lang, handle string) string { return l.text().followManualBody(handle) }

// FollowManualBack is the link from that page back to the blog.
func FollowManualBack(l Lang) string { return l.text().followManualBack() }

// ReactionsLabel names, for a screen reader, the group of a post's counts
// of likes and boosts.
func ReactionsLabel(l Lang) string { return l.text().reactionsLabel() }

// LikesCount says how many accounts liked a post, n.
func LikesCount(l Lang, n int) string { return l.text().likesCount(n, l.form(n)) }

// BoostsCount says how many accounts boosted a post, n.
func BoostsCount(l Lang, n int) string { return l.text().boostsCount(n, l.form(n)) }

// FollowContinue is the link to the reader's own server, where they
// confirm the follow.
func FollowContinue(l Lang) string { return l.text().followContinue() }

// MailRelayTestSubject is the subject of the message pisati mail test
// sends.
func MailRelayTestSubject(l Lang) string { return l.text().mailRelayTestSubject() }

// MailRelayTestBody is the text of the message pisati mail test sends,
// naming site, the site whose relay it checks.
func MailRelayTestBody(l Lang, site string) string { return l.text().mailRelayTestBody(site) }

// Dir returns the direction l is written in, as a page's dir attribute
// takes it: ltr for English.
func (l Lang) Dir() string { return l.text().dir() }

// The mail Pisati sends. Each account message's subject starts with the
// site's name; its text names a moment as MailTime writes it, in UTC,
// whatever time zone it is given in, and ends with MailSignature, which
// the caller adds.

// MailMethodChangedSubject is the subject of the message that tells an
// account a sign-in method changed, on the site named site.
func MailMethodChangedSubject(l Lang, site string) string {
	return l.text().mailMethodChangedSubject(site)
}

// MailMethodChangedBody is the text of that message: the account
// username's sign-in method changed at at, and the security page under
// base, the site's address, to check.
func MailMethodChangedBody(l Lang, username string, at time.Time, base string) string {
	return l.text().mailMethodChangedBody(username, at, base)
}

// MailRecoveryUsedSubject is the subject of the message that tells an
// account a recovery code was used.
func MailRecoveryUsedSubject(l Lang, site string) string {
	return l.text().mailRecoveryUsedSubject(site)
}

// MailRecoveryUsedBody is the text of that message: username signed in
// with a recovery code at at, and has left codes left, in the plural form
// left takes in l.
func MailRecoveryUsedBody(l Lang, username string, at time.Time, left int, base string) string {
	return l.text().mailRecoveryUsedBody(username, at, left, l.form(left), base)
}

// MailSecondStepFailedSubject is the subject of the message that tells an
// account someone typed its password but not its second step.
func MailSecondStepFailedSubject(l Lang, site string) string {
	return l.text().mailSecondStepFailedSubject(site)
}

// MailSecondStepFailedBody is the text of that message: when, and from
// which browser and system, as BrowserName and SystemName name them.
func MailSecondStepFailedBody(l Lang, username string, at time.Time, browser, system, base string) string {
	return l.text().mailSecondStepFailedBody(username, at, browser, system, base)
}

// MailNewBrowserSubject is the subject of the message that tells an
// account it was signed in to from a browser not seen before, named by
// browser and system.
func MailNewBrowserSubject(l Lang, site, browser, system string) string {
	return l.text().mailNewBrowserSubject(site, browser, system)
}

// MailNewBrowserBody is the text of that message.
func MailNewBrowserBody(l Lang, username, browser, system string, at time.Time, base string) string {
	return l.text().mailNewBrowserBody(username, browser, system, at, base)
}

// MailAdminResetSubject is the subject of the message that tells an
// account an admin reset its sign-in.
func MailAdminResetSubject(l Lang, site string) string { return l.text().mailAdminResetSubject(site) }

// MailAdminResetBody is the text of that message: an admin of site reset
// what, as MailAdminResetWhat words it, for username at at.
func MailAdminResetBody(l Lang, site, what, username string, at time.Time) string {
	return l.text().mailAdminResetBody(site, what, username, at)
}

// MailAdminResetWhat names what a reset of kind k reset, for
// MailAdminResetBody. The zero ResetKind, and any value no constant
// names, get the words for every sign-in method, which hold for any
// reset.
func MailAdminResetWhat(l Lang, k app.ResetKind) string { return l.text().mailAdminResetWhat(k) }

// MailResetSubject is the subject of the message that holds a link to
// reset a password.
func MailResetSubject(l Lang, site string) string { return l.text().mailResetSubject(site) }

// MailResetBody is the text of that message, with the link, link.
func MailResetBody(l Lang, username, link string) string {
	return l.text().mailResetBody(username, link)
}

// MailAddressConfirmSubject is the subject of the message that holds a
// link to confirm an account's new address.
func MailAddressConfirmSubject(l Lang, site string) string {
	return l.text().mailAddressConfirmSubject(site)
}

// MailAddressConfirmBody is the text of that message, with the link.
func MailAddressConfirmBody(l Lang, username, link string) string {
	return l.text().mailAddressConfirmBody(username, link)
}

// MailAddressChangingSubject is the subject of the message that tells an
// account's old address it is being changed.
func MailAddressChangingSubject(l Lang, site string) string {
	return l.text().mailAddressChangingSubject(site)
}

// MailAddressChangingBody is the text of that message, with the link
// that reports the change.
func MailAddressChangingBody(l Lang, username string, at time.Time, link string) string {
	return l.text().mailAddressChangingBody(username, at, link)
}

// MailAddressRemovedSubject is the subject of the message that tells an
// address it was removed from an account.
func MailAddressRemovedSubject(l Lang, site string) string {
	return l.text().mailAddressRemovedSubject(site)
}

// MailAddressRemovedBody is the text of that message, with the link that
// reports the change.
func MailAddressRemovedBody(l Lang, username string, at time.Time, link string) string {
	return l.text().mailAddressRemovedBody(username, at, link)
}

// MailAddressTakenSubject is the subject of the message that tells an
// account's address someone tried to add it to another account.
func MailAddressTakenSubject(l Lang, site string) string {
	return l.text().mailAddressTakenSubject(site)
}

// MailAddressTakenBody is the text of that message.
func MailAddressTakenBody(l Lang, site string, at time.Time) string {
	return l.text().mailAddressTakenBody(site, at)
}

// MailAddressReportedSubject is the subject of the message that tells an
// admin an account reported a change of its address.
func MailAddressReportedSubject(l Lang, site string) string {
	return l.text().mailAddressReportedSubject(site)
}

// MailAddressReportedBody is the text of that message, naming the
// account, username, and the command that shows it.
func MailAddressReportedBody(l Lang, username string) string {
	return l.text().mailAddressReportedBody(username)
}

// MailAdminDigestSubject is the subject of the daily message that tells an
// owner or admin of the site named site that signups sign-ups and reports
// reports are waiting, each in the plural form its count takes in l.
func MailAdminDigestSubject(l Lang, site string, signups, reports int) string {
	return l.text().mailAdminDigestSubject(site, signups, l.form(signups), reports, l.form(reports))
}

// MailAdminDigestBody is the text of that message: the two counts, then
// the link to the panel of the site at base, then the line that says
// where to turn the message off.
func MailAdminDigestBody(l Lang, signups, reports int, base string) string {
	return l.text().mailAdminDigestBody(signups, l.form(signups), reports, l.form(reports), base)
}

// BlogHiddenNote tells a writer, on their blogs page, that an admin of
// the site hid the blog from the site's lists and search engines.
func BlogHiddenNote(l Lang) string { return l.text().blogHiddenNote() }

// BlogSuspendedNote tells a writer, on their blogs page, that an admin of
// the site suspended the blog, and what they can still do with it.
func BlogSuspendedNote(l Lang) string { return l.text().blogSuspendedNote() }

// BlogLiftedNote tells a writer, on their blogs page, that an admin of
// the site made the blog normal again, on the day of at, in UTC.
func BlogLiftedNote(l Lang, at time.Time) string { return l.text().blogLiftedNote(at) }

// StandingReason gives the reason an admin of the site gave a writer for
// hiding or suspending a blog, after BlogHiddenNote or BlogSuspendedNote.
func StandingReason(l Lang, reason string) string { return l.text().standingReason(reason) }

// MailBlogStandingSubject is the subject of the message that tells a
// writer an admin of the site gave their blog named name the standing s;
// "" for the zero Standing and any value no constant names.
func MailBlogStandingSubject(l Lang, name string, s blog.Standing) string {
	return l.text().mailBlogStandingSubject(name, s)
}

// MailBlogStandingBody is the text of that message: the blogs page's line
// for s (BlogHiddenNote, BlogSuspendedNote, or BlogLiftedNote of at), the
// reason, when given, for a blog hidden or suspended (StandingReason),
// then the link to the blogs page of the site at base; "" for the zero
// Standing and any value no constant names.
func MailBlogStandingBody(l Lang, s blog.Standing, reason string, at time.Time, base string) string {
	return l.text().mailBlogStandingBody(s, reason, at, base)
}

// MailTokenMadeSubject is the subject of the message that tells an
// account a token was made on it, on the site named site.
func MailTokenMadeSubject(l Lang, site string) string { return l.text().mailTokenMadeSubject(site) }

// MailTokenMadeBody is the text of that message: the token's name, what
// it may do, which blogs it reaches, and when it ends, then the link to
// the token pages under base, the site's address, to revoke it.
func MailTokenMadeBody(l Lang, t app.TokenInfo, base string) string {
	return l.text().mailTokenMadeBody(t, base)
}

// MailSignature ends every account message: the signature separator, a
// line of its own, then the site's name, site, and its address, base.
func MailSignature(l Lang, site, base string) string { return l.text().mailSignature(site, base) }

// MailSubscribeConfirmSubject is the subject of the message that holds a
// link to confirm a subscription to the blog titled blog.
func MailSubscribeConfirmSubject(l Lang, blog string) string {
	return l.text().mailSubscribeConfirmSubject(blog)
}

// MailSubscribeConfirmBody is the text of that message, with the link.
func MailSubscribeConfirmBody(l Lang, blog, link string) string {
	return l.text().mailSubscribeConfirmBody(blog, link)
}

// MailReplyToConfirmSubject is the subject of the message that holds a
// link to confirm an address as the reply-to address of a blog's
// newsletter.
func MailReplyToConfirmSubject(l Lang, blog string) string {
	return l.text().mailReplyToConfirmSubject(blog)
}

// MailReplyToConfirmBody is the text of that message: owner, the blog's
// owner, asked for it; with the link.
func MailReplyToConfirmBody(l Lang, owner, blog, link string) string {
	return l.text().mailReplyToConfirmBody(owner, blog, link)
}

// MailNewsletterUntitled is the subject of the newsletter of a post with
// no title, on the blog titled blog.
func MailNewsletterUntitled(l Lang, blog string) string { return l.text().mailNewsletterUntitled(blog) }

// MailTestSubject is the subject of a test of a newsletter whose subject
// is subject.
func MailTestSubject(l Lang, subject string) string { return l.text().mailTestSubject(subject) }

// MailReadFullPost is the link that ends a newsletter's excerpt, in HTML.
func MailReadFullPost(l Lang) string { return l.text().mailReadFullPost() }

// MailReadFullPostText is the line that ends a newsletter's excerpt, in
// text, with the post's address, postURL.
func MailReadFullPostText(l Lang, postURL string) string {
	return l.text().mailReadFullPostText(postURL)
}

// MailNewsletterWhy is the newsletter footer's line that says why the
// reader gets it: they subscribed to the blog titled blog, whose address,
// blogURL, is its value, for HTML to link.
func MailNewsletterWhy(l Lang, blog, blogURL string) Framed {
	return l.text().mailNewsletterWhy(blog, blogURL)
}

// MailUnsubscribe is the newsletter footer's link that unsubscribes, in
// HTML.
func MailUnsubscribe(l Lang) string { return l.text().mailUnsubscribe() }

// MailUnsubscribeText is the newsletter footer's line that unsubscribes,
// in text, with the reader's own address for it, url.
func MailUnsubscribeText(l Lang, url string) string { return l.text().mailUnsubscribeText(url) }

// MailNewsletterFooter is a newsletter's footer, in text: a rule, the
// line that says why the reader gets it, the line that unsubscribes, and
// postal, the blog's postal address, on lines of its own when it is not
// "".
func MailNewsletterFooter(l Lang, blog, blogURL, unsubscribeURL, postal string) string {
	return l.text().mailNewsletterFooter(blog, blogURL, unsubscribeURL, postal)
}

// MailAdminFooter ends a message the admins of the site named site send
// to every account: a rule, then what the message is.
func MailAdminFooter(l Lang, site string) string { return l.text().mailAdminFooter(site) }

// NoticeAddressChanged tells every session of an account that its email
// address was added, changed or removed at at.
func NoticeAddressChanged(l Lang, at time.Time) string {
	return l.text().noticeAddressChanged(DateTime(l, at))
}

// EventAddressAdded tells of an email address added to the account.
func EventAddressAdded(l Lang) string { return l.text().eventAddressAdded() }

// EventAddressChanged tells of the account's email address changed.
func EventAddressChanged(l Lang) string { return l.text().eventAddressChanged() }

// EventAddressRemoved tells of the account's email address removed.
func EventAddressRemoved(l Lang) string { return l.text().eventAddressRemoved() }

// EventAddressReported tells of a change of the account's email address
// reported as not its own, and undone.
func EventAddressReported(l Lang) string { return l.text().eventAddressReported() }

// EventPasswordReset tells of the password reset with an emailed link.
func EventPasswordReset(l Lang) string { return l.text().eventPasswordReset() }

// EventNewBlogsAllowed tells of an admin of the site allowing the account
// to make new blogs again.
func EventNewBlogsAllowed(l Lang) string { return l.text().eventNewBlogsAllowed() }

// EventUnproven says of an entry of the log that it is not proven, as the
// log was changed outside Pisati after it was written.
func EventUnproven(l Lang) string { return l.text().eventUnproven() }

// EventProviderReplaced tells of the link to the provider the site used
// before deleted, as the site now uses the provider named name.
func EventProviderReplaced(l Lang, name string) string { return l.text().eventProviderReplaced(name) }

// EventLogAcknowledged tells of the operator acknowledging that the log
// was changed outside Pisati.
func EventLogAcknowledged(l Lang) string { return l.text().eventLogAcknowledged() }

// EventAppApproved describes the app's security event.
func EventAppApproved(l Lang, name string) string { return l.text().eventAppApproved(name) }

// EventAppSignedIn describes the app's security event.
func EventAppSignedIn(l Lang, name string) string { return l.text().eventAppSignedIn(name) }

// EventTokenCodeReused describes the app's security event.
func EventTokenCodeReused(l Lang, name string) string { return l.text().eventTokenCodeReused(name) }

// EventTokenMade tells of the personal token named name made.
func EventTokenMade(l Lang, name string) string { return l.text().eventTokenMade(name) }

// EventTokenRevoked tells of the token, an app's too, named name revoked.
func EventTokenRevoked(l Lang, name string) string { return l.text().eventTokenRevoked(name) }

// EventTokensEnded tells of every token of the account ended, apps' too,
// by a recovery or a reset of the account.
func EventTokensEnded(l Lang) string { return l.text().eventTokensEnded() }

// EventTokenRefused tells of the token, an app's too, named name used
// after it ended.
func EventTokenRefused(l Lang, name string) string { return l.text().eventTokenRefused(name) }

// TokensTitle is the token pages' name and heading, and the account
// page's link to them.
func TokensTitle(l Lang) string { return l.text().tokensTitle() }

// TokensIntro says what a token may do, and what it may not.
func TokensIntro(l Lang) string { return l.text().tokensIntro() }

// TokensNone says the account has no tokens.
func TokensNone(l Lang) string { return l.text().tokensNone() }

// TokenScopes names what a token with s may do, in their order: read,
// create.
func TokenScopes(l Lang, s apitoken.Scopes) string { return l.text().tokenScopes(s) }

// TokenAllBlogs says a token reaches every blog of its account.
func TokenAllBlogs(l Lang) string { return l.text().tokenAllBlogs() }

// TokenBlogNames names the blogs a token limited to some reaches, or says
// that its blogs were deleted, for none.
func TokenBlogNames(l Lang, blogs []app.TokenBlog) string { return l.text().tokenBlogNames(blogs) }

// tokenDay is a day the token pages show, on a page read at now: its day
// and month, in UTC, as the site's other times are, and its year too when
// that is not now's, as in 18 Dec, or 18 Dec 2027.
func tokenDay(at, now time.Time) string {
	at, now = at.UTC(), now.UTC()
	if at.Year() == now.Year() {
		return at.Format("2 Jan")
	}
	return at.Format("2 Jan 2006")
}

// TokenMade says when a token was made, at, as a day, on a page read at
// now: the year only when it is not now's.
func TokenMade(l Lang, at, now time.Time) string { return l.text().tokenMade(tokenDay(at, now)) }

// TokenLastUsed says how long before now a token was last used, at: in
// whole minutes under an hour, never less than one, whole hours under a
// day, then whole days.
func TokenLastUsed(l Lang, at, now time.Time) string {
	switch ago := now.Sub(at); {
	case ago < time.Hour:
		n := max(int(ago/time.Minute), 1)
		return l.text().tokenLastUsedMinutes(n, l.form(n))
	case ago < 24*time.Hour:
		n := int(ago / time.Hour)
		return l.text().tokenLastUsedHours(n, l.form(n))
	default:
		n := int(ago / (24 * time.Hour))
		return l.text().tokenLastUsedDays(n, l.form(n))
	}
}

// TokenNeverUsed says a token was never used.
func TokenNeverUsed(l Lang) string { return l.text().tokenNeverUsed() }

// TokenEnds says when a live token ends, at, as a day, on a page read at
// now: the year only when it is not now's.
func TokenEnds(l Lang, at, now time.Time) string { return l.text().tokenEnds(tokenDay(at, now)) }

// TokenRevoked says when a token was revoked, at, as a day, on a page
// read at now: the year only when it is not now's.
func TokenRevoked(l Lang, at, now time.Time) string { return l.text().tokenRevoked(tokenDay(at, now)) }

// TokenEndedByReset says when a recovery or reset of the account ended a
// token, at, as a day, on a page read at now: the year only when it is
// not now's.
func TokenEndedByReset(l Lang, at, now time.Time) string {
	return l.text().tokenEndedByReset(tokenDay(at, now))
}

// TokenExpired says when a token reached its end, at, as a day, on a page
// read at now: the year only when it is not now's.
func TokenExpired(l Lang, at, now time.Time) string { return l.text().tokenExpired(tokenDay(at, now)) }

// RevokeButton labels the button that revokes a token.
func RevokeButton(l Lang) string { return l.text().revokeButton() }

// NewTokenTitle heads the form that makes a token, and the link to it.
func NewTokenTitle(l Lang) string { return l.text().newTokenTitle() }

// TokenMayLegend names the group of what a new token may do.
func TokenMayLegend(l Lang) string { return l.text().tokenMayLegend() }

// TokenScope names the scope sc, as the form offers it; "" for a value
// no constant names.
func TokenScope(sc apitoken.Scope) string { return tokenScope(sc) }

// TokenScopeHint says what a token with the scope sc may do; "" for a
// value no constant names.
func TokenScopeHint(l Lang, sc apitoken.Scope) string { return l.text().tokenScopeHint(sc) }

// TokenBlogsLegend names the group of which blogs a new token reaches.
func TokenBlogsLegend(l Lang) string { return l.text().tokenBlogsLegend() }

// TokenAllMyBlogs offers a new token every blog of the account, now and
// later.
func TokenAllMyBlogs(l Lang) string { return l.text().tokenAllMyBlogs() }

// TokenOnlyThese offers a new token only the blogs ticked.
func TokenOnlyThese(l Lang) string { return l.text().tokenOnlyThese() }

// TokenLifeLegend names the group of how long a new token lasts.
func TokenLifeLegend(l Lang) string { return l.text().tokenLifeLegend() }

// TokenLife names the life lf as the form offers it; "" for a value no
// constant names.
func TokenLife(l Lang, lf apitoken.Life) string { return l.text().tokenLife(lf) }

// MakeTokenButton labels the button that makes a token.
func MakeTokenButton(l Lang) string { return l.text().makeTokenButton() }

// TokenShownTitle heads the page that shows a new token, once.
func TokenShownTitle(l Lang) string { return l.text().tokenShownTitle() }

// TokenShownOnce labels the field that holds a new token: it is shown
// this once.
func TokenShownOnce(l Lang) string { return l.text().tokenShownOnce() }

// TokenEndsOn says the day a new token ends, at, as AdminDate shows it.
func TokenEndsOn(l Lang, at time.Time) string { return l.text().tokenEndsOn(at) }

// BackToTokens links back to the list of tokens.
func BackToTokens(l Lang) string { return l.text().backToTokens() }

// TokenNoScope refuses a new token with nothing ticked that it may do.
func TokenNoScope(l Lang) string { return l.text().tokenNoScope() }

// TokenNoBlog refuses a new token that reaches no blog.
func TokenNoBlog(l Lang) string { return l.text().tokenNoBlog() }

// TokenBadName refuses a new token's name that is not one of up to most
// characters.
func TokenBadName(l Lang, most int) string { return l.text().tokenBadName(most) }

// TokenTooMany refuses a new token to an account that has n, as many as
// it may.
func TokenTooMany(l Lang, n int) string { return l.text().tokenTooMany(n) }

// TokenMadeAlready says a form that made a token was sent again, which
// made no other, and what to do when the token was not copied.
func TokenMadeAlready(l Lang) string { return l.text().tokenMadeAlready() }

// TokensOff says no new token can be made while the site's API and apps are off,
// and that the tokens listed can still be revoked.
func TokensOff(l Lang) string { return l.text().tokensOff() }

// EmailHeading heads the account's email page, and its link.
func EmailHeading(l Lang) string { return l.text().emailHeading() }

// EmailNone says the account has no email address, and what one is for.
func EmailNone(l Lang) string { return l.text().emailNone() }

// EmailCurrent names the account's email address, address.
func EmailCurrent(l Lang, address string) string { return l.text().emailCurrent(address) }

// EmailPending says a link went to address, which becomes the account's
// once it is opened.
func EmailPending(l Lang, address string) string { return l.text().emailPending(address) }

// EmailLabel labels the email address field.
func EmailLabel(l Lang) string { return l.text().emailLabel() }

// EmailHint says what happens to the address typed, and who sees it.
func EmailHint(l Lang) string { return l.text().emailHint() }

// EmailCodeLabel labels the field of the second factor's code.
func EmailCodeLabel(l Lang) string { return l.text().emailCodeLabel() }

// EmailPasskeyHint asks for one of the account's passkeys.
func EmailPasskeyHint(l Lang) string { return l.text().emailPasskeyHint() }

// EmailSave is the button that adds an address, for an account with none.
func EmailSave(l Lang) string { return l.text().emailSave() }

// EmailChange is the button that changes the account's address.
func EmailChange(l Lang) string { return l.text().emailChange() }

// EmailRemove is the button that removes the account's address.
func EmailRemove(l Lang) string { return l.text().emailRemove() }

// EmailRemoveHint says what removing the address takes away.
func EmailRemoveHint(l Lang) string { return l.text().emailRemoveHint() }

// EmailSent is the answer to every request for a new address, whoever
// holds it.
func EmailSent(l Lang) string { return l.text().emailSent() }

// EmailRemoved says the account's address is removed.
func EmailRemoved(l Lang) string { return l.text().emailRemoved() }

// EmailInvalid says what was typed is no address.
func EmailInvalid(l Lang) string { return l.text().emailInvalid() }

// EmailWrongCode says the second factor given was not right.
func EmailWrongCode(l Lang) string { return l.text().emailWrongCode() }

// EmailTooMany says the account has asked for its 5 links today.
func EmailTooMany(l Lang) string { return l.text().emailTooMany() }

// EmailConfirmTitle heads the page of an address's confirmation link.
func EmailConfirmTitle(l Lang) string { return l.text().emailConfirmTitle() }

// EmailConfirmBody asks whether address is to be the account's.
func EmailConfirmBody(l Lang, address string) string { return l.text().emailConfirmBody(address) }

// EmailConfirmButton is the button that confirms an address.
func EmailConfirmButton(l Lang) string { return l.text().emailConfirmButton() }

// EmailConfirmed says address is now the account's.
func EmailConfirmed(l Lang, address string) string { return l.text().emailConfirmed(address) }

// LinkGoneTitle heads the page of a mailed link that no longer works.
func LinkGoneTitle(l Lang) string { return l.text().linkGoneTitle() }

// LinkGoneBody says why a mailed link may no longer work.
func LinkGoneBody(l Lang) string { return l.text().linkGoneBody() }

// ReportTitle heads the page of an email change's report link.
func ReportTitle(l Lang) string { return l.text().reportTitle() }

// ReportBody says what reporting an email change does.
func ReportBody(l Lang) string { return l.text().reportBody() }

// ReportButton is the button that reports an email change.
func ReportButton(l Lang) string { return l.text().reportButton() }

// Reported says the change is undone, and what to do next.
func Reported(l Lang) string { return l.text().reported() }

// ForgotLink is the sign-in page's link to the page that asks for a
// password reset link.
func ForgotLink(l Lang) string { return l.text().forgotLink() }

// ResetTitle heads the page that asks for a password reset link.
func ResetTitle(l Lang) string { return l.text().resetTitle() }

// ResetLabel labels the field that names the account to reset.
func ResetLabel(l Lang) string { return l.text().resetLabel() }

// ResetButton is the button that asks for a reset link.
func ResetButton(l Lang) string { return l.text().resetButton() }

// ResetSent is the answer to every request for a reset link, whatever it
// names.
func ResetSent(l Lang) string { return l.text().resetSent() }

// ResetNoMail says where to turn without a confirmed address.
func ResetNoMail(l Lang) string { return l.text().resetNoMail() }

// ResetFormTitle heads the page of a reset link.
func ResetFormTitle(l Lang) string { return l.text().resetFormTitle() }

// ResetPasswordLabel labels the new password's field.
func ResetPasswordLabel(l Lang) string { return l.text().resetPasswordLabel() }

// ResetCodeLabel labels the field of the second factor's code.
func ResetCodeLabel(l Lang) string { return l.text().resetCodeLabel() }

// ResetPasskeyHint asks for one of the account's passkeys after the new
// password.
func ResetPasskeyHint(l Lang) string { return l.text().resetPasskeyHint() }

// ResetPasskeyNoScript says a reset with a passkey needs JavaScript, and
// what to do without it.
func ResetPasskeyNoScript(l Lang) string { return l.text().resetPasskeyNoScript() }

// ResetSave is the button that sets the new password.
func ResetSave(l Lang) string { return l.text().resetSave() }

// ResetDone says the password is changed and every session signed out.
func ResetDone(l Lang) string { return l.text().resetDone() }

// ResetWrong says the code or passkey given was not right.
func ResetWrong(l Lang) string { return l.text().resetWrong() }

// ResetTooMany says how many seconds to wait after too many tries.
func ResetTooMany(l Lang, seconds int) string {
	return l.text().resetTooMany(seconds, l.form(seconds))
}

// NewsletterHeading heads a blog's newsletter page.
func NewsletterHeading(l Lang) string { return l.text().newsletterHeading() }

// NewsletterLink is the link to a blog's newsletter page.
func NewsletterLink(l Lang) string { return l.text().newsletterLink() }

// NewsletterOn labels the switch that turns subscriptions on.
func NewsletterOn(l Lang) string { return l.text().newsletterOn() }

// NewsletterOnHint describes that switch.
func NewsletterOnHint(l Lang) string { return l.text().newsletterOnHint() }

// NewsletterFormat labels the choice of format.
func NewsletterFormat(l Lang) string { return l.text().newsletterFormat() }

// NewsletterFormatHTML is the choice of simple HTML.
func NewsletterFormatHTML(l Lang) string { return l.text().newsletterFormatHTML() }

// NewsletterFormatHTMLHint describes simple HTML.
func NewsletterFormatHTMLHint(l Lang) string { return l.text().newsletterFormatHTMLHint() }

// NewsletterFormatText is the choice of plain text.
func NewsletterFormatText(l Lang) string { return l.text().newsletterFormatText() }

// NewsletterFormatTextHint describes plain text.
func NewsletterFormatTextHint(l Lang) string { return l.text().newsletterFormatTextHint() }

// NewsletterContent labels the choice of length.
func NewsletterContent(l Lang) string { return l.text().newsletterContent() }

// NewsletterFull is the choice of the whole post.
func NewsletterFull(l Lang) string { return l.text().newsletterFull() }

// NewsletterExcerpt is the choice of an excerpt.
func NewsletterExcerpt(l Lang) string { return l.text().newsletterExcerpt() }

// NewsletterHold labels the hold.
func NewsletterHold(l Lang) string { return l.text().newsletterHold() }

// NewsletterHoldHint describes the hold.
func NewsletterHoldHint(l Lang) string { return l.text().newsletterHoldHint() }

// NewsletterReplyTo labels the reply-to address.
func NewsletterReplyTo(l Lang) string { return l.text().newsletterReplyTo() }

// NewsletterReplyToHint describes the reply-to address.
func NewsletterReplyToHint(l Lang) string { return l.text().newsletterReplyToHint() }

// NewsletterPostal labels the postal address.
func NewsletterPostal(l Lang) string { return l.text().newsletterPostal() }

// NewsletterPostalHint describes the postal address.
func NewsletterPostalHint(l Lang) string { return l.text().newsletterPostalHint() }

// NewsletterSave is the button that saves the newsletter settings.
func NewsletterSave(l Lang) string { return l.text().newsletterSave() }

// NewsletterSaved says the newsletter settings are saved.
func NewsletterSaved(l Lang) string { return l.text().newsletterSaved() }

// NewsletterPausedSite says the site's admins paused subscriptions.
func NewsletterPausedSite(l Lang) string { return l.text().newsletterPausedSite() }

// NewsletterPausedVisibility says the blog is not public.
func NewsletterPausedVisibility(l Lang) string { return l.text().newsletterPausedVisibility() }

// NewsletterPausedOff says the blog's switch is off.
func NewsletterPausedOff(l Lang) string { return l.text().newsletterPausedOff() }

// NewsletterHoldInvalid says the hold is not a number of minutes in range.
func NewsletterHoldInvalid(l Lang) string { return l.text().newsletterHoldInvalid() }

// NewsletterPostalInvalid says the postal address is too long.
func NewsletterPostalInvalid(l Lang) string { return l.text().newsletterPostalInvalid() }

// NewsletterReplyToASCII says the reply-to address is not ASCII.
func NewsletterReplyToASCII(l Lang) string { return l.text().newsletterReplyToASCII() }

// NewsletterMembersOnly says a members-only site offers subscriptions to members alone.
func NewsletterMembersOnly(l Lang) string { return l.text().newsletterMembersOnly() }

// ReplyToConfirmTitle heads the page of a reply-to confirmation link.
func ReplyToConfirmTitle(l Lang) string { return l.text().replyToConfirmTitle() }

// ReplyToConfirmButton is the button that confirms a reply-to address.
func ReplyToConfirmButton(l Lang) string { return l.text().replyToConfirmButton() }

// NewsletterReplyToPending says the reply-to address waits to be confirmed.
func NewsletterReplyToPending(l Lang, address string) string {
	return l.text().newsletterReplyToPending(address)
}

// NewsletterCount says how many subscribers will receive the next post, n,
// in the plural form n takes.
func NewsletterCount(l Lang, n int) string { return l.text().newsletterCount(n, l.form(n)) }

// ReplyToConfirmBody asks whether address is to be the reply-to address
// of the newsletter of the blog titled blog.
func ReplyToConfirmBody(l Lang, address, blog string) string {
	return l.text().replyToConfirmBody(address, blog)
}

// ReplyToConfirmed says replies now go to address.
func ReplyToConfirmed(l Lang, address string) string { return l.text().replyToConfirmed(address) }

// SubscribeHeading heads the subscribe form of a blog.
func SubscribeHeading(l Lang) string { return l.text().subscribeHeading() }

// SubscribeLabel labels the subscribe form's address field.
func SubscribeLabel(l Lang) string { return l.text().subscribeLabel() }

// SubscribeHint describes that field: a link confirms the address, owner,
// the blog's owner's username, will see it, and it can be unsubscribed.
func SubscribeHint(l Lang, owner string) string { return l.text().subscribeHint(owner) }

// SubscribeButton is the subscribe form's button.
func SubscribeButton(l Lang) string { return l.text().subscribeButton() }

// SubscribeInvalid says the subscribe form's address is no address.
func SubscribeInvalid(l Lang) string { return l.text().subscribeInvalid() }

// SubscribeTooMany says the visitor has tried to subscribe too often, and
// may try again in seconds, in the plural form seconds takes.
func SubscribeTooMany(l Lang, seconds int) string {
	return l.text().subscribeTooMany(seconds, l.form(seconds))
}

// SubscribeSentTitle heads the page every subscription is answered with.
func SubscribeSentTitle(l Lang) string { return l.text().subscribeSentTitle() }

// SubscribeSentBody is that page's text, the same whatever the address,
// of the blog titled blog.
func SubscribeSentBody(l Lang, blog string) string { return l.text().subscribeSentBody(blog) }

// SubscribeBack is that page's link back to the blog titled blog.
func SubscribeBack(l Lang, blog string) string { return l.text().subscribeBack(blog) }

// SubscriptionConfirmTitle heads the page of a subscription's
// confirmation link, to the blog titled blog.
func SubscriptionConfirmTitle(l Lang, blog string) string {
	return l.text().subscriptionConfirmTitle(blog)
}

// SubscriptionConfirmBody says new posts will go to address.
func SubscriptionConfirmBody(l Lang, address string) string {
	return l.text().subscriptionConfirmBody(address)
}

// SubscriptionConfirmButton is the button that confirms a subscription.
func SubscriptionConfirmButton(l Lang) string { return l.text().subscriptionConfirmButton() }

// SubscriptionConfirmed says the subscription to the blog titled blog is
// confirmed.
func SubscriptionConfirmed(l Lang, blog string) string { return l.text().subscriptionConfirmed(blog) }

// SubscribeAsMember is the button with which a member of a members-only
// site subscribes with their account's address.
func SubscribeAsMember(l Lang) string { return l.text().subscribeAsMember() }

// SubscribedAsMember says a member is subscribed with their account's
// address.
func SubscribedAsMember(l Lang) string { return l.text().subscribedAsMember() }

// SubscribeNeedsAddress tells a member with no confirmed address to add
// one before subscribing; it links to the account's email page.
func SubscribeNeedsAddress(l Lang) string { return l.text().subscribeNeedsAddress() }

// SubscribeMemberFull tells a member that a blog at its cap of
// subscribers takes no more.
func SubscribeMemberFull(l Lang) string { return l.text().subscribeMemberFull() }

// SubscribersTitle heads the subscribers page of the blog titled blog.
func SubscribersTitle(l Lang, blog string) string { return l.text().subscribersTitle(blog) }

// SubscribersCount says how many confirmed subscribers a blog has, n, in
// the plural form n takes.
func SubscribersCount(l Lang, n int) string { return l.text().subscribersCount(n, l.form(n)) }

// SubscribersEmpty says a blog has no confirmed subscriber.
func SubscribersEmpty(l Lang) string { return l.text().subscribersEmpty() }

// SubscriberColumn heads the subscribers table's first column: each
// subscriber's address, or a member's username.
func SubscriberColumn(l Lang) string { return l.text().subscriberColumn() }

// SubscribersLink is the newsletter page's link to the blog's
// subscribers page.
func SubscribersLink(l Lang) string { return l.text().subscribersLink() }

// SubscriberSince heads the column of when each subscriber was confirmed.
func SubscriberSince(l Lang) string { return l.text().subscriberSince() }

// SubscriberActions heads the column of each subscriber's button.
func SubscriberActions(l Lang) string { return l.text().subscriberActions() }

// SubscriberRemove is the button that removes a subscriber.
func SubscriberRemove(l Lang) string { return l.text().subscriberRemove() }

// SubscriberRemoveLabel names that button for the subscriber address, as
// the row shows it.
func SubscriberRemoveLabel(l Lang, address string) string {
	return l.text().subscriberRemoveLabel(address)
}

// SubscriberRemoved says a subscriber is removed.
func SubscriberRemoved(l Lang) string { return l.text().subscriberRemoved() }

// SubscribersExport is the link that downloads a blog's subscribers as
// CSV.
func SubscribersExport(l Lang) string { return l.text().subscribersExport() }

// SubscribersNewer is the link to the page of newer subscribers.
func SubscribersNewer(l Lang) string { return l.text().subscribersNewer() }

// SubscribersOlder is the link to the page of older subscribers.
func SubscribersOlder(l Lang) string { return l.text().subscribersOlder() }

// UnsubscribeTitle heads the page of a newsletter's unsubscribe link.
func UnsubscribeTitle(l Lang) string { return l.text().unsubscribeTitle() }

// UnsubscribeBody asks whether to stop getting new posts by email.
func UnsubscribeBody(l Lang) string { return l.text().unsubscribeBody() }

// UnsubscribeButton is the button that unsubscribes.
func UnsubscribeButton(l Lang) string { return l.text().unsubscribeButton() }

// Unsubscribed says the reader is unsubscribed, whatever the link was.
func Unsubscribed(l Lang) string { return l.text().unsubscribed() }

// PostEmailLink is the link to a post's email page.
func PostEmailLink(l Lang) string { return l.text().postEmailLink() }

// PostEmailTitle heads the email page of the post titled post.
func PostEmailTitle(l Lang, post string) string { return l.text().postEmailTitle(post) }

// PostEmailWaiting says a newsletter goes out at at, a time as the page
// writes it.
func PostEmailWaiting(l Lang, at string) string { return l.text().postEmailWaiting(at) }

// PostEmailSending says a newsletter is going out: sent of total.
func PostEmailSending(l Lang, sent, total int) string { return l.text().postEmailSending(sent, total) }

// PostEmailSent says a newsletter went to n subscribers, in the plural
// form n takes.
func PostEmailSent(l Lang, n int) string { return l.text().postEmailSent(n, l.form(n)) }

// PostEmailPartly says a newsletter went to sent of total subscribers, and
// why not to the rest: reason, one of the Drop texts.
func PostEmailPartly(l Lang, sent, total int, reason string) string {
	return l.text().postEmailPartly(sent, total, reason)
}

// PostEmailNot says a newsletter went to no one, and why: reason, one of
// the Drop texts.
func PostEmailNot(l Lang, reason string) string { return l.text().postEmailNot(reason) }

// PostEmailNotYet says a post that is not public yet is emailed when it
// first is.
func PostEmailNotYet(l Lang) string { return l.text().postEmailNotYet() }

// PostEmailNever says a post published before its blog had a newsletter
// is not emailed.
func PostEmailNever(l Lang) string { return l.text().postEmailNever() }

// PostEmailSkip labels the box that stops a post being emailed.
func PostEmailSkip(l Lang) string { return l.text().postEmailSkip() }

// PostEmailSkipSave is the button that saves that choice.
func PostEmailSkipSave(l Lang) string { return l.text().postEmailSkipSave() }

// PostEmailTest is the button that sends the writer a test.
func PostEmailTest(l Lang) string { return l.text().postEmailTest() }

// PostEmailTestSent says a test is on its way to address.
func PostEmailTestSent(l Lang, address string) string { return l.text().postEmailTestSent(address) }

// PostEmailTestNoAddress tells a writer with no confirmed address to add
// one to send themselves a test.
func PostEmailTestNoAddress(l Lang) string { return l.text().postEmailTestNoAddress() }

// PostEmailTestTooMany says the writer has sent the most tests an hour
// takes.
func PostEmailTestTooMany(l Lang) string { return l.text().postEmailTestTooMany() }

// DropMailOff says a newsletter was not sent as mail was off when it was
// due.
func DropMailOff(l Lang) string { return l.text().dropMailOff() }

// DropSiteOff says it was not sent as the site's subscriptions were off.
func DropSiteOff(l Lang) string { return l.text().dropSiteOff() }

// DropBlogOff says it was not sent as the blog's newsletter was off.
func DropBlogOff(l Lang) string { return l.text().dropBlogOff() }

// DropNotPublic says it was not sent as the post or the blog was not
// public.
func DropNotPublic(l Lang) string { return l.text().dropNotPublic() }

// DropWriterOff says it was not sent as the writer's account was turned
// off.
func DropWriterOff(l Lang) string { return l.text().dropWriterOff() }

// DropSkipped says it was not sent as the writer chose not to email it.
func DropSkipped(l Lang) string { return l.text().dropSkipped() }

// DropRelayFailing says the rest was not sent as the mail server kept
// failing.
func DropRelayFailing(l Lang) string { return l.text().dropRelayFailing() }

// DropNoSMTPUTF8 says n subscribers got nothing as the mail server takes
// no address with letters outside English, in the plural form n takes.
func DropNoSMTPUTF8(l Lang, n int) string { return l.text().dropNoSMTPUTF8(n, l.form(n)) }

// AdminLink is the link to the admin panel, which the account page shows
// the owner and the admins, and the name of the panel's own links.
func AdminLink(l Lang) string { return l.text().adminLink() }

// AdminOverview is the panel's first page's link, name and heading.
func AdminOverview(l Lang) string { return l.text().adminOverview() }

// AdminNavSignups is the panel's link to the sign-ups, with how many wait,
// n, when any do.
func AdminNavSignups(l Lang, n int) string { return l.text().adminNavSignups(n) }

// AdminAccounts is the panel's link to the accounts, and their page's
// name and heading.
func AdminAccounts(l Lang) string { return l.text().adminAccounts() }

// AdminWaiting is the overview's heading of what waits for the admins.
func AdminWaiting(l Lang) string { return l.text().adminWaiting() }

// AdminAttention is the overview's heading of what needs attention.
func AdminAttention(l Lang) string { return l.text().adminAttention() }

// AdminThisSite is the overview's heading of the site's counts.
func AdminThisSite(l Lang) string { return l.text().adminThisSite() }

// AdminSignupsWaiting says n sign-ups wait to be reviewed, in the plural
// form n takes.
func AdminSignupsWaiting(l Lang, n int) string { return l.text().adminSignupsWaiting(n, l.form(n)) }

// AdminReportsOpen says n reports are open, in the plural form n takes.
func AdminReportsOpen(l Lang, n int) string { return l.text().adminReportsOpen(n, l.form(n)) }

// AdminNothingWaiting says nothing waits for the admins.
func AdminNothingWaiting(l Lang) string { return l.text().adminNothingWaiting() }

// AdminServersFailing says n servers have accepted no delivery since
// since, in the plural form n takes.
func AdminServersFailing(l Lang, n int, since time.Time) string {
	return l.text().adminServersFailing(n, l.form(n), since)
}

// AdminNothingNeedsAttention says nothing needs the admins' attention.
func AdminNothingNeedsAttention(l Lang) string { return l.text().adminNothingNeedsAttention() }

// AdminSiteCounts gives the site's accounts, blogs and published posts,
// each in the plural form its count takes, and the version of Pisati it
// runs.
func AdminSiteCounts(l Lang, accounts, blogs, published int, version string) string {
	return l.text().adminSiteCounts(accounts, l.form(accounts), blogs, l.form(blogs), published, l.form(published), version)
}

// AdminOwnership is the link to the page that moves the site's ownership,
// and that page's name and heading.
func AdminOwnership(l Lang) string { return l.text().adminOwnership() }

// AdminOwnershipIntro says what the ownership page's form does.
func AdminOwnershipIntro(l Lang) string { return l.text().adminOwnershipIntro() }

// AdminOwnershipButton is the button that moves the site's ownership.
func AdminOwnershipButton(l Lang) string { return l.text().adminOwnershipButton() }

// AdminSignups is the sign-ups page's name and heading.
func AdminSignups(l Lang) string { return l.text().adminSignups() }

// AdminNoSignups says no sign-up waits.
func AdminNoSignups(l Lang) string { return l.text().adminNoSignups() }

// AdminSignupsMore says only the oldest n sign-ups are shown.
func AdminSignupsMore(l Lang, n int) string { return l.text().adminSignupsMore(n) }

// AdminApplied says when a sign-up was sent, at.
func AdminApplied(l Lang, at time.Time) string { return l.text().adminApplied(DateTime(l, at)) }

// AdminApprove is the button that approves a sign-up.
func AdminApprove(l Lang) string { return l.text().adminApprove() }

// AdminDecline is the button that declines a sign-up.
func AdminDecline(l Lang) string { return l.text().adminDecline() }

// RoleLabel names an account's role.
func RoleLabel(l Lang) string { return l.text().roleLabel() }

// StateLabel names an account's state.
func StateLabel(l Lang) string { return l.text().stateLabel() }

// MadeLabel names when an account was made.
func MadeLabel(l Lang) string { return l.text().madeLabel() }

// RoleName names the role r: "" for one that is none of the roles.
func RoleName(l Lang, r account.Role) string { return l.text().roleName(r) }

// StateName names the state st: "" for one that is none of the states.
func StateName(l Lang, st account.State) string { return l.text().stateName(st) }

// AnyChoice is the choice of a filter that narrows nothing.
func AnyChoice(l Lang) string { return l.text().anyChoice() }

// FilterButton is the button that shows what a filter's choices match.
func FilterButton(l Lang) string { return l.text().filterButton() }

// NextPage is the link to a list's next page.
func NextPage(l Lang) string { return l.text().nextPage() }

// AdminNoAccounts says no account matches the filter.
func AdminNoAccounts(l Lang) string { return l.text().adminNoAccounts() }

// AdminDate is a date the panel shows, as at.
func AdminDate(l Lang, at time.Time) string { return l.text().adminDate(at) }

// AdminAddress says an account's email address, address, which is
// confirmed.
func AdminAddress(l Lang, address string) string { return l.text().adminAddress(address) }

// AdminAddressUnconfirmed says an account's email address, address, which
// is not confirmed yet.
func AdminAddressUnconfirmed(l Lang, address string) string {
	return l.text().adminAddressUnconfirmed(address)
}

// AdminNoAddress says an account has no email address.
func AdminNoAddress(l Lang) string { return l.text().adminNoAddress() }

// AdminMadeBy says when an account was made, at, and how, o; provider
// is the name of the site's OIDC provider, for an account made with it.
func AdminMadeBy(l Lang, at time.Time, o app.Origin, provider string) string {
	return l.text().adminMadeBy(DateTime(l, at), o, provider)
}

// AdminWays says how an account signs in, ways; provider is the name of
// the site's OIDC provider.
func AdminWays(l Lang, ways []app.SignInWay, provider string) string {
	return l.text().adminWays(ways, provider)
}

// AdminNoReset says the panel does not reset how an account signs in,
// and names the two ways there are.
func AdminNoReset(l Lang) string { return l.text().adminNoReset() }

// AdminBlogsHeading is the heading of an account's blogs on its page.
func AdminBlogsHeading(l Lang) string { return l.text().adminBlogsHeading() }

// VisibilityName names a blog's visibility v in a word: "" for none.
func VisibilityName(l Lang, v blog.Visibility) string { return l.text().visibilityName(v) }

// StandingName names a blog's standing st: "" for none.
func StandingName(l Lang, st blog.Standing) string { return l.text().standingName(st) }

// AdminPrivateCounts says how many posts, and how many drafts, a private
// blog holds, which only its writer can read.
func AdminPrivateCounts(l Lang, posts, drafts int) string {
	return l.text().adminPrivateCounts(posts, l.form(posts), drafts, l.form(drafts))
}

// AdminHiddenCounts says how many drafts and scheduled posts a blog
// holds, which only its writer can read; "" when it holds none.
func AdminHiddenCounts(l Lang, drafts, scheduled int) string {
	return l.text().adminHiddenCounts(drafts, l.form(drafts), scheduled, l.form(scheduled))
}

// AdminBlogsHeld says an account can't make new blogs, as one of its
// blogs was deleted while suspended.
func AdminBlogsHeld(l Lang) string { return l.text().adminBlogsHeld() }

// AdminAllowBlogs is the button that allows the account new blogs again.
func AdminAllowBlogs(l Lang) string { return l.text().adminAllowBlogs() }

// AdminChangeRole is the button that changes an account's role.
func AdminChangeRole(l Lang) string { return l.text().adminChangeRole() }

// AdminTurnOff is the button that turns an account off.
func AdminTurnOff(l Lang) string { return l.text().adminTurnOff() }

// AdminTurnOn is the button that turns an account on again.
func AdminTurnOn(l Lang) string { return l.text().adminTurnOn() }

// AdminSignOut is the button that signs an account out everywhere.
func AdminSignOut(l Lang) string { return l.text().adminSignOut() }

// AdminDeleteAccount is the link to the page that deletes an account,
// and that page's button.
func AdminDeleteAccount(l Lang) string { return l.text().adminDeleteAccount() }

// AdminDeleteTitle is the name and heading of the page that deletes the
// account username.
func AdminDeleteTitle(l Lang, username string) string { return l.text().adminDeleteTitle(username) }

// AdminDeleteIntro says what typing the username to delete an account
// does.
func AdminDeleteIntro(l Lang) string { return l.text().adminDeleteIntro() }

// AdminInvitesNone says there is no invite.
func AdminInvitesNone(l Lang) string { return l.text().adminInvitesNone() }

// AdminInviteMaker says who made an invite: maker, or the command line
// for "".
func AdminInviteMaker(l Lang, maker string) string { return l.text().adminInviteMaker(maker) }

// The lines a page of the panel shows once a change it sent has been
// made.

// AdminDoneRole says the account's role was changed.
func AdminDoneRole(l Lang) string { return l.text().adminDoneRole() }

// AdminDoneOff says the account was turned off.
func AdminDoneOff(l Lang) string { return l.text().adminDoneOff() }

// AdminDoneOn says the account was turned on again.
func AdminDoneOn(l Lang) string { return l.text().adminDoneOn() }

// AdminDoneSignedOut says the account was signed out everywhere.
func AdminDoneSignedOut(l Lang) string { return l.text().adminDoneSignedOut() }

// AdminDoneBlogs says the account may make new blogs again.
func AdminDoneBlogs(l Lang) string { return l.text().adminDoneBlogs() }

// AdminDoneDeleted says the account was deleted.
func AdminDoneDeleted(l Lang) string { return l.text().adminDoneDeleted() }

// AdminDoneOwnership says the site's ownership moved, and the admin is
// now an admin.
func AdminDoneOwnership(l Lang) string { return l.text().adminDoneOwnership() }

// AdminDoneApproved says the sign-up was approved.
func AdminDoneApproved(l Lang) string { return l.text().adminDoneApproved() }

// AdminDoneDeclined says the sign-up was declined.
func AdminDoneDeclined(l Lang) string { return l.text().adminDoneDeclined() }

// AdminDoneWithdrawn says the invite was withdrawn.
func AdminDoneWithdrawn(l Lang) string { return l.text().adminDoneWithdrawn() }

// AdminHideText says what hiding a blog does.
func AdminHideText(l Lang) string { return l.text().adminHideText() }

// AdminSuspendText says what suspending a blog does.
func AdminSuspendText(l Lang) string { return l.text().adminSuspendText() }

// AdminLift is the button that makes a blog normal again.
func AdminLift(l Lang) string { return l.text().adminLift() }

// AdminReasonLabel labels the field of the reason a writer is shown.
func AdminReasonLabel(l Lang) string { return l.text().adminReasonLabel() }

// AdminReasonTooLong refuses a reason of more than most characters.
func AdminReasonTooLong(l Lang, most int) string { return l.text().adminReasonTooLong(most) }

// AdminHideButton is the button that hides a blog.
func AdminHideButton(l Lang) string { return l.text().adminHideButton() }

// AdminSuspendButton is the button that suspends a blog.
func AdminSuspendButton(l Lang) string { return l.text().adminSuspendButton() }

// AdminReportSays heads a report's comment, naming the server that sent it, host.
func AdminReportSays(l Lang, host string) string { return l.text().adminReportSays(host) }

// AdminReportNoReason says the server host sent a report with no comment.
func AdminReportNoReason(l Lang, host string) string { return l.text().adminReportNoReason(host) }

// AdminReportPosts heads the posts a report names.
func AdminReportPosts(l Lang) string { return l.text().adminReportPosts() }

// AdminReportUnreadable stands for a post a report names that an admin may not read.
func AdminReportUnreadable(l Lang) string { return l.text().adminReportUnreadable() }

// AdminBlockButton is the button that goes to the page that blocks the server host.
func AdminBlockButton(l Lang, host string) string { return l.text().adminBlockButton(host) }

// AdminReportClose is the button that closes a report.
func AdminReportClose(l Lang) string { return l.text().adminReportClose() }

// AdminReportReopen is the button that opens a closed report again.
func AdminReportReopen(l Lang) string { return l.text().adminReportReopen() }

// AdminNoReports says no report is open.
func AdminNoReports(l Lang) string { return l.text().adminNoReports() }

// AdminSearchNav is the panel's link to its search, and that page's name and heading.
func AdminSearchNav(l Lang) string { return l.text().adminSearchNav() }

// AdminSearchHintAccounts says what a search of accounts takes.
func AdminSearchHintAccounts(l Lang) string { return l.text().adminSearchHintAccounts() }

// AdminSearchHintBlogs says what a search of blogs takes.
func AdminSearchHintBlogs(l Lang) string { return l.text().adminSearchHintBlogs() }

// AdminSearchHintPosts says what a search of posts takes.
func AdminSearchHintPosts(l Lang) string { return l.text().adminSearchHintPosts() }

// AdminNothingMatches says a search found nothing.
func AdminNothingMatches(l Lang) string { return l.text().adminNothingMatches() }

// AdminSearchCut says only the first n accounts or blogs a search found
// are shown, and that more of the name finds fewer.
func AdminSearchCut(l Lang, n int) string { return l.text().adminSearchCut(n) }

// AdminReportsTitle is the reports page's name and heading.
func AdminReportsTitle(l Lang) string { return l.text().adminReportsTitle() }

// AdminReportsClosedLink is the link to the closed reports.
func AdminReportsClosedLink(l Lang) string { return l.text().adminReportsClosedLink() }

// AdminReportsOpenLink is the link to the open reports.
func AdminReportsOpenLink(l Lang) string { return l.text().adminReportsOpenLink() }

// AdminNoClosedReports says no report is closed.
func AdminNoClosedReports(l Lang) string { return l.text().adminNoClosedReports() }

// AdminReportLine says in a list that the server host reported the blog blog.
func AdminReportLine(l Lang, host, blog string) string { return l.text().adminReportLine(host, blog) }

// AdminBlogLabel names a blog, as a column or a line's label.
func AdminBlogLabel(l Lang) string { return l.text().adminBlogLabel() }

// AdminArrivedLabel names when a report arrived.
func AdminArrivedLabel(l Lang) string { return l.text().adminArrivedLabel() }

// AdminStandingLabel names a blog's standing.
func AdminStandingLabel(l Lang) string { return l.text().adminStandingLabel() }

// AdminWriterLabel names the account that writes a blog.
func AdminWriterLabel(l Lang) string { return l.text().adminWriterLabel() }

// AdminNoBlogs says the site has no blog.
func AdminNoBlogs(l Lang) string { return l.text().adminNoBlogs() }

// AdminNoPublished says a blog has no published post.
func AdminNoPublished(l Lang) string { return l.text().adminNoPublished() }

// AdminBackToBlog is the link from a post back to its blog, name.
func AdminBackToBlog(l Lang, name string) string { return l.text().adminBackToBlog(name) }

// AdminSearchTextLabel labels the box of the panel's search.
func AdminSearchTextLabel(l Lang) string { return l.text().adminSearchTextLabel() }

// AdminSearchKindLegend is the legend of the choice of what to search.
func AdminSearchKindLegend(l Lang) string { return l.text().adminSearchKindLegend() }

// AdminDoneStanding says the blog's standing was changed.
func AdminDoneStanding(l Lang) string { return l.text().adminDoneStanding() }

// AdminDoneReportClosed says the report was closed.
func AdminDoneReportClosed(l Lang) string { return l.text().adminDoneReportClosed() }

// AdminDoneReportReopened says the report was opened again.
func AdminDoneReportReopened(l Lang) string { return l.text().adminDoneReportReopened() }

// AdminNavReports is the panel's link to the reports, with how many are
// open, n, when any are.
func AdminNavReports(l Lang, n int) string { return l.text().adminNavReports(n) }

// AdminStateOpen says a report is open.
func AdminStateOpen(l Lang) string { return l.text().adminStateOpen() }

// AdminStateClosed says a report is closed.
func AdminStateClosed(l Lang) string { return l.text().adminStateClosed() }

// EditingRefused is what a writer is told when they change a suspended blog, and what the editor and the settings of one say in place of their save buttons.
func EditingRefused(l Lang) string { return l.text().editingRefused() }

// NewBlogRefused is what a writer is told when they make a new blog while an admin's block on new blogs holds.
func NewBlogRefused(l Lang) string { return l.text().newBlogRefused() }

// EmailDigestSwitch is the label of an owner's or admin's switch for the daily email, on their email page.
func EmailDigestSwitch(l Lang) string { return l.text().emailDigestSwitch() }

// EmailDigestSaved says the daily email's switch was saved.
func EmailDigestSaved(l Lang) string { return l.text().emailDigestSaved() }

// AdminStaleForm is what a form of long text says when it was sent too long after the admin confirmed it was them.
func AdminStaleForm(l Lang) string { return l.text().adminStaleForm() }

// AdminStaleLink is the link, opened in a new tab, that confirms it is the admin.
func AdminStaleLink(l Lang) string { return l.text().adminStaleLink() }

// AdminNavFederation is the panel's link to the federation page.
func AdminNavFederation(l Lang) string { return l.text().adminNavFederation() }

// AdminNavSettings is the panel's link to the settings page.
func AdminNavSettings(l Lang) string { return l.text().adminNavSettings() }

// AdminNavMessages is the panel's link to the messages page.
func AdminNavMessages(l Lang) string { return l.text().adminNavMessages() }

// AdminNavHistory is the panel's link to the history.
func AdminNavHistory(l Lang) string { return l.text().adminNavHistory() }

// AdminNavPages is the panel's link to the site's pages.
func AdminNavPages(l Lang) string { return l.text().adminNavPages() }

// AdminPreviewButton is the button that shows a message as it will go.
func AdminPreviewButton(l Lang) string { return l.text().adminPreviewButton() }

// AdminSendToEvery is the button that sends a message to every account.
func AdminSendToEvery(l Lang) string { return l.text().adminSendToEvery() }

// AdminPageAbout names the About page.
func AdminPageAbout(l Lang) string { return l.text().adminPageAbout() }

// AdminPagePrivacy names the Privacy page.
func AdminPagePrivacy(l Lang) string { return l.text().adminPagePrivacy() }

// AdminPageConflict is what a page's form says when another admin saved it first.
func AdminPageConflict(l Lang) string { return l.text().adminPageConflict() }

// AdminSettingsSaved says the settings form was saved.
func AdminSettingsSaved(l Lang) string { return l.text().adminSettingsSaved() }

// AdminEmbedHosts is the heading of the list of hosts posts may embed from.
func AdminEmbedHosts(l Lang) string { return l.text().adminEmbedHosts() }

// AdminEmbedLabel is the label of the field of a host to add.
func AdminEmbedLabel(l Lang) string { return l.text().adminEmbedLabel() }

// AdminEmbedHint is the hint of that field.
func AdminEmbedHint(l Lang) string { return l.text().adminEmbedHint() }

// AdminEmbedAdd is the button that adds the host.
func AdminEmbedAdd(l Lang) string { return l.text().adminEmbedAdd() }

// AdminEmbedNone says the list is empty.
func AdminEmbedNone(l Lang) string { return l.text().adminEmbedNone() }

// AdminDoneEmbedAdded says a host was added.
func AdminDoneEmbedAdded(l Lang) string { return l.text().adminDoneEmbedAdded() }

// AdminDoneEmbedRemoved says a host was removed.
func AdminDoneEmbedRemoved(l Lang) string { return l.text().adminDoneEmbedRemoved() }

// AdminDoneEmbedHeld says a host was not added, as the list holds it
// already.
func AdminDoneEmbedHeld(l Lang) string { return l.text().adminDoneEmbedHeld() }

// AdminDoneEmbedNotHeld says a host was not removed, as the list does not
// hold it.
func AdminDoneEmbedNotHeld(l Lang) string { return l.text().adminDoneEmbedNotHeld() }

// AdminEmbedFull says the list is full.
func AdminEmbedFull(l Lang) string { return l.text().adminEmbedFull() }

// AdminRuleSingleMode is the settings page's line for the reader or Chorus turned on in single mode.
func AdminRuleSingleMode(l Lang) string { return l.text().adminRuleSingleMode() }

// AdminRuleChorusNeedsReader is its line for Chorus on with the reader off.
func AdminRuleChorusNeedsReader(l Lang) string { return l.text().adminRuleChorusNeedsReader() }

// AdminRuleMembersOnly is its line for members-only turned on with federation on.
func AdminRuleMembersOnly(l Lang) string { return l.text().adminRuleMembersOnly() }

// AdminRuleFederation is its line for federation turned on with members-only on.
func AdminRuleFederation(l Lang) string { return l.text().adminRuleFederation() }

// AdminRuleAddress is its line for federation turned on at an address that cannot federate.
func AdminRuleAddress(l Lang) string { return l.text().adminRuleAddress() }

// AdminFedOn says federation is on.
func AdminFedOn(l Lang) string { return l.text().adminFedOn() }

// AdminFedOff says federation is off.
func AdminFedOff(l Lang) string { return l.text().adminFedOff() }

// AdminFedBlogsLabel labels how many blogs are on the fediverse.
func AdminFedBlogsLabel(l Lang) string { return l.text().adminFedBlogsLabel() }

// AdminFedFollowersLabel labels how many followers the blogs have.
func AdminFedFollowersLabel(l Lang) string { return l.text().adminFedFollowersLabel() }

// AdminFedServersLabel labels how many servers the followers are on.
func AdminFedServersLabel(l Lang) string { return l.text().adminFedServersLabel() }

// AdminFedFailing is the heading of the failing servers.
func AdminFedFailing(l Lang) string { return l.text().adminFedFailing() }

// AdminFedBlocked is the heading of the blocked servers.
func AdminFedBlocked(l Lang) string { return l.text().adminFedBlocked() }

// AdminFedAllowed is the heading of the allowed servers.
func AdminFedAllowed(l Lang) string { return l.text().adminFedAllowed() }

// AdminFedNoneBlocked says no server is blocked.
func AdminFedNoneBlocked(l Lang) string { return l.text().adminFedNoneBlocked() }

// AdminFedNoneAllowed says no server is allowed.
func AdminFedNoneAllowed(l Lang) string { return l.text().adminFedNoneAllowed() }

// AdminFedServerLabel is the label of the field of a server's name.
func AdminFedServerLabel(l Lang) string { return l.text().adminFedServerLabel() }

// AdminFedServerHint is the hint of that field.
func AdminFedServerHint(l Lang) string { return l.text().adminFedServerHint() }

// AdminFedBlockLegend is the legend of the form that starts a block.
func AdminFedBlockLegend(l Lang) string { return l.text().adminFedBlockLegend() }

// AdminFedAllowLegend is the legend of the form that allows a server.
func AdminFedAllowLegend(l Lang) string { return l.text().adminFedAllowLegend() }

// AdminFedContinue is the button that goes on to confirm a block.
func AdminFedContinue(l Lang) string { return l.text().adminFedContinue() }

// AdminFedAllow is the button that allows a server.
func AdminFedAllow(l Lang) string { return l.text().adminFedAllow() }

// AdminFedFull says the lists are full.
func AdminFedFull(l Lang) string { return l.text().adminFedFull() }

// AdminDoneBlocked says a server was blocked.
func AdminDoneBlocked(l Lang) string { return l.text().adminDoneBlocked() }

// AdminDoneUnblocked says a block was lifted.
func AdminDoneUnblocked(l Lang) string { return l.text().adminDoneUnblocked() }

// AdminDoneAllowed says a server was allowed.
func AdminDoneAllowed(l Lang) string { return l.text().adminDoneAllowed() }

// AdminDoneDisallowed says a server was taken off the allowed servers.
func AdminDoneDisallowed(l Lang) string { return l.text().adminDoneDisallowed() }

// AdminMessagesOff says the messages page has no form because the site sends no email.
func AdminMessagesOff(l Lang) string { return l.text().adminMessagesOff() }

// AdminMessageToLegend is the legend of the choice of who gets a message.
func AdminMessageToLegend(l Lang) string { return l.text().adminMessageToLegend() }

// AdminMessageEvery is the choice of every account.
func AdminMessageEvery(l Lang) string { return l.text().adminMessageEvery() }

// AdminMessageOne is the choice of one account.
func AdminMessageOne(l Lang) string { return l.text().adminMessageOne() }

// AdminMessageUsername is the label of the field of the one account's username.
func AdminMessageUsername(l Lang) string { return l.text().adminMessageUsername() }

// AdminMessageSubject is the label of the subject.
func AdminMessageSubject(l Lang) string { return l.text().adminMessageSubject() }

// AdminMessageBody is the label of the message's text.
func AdminMessageBody(l Lang) string { return l.text().adminMessageBody() }

// AdminMessagePreview heads the preview of a message.
func AdminMessagePreview(l Lang) string { return l.text().adminMessagePreview() }

// AdminMessageNoRecipient says the one account named cannot get the message.
func AdminMessageNoRecipient(l Lang) string { return l.text().adminMessageNoRecipient() }

// AdminMessageNobody says no account could get the message.
func AdminMessageNobody(l Lang) string { return l.text().adminMessageNobody() }

// AdminMessageNeedsOne says the one account's username is missing.
func AdminMessageNeedsOne(l Lang) string { return l.text().adminMessageNeedsOne() }

// AdminDoneMessage says a message was queued.
func AdminDoneMessage(l Lang) string { return l.text().adminDoneMessage() }

// AdminHistoryNone says the history is empty.
func AdminHistoryNone(l Lang) string { return l.text().adminHistoryNone() }

// AdminPageTheirs labels the text another admin saved.
func AdminPageTheirs(l Lang) string { return l.text().adminPageTheirs() }

// AdminPageYours labels the text the admin typed.
func AdminPageYours(l Lang) string { return l.text().adminPageYours() }

// AdminDonePage says a page was saved.
func AdminDonePage(l Lang) string { return l.text().adminDonePage() }

// AdminBlockConfirm asks to confirm the block of the server host, saying
// how many followers it removes, followers, from every blog.
func AdminBlockConfirm(l Lang, host string, followers int) string {
	return l.text().adminBlockConfirm(host, followers, l.form(followers))
}

// AdminSendTo is the button that sends a message to the one account
// username.
func AdminSendTo(l Lang, username string) string { return l.text().adminSendTo(username) }

// AdminPageHint says where the page at path is shown, and that an empty
// page is not there.
func AdminPageHint(l Lang, path string) string { return l.text().adminPageHint(path) }

// SettingChoice is one of the values a setting of the site takes, as the
// settings page offers it: Value, which the form sends, and Words, its
// label.
type SettingChoice struct {
	Value, Words string
}

// AdminSettingLabel is the plain label of the site's setting named name,
// which the settings page shows before the name: the name itself for a
// name no label is written for.
func AdminSettingLabel(l Lang, name string) string { return l.text().adminSettingLabel(name) }

// AdminSettingChoices returns the values the setting named name takes, in
// the order the settings page offers them, each with its words; none for a
// setting typed in as text.
func AdminSettingChoices(l Lang, name string) []SettingChoice {
	return l.text().adminSettingChoices(name)
}

// AdminSettingTextHint says what the setting named name takes, for a
// setting typed in as text; "" for one with choices.
func AdminSettingTextHint(l Lang, name string) string { return l.text().adminSettingTextHint(name) }

// AdminFedFailingSince names a server that has not accepted deliveries
// since the day of since.
func AdminFedFailingSince(l Lang, host string, since time.Time) string {
	return l.text().adminFedFailingSince(host, since)
}

// AdminFedUnblock is the button that lifts the block on the server host.
func AdminFedUnblock(l Lang, host string) string { return l.text().adminFedUnblock(host) }

// AdminFedDisallow is the button that takes the server host off the
// allowed servers.
func AdminFedDisallow(l Lang, host string) string { return l.text().adminFedDisallow(host) }

// AdminEmbedRemove is the button that removes the host from the embed
// hosts.
func AdminEmbedRemove(l Lang, host string) string { return l.text().adminEmbedRemove(host) }

// AdminMessageSubjectProblem says what a message's subject needs: from 1
// to max characters.
func AdminMessageSubjectProblem(l Lang, maxChars int) string {
	return l.text().adminMessageSubjectProblem(maxChars)
}

// AdminMessageBodyProblem says what a message's text needs: some text, and
// at most kib KiB.
func AdminMessageBodyProblem(l Lang, kib int) string { return l.text().adminMessageBodyProblem(kib) }

// AdminHistoryWho names who made the change e records: the command line,
// the admin by their username, or by their public ID once their account
// is gone.
func AdminHistoryWho(l Lang, e app.Entry) string { return l.text().adminHistoryWho(e) }

// AdminHistoryDid says what e's change did, up to what it was done to.
func AdminHistoryDid(l Lang, e app.Entry) string { return l.text().adminHistoryDid(e) }

// AdminHistoryTarget names what e's change was made to: a site page by
// its title, anything else by its name, or
// by the start of its public ID once it is gone; "" for a change that was
// made to nothing in particular.
func AdminHistoryTarget(l Lang, e app.Entry) string { return l.text().adminHistoryTarget(e) }

// AdminHistoryDetail ends the line of e: what follows the name of a
// server taken off the allowed servers, or the old and the new value of a
// setting or a role, then the reason, when it has one; "" for none.
func AdminHistoryDetail(l Lang, e app.Entry) string { return l.text().adminHistoryDetail(e) }

// AdminSettingRefused says the setting name refuses value, which the
// settings page shows beside it, by the setting's label: for a setting
// typed in as text, with what it takes.
func AdminSettingRefused(l Lang, name, value string) string {
	return l.text().adminSettingRefused(name, value)
}

// The import page's texts.

// ImportFilesLink is the posts page's link to a blog's import page.
func ImportFilesLink(l Lang) string { return l.text().importFilesLink() }

// ImportTitle heads the import page of the blog titled blog, and names
// it.
func ImportTitle(l Lang, blog string) string { return l.text().importTitle(blog) }

// ImportFilesLabel labels the field the files are chosen in.
func ImportFilesLabel(l Lang) string { return l.text().importFilesLabel() }

// ImportFilesHint says which files the field takes, and how many, most.
func ImportFilesHint(l Lang, most int) string { return l.text().importFilesHint(most) }

// ImportDraftsOnly says each file becomes a draft, and nothing is
// published.
func ImportDraftsOnly(l Lang) string { return l.text().importDraftsOnly() }

// ImportTimeLimit says how many seconds sending the files may take, most,
// and what to do on a slow connection.
func ImportTimeLimit(l Lang, seconds int) string {
	return l.text().importTimeLimit(seconds, l.form(seconds))
}

// ImportButton is the button that imports the files chosen.
func ImportButton(l Lang) string { return l.text().importButton() }

// ImportResultTitle heads the result of an import into the blog titled
// blog: how many files made a draft, made, and how many were refused.
func ImportResultTitle(l Lang, blog string, made, refused int) string {
	return l.text().importResultTitle(blog, made, refused)
}

// ImportMade says a file made a draft.
func ImportMade(l Lang) string { return l.text().importMade() }

// ImportRefused says a file made no draft.
func ImportRefused(l Lang) string { return l.text().importRefused() }

// ImportEditDraft links to the draft a file made, a post.
func ImportEditDraft(l Lang) string { return l.text().importEditDraft() }

// ImportEditPage links to the draft a file made, a page.
func ImportEditPage(l Lang) string { return l.text().importEditPage() }

// ImportKeysNotUsed names the keys of a file's front matter that nothing
// read.
func ImportKeysNotUsed(l Lang, keys []string) string { return l.text().importKeysNotUsed(keys) }

// ImportTagsLeftOut names the tags of a file's front matter that are no
// hashtag.
func ImportTagsLeftOut(l Lang, tags []string) string { return l.text().importTagsLeftOut(tags) }

// ImportFrontMatterUnread says a file's front matter could not be read,
// so it is part of the draft's text.
func ImportFrontMatterUnread(l Lang) string { return l.text().importFrontMatterUnread() }

// ImportNotText says a file is not text.
func ImportNotText(l Lang) string { return l.text().importNotText() }

// ImportTooLarge says a file is too large.
func ImportTooLarge(l Lang) string { return l.text().importTooLarge() }

// ImportEnding says which endings an imported file's name may have.
func ImportEnding(l Lang) string { return l.text().importEnding() }

// ImportExtraCopy says a file is an export's extra copy of a published
// or scheduled text.
func ImportExtraCopy(l Lang) string { return l.text().importExtraCopy() }

// ImportPostsLimit says the blog has as many posts as it may have.
func ImportPostsLimit(l Lang) string { return l.text().importPostsLimit() }

// ImportPagesLimit says the blog has as many pages as it may have.
func ImportPagesLimit(l Lang) string { return l.text().importPagesLimit() }

// ImportValueRefused says what the editor says of a refused value, line,
// after the name of its front matter key, key.
func ImportValueRefused(l Lang, key, line string) string {
	return l.text().importValueRefused(key, line)
}

// ImportTooMuch refuses a form of more files than files, or more than mb
// megabytes.
func ImportTooMuch(l Lang, files, mb int) string { return l.text().importTooMuch(files, mb) }

// ImportNoFile refuses a form with no file chosen.
func ImportNoFile(l Lang) string { return l.text().importNoFile() }

// MailAppSubject names the site where an app was approved.
func MailAppSubject(l Lang, site string) string { return l.text().mailAppSubject(site) }

// MailAppBody names the approved app, its access and the way to revoke it.
func MailAppBody(l Lang, t app.TokenInfo, host, base string) string {
	return l.text().mailAppBody(t, host, base)
}

// ConsentTitle gives the title text on the app approval page.
func ConsentTitle(l Lang) string { return l.text().consentTitle() }

// ConsentErrorTitle gives the errortitle text on the app approval page.
func ConsentErrorTitle(l Lang) string { return l.text().consentErrorTitle() }

// ConsentUnnamed gives the unnamed text on the app approval page.
func ConsentUnnamed(l Lang) string { return l.text().consentUnnamed() }

// ConsentLoopback gives the loopback text on the app approval page.
func ConsentLoopback(l Lang) string { return l.text().consentLoopback() }

// ConsentLegend gives the legend text on the app approval page.
func ConsentLegend(l Lang) string { return l.text().consentLegend() }

// ConsentAllow gives the allow text on the app approval page.
func ConsentAllow(l Lang) string { return l.text().consentAllow() }

// ConsentRefuse gives the refuse text on the app approval page.
func ConsentRefuse(l Lang) string { return l.text().consentRefuse() }

// ConsentIdentity gives the identity text on the app approval page.
func ConsentIdentity(l Lang) string { return l.text().consentIdentity() }

// ConsentProfile gives the profile text on the app approval page.
func ConsentProfile(l Lang) string { return l.text().consentProfile() }

// ConsentIdentify gives the identify text on the app approval page.
func ConsentIdentify(l Lang) string { return l.text().consentIdentify() }

// ConsentReturn gives the return text on the app approval page.
func ConsentReturn(l Lang, address string) string { return l.text().consentReturn(address) }

// ConsentElsewhere gives the elsewhere text on the app approval page.
func ConsentElsewhere(l Lang, home, host string) string { return l.text().consentElsewhere(home, host) }

// ConsentLimit gives the limit text on the app approval page.
func ConsentLimit(l Lang, n int) string { return l.text().consentLimit(n) }

// ConsentUnknown gives the unknown text on the app approval page.
func ConsentUnknown(l Lang, names []string) string { return l.text().consentUnknown(names) }

// ConsentHeading names the app and the blog when only one is eligible.
func ConsentHeading(l Lang, c app.Consent) string { return l.text().consentHeading(c) }

// ConsentProblem explains a local refusal.
func ConsentProblem(l Lang, why app.ConsentFault) string { return l.text().consentProblem(why) }

// AppTokenName identifies the app that received a token, even if unnamed.
func AppTokenName(l Lang, name, host string) string { return l.text().appTokenName(name, host) }

// TokenAppsOff explains why the site's app tokens cannot be used.
func TokenAppsOff(l Lang) string { return l.text().tokenAppsOff() }

// CardRead labels the link from a framed card to its post.
func CardRead(l Lang) string { return l.text().cardRead() }

// CardUnavailable stands in for every post the public cannot read.
func CardUnavailable(l Lang) string { return l.text().cardUnavailable() }
