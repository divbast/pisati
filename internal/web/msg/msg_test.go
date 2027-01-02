// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package msg_test

import (
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// messages is every message without arguments, by its function's name.
var messages = map[string]func(msg.Lang) string{
	"CardRead":               msg.CardRead,
	"CardUnavailable":        msg.CardUnavailable,
	"SiteName":               msg.SiteName,
	"SkipToContent":          msg.SkipToContent,
	"ThemeLabel":             msg.ThemeLabel,
	"ThemeLight":             msg.ThemeLight,
	"ThemeDark":              msg.ThemeDark,
	"ThemeAuto":              msg.ThemeAuto,
	"SignInLink":             msg.SignInLink,
	"SignInTitle":            msg.SignInTitle,
	"UsernameLabel":          msg.UsernameLabel,
	"PasswordLabel":          msg.PasswordLabel,
	"SignInButton":           msg.SignInButton,
	"NotFoundTitle":          msg.NotFoundTitle,
	"NotFoundBody":           msg.NotFoundBody,
	"ForbiddenTitle":         msg.ForbiddenTitle,
	"ForbiddenBody":          msg.ForbiddenBody,
	"InvalidTitle":           msg.InvalidTitle,
	"ConflictTitle":          msg.ConflictTitle,
	"ConflictBody":           msg.ConflictBody,
	"TooManyTitle":           msg.TooManyTitle,
	"TooManyBody":            msg.TooManyBody,
	"ServerErrorTitle":       msg.ServerErrorTitle,
	"ServerErrorBody":        msg.ServerErrorBody,
	"BackHome":               msg.BackHome,
	"SignOutButton":          msg.SignOutButton,
	"SecurityTitle":          msg.SecurityTitle,
	"WritingHeading":         msg.WritingHeading,
	"EditorLegend":           msg.EditorLegend,
	"EditorPadLabel":         msg.EditorPadLabel,
	"EditorRichLabel":        msg.EditorRichLabel,
	"EditorHelp":             msg.EditorHelp,
	"OpenRich":               msg.OpenRich,
	"OpenPad":                msg.OpenPad,
	"RichCodeFont":           msg.RichCodeFont,
	"RichSaveRefused":        msg.RichSaveRefused,
	"RichDifferent":          msg.RichDifferent,
	"RichFailed":             msg.RichFailed,
	"RichHint":               msg.RichHint,
	"RichFiles":              msg.RichFiles,
	"RichStopped":            msg.RichStopped,
	"RichCodeStale":          msg.RichCodeStale,
	"RichOneLine":            msg.RichOneLine,
	"RichTyped":              msg.RichTyped,
	"RichSwitchRefused":      msg.RichSwitchRefused,
	"RichReadBack":           msg.RichReadBack,
	"RichFormatting":         msg.RichFormatting,
	"RichBold":               msg.RichBold,
	"RichItalic":             msg.RichItalic,
	"RichStrike":             msg.RichStrike,
	"RichHeading":            msg.RichHeading,
	"RichHeadingOne":         msg.RichHeadingOne,
	"RichHeadingSix":         msg.RichHeadingSix,
	"RichBulletList":         msg.RichBulletList,
	"RichOrderedList":        msg.RichOrderedList,
	"RichTaskList":           msg.RichTaskList,
	"RichQuote":              msg.RichQuote,
	"RichCode":               msg.RichCode,
	"RichMaths":              msg.RichMaths,
	"RichLink":               msg.RichLink,
	"RichImage":              msg.RichImage,
	"RichTable":              msg.RichTable,
	"RichFootnote":           msg.RichFootnote,
	"RichRule":               msg.RichRule,
	"RichMore":               msg.RichMore,
	"RichUndo":               msg.RichUndo,
	"RichRedo":               msg.RichRedo,
	"RichCodeBlock":          msg.RichCodeBlock,
	"RichMathsBlock":         msg.RichMathsBlock,
	"RichHTMLBlock":          msg.RichHTMLBlock,
	"RichMoreLine":           msg.RichMoreLine,
	"RichNoSignature":        msg.RichNoSignature,
	"RichEmailSignUp":        msg.RichEmailSignUp,
	"RichAddress":            msg.RichAddress,
	"RichTitle":              msg.RichTitle,
	"RichRemove":             msg.RichRemove,
	"RichCancel":             msg.RichCancel,
	"RichImageAddress":       msg.RichImageAddress,
	"RichImageProblem":       msg.RichImageProblem,
	"RichLinkProblem":        msg.RichLinkProblem,
	"RichDescription":        msg.RichDescription,
	"RichInsert":             msg.RichInsert,
	"RichColumns":            msg.RichColumns,
	"RichRows":               msg.RichRows,
	"RichAddRow":             msg.RichAddRow,
	"RichAddColumn":          msg.RichAddColumn,
	"RichDeleteRow":          msg.RichDeleteRow,
	"RichDeleteColumn":       msg.RichDeleteColumn,
	"RichAlign":              msg.RichAlign,
	"RichLeft":               msg.RichLeft,
	"RichCentre":             msg.RichCentre,
	"RichRight":              msg.RichRight,
	"RichNone":               msg.RichNone,
	"RichDeleteTable":        msg.RichDeleteTable,
	"RichTeX":                msg.RichTeX,
	"RichOwnLine":            msg.RichOwnLine,
	"RichStale":              msg.RichStale,
	"RichPlain":              msg.RichPlain,
	"RichNotOne":             msg.RichNotOne,
	"RichInTable":            msg.RichInTable,
	"RichMathsSelection":     msg.RichMathsSelection,
	"RichMathsOff":           msg.RichMathsOff,
	"RichLanguage":           msg.RichLanguage,
	"RichHTML":               msg.RichHTML,
	"RichKept":               msg.RichKept,
	"RichFootnoteLabel":      msg.RichFootnoteLabel,
	"RichFootnoteUnused":     msg.RichFootnoteUnused,
	"RichFootnoteMissing":    msg.RichFootnoteMissing,
	"RichMarkerMore":         msg.RichMarkerMore,
	"RichHeadingTwo":         msg.RichHeadingTwo,
	"RichHeadingThree":       msg.RichHeadingThree,
	"RichHeadingFour":        msg.RichHeadingFour,
	"RichHeadingFive":        msg.RichHeadingFive,
	"EditorSaved":            msg.EditorSaved,
	"SessionsHeading":        msg.SessionsHeading,
	"UnknownBrowser":         msg.UnknownBrowser,
	"UnknownSystem":          msg.UnknownSystem,
	"SessionThis":            msg.SessionThis,
	"SignInWrong":            msg.SignInWrong,
	"SecondStepTitle":        msg.SecondStepTitle,
	"SecondStepIntro":        msg.SecondStepIntro,
	"CodeLabel":              msg.CodeLabel,
	"StartOverTitle":         msg.StartOverTitle,
	"StartOverBody":          msg.StartOverBody,
	"ProveTitle":             msg.ProveTitle,
	"PasskeySignInButton":    msg.PasskeySignInButton,
	"TOTPQRLabel":            msg.TOTPQRLabel,
	"EnrolTitle":             msg.EnrolTitle,
	"EnrolIntro":             msg.EnrolIntro,
	"EnrolPasskeyButton":     msg.EnrolPasskeyButton,
	"EnrolPasswordChoice":    msg.EnrolPasswordChoice,
	"NewPasswordLabel":       msg.NewPasswordLabel,
	"NewPasswordHint":        msg.NewPasswordHint,
	"NewPasswordAgainLabel":  msg.NewPasswordAgainLabel,
	"PasswordsDiffer":        msg.PasswordsDiffer,
	"PasswordTooShort":       msg.PasswordTooShort,
	"PasswordTooLong":        msg.PasswordTooLong,
	"PasswordContextWord":    msg.PasswordContextWord,
	"SavePasswordButton":     msg.SavePasswordButton,
	"TOTPTitle":              msg.TOTPTitle,
	"TOTPIntro":              msg.TOTPIntro,
	"TOTPKeyLabel":           msg.TOTPKeyLabel,
	"ConfirmButton":          msg.ConfirmButton,
	"TOTPWrong":              msg.TOTPWrong,
	"RecoveryTitle":          msg.RecoveryTitle,
	"RecoveryIntro":          msg.RecoveryIntro,
	"RecoverySavedLabel":     msg.RecoverySavedLabel,
	"RecoverySavedRequired":  msg.RecoverySavedRequired,
	"FinishButton":           msg.FinishButton,
	"ProveIntro":             msg.ProveIntro,
	"ProveThenPasskeyIntro":  msg.ProveThenPasskeyIntro,
	"RecoverTitle":           msg.RecoverTitle,
	"RecoverIntro":           msg.RecoverIntro,
	"WaitingTitle":           msg.WaitingTitle,
	"WaitingBody":            msg.WaitingBody,
	"ConfirmWrong":           msg.ConfirmWrong,
	"ConfirmWithPasskey":     msg.ConfirmWithPasskey,
	"ContinueButton":         msg.ContinueButton,
	"DeadLinkTitle":          msg.DeadLinkTitle,
	"LinkResetTitle":         msg.LinkResetTitle,
	"LinkIntro":              msg.LinkIntro,
	"LinkDead":               msg.LinkDead,
	"SignUpLink":             msg.SignUpLink,
	"SignupTitle":            msg.SignupTitle,
	"SignupClosed":           msg.SignupClosed,
	"SignupApprovalIntro":    msg.SignupApprovalIntro,
	"NoteLabel":              msg.NoteLabel,
	"NoteHint":               msg.NoteHint,
	"ApplyButton":            msg.ApplyButton,
	"InviteTitle":            msg.InviteTitle,
	"InviteIntro":            msg.InviteIntro,
	"InviteDead":             msg.InviteDead,
	"InvitesTitle":           msg.InvitesTitle,
	"MakeInviteButton":       msg.MakeInviteButton,
	"ExpiresLabel":           msg.ExpiresLabel,
	"Expiry1Day":             msg.Expiry1Day,
	"Expiry7Days":            msg.Expiry7Days,
	"Expiry30Days":           msg.Expiry30Days,
	"UsesLabel":              msg.UsesLabel,
	"InviteLinkShownOnce":    msg.InviteLinkShownOnce,
	"InviteEnded":            msg.InviteEnded,
	"WithdrawButton":         msg.WithdrawButton,
	"ExportLink":             msg.ExportLink,
	"DeleteLink":             msg.DeleteLink,
	"ExportTitle":            msg.ExportTitle,
	"ExportIntro":            msg.ExportIntro,
	"DownloadButton":         msg.DownloadButton,
	"ExportReadme":           msg.ExportReadme,
	"DeleteTitle":            msg.DeleteTitle,
	"DeleteIntro":            msg.DeleteIntro,
	"DeleteExportFirst":      msg.DeleteExportFirst,
	"DeleteConfirmLabel":     msg.DeleteConfirmLabel,
	"DeleteButton":           msg.DeleteButton,
	"DeleteMismatch":         msg.DeleteMismatch,
	"DeleteOwner":            msg.DeleteOwner,
	"DeletedTitle":           msg.DeletedTitle,
	"DeletedBody":            msg.DeletedBody,
	"PreviewDraft":           msg.PreviewDraft,
	"PreviewChanges":         msg.PreviewChanges,
	"PreviewShared":          msg.PreviewShared,
	"BackToEditing":          msg.BackToEditing,
	"ShareDeadBody":          msg.ShareDeadBody,
	"Untitled":               msg.Untitled,
	"Saving":                 msg.Saving,
	"KeptOffline":            msg.KeptOffline,
	"OtherTab":               msg.OtherTab,
	"NewerElsewhere":         msg.NewerElsewhere,
	"NotSavedYet":            msg.NotSavedYet,
	"NewPostKept":            msg.NewPostKept,
	"UseItButton":            msg.UseItButton,
	"DiscardItButton":        msg.DiscardItButton,
	"CompareLink":            msg.CompareLink,
	"DiffRemoved":            msg.DiffRemoved,
	"DiffAdded":              msg.DiffAdded,
	"NoChanges":              msg.NoChanges,
	"OnlySpacingChanged":     msg.OnlySpacingChanged,
	"RestoreButton":          msg.RestoreButton,
	"RestoreHint":            msg.RestoreHint,
	"LandingSignIn":          msg.LandingSignIn,
	"LandingSignUp":          msg.LandingSignUp,
	"LandingReader":          msg.LandingReader,
	"ReaderTitle":            msg.ReaderTitle,
	"SitePageAbout":          msg.SitePageAbout,
	"SitePagePrivacy":        msg.SitePagePrivacy,
	"ReaderEmpty":            msg.ReaderEmpty,
	"SiteBarAccount":         msg.SiteBarAccount,
	"SiteBarLabel":           msg.SiteBarLabel,
	"ReadMore":               msg.ReadMore,
	"PagingLabel":            msg.PagingLabel,
	"NewerPosts":             msg.NewerPosts,
	"OlderPosts":             msg.OlderPosts,
	"NoPostsYet":             msg.NoPostsYet,
	"ArchiveLink":            msg.ArchiveLink,
	"ArchiveHeading":         msg.ArchiveHeading,
	"PreviousInNovel":        msg.PreviousInNovel,
	"NextInNovel":            msg.NextInNovel,
	"PostNavLabel":           msg.PostNavLabel,
	"EditThisPost":           msg.EditThisPost,
	"OpenPostsList":          msg.OpenPostsList,
	"BusyTitle":              msg.BusyTitle,
	"BusyBody":               msg.BusyBody,
	"SearchLabel":            msg.SearchLabel,
	"SearchButton":           msg.SearchButton,
	"SearchOwnTitle":         msg.SearchOwnTitle,
	"SearchPrompt":           msg.SearchPrompt,
	"SearchTooLong":          msg.SearchTooLong,
	"SearchTooSlow":          msg.SearchTooSlow,
	"SearchKindPage":         msg.SearchKindPage,
	"SearchStateDraft":       msg.SearchStateDraft,
	"SearchStateScheduled":   msg.SearchStateScheduled,
	"SearchStatePublished":   msg.SearchStatePublished,
	"PostsSearchLabel":       msg.PostsSearchLabel,
	"PostsNewer":             msg.PostsNewer,
	"PostsOlder":             msg.PostsOlder,
	"UnlockBody":             msg.UnlockBody,
	"UnlockPasswordLabel":    msg.UnlockPasswordLabel,
	"UnlockButton":           msg.UnlockButton,
	"UnlockWrong":            msg.UnlockWrong,
	"FollowersEmpty":         msg.FollowersEmpty,
	"FollowerAccount":        msg.FollowerAccount,
	"FollowerServer":         msg.FollowerServer,
	"FollowerActions":        msg.FollowerActions,
	"FollowerRemove":         msg.FollowerRemove,
	"FollowerBlock":          msg.FollowerBlock,
	"BlockedHeading":         msg.BlockedHeading,
	"BlockedEmpty":           msg.BlockedEmpty,
	"FollowerUnblock":        msg.FollowerUnblock,
	"BlocksFull":             msg.BlocksFull,
	"FollowersNewer":         msg.FollowersNewer,
	"FollowersOlder":         msg.FollowersOlder,
	"FediverseHeading":       msg.FediverseHeading,
	"GopherHeading":          msg.GopherHeading,
	"GopherLabel":            msg.GopherLabel,
	"GopherHint":             msg.GopherHint,
	"GopherNotSetUp":         msg.GopherNotSetUp,
	"GopherNotServed":        msg.GopherNotServed,
	"FediverseOffSite":       msg.FediverseOffSite,
	"FediverseOffVisibility": msg.FediverseOffVisibility,
	"FediverseHidden":        msg.FediverseHidden,
	"BlogSuspended":          msg.BlogSuspended,
	"MailRelayTestSubject":   msg.MailRelayTestSubject,
	"MailReadFullPost":       msg.MailReadFullPost,
	"MailUnsubscribe":        msg.MailUnsubscribe,

	// The subscribe form and its pages.
	"SubscribeHeading":          msg.SubscribeHeading,
	"SubscribeLabel":            msg.SubscribeLabel,
	"SubscribeButton":           msg.SubscribeButton,
	"SubscribeInvalid":          msg.SubscribeInvalid,
	"SubscribeSentTitle":        msg.SubscribeSentTitle,
	"SubscriptionConfirmButton": msg.SubscriptionConfirmButton,
	"SubscribeAsMember":         msg.SubscribeAsMember,
	"SubscribedAsMember":        msg.SubscribedAsMember,
	"SubscribeNeedsAddress":     msg.SubscribeNeedsAddress,
	"SubscribeMemberFull":       msg.SubscribeMemberFull,

	// The subscribers page and the unsubscribe page.
	"SubscribersEmpty":  msg.SubscribersEmpty,
	"SubscriberColumn":  msg.SubscriberColumn,
	"SubscribersLink":   msg.SubscribersLink,
	"SubscriberSince":   msg.SubscriberSince,
	"SubscriberActions": msg.SubscriberActions,
	"SubscriberRemove":  msg.SubscriberRemove,
	"SubscriberRemoved": msg.SubscriberRemoved,
	"SubscribersExport": msg.SubscribersExport,
	"SubscribersNewer":  msg.SubscribersNewer,
	"SubscribersOlder":  msg.SubscribersOlder,
	"UnsubscribeTitle":  msg.UnsubscribeTitle,
	"UnsubscribeBody":   msg.UnsubscribeBody,
	"UnsubscribeButton": msg.UnsubscribeButton,
	"Unsubscribed":      msg.Unsubscribed,

	// A post's email page.
	"PostEmailLink":              msg.PostEmailLink,
	"PostEmailNotYet":            msg.PostEmailNotYet,
	"PostEmailNever":             msg.PostEmailNever,
	"PostEmailSkip":              msg.PostEmailSkip,
	"PostEmailSkipSave":          msg.PostEmailSkipSave,
	"PostEmailTest":              msg.PostEmailTest,
	"PostEmailTestNoAddress":     msg.PostEmailTestNoAddress,
	"PostEmailTestTooMany":       msg.PostEmailTestTooMany,
	"DropMailOff":                msg.DropMailOff,
	"DropSiteOff":                msg.DropSiteOff,
	"DropBlogOff":                msg.DropBlogOff,
	"DropNotPublic":              msg.DropNotPublic,
	"DropWriterOff":              msg.DropWriterOff,
	"DropSkipped":                msg.DropSkipped,
	"DropRelayFailing":           msg.DropRelayFailing,
	"AdminLink":                  msg.AdminLink,
	"AdminOverview":              msg.AdminOverview,
	"AdminAccounts":              msg.AdminAccounts,
	"AdminWaiting":               msg.AdminWaiting,
	"AdminAttention":             msg.AdminAttention,
	"AdminThisSite":              msg.AdminThisSite,
	"AdminNothingWaiting":        msg.AdminNothingWaiting,
	"AdminNothingNeedsAttention": msg.AdminNothingNeedsAttention,
	"AdminOwnership":             msg.AdminOwnership,
	"AdminOwnershipIntro":        msg.AdminOwnershipIntro,
	"AdminOwnershipButton":       msg.AdminOwnershipButton,
	"AdminSignups":               msg.AdminSignups,
	"AdminNoSignups":             msg.AdminNoSignups,
	"AdminApprove":               msg.AdminApprove,
	"AdminDecline":               msg.AdminDecline,
	"RoleLabel":                  msg.RoleLabel,
	"StateLabel":                 msg.StateLabel,
	"MadeLabel":                  msg.MadeLabel,
	"AnyChoice":                  msg.AnyChoice,
	"FilterButton":               msg.FilterButton,
	"NextPage":                   msg.NextPage,
	"AdminNoAccounts":            msg.AdminNoAccounts,
	"AdminNoAddress":             msg.AdminNoAddress,
	"AdminNoReset":               msg.AdminNoReset,
	"AdminBlogsHeading":          msg.AdminBlogsHeading,
	"AdminBlogsHeld":             msg.AdminBlogsHeld,
	"AdminAllowBlogs":            msg.AdminAllowBlogs,
	"AdminChangeRole":            msg.AdminChangeRole,
	"AdminTurnOff":               msg.AdminTurnOff,
	"AdminTurnOn":                msg.AdminTurnOn,
	"AdminSignOut":               msg.AdminSignOut,
	"AdminDeleteAccount":         msg.AdminDeleteAccount,
	"AdminDeleteIntro":           msg.AdminDeleteIntro,
	"AdminInvitesNone":           msg.AdminInvitesNone,
	"AdminDoneRole":              msg.AdminDoneRole,
	"AdminDoneOff":               msg.AdminDoneOff,
	"AdminDoneOn":                msg.AdminDoneOn,
	"AdminDoneSignedOut":         msg.AdminDoneSignedOut,
	"AdminDoneBlogs":             msg.AdminDoneBlogs,
	"AdminDoneDeleted":           msg.AdminDoneDeleted,
	"AdminDoneOwnership":         msg.AdminDoneOwnership,
	"AdminDoneApproved":          msg.AdminDoneApproved,
	"AdminDoneDeclined":          msg.AdminDoneDeclined,
	"AdminDoneWithdrawn":         msg.AdminDoneWithdrawn,
	"AdminHideText":              msg.AdminHideText,
	"AdminSuspendText":           msg.AdminSuspendText,
	"AdminLift":                  msg.AdminLift,
	"AdminReasonLabel":           msg.AdminReasonLabel,
	"AdminHideButton":            msg.AdminHideButton,
	"AdminSuspendButton":         msg.AdminSuspendButton,
	"AdminReportPosts":           msg.AdminReportPosts,
	"AdminReportUnreadable":      msg.AdminReportUnreadable,
	"AdminReportClose":           msg.AdminReportClose,
	"AdminReportReopen":          msg.AdminReportReopen,
	"AdminNoReports":             msg.AdminNoReports,
	"AdminSearchNav":             msg.AdminSearchNav,
	"AdminSearchHintAccounts":    msg.AdminSearchHintAccounts,
	"AdminSearchHintBlogs":       msg.AdminSearchHintBlogs,
	"AdminSearchHintPosts":       msg.AdminSearchHintPosts,
	"AdminNothingMatches":        msg.AdminNothingMatches,
	"AdminReportsTitle":          msg.AdminReportsTitle,
	"AdminReportsClosedLink":     msg.AdminReportsClosedLink,
	"AdminReportsOpenLink":       msg.AdminReportsOpenLink,
	"AdminNoClosedReports":       msg.AdminNoClosedReports,
	"AdminBlogLabel":             msg.AdminBlogLabel,
	"AdminArrivedLabel":          msg.AdminArrivedLabel,
	"AdminStandingLabel":         msg.AdminStandingLabel,
	"AdminWriterLabel":           msg.AdminWriterLabel,
	"AdminNoBlogs":               msg.AdminNoBlogs,
	"AdminNoPublished":           msg.AdminNoPublished,
	"AdminSearchTextLabel":       msg.AdminSearchTextLabel,
	"AdminSearchKindLegend":      msg.AdminSearchKindLegend,
	"AdminStateOpen":             msg.AdminStateOpen,
	"AdminStateClosed":           msg.AdminStateClosed,
	"AdminDoneStanding":          msg.AdminDoneStanding,
	"AdminDoneReportClosed":      msg.AdminDoneReportClosed,
	"AdminDoneReportReopened":    msg.AdminDoneReportReopened,
}

func TestEveryMessageHasText(t *testing.T) {
	t.Parallel()

	for name, text := range messages {
		got := text(msg.English)
		if got == "" || strings.TrimSpace(got) != got {
			t.Errorf("%s(English) = %q, want text with no space at either end", name, got)
		}
	}
}

func TestEnglishIsTheZeroLang(t *testing.T) {
	t.Parallel()

	var zero msg.Lang
	if zero != msg.English {
		t.Errorf("the zero Lang is %v, want English", zero)
	}
	if got := msg.English.Code(); got != "en" {
		t.Errorf("English.Code() = %q, want en", got)
	}
}

func TestPageTitle(t *testing.T) {
	t.Parallel()

	if got, want := msg.PageTitle(msg.English, "Sign in", "Riverside"), "Sign in · Riverside"; got != want {
		t.Errorf("PageTitle(English, %q, %q) = %q, want %q", "Sign in", "Riverside", got, want)
	}
}

func TestInvalidReasonGivesEachReasonItsOwnText(t *testing.T) {
	t.Parallel()

	reasons := []app.Reason{
		app.Required, app.TooShort, app.TooLong, app.NotAllowed, app.Malformed, app.Taken, app.Wrong, app.Expired,
		app.Mismatch,
	}
	seen := map[string]app.Reason{}
	for _, r := range reasons {
		got := msg.InvalidReason(msg.English, r)
		if got == "" {
			t.Errorf("InvalidReason(English, %v) is empty", r)
		}
		if other, ok := seen[got]; ok {
			t.Errorf("InvalidReason gives %v and %v the same text, %q", other, r, got)
		}
		seen[got] = r
	}
	// The zero Reason, and one outside the set, get a text of their own
	// that no rule has.
	for _, r := range []app.Reason{0, app.Mismatch + 1} {
		got := msg.InvalidReason(msg.English, r)
		if got == "" {
			t.Errorf("InvalidReason(English, %d) is empty", r)
		}
		if other, ok := seen[got]; ok {
			t.Errorf("InvalidReason(English, %d) = %q, the text of %v", r, got, other)
		}
	}
}

func TestInvalidReasonApprovedTexts(t *testing.T) {
	t.Parallel()

	for r, want := range map[app.Reason]string{
		app.Taken:    "That username is taken. Choose another.",
		app.Wrong:    "That isn't right. Check it and try again.",
		app.Expired:  "This has expired.",
		app.Mismatch: "That doesn't match.",
	} {
		if got := msg.InvalidReason(msg.English, r); got != want {
			t.Errorf("InvalidReason(English, %v) = %q, want %q", r, got, want)
		}
	}
}

func TestSessionTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"SignOutButton":   {msg.SignOutButton(en), "Sign out"},
		"SecurityTitle":   {msg.SecurityTitle(en), "Sign-in and security"},
		"SessionsHeading": {msg.SessionsHeading(en), "Where you're signed in"},
		"UnknownBrowser":  {msg.UnknownBrowser(en), "Unknown browser"},
		"UnknownSystem":   {msg.UnknownSystem(en), "an unknown system"},
		"SessionThis":     {msg.SessionThis(en), "This browser"},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
	at := time.Date(2026, 11, 26, 14, 5, 59, 0, time.FixedZone("AEDT", 11*60*60))
	for name, c := range map[string]struct{ got, want string }{
		"DateTime":        {msg.DateTime(en, at), "26 November 2026, 03:05 UTC"},
		"SessionSignedIn": {msg.SessionSignedIn(en, at), "Signed in 26 November 2026, 03:05 UTC"},
		"SessionLastUsed": {msg.SessionLastUsed(en, at), "Last used 26 November 2026, 03:05 UTC"},
		"SessionAgent":    {msg.SessionAgent(en, auth.Agent{Browser: auth.BrowserFirefox, System: auth.SystemMacOS}), "Firefox on macOS"},
		"SessionAgent of an unknown browser": {
			msg.SessionAgent(en, auth.Agent{System: auth.SystemLinux}), "Unknown browser on Linux",
		},
		"SessionAgent of an unknown system": {
			msg.SessionAgent(en, auth.Agent{Browser: auth.BrowserSamsung}), "Samsung Internet on an unknown system",
		},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", name, c.got, c.want)
		}
	}
	if got := msg.DateTime(en, time.Date(2026, 1, 5, 9, 7, 0, 0, time.UTC)); got != "5 January 2026, 09:07 UTC" {
		t.Errorf("DateTime of a day with one digit = %q, want 5 January 2026, 09:07 UTC", got)
	}
}

// TestSecondStepWrongCounts: the count of tries left takes its plural
// form by CLDR's rules for English: one for 1, other for every other
// count, 0 among them.
func TestSecondStepWrongCounts(t *testing.T) {
	t.Parallel()

	for n, want := range map[int]string{
		1:  "That code is wrong. You have 1 more try.",
		2:  "That code is wrong. You have 2 more tries.",
		4:  "That code is wrong. You have 4 more tries.",
		0:  "That code is wrong. You have 0 more tries.",
		11: "That code is wrong. You have 11 more tries.",
		21: "That code is wrong. You have 21 more tries.",
	} {
		if got := msg.SecondStepWrong(msg.English, n); got != want {
			t.Errorf("SecondStepWrong(English, %d) = %q, want %q", n, got, want)
		}
	}
	// A count below 0, which no caller gives, still gets a form, by its
	// absolute value, as CLDR judges a count, and is written as it is; so
	// does the one whose absolute value no int holds.
	for n, want := range map[int]string{
		-1:          "That code is wrong. You have -1 more try.",
		-4:          "That code is wrong. You have -4 more tries.",
		10_000_001:  "That code is wrong. You have 10000001 more tries.",
		math.MinInt: "That code is wrong. You have " + strconv.Itoa(math.MinInt) + " more tries.",
	} {
		if got := msg.SecondStepWrong(msg.English, n); got != want {
			t.Errorf("SecondStepWrong(English, %d) = %q, want %q", n, got, want)
		}
	}
}

// TestSignInTryLaterCounts: the seconds to wait take their plural form by
// CLDR's rules for English, as the tries left do.
func TestSignInTryLaterCounts(t *testing.T) {
	t.Parallel()

	for n, want := range map[int]string{
		1:   "Too many tries. Try again in 1 second.",
		2:   "Too many tries. Try again in 2 seconds.",
		0:   "Too many tries. Try again in 0 seconds.",
		21:  "Too many tries. Try again in 21 seconds.",
		300: "Too many tries. Try again in 300 seconds.",
		-1:  "Too many tries. Try again in -1 second.",
	} {
		if got := msg.SignInTryLater(msg.English, n); got != want {
			t.Errorf("SignInTryLater(English, %d) = %q, want %q", n, got, want)
		}
	}
}

func TestSignInTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"SignInWrong":     {msg.SignInWrong(en), "The username or password is wrong."},
		"SecondStepTitle": {msg.SecondStepTitle(en), "Enter your code"},
		"SecondStepIntro": {
			msg.SecondStepIntro(en), "Enter the 6-digit code from your authenticator app, or one of your recovery codes.",
		},
		"CodeLabel":      {msg.CodeLabel(en), "Code"},
		"StartOverTitle": {msg.StartOverTitle(en), "Start again"},
		"StartOverBody": {
			msg.StartOverBody(en), "This step timed out, or it was already used. Start again from the beginning.",
		},
		"ProveTitle":          {msg.ProveTitle(en), "Confirm it's you"},
		"PasskeySignInButton": {msg.PasskeySignInButton(en), "Sign in with a passkey"},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

func TestBrowserAndSystemNames(t *testing.T) {
	t.Parallel()

	en := msg.English
	browsers := map[auth.Browser]string{
		auth.BrowserOther: "Unknown browser", auth.BrowserFirefox: "Firefox", auth.BrowserChrome: "Chrome",
		auth.BrowserSafari: "Safari", auth.BrowserEdge: "Edge", auth.BrowserOpera: "Opera",
		auth.BrowserSamsung: "Samsung Internet", auth.BrowserSamsung + 1: "Unknown browser",
	}
	for b, want := range browsers {
		if got := msg.BrowserName(en, b); got != want {
			t.Errorf("BrowserName(English, %d) = %q, want %q", b, got, want)
		}
	}
	systems := map[auth.System]string{
		auth.SystemOther: "an unknown system", auth.SystemWindows: "Windows", auth.SystemMacOS: "macOS",
		auth.SystemIOS: "iOS", auth.SystemAndroid: "Android", auth.SystemLinux: "Linux", auth.SystemChromeOS: "ChromeOS",
		auth.SystemChromeOS + 1: "an unknown system",
	}
	for s, want := range systems {
		if got := msg.SystemName(en, s); got != want {
			t.Errorf("SystemName(English, %d) = %q, want %q", s, got, want)
		}
	}
	// Every browser and system ReadAgent tells apart has a name.
	for b := auth.BrowserOther; b.String() != ""; b++ {
		if _, ok := browsers[b]; !ok {
			t.Errorf("the browser %s has no name in this test", b)
		}
	}
	for s := auth.SystemOther; s.String() != ""; s++ {
		if _, ok := systems[s]; !ok {
			t.Errorf("the system %s has no name in this test", s)
		}
	}
}

func TestNoticeTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	at := time.Date(2026, 11, 26, 14, 5, 59, 0, time.FixedZone("AEDT", 11*60*60))
	safari := auth.Agent{Browser: auth.BrowserSafari, System: auth.SystemIOS}
	for name, c := range map[string]struct{ got, want string }{
		"NoticeMethodChanged": {
			msg.NoticeMethodChanged(en, at),
			"Your sign-in methods changed on 26 November 2026, 03:05 UTC. If this wasn't you, sign out everywhere " +
				"else, then contact the site's admin.",
		},
		"NoticeRecovery": {
			msg.NoticeRecovery(en, at),
			"Someone signed in to your account with a recovery code on 26 November 2026, 03:05 UTC. If this wasn't " +
				"you, sign out everywhere else, then contact the site's admin.",
		},
		"NoticeSecondStepFailed": {
			msg.NoticeSecondStepFailed(en, at, safari),
			"Someone gave your password on 26 November 2026, 03:05 UTC, using Safari on iOS, but not the code. If " +
				"this wasn't you, change your password.",
		},
		"NoticeNewBrowser": {
			msg.NoticeNewBrowser(en, at, safari),
			"New sign-in on 26 November 2026, 03:05 UTC, using Safari on iOS. If this wasn't you, sign out " +
				"everywhere and change your password.",
		},
		"NoticeNewBrowser of an unknown browser and system": {
			msg.NoticeNewBrowser(en, at, auth.Agent{}),
			"New sign-in on 26 November 2026, 03:05 UTC, using Unknown browser on an unknown system. If this " +
				"wasn't you, sign out everywhere and change your password.",
		},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", name, c.got, c.want)
		}
	}
}

func TestEnrolTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"EnrolTitle":            {msg.EnrolTitle(en), "Set up how you sign in"},
		"EnrolIntro":            {msg.EnrolIntro(en), "Choose how you'll sign in. A passkey is the simplest and safest."},
		"EnrolPasskeyButton":    {msg.EnrolPasskeyButton(en), "Create a passkey"},
		"EnrolPasswordChoice":   {msg.EnrolPasswordChoice(en), "Use a password and an authenticator app"},
		"NewPasswordLabel":      {msg.NewPasswordLabel(en), "New password"},
		"NewPasswordHint":       {msg.NewPasswordHint(en), "At least 15 characters. Spaces are fine. Your password manager can make one."},
		"NewPasswordAgainLabel": {msg.NewPasswordAgainLabel(en), "Type the new password again"},
		"PasswordsDiffer":       {msg.PasswordsDiffer(en), "The two passwords are different."},
		"PasswordTooShort":      {msg.PasswordTooShort(en), "Use at least 15 characters."},
		"PasswordTooLong":       {msg.PasswordTooLong(en), "That password is too long."},
		"PasswordContextWord":   {msg.PasswordContextWord(en), "Don't use your username or the site's name in your password."},
		"SavePasswordButton":    {msg.SavePasswordButton(en), "Save password"},
		"TOTPTitle":             {msg.TOTPTitle(en), "Set up an authenticator app"},
		"TOTPIntro": {
			msg.TOTPIntro(en),
			"Scan this code with your authenticator app, or type the key into it. Then enter the 6-digit code it shows.",
		},
		"TOTPQRLabel":   {msg.TOTPQRLabel(en), "QR code for your authenticator app"},
		"TOTPKeyLabel":  {msg.TOTPKeyLabel(en), "Key"},
		"ConfirmButton": {msg.ConfirmButton(en), "Confirm"},
		"TOTPWrong": {
			msg.TOTPWrong(en), "That code is wrong. Check that your phone's clock is right, and try the newest code.",
		},
		"RecoveryTitle": {msg.RecoveryTitle(en), "Save your recovery codes"},
		"RecoveryIntro": {
			msg.RecoveryIntro(en),
			"If you lose your authenticator app, your password and one of these codes get you back in. Each code works " +
				"once. Keep them somewhere safe, such as your password manager. They are shown only until you finish.",
		},
		"RecoverySavedLabel":    {msg.RecoverySavedLabel(en), "I have saved these codes"},
		"RecoverySavedRequired": {msg.RecoverySavedRequired(en), "Tick the box to say you've saved the codes."},
		"FinishButton":          {msg.FinishButton(en), "Finish"},
		"ProveIntro":            {msg.ProveIntro(en), "Enter the code from your authenticator app to finish."},
		"ProveThenPasskeyIntro": {
			msg.ProveThenPasskeyIntro(en), "Enter the code from your authenticator app. Then you add a passkey.",
		},
		"RecoverTitle": {msg.RecoverTitle(en), "Set up a new second step"},
		"RecoverIntro": {
			msg.RecoverIntro(en),
			"You signed in with a recovery code. Set up a new authenticator app or add a passkey before you do anything else.",
		},
		"WaitingTitle":       {msg.WaitingTitle(en), "Your application is waiting"},
		"ConfirmWrong":       {msg.ConfirmWrong(en), "That password or code is wrong."},
		"ConfirmWithPasskey": {msg.ConfirmWithPasskey(en), "Or confirm it's you with a passkey"},
		"WaitingBody": {
			msg.WaitingBody(en), "An admin will look at it. Sign in again later to see whether it has been approved.",
		},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

// TestLinkTextsApproved: the one-time link's pages, in the approved
// words.
func TestLinkTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	u, err := account.ParseUsername("alice")
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ got, want string }{
		"ContinueButton": {msg.ContinueButton(en), "Continue"},
		"DeadLinkTitle":  {msg.DeadLinkTitle(en), "This link doesn't work"},
		"LinkTitle":      {msg.LinkTitle(en, u), "Set up sign-in for alice"},
		"LinkResetTitle": {msg.LinkResetTitle(en), "Reset your password"},
		"LinkIntro":      {msg.LinkIntro(en), "This link works once. Continue to set up how you sign in."},
		"LinkDead": {
			msg.LinkDead(en), "This link doesn't work any more. It has expired or been used. Ask the site's admin for a new one.",
		},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

func TestSetupTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"SetupTitle": {msg.SetupTitle(en), "Set up this site"},
		"SetupIntro": {
			msg.SetupIntro(en), "Enter the setup token the site's operator gave you, and choose the owner's username.",
		},
		"SetupTokenLabel":  {msg.SetupTokenLabel(en), "Setup token"},
		"SetupWrongToken":  {msg.SetupWrongToken(en), "That setup token is wrong."},
		"SetupDone":        {msg.SetupDone(en), "This site is already set up."},
		"NotSetUpTitle":    {msg.NotSetUpTitle(en), "This site isn't set up yet"},
		"NotSetUpBody":     {msg.NotSetUpBody(en), "Its owner hasn't finished setting it up. Try again later."},
		"SetUpButton":      {msg.SetUpButton(en), "Set up"},
		"UsernameReserved": {msg.UsernameReserved(en), "That username is reserved. Choose another."},
		"UsernameHint": {
			msg.UsernameHint(en),
			"2 to 30 characters: lowercase letters a to z, digits, and single hyphens, not at the start or end.",
		},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

// TestSignupTextsApproved holds the sign-up's and the invites' texts to
// the approved table, the counted one in each of its forms.
func TestSignupTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	at := time.Date(2026, 12, 5, 14, 5, 0, 0, time.UTC)
	for name, c := range map[string]struct{ got, want string }{
		"SignUpLink":   {msg.SignUpLink(en), "Don't have an account? Sign up"},
		"SignupTitle":  {msg.SignupTitle(en), "Create an account"},
		"SignupClosed": {msg.SignupClosed(en), "This site isn't taking new accounts. You need an invite."},
		"SignupApprovalIntro": {
			msg.SignupApprovalIntro(en), "An admin looks at each application. Tell them a little about yourself.",
		},
		"NoteLabel":   {msg.NoteLabel(en), "Why do you want to join?"},
		"NoteHint":    {msg.NoteHint(en), "Up to 500 characters."},
		"ApplyButton": {msg.ApplyButton(en), "Apply"},
		"InviteTitle": {msg.InviteTitle(en), "You're invited"},
		"InviteIntro": {msg.InviteIntro(en), "Choose a username to create your account."},
		"InviteDead": {
			msg.InviteDead(en), "This invite doesn't work any more. It has expired, been used up or been withdrawn.",
		},
		"InvitesTitle":        {msg.InvitesTitle(en), "Invites"},
		"MakeInviteButton":    {msg.MakeInviteButton(en), "Make an invite"},
		"ExpiresLabel":        {msg.ExpiresLabel(en), "Expires after"},
		"Expiry1Day":          {msg.Expiry1Day(en), "1 day"},
		"Expiry7Days":         {msg.Expiry7Days(en), "7 days"},
		"Expiry30Days":        {msg.Expiry30Days(en), "30 days"},
		"UsesLabel":           {msg.UsesLabel(en), "How many accounts it can make"},
		"InviteLinkShownOnce": {msg.InviteLinkShownOnce(en), "Copy this link now. It won't be shown again."},
		"InvitesFull": {
			msg.InvitesFull(en, 20),
			"You have 20 invites that still work, which is the most you can have. Withdraw one, or wait until one expires.",
		},
		"InviteMade(0)":   {msg.InviteMade(en, 0), "0 accounts made"},
		"InviteMade(1)":   {msg.InviteMade(en, 1), "1 account made"},
		"InviteMade(2)":   {msg.InviteMade(en, 2), "2 accounts made"},
		"InviteMade(100)": {msg.InviteMade(en, 100), "100 accounts made"},
		"InviteExpires":   {msg.InviteExpires(en, at), "Expires 5 December 2026, 14:05 UTC"},
		"InviteEnded":     {msg.InviteEnded(en), "No longer works"},
		"WithdrawButton":  {msg.WithdrawButton(en), "Withdraw"},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

// TestPasswordStrength: each of zxcvbn's five scores has its level, the
// weakest first, and a strength no constant names is a bug's error.
func TestPasswordStrength(t *testing.T) {
	t.Parallel()

	want := []string{
		"Strength: very weak", "Strength: weak", "Strength: fair", "Strength: strong", "Strength: very strong",
	}
	strengths := msg.Strengths()
	if len(strengths) != len(want) {
		t.Fatalf("%d strengths, want %d", len(strengths), len(want))
	}
	for i, s := range strengths {
		if int(s) != i {
			t.Errorf("strength number %d is %d, want zxcvbn's score %d", i, s, i)
		}
		if got, err := msg.PasswordStrength(msg.English, s); err != nil || got != want[i] {
			t.Errorf("PasswordStrength(English, %d) = %q, %v; want %q", s, got, err, want[i])
		}
	}
	strengths[0] = msg.StrengthVeryStrong
	if msg.Strengths()[0] != msg.StrengthVeryWeak {
		t.Error("Strengths shares its slice with its callers")
	}
	if got, err := msg.PasswordStrength(msg.English, msg.StrengthVeryStrong+1); err == nil || got != "" {
		t.Errorf("PasswordStrength of no strength = %q, %v; want a bug's error", got, err)
	}
}

// TestSecurityTextsApproved: the step-up page's and the sign-in and
// security page's texts are the approved ones, word for word.
func TestSecurityTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"ConfirmTitle":         {msg.ConfirmTitle(en), "Confirm it's you"},
		"ConfirmIntro":         {msg.ConfirmIntro(en), "For your safety, sign in again before you do this."},
		"PasswordHeading":      {msg.PasswordHeading(en), "Password"},
		"NoPassword":           {msg.NoPassword(en), "You don't have a password."},
		"ChangePasswordButton": {msg.ChangePasswordButton(en), "Change password"},
		"RemovePasswordButton": {msg.RemovePasswordButton(en), "Remove password"},
		"TOTPHeading":          {msg.TOTPHeading(en), "Authenticator app"},
		"TOTPOn":               {msg.TOTPOn(en), "On"},
		"TOTPOff":              {msg.TOTPOff(en), "Not set up"},
		"SetUpButton":          {msg.SetUpButton(en), "Set up"},
		"RemoveButton":         {msg.RemoveButton(en), "Remove"},
		"LastMethodCannotGo":   {msg.LastMethodCannotGo(en), "This is your only way to sign in, so it can't be removed."},
		"RemoveRefused": {
			msg.RemoveRefused(en),
			"You can't remove this. Without it, your account wouldn't meet this site's sign-in rules.",
		},
		"RecoveryHeading":     {msg.RecoveryHeading(en), "Recovery codes"},
		"RecoveryLeft(1)":     {msg.RecoveryLeft(en, 1), "1 code left"},
		"RecoveryLeft(0)":     {msg.RecoveryLeft(en, 0), "0 codes left"},
		"RecoveryLeft(10)":    {msg.RecoveryLeft(en, 10), "10 codes left"},
		"NewCodesButton":      {msg.NewCodesButton(en), "Make new codes"},
		"NewCodesWarning":     {msg.NewCodesWarning(en), "Making new codes cancels your old ones."},
		"RecoveryLow":         {msg.RecoveryLow(en), "You're running low on recovery codes. Make a new set."},
		"SignOutOthersButton": {msg.SignOutOthersButton(en), "Sign out everywhere else"},
		"SignOutOthersOffer": {
			msg.SignOutOthersOffer(en), "Your sign-in methods changed. Sign out everywhere else too?",
		},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

func TestRichTextsApproved(t *testing.T) {
	t.Parallel()
	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"RichDifferent":       {msg.RichDifferent(en), "This post has Markdown the rich editor can't keep exactly, so it is open in the plain editor."},
		"RichFailed":          {msg.RichFailed(en), "The rich editor couldn't open this post just now, so it is open in the plain editor. Load the page again to try once more."},
		"RichHint":            {msg.RichHint(en), "To leave the text with the keyboard, press Escape, then Tab."},
		"RichFiles":           {msg.RichFiles(en), "Files can't be pasted or dropped here. Add an image by its address, with the Image button."},
		"RichStopped":         {msg.RichStopped(en), "The editor has stopped saving your changes. Copy your text, then load the page again."},
		"RichCodeStale":       {msg.RichCodeStale(en), "The code colours are out of date."},
		"RichOneLine":         {msg.RichOneLine(en), "A formula inside the text must be on one line. Use a maths block for a formula with several lines."},
		"RichTyped":           {msg.RichTyped(en), "The plain editor stays open because you started writing. Load the page again to use the rich editor."},
		"RichSwitchRefused":   {msg.RichSwitchRefused(en), "Save the post first. Switching editors now would lose your changes to the address, date, kind, menu place or blog."},
		"RichReadBack":        {msg.RichReadBack(en), "Some formatting here can't be saved exactly as shown. Open the post in the plain editor to see the saved text."},
		"RichFormatting":      {msg.RichFormatting(en), "Formatting"},
		"RichBold":            {msg.RichBold(en), "Bold"},
		"RichItalic":          {msg.RichItalic(en), "Italic"},
		"RichStrike":          {msg.RichStrike(en), "Strikethrough"},
		"RichHeading":         {msg.RichHeading(en), "Heading"},
		"RichHeadingOne":      {msg.RichHeadingOne(en), "Heading 1"},
		"RichHeadingSix":      {msg.RichHeadingSix(en), "Heading 6"},
		"RichBulletList":      {msg.RichBulletList(en), "Bulleted list"},
		"RichOrderedList":     {msg.RichOrderedList(en), "Numbered list"},
		"RichTaskList":        {msg.RichTaskList(en), "Task list"},
		"RichQuote":           {msg.RichQuote(en), "Quote"},
		"RichCode":            {msg.RichCode(en), "Code"},
		"RichMaths":           {msg.RichMaths(en), "Maths"},
		"RichLink":            {msg.RichLink(en), "Link"},
		"RichImage":           {msg.RichImage(en), "Image"},
		"RichTable":           {msg.RichTable(en), "Table"},
		"RichFootnote":        {msg.RichFootnote(en), "Footnote"},
		"RichRule":            {msg.RichRule(en), "Horizontal line"},
		"RichMore":            {msg.RichMore(en), "More"},
		"RichUndo":            {msg.RichUndo(en), "Undo"},
		"RichRedo":            {msg.RichRedo(en), "Redo"},
		"RichCodeBlock":       {msg.RichCodeBlock(en), "Code block"},
		"RichMathsBlock":      {msg.RichMathsBlock(en), "Maths block"},
		"RichHTMLBlock":       {msg.RichHTMLBlock(en), "HTML block"},
		"RichMoreLine":        {msg.RichMoreLine(en), "Read-more line"},
		"RichNoSignature":     {msg.RichNoSignature(en), "No signature under this post"},
		"RichEmailSignUp":     {msg.RichEmailSignUp(en), "Email sign-up form"},
		"RichAddress":         {msg.RichAddress(en), "Address"},
		"RichTitle":           {msg.RichTitle(en), "Title (optional)"},
		"RichRemove":          {msg.RichRemove(en), "Remove link"},
		"RichCancel":          {msg.RichCancel(en), "Cancel"},
		"RichImageAddress":    {msg.RichImageAddress(en), "Image address (https)"},
		"RichImageProblem":    {msg.RichImageProblem(en), "Enter an HTTPS image address."},
		"RichLinkProblem":     {msg.RichLinkProblem(en), "Use a relative address or an HTTP, HTTPS, mailto, Gopher, or Gemini link."},
		"RichDescription":     {msg.RichDescription(en), "Description"},
		"RichInsert":          {msg.RichInsert(en), "Insert"},
		"RichColumns":         {msg.RichColumns(en), "Columns"},
		"RichRows":            {msg.RichRows(en), "Rows"},
		"RichAddRow":          {msg.RichAddRow(en), "Add a row"},
		"RichAddColumn":       {msg.RichAddColumn(en), "Add a column"},
		"RichDeleteRow":       {msg.RichDeleteRow(en), "Delete this row"},
		"RichDeleteColumn":    {msg.RichDeleteColumn(en), "Delete this column"},
		"RichAlign":           {msg.RichAlign(en), "Align this column"},
		"RichLeft":            {msg.RichLeft(en), "Left"},
		"RichCentre":          {msg.RichCentre(en), "Centre"},
		"RichRight":           {msg.RichRight(en), "Right"},
		"RichNone":            {msg.RichNone(en), "Not set"},
		"RichDeleteTable":     {msg.RichDeleteTable(en), "Delete the table"},
		"RichTeX":             {msg.RichTeX(en), "TeX"},
		"RichOwnLine":         {msg.RichOwnLine(en), "Show on its own line"},
		"RichStale":           {msg.RichStale(en), "This drawing is out of date."},
		"RichPlain":           {msg.RichPlain(en), "This TeX can't be drawn."},
		"RichNotOne":          {msg.RichNotOne(en), "This must be one expression. Remove the lone $ or the blank line."},
		"RichMathsSelection":  {msg.RichMathsSelection(en), "The Maths button can't use this selection. Select only text, in one paragraph, with no $ and no space at its start or end."},
		"RichInTable":         {msg.RichInTable(en), "In a table, a formula can't hold \"|\". Write \\vert in its place."},
		"RichMathsOff":        {msg.RichMathsOff(en), "Maths is turned off for this blog."},
		"RichLanguage":        {msg.RichLanguage(en), "Language"},
		"RichHTML":            {msg.RichHTML(en), "HTML, shown as source"},
		"RichKept":            {msg.RichKept(en), "Markdown, kept as written"},
		"RichFootnoteLabel":   {msg.RichFootnoteLabel(en), "Footnote {label}"},
		"RichFootnoteUnused":  {msg.RichFootnoteUnused(en), "No mark in the post points to this footnote."},
		"RichFootnoteMissing": {msg.RichFootnoteMissing(en), "This footnote mark has no text."},
		"RichMarkerMore":      {msg.RichMarkerMore(en), "Read-more line: the excerpt ends here"},
		"RichHeadingTwo":      {msg.RichHeadingTwo(en), "Heading 2"},
		"RichHeadingThree":    {msg.RichHeadingThree(en), "Heading 3"},
		"RichHeadingFour":     {msg.RichHeadingFour(en), "Heading 4"},
		"RichHeadingFive":     {msg.RichHeadingFive(en), "Heading 5"},
		"OpenRich":            {msg.OpenRich(en), "Open in the rich editor"},
		"OpenPad":             {msg.OpenPad(en), "Open in the plain editor"},
		"RichCodeFont":        {msg.RichCodeFont(en), "Posts in the Code font are always written in the plain editor."},
		"RichSaveRefused":     {msg.RichSaveRefused(en), "The rich editor's changes couldn't be saved, because this post's earlier text can't be kept in its history. Your text is still on this page. To save it, choose \"Open in the plain editor\"."},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

func TestEditorPreferenceTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"WritingHeading":  {msg.WritingHeading(en), "Writing"},
		"EditorLegend":    {msg.EditorLegend(en), "Editor"},
		"EditorPadLabel":  {msg.EditorPadLabel(en), "Plain editor: you write Markdown as text"},
		"EditorRichLabel": {msg.EditorRichLabel(en), "Rich editor: you see the formatting while you write"},
		"EditorHelp":      {msg.EditorHelp(en), "Posts are stored as Markdown with either editor. You can open any post in the other editor from the writing page."},
		"EditorSaved":     {msg.EditorSaved(en), "Your editor choice is saved."},
		"SaveButton":      {msg.SaveButton(en), "Save"},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

func TestPasskeyTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	at := time.Date(2026, time.November, 26, 14, 5, 0, 0, time.UTC)
	for name, c := range map[string]struct{ got, want string }{
		"PasskeyFailed":         {msg.PasskeyFailed(en), "The passkey didn't work. Try again, or sign in another way."},
		"PasskeyUnsupported":    {msg.PasskeyUnsupported(en), "This browser can't use passkeys. Sign in another way."},
		"PasswordSignInHeading": {msg.PasswordSignInHeading(en), "Or use your username and password"},
		"PasskeysHeading":       {msg.PasskeysHeading(en), "Passkeys"},
		"PasskeyAdded":          {msg.PasskeyAdded(en, at), "Added 26 November 2026, 14:05 UTC"},
		"StepUpAfterRecovery": {
			msg.StepUpAfterRecovery(en, at), "This was set up during a recovery, so it can confirm it's you only from " +
				"26 November 2026, 14:05 UTC. Until then, use a way to sign in you had before.",
		},
		"PasskeyLastUsed":  {msg.PasskeyLastUsed(en, at), "Last used 26 November 2026, 14:05 UTC"},
		"PasskeyNeverUsed": {msg.PasskeyNeverUsed(en), "Not used yet"},
		"NameLabel":        {msg.NameLabel(en), "Name"},
		"RenameButton":     {msg.RenameButton(en), "Rename"},
		"AddPasskeyButton": {msg.AddPasskeyButton(en), "Add a passkey"},
		"SecondPasskeyPrompt": {
			msg.SecondPasskeyPrompt(en), "You have one passkey. Add another, so you can still sign in if you lose this device.",
		},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

// TestLogTextsApproved: the security log's texts, each event's by what it
// names, and the notices' button, are the approved ones, word for word.
func TestLogTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"LogHeading":                       {msg.LogHeading(en), "Security log"},
		"EventSignedIn(passkey)":           {msg.EventSignedIn(en, auth.MethodPasskey, "Example ID"), "Signed in with a passkey"},
		"EventSignedIn(password+totp)":     {msg.EventSignedIn(en, auth.MethodPasswordTOTP, "Example ID"), "Signed in with a password and a code"},
		"EventSignedIn(password)":          {msg.EventSignedIn(en, auth.MethodPassword, "Example ID"), "Signed in with a password"},
		"EventSignedIn(password+recovery)": {msg.EventSignedIn(en, auth.MethodPasswordRecovery, "Example ID"), "Signed in with a password and a recovery code"},
		"EventSignedIn(provider)":          {msg.EventSignedIn(en, auth.MethodProvider, "Example ID"), "Signed in with Example ID"},
		"EventSignedIn(provider+mfa)":      {msg.EventSignedIn(en, auth.MethodProviderMFA, "Example ID"), "Signed in with Example ID"},
		"EventSignedIn(provider+totp)":     {msg.EventSignedIn(en, auth.MethodProviderTOTP, "Example ID"), "Signed in with Example ID and a code"},
		"EventSignedIn(recovered)":         {msg.EventSignedIn(en, auth.MethodRecovered, "Example ID"), ""},
		"EventSignedIn(enrolment)":         {msg.EventSignedIn(en, auth.MethodEnrolment, "Example ID"), ""},
		"EventSignedIn(none)":              {msg.EventSignedIn(en, 0, "Example ID"), ""},
		"EventMethodAdded(passkey)":        {msg.EventMethodAdded(en, auth.FactorPasskey), "Passkey added"},
		"EventMethodAdded(password)":       {msg.EventMethodAdded(en, auth.FactorPassword), "Password added"},
		"EventMethodAdded(totp)":           {msg.EventMethodAdded(en, auth.FactorTOTP), "Authenticator app added"},
		"EventMethodAdded(none)":           {msg.EventMethodAdded(en, 0), ""},
		"EventMethodRemoved(passkey)":      {msg.EventMethodRemoved(en, auth.FactorPasskey), "Passkey removed"},
		"EventMethodRemoved(password)":     {msg.EventMethodRemoved(en, auth.FactorPassword), "Password removed"},
		"EventMethodRemoved(totp)":         {msg.EventMethodRemoved(en, auth.FactorTOTP), "Authenticator app removed"},
		"EventMethodRemoved(none)":         {msg.EventMethodRemoved(en, 0), ""},
		"EventProviderLinked":              {msg.EventProviderLinked(en, "Example ID"), "Example ID linked"},
		"EventProviderUnlinked":            {msg.EventProviderUnlinked(en, "Example ID"), "Example ID unlinked"},
		"EventPasswordChanged":             {msg.EventPasswordChanged(en), "Password changed"},
		"EventCodesMade":                   {msg.EventCodesMade(en), "New recovery codes made"},
		"EventCodeUsed":                    {msg.EventCodeUsed(en), "Recovery code used"},
		"EventRecovered":                   {msg.EventRecovered(en), "New second step set up after a recovery"},
		"EventSessionRevoked":              {msg.EventSessionRevoked(en), "A session was signed out"},
		"EventOthersRevoked":               {msg.EventOthersRevoked(en), "Signed out everywhere else"},
		"EventSignedOutEverywhere":         {msg.EventSignedOutEverywhere(en), "Signed out everywhere"},
		"EventExported":                    {msg.EventExported(en), "Data exported"},
		"EventRoleChanged(owner)":          {msg.EventRoleChanged(en, account.RoleOwner), "Role changed to owner"},
		"EventRoleChanged(admin)":          {msg.EventRoleChanged(en, account.RoleAdmin), "Role changed to admin"},
		"EventRoleChanged(trusted)":        {msg.EventRoleChanged(en, account.RoleTrusted), "Role changed to trusted"},
		"EventRoleChanged(user)":           {msg.EventRoleChanged(en, account.RoleUser), "Role changed to user"},
		"EventRoleChanged(none)":           {msg.EventRoleChanged(en, 0), ""},
		"EventDisabled":                    {msg.EventDisabled(en), "Account turned off"},
		"EventEnabled":                     {msg.EventEnabled(en), "Account turned on"},
		"EventReset(password)":             {msg.EventReset(en, app.ResetPassword), "Password reset"},
		"EventReset(methods)":              {msg.EventReset(en, app.ResetMethods), "Every sign-in method removed"},
		"EventReset(none)":                 {msg.EventReset(en, 0), ""},
		"EventBecameOwner":                 {msg.EventBecameOwner(en), "Became the site's owner"},
		"EventGaveOwnership":               {msg.EventGaveOwnership(en), "Gave the site's ownership away"},
		"EventApproved":                    {msg.EventApproved(en), "Application approved"},
		"EventShareMade":                   {msg.EventShareMade(en), "Share link made for a draft"},
		"EventShareWithdrawn":              {msg.EventShareWithdrawn(en), "Share link withdrawn"},
		"EventCreated":                     {msg.EventCreated(en), "Account created"},
		"ByYou":                            {msg.ByYou(en), "by you"},
		"ByOperator":                       {msg.ByOperator(en), "by the site's operator, with the command line"},
		"ByAdmin":                          {msg.ByAdmin(en), "by an admin of the site"},
		"DismissButton":                    {msg.DismissButton(en), "Dismiss"},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

func TestProviderTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"ProviderSignInButton": {msg.ProviderSignInButton(en, "Example ID"), "Sign in with Example ID"},
		"ProviderLinked":       {msg.ProviderLinked(en, "Example ID"), "Linked to Example ID"},
		"LinkButton":           {msg.LinkButton(en), "Link"},
		"UnlinkButton":         {msg.UnlinkButton(en), "Unlink"},
		"ChooseUsernameTitle":  {msg.ChooseUsernameTitle(en), "Choose a username"},
		"ChooseUsernameIntro": {
			msg.ChooseUsernameIntro(en, "Example ID"),
			"Your Example ID account has no username that can be used here. Choose one.",
		},
		"ProviderFailed":      {msg.ProviderFailed(en, "Example ID"), "Signing in with Example ID didn't work. Try again."},
		"ProviderUnreachable": {msg.ProviderUnreachable(en, "Example ID"), "Example ID can't be reached right now. Try again later."},
		"ProviderInUse": {
			msg.ProviderInUse(en, "Example ID"), "That Example ID account is already linked to another account here.",
		},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", name, c.got, c.want)
		}
	}
}

// TestExportReadme: the export page's intro and the export's README are
// the approved texts exactly: the README says what account.json holds,
// and what the folder blogs holds, a folder for each blog with its
// settings, its CSS and a Markdown file for each post and page.
func TestExportReadme(t *testing.T) {
	t.Parallel()

	en := msg.English
	const intro = "Download a file with your account's details, sessions, security log, blogs and posts. It holds no " +
		"passwords, codes or keys."
	if got := msg.ExportIntro(en); got != intro {
		t.Errorf("ExportIntro = %q, want %q", got, intro)
	}
	const readme = "This export holds account.json, this README and a folder, blogs. account.json has your account's " +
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
	if got := msg.ExportReadme(en); got != readme {
		t.Errorf("ExportReadme = %q, want %q", got, readme)
	}
	for _, member := range []string{"deleted_blogs", "security_log_proven_from", "unproven", "subscribe to by email"} {
		if !strings.Contains(msg.ExportReadme(en), member) {
			t.Errorf("the export's README does not name %s", member)
		}
	}
}

func TestExportAndDeletionTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"ExportLink":     {msg.ExportLink(en), "Export your data"},
		"DeleteLink":     {msg.DeleteLink(en), "Delete your account"},
		"ExportTitle":    {msg.ExportTitle(en), "Export your data"},
		"DownloadButton": {msg.DownloadButton(en), "Download"},
		"DeleteTitle":    {msg.DeleteTitle(en), "Delete your account"},
		"DeleteIntro": {
			msg.DeleteIntro(en),
			"This deletes your account and everything in it, at once. It can't be undone. Your username stays " +
				"reserved, and no one can use it again.",
		},
		"DeleteExportFirst":  {msg.DeleteExportFirst(en), "Export your data first"},
		"DeleteConfirmLabel": {msg.DeleteConfirmLabel(en), "Type your username to confirm"},
		"DeleteButton":       {msg.DeleteButton(en), "Delete my account"},
		"DeleteMismatch":     {msg.DeleteMismatch(en), "That isn't your username."},
		"DeleteOwner": {
			msg.DeleteOwner(en),
			"You own this site, so you can't delete your account until ownership moves to another account.",
		},
		"DeletedTitle": {msg.DeletedTitle(en), "Your account is deleted"},
		"DeletedBody":  {msg.DeletedBody(en), "Everything in it is gone."},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

func TestPreviewTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"PreviewDraft":   {msg.PreviewDraft(en), "This is a preview. Only you can see it."},
		"PreviewChanges": {msg.PreviewChanges(en), "This is a preview of your latest changes. Readers still see the published version."},
		"PreviewShared":  {msg.PreviewShared(en), "This is a draft, shared with you before it's published."},
		"BackToEditing":  {msg.BackToEditing(en), "Back to editing"},
		"MathsFailed(1)": {msg.MathsFailed(en, 1), "1 maths expression couldn't be drawn. They're shown as TeX."},
		"MathsFailed(3)": {msg.MathsFailed(en, 3), "3 maths expressions couldn't be drawn. They're shown as TeX."},
		"ShareDeadBody":  {msg.ShareDeadBody(en), "Ask the person who gave it to you for a new one."},
		"Untitled":       {msg.Untitled(en), "Untitled"},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

// TestBlogPageTextsApproved: the lines of the writer's blog pages, as the
// approved table words them.
func TestBlogPageTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	sydney, err := time.LoadLocation("Australia/Sydney")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 26, 3, 5, 0, 0, time.UTC)
	for name, c := range map[string]struct{ got, want string }{
		"BlogHiddenNote":         {msg.BlogHiddenNote(en), "An admin of the site has hidden this blog from the site's lists and search engines. Its address, feeds and followers keep working."},
		"BlogSuspendedNote":      {msg.BlogSuspendedNote(en), "An admin of the site has suspended this blog. Nobody else can see it, and it sends nothing. You can still read, export and delete its posts, or delete the blog."},
		"BlogLiftedNote":         {msg.BlogLiftedNote(en, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)), "An admin of the site made this blog normal again on 14 December."},
		"StandingReason":         {msg.StandingReason(en, "Spam links"), "Reason: Spam links"},
		"NewBlogRefused":         {msg.NewBlogRefused(en), "You can't make a new blog while one of your blogs is suspended, or after one was deleted while suspended. An admin of the site can allow it again."},
		"EditingRefused":         {msg.EditingRefused(en), "This blog is suspended, so it can't be changed."},
		"EmailDigestSwitch":      {msg.EmailDigestSwitch(en), "Send me a daily email when sign-ups or reports are waiting"},
		"BlogsLink":              {msg.BlogsLink(en), "Your blogs"},
		"BlogsTitle":             {msg.BlogsTitle(en), "Your blogs"},
		"BlogPostCount(1)":       {msg.BlogPostCount(en, 1), "1 post"},
		"BlogPostCount(0)":       {msg.BlogPostCount(en, 0), "0 posts"},
		"BlogPostCount(12)":      {msg.BlogPostCount(en, 12), "12 posts"},
		"NoBlogs":                {msg.NoBlogs(en), "You don't have a blog yet."},
		"NewBlogHeading":         {msg.NewBlogHeading(en), "Make a new blog"},
		"BlogNameLabel":          {msg.BlogNameLabel(en), "Blog name"},
		"BlogNameFixed":          {msg.BlogNameFixed(en), "The name is part of the blog's address. It can't be changed later."},
		"BlogNameTaken":          {msg.BlogNameTaken(en), "That name is taken. Choose another."},
		"BlogNameReserved":       {msg.BlogNameReserved(en), "That name is reserved. Choose another."},
		"BlogLimit(1)":           {msg.BlogLimit(en, 1), "You have 1 blog, as many as this site allows."},
		"BlogLimit(3)":           {msg.BlogLimit(en, 3), "You have 3 blogs, as many as this site allows."},
		"MakeBlogButton":         {msg.MakeBlogButton(en), "Make the blog"},
		"SettingsLink":           {msg.SettingsLink(en), "Settings"},
		"PostsLink":              {msg.PostsLink(en), "Posts"},
		"BlogSettingsTitle":      {msg.BlogSettingsTitle(en, "Notes"), "Settings for Notes"},
		"BlogTitleLabel":         {msg.BlogTitleLabel(en), "Title"},
		"BlogTitleLength":        {msg.BlogTitleLength(en), "Use 1 to 100 characters."},
		"BlogTitleForm":          {msg.BlogTitleForm(en), "The title must be one line of plain text."},
		"BlogDescriptionLabel":   {msg.BlogDescriptionLabel(en), "Description"},
		"BlogDescriptionHint":    {msg.BlogDescriptionHint(en), "A line or two about the blog. Markdown works for links and emphasis."},
		"DescriptionTooLong":     {msg.DescriptionTooLong(en), "The description can be at most 300 characters."},
		"VisibilityLabel":        {msg.VisibilityLabel(en), "Who can read it"},
		"VisibilityPublic":       {msg.VisibilityPublic(en), "Public: anyone can read it, and it's listed on this site."},
		"VisibilityUnlisted":     {msg.VisibilityUnlisted(en), "Unlisted: anyone with the link, and the site's admins, can read it. It isn't listed, and search engines are asked not to index it."},
		"FeedContentLabel":       {msg.FeedContentLabel(en), "What feeds hold"},
		"FeedContentFull":        {msg.FeedContentFull(en), "Whole posts"},
		"FeedContentExcerpt":     {msg.FeedContentExcerpt(en), "Each post up to its \u201cRead more\u201d mark"},
		"FeedContentHint":        {msg.FeedContentHint(en), "A post with no mark is sent whole."},
		"VisibilityPrivate":      {msg.VisibilityPrivate(en), "Private: only you, when you're signed in."},
		"Visibility (password)":  {msg.VisibilityPassword(en), "Password: anyone with the password, and the site's admins, can read it. Readers type a password you choose."},
		"BlogPasswordLabel":      {msg.BlogPasswordLabel(en), "Blog password"},
		"BlogPasswordHint":       {msg.BlogPasswordHint(en), "At least 15 characters. Give it only to the people you want to read the blog."},
		"BlogPasswordKept":       {msg.BlogPasswordKept(en), "Leave this empty to keep the current password."},
		"BlogPasswordRequired":   {msg.BlogPasswordRequired(en), "A blog that asks for a password needs one. Choose it here."},
		"FormatLabel":            {msg.FormatLabel(en), "Layout"},
		"FormatBlog":             {msg.FormatBlog(en), "Blog: newest posts first, with dates"},
		"FormatNovel":            {msg.FormatNovel(en), "Novel: oldest posts first, without dates"},
		"FormatNotebook":         {msg.FormatNotebook(en), "Notebook: newest posts first, without dates"},
		"PostLanguageLabel":      {msg.PostLanguageLabel(en), "Language of new posts"},
		"LanguageHint":           {msg.LanguageHint(en), "A language tag, such as en, fa or pt-BR."},
		"LanguageMalformed":      {msg.LanguageMalformed(en), "Use a language tag, such as en, fa or pt-BR."},
		"DirectionLabel":         {msg.DirectionLabel(en), "Writing direction"},
		"DirAuto":                {msg.DirAuto(en), "Automatic"},
		"DirLTR":                 {msg.DirLTR(en), "Left to right"},
		"DirRTL":                 {msg.DirRTL(en), "Right to left"},
		"TimeZoneLabel":          {msg.TimeZoneLabel(en), "Time zone"},
		"TimeZoneHint":           {msg.TimeZoneHint(en), "Scheduled posts use it. For example: Australia/Sydney, Europe/Zagreb or UTC."},
		"TimeZoneUnknown":        {msg.TimeZoneUnknown(en), "That isn't a time zone this site knows. Use a name such as Europe/Zagreb."},
		"MathsLabel":             {msg.MathsLabel(en), "Draw maths written as $…$ and $$…$$"},
		"MathsHint":              {msg.MathsHint(en), `When this is on, write \$ for a dollar sign.`},
		"SignatureLabel":         {msg.SignatureLabel(en), "Signature"},
		"SignatureHint":          {msg.SignatureHint(en), "Shown under each post, but not on pages. Markdown works here. Put <!--nosig--> in a post to leave it out there."},
		"SignatureTooLong":       {msg.SignatureTooLong(en), "The signature can be at most 2,000 characters."},
		"LookHeading":            {msg.LookHeading(en), "How it looks"},
		"AccentLabel":            {msg.AccentLabel(en), "Accent colour"},
		"AccentHint":             {msg.AccentHint(en), "A hue from 0 to 359. 250 is blue."},
		"AccentOutOfRange":       {msg.AccentOutOfRange(en), "Use a whole number from 0 to 359."},
		"WidthLabel":             {msg.WidthLabel(en), "Text width"},
		"WidthNarrow":            {msg.WidthNarrow(en), "Narrow"},
		"WidthMedium":            {msg.WidthMedium(en), "Medium"},
		"WidthWide":              {msg.WidthWide(en), "Wide"},
		"SchemeLabel":            {msg.SchemeLabel(en), "Colours"},
		"SchemeSystem":           {msg.SchemeSystem(en), "Follow the reader's device"},
		"SchemeLight":            {msg.SchemeLight(en), "Light"},
		"SchemeDark":             {msg.SchemeDark(en), "Dark"},
		"VerificationLabel":      {msg.VerificationLabel(en), "Verification link"},
		"VerificationHint":       {msg.VerificationHint(en), "The https address of a profile of yours that links back to this blog, such as a Mastodon profile."},
		"VerificationMalformed":  {msg.VerificationMalformed(en), "Use an https address, such as https://mastodon.example/@you."},
		"SaveSettingsButton":     {msg.SaveSettingsButton(en), "Save settings"},
		"Saved":                  {msg.Saved(en), "Saved."},
		"CSSHeading":             {msg.CSSHeading(en), "Custom CSS"},
		"CSSHintSafe":            {msg.CSSHintSafe(en), "It styles this blog's pages only. url(), @import and @property are taken out."},
		"CSSHintRich":            {msg.CSSHintRich(en), "It styles this blog's pages only. url() may load https addresses. @import and @property are taken out."},
		"CSSUnreadable":          {msg.CSSUnreadable(en, 7), "The CSS can't be read at line 7. Fix it and save again."},
		"CSSTooLong":             {msg.CSSTooLong(en), "The CSS is too long. It can be at most 64 KB."},
		"SaveCSSButton":          {msg.SaveCSSButton(en), "Save CSS"},
		"DeleteBlogLink":         {msg.DeleteBlogLink(en), "Delete this blog"},
		"DeleteBlogTitle":        {msg.DeleteBlogTitle(en, "notes"), "Delete the blog notes"},
		"DeleteBlogIntro(1)":     {msg.DeleteBlogIntro(en, 1), "This deletes the blog and its 1 post or page, at once. It can't be undone. Its name stays reserved, and no one can use it again."},
		"DeleteBlogIntro(4)":     {msg.DeleteBlogIntro(en, 4), "This deletes the blog and its 4 posts and pages, at once. It can't be undone. Its name stays reserved, and no one can use it again."},
		"DeleteBlogConfirmLabel": {msg.DeleteBlogConfirmLabel(en), "Type the blog's name to confirm"},
		"DeleteBlogButton":       {msg.DeleteBlogButton(en), "Delete this blog"},
		"DeleteBlogMismatch":     {msg.DeleteBlogMismatch(en), "That isn't this blog's name."},
		"AccountBlogStays":       {msg.AccountBlogStays(en), "This blog has your username, so it goes only when your account is deleted."},
		"BlogDeletedTitle":       {msg.BlogDeletedTitle(en, "notes"), "The blog notes is deleted"},
		"NewPostButton":          {msg.NewPostButton(en), "New post"},
		"DraftsHeading":          {msg.DraftsHeading(en), "Drafts"},
		"ScheduledHeading":       {msg.ScheduledHeading(en), "Scheduled"},
		"PublishedHeading":       {msg.PublishedHeading(en), "Published"},
		"PagesHeading":           {msg.PagesHeading(en), "Pages"},
		"NothingHere":            {msg.NothingHere(en), "Nothing here yet."},
		"PostSavedOn":            {msg.PostSavedOn(en, "D"), "Last saved D"},
		"PostPublishedOn":        {msg.PostPublishedOn(en, "D"), "Published D"},
		"PostScheduledFor":       {msg.PostScheduledFor(en, "D"), "Scheduled for D"},
		"PostOverdue":            {msg.PostOverdue(en, "D"), "Its time, D, passed while your account was turned off. Publish it, or set a new time."},
		"PostHasChanges":         {msg.PostHasChanges(en), "Has changes that aren't published"},
		"EditLink":               {msg.EditLink(en), "Edit"},
		"PreviewLink":            {msg.PreviewLink(en), "Preview"},
		// A scheduled time is shown in its blog's zone, named.
		"DateTimeIn zone": {msg.DateTimeIn(en, at.In(sydney)), "26 November 2026, 14:05 (Australia/Sydney)"},
		"DateTimeIn UTC":  {msg.DateTimeIn(en, at), "26 November 2026, 03:05 (UTC)"},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

// TestPadTextsApproved: the lines of the pad, the page of two versions,
// a post's deletion and its share link, as the approved table words them.
func TestPadTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"PadNewTitle":         {msg.PadNewTitle(en), "New post"},
		"PadEditTitle":        {msg.PadEditTitle(en, "Notes"), "Edit Notes"},
		"TitleLabel":          {msg.TitleLabel(en), "Title"},
		"TitleHint":           {msg.TitleHint(en), "Optional."},
		"PostTitleTooLong":    {msg.PostTitleTooLong(en), "The title can be at most 200 characters, on one line."},
		"TextLabel":           {msg.TextLabel(en), "Text"},
		"TextHint":            {msg.TextHint(en), "Markdown works here."},
		"PostTextTooLong":     {msg.PostTextTooLong(en), "The text is too long. It can be at most 256 KB."},
		"PostSettingsHeading": {msg.PostSettingsHeading(en), "Post settings"},
		"BlogLabel":           {msg.BlogLabel(en), "Blog"},
		"KindLabel":           {msg.KindLabel(en), "Kind"},
		"KindPost":            {msg.KindPost(en), "Post: shown in the blog's stream"},
		"KindPage":            {msg.KindPage(en), "Page: shown in the blog's menu"},
		"MenuPlaceLabel":      {msg.MenuPlaceLabel(en), "Place in the menu"},
		"MenuPlaceRange":      {msg.MenuPlaceRange(en), "Use a whole number from 1 to 50."},
		"FontLabel":           {msg.FontLabel(en), "Font"},
		"FontSerif":           {msg.FontSerif(en), "Serif"},
		"FontSans":            {msg.FontSans(en), "Sans serif"},
		"FontMono":            {msg.FontMono(en), "Monospace"},
		"FontWrap":            {msg.FontWrap(en), "Monospace, wrapped"},
		"FontCode":            {msg.FontCode(en), "Code"},
		"LanguageLabel":       {msg.LanguageLabel(en), "Language"},
		"SlugLabel":           {msg.SlugLabel(en), "Address"},
		"SlugHint":            {msg.SlugHint(en, "https://blog.example.org/notes/"), "The end of the post's address, after https://blog.example.org/notes/. Leave it empty to make one from the title."},
		"SlugTaken":           {msg.SlugTaken(en), "Another post in this blog uses that address. Choose another."},
		"SlugReserved":        {msg.SlugReserved(en), "The blog itself uses that address. Choose another."},
		"SlugEmpty":           {msg.SlugEmpty(en), "That address has no letters or digits."},
		"DateLabel":           {msg.DateLabel(en), "Date"},
		"DateHint":            {msg.DateHint(en, "Australia/Sydney"), "Optional, in Australia/Sydney. A future date schedules the post; a past one backdates it."},
		"DateMalformed":       {msg.DateMalformed(en), "Use a date and time, such as 2026-12-24 18:30."},
		"TimeSkipped":         {msg.TimeSkipped(en, "Europe/Zagreb"), "That time doesn't exist in Europe/Zagreb, because the clocks change then. Choose another."},
		"PagesLimit(50)":      {msg.PagesLimit(en, 50), "A blog can have at most 50 pages."},
		"PagesLimit(1)":       {msg.PagesLimit(en, 1), "A blog can have at most 1 page."},
		"PostsLimit(10000)":   {msg.PostsLimit(en, 10_000), "A blog can have at most 10,000 posts and pages."},
		"PostsLimit(1)":       {msg.PostsLimit(en, 1), "A blog can have at most 1 post or page."},
		"SaveButton":          {msg.SaveButton(en), "Save"},
		"PreviewButton":       {msg.PreviewButton(en), "Preview"},
		"PublishButton":       {msg.PublishButton(en), "Publish"},
		"ScheduleButton":      {msg.ScheduleButton(en), "Schedule"},
		"UpdateButton":        {msg.UpdateButton(en), "Update"},
		"UnpublishButton":     {msg.UnpublishButton(en), "Unpublish"},
		"UnscheduleButton":    {msg.UnscheduleButton(en), "Cancel the schedule"},
		"HistoryLink":         {msg.HistoryLink(en), "History"},
		"ShareLinkLink":       {msg.ShareLinkLink(en), "Share link"},
		"DeletePostLink":      {msg.DeletePostLink(en), "Delete"},
		"SavedAt":             {msg.SavedAt(en, "D"), "Saved D"},
		"TwoVersionsTitle":    {msg.TwoVersionsTitle(en), "Two versions of this post"},
		"TwoVersionsIntro":    {msg.TwoVersionsIntro(en), "It was saved somewhere else after you started editing here. Choose which text to keep."},
		"ConflictTheirs":      {msg.ConflictTheirs(en, "D"), "Saved elsewhere, D"},
		"ConflictYours":       {msg.ConflictYours(en), "Yours, from this page"},
		"KeepMineButton":      {msg.KeepMineButton(en), "Keep mine"},
		"KeepTheirsButton":    {msg.KeepTheirsButton(en), "Keep the other one"},
		"Saving":              {msg.Saving(en), "Saving…"},
		"KeptOffline":         {msg.KeptOffline(en), "You're offline. Your text is kept in this browser until you sign out, and is sent when you're back online."},
		"OtherTab":            {msg.OtherTab(en), "This post is open in another tab too. Saving in both can lead to two versions."},
		"NewerElsewhere":      {msg.NewerElsewhere(en), "A newer version was saved in another tab or on another device."},
		"NotSavedYet":         {msg.NotSavedYet(en), "Your text couldn't be saved just now. It's kept in this browser until you sign out, and saving will be tried again."},
		"NewPostKept":         {msg.NewPostKept(en), "This browser kept a new post you hadn't saved."},
		"UseItButton":         {msg.UseItButton(en), "Use it"},
		"DiscardItButton":     {msg.DiscardItButton(en), "Discard it"},
		"WordCount(1)":        {msg.WordCount(en, 1), "1 word"},
		"WordCount(0)":        {msg.WordCount(en, 0), "0 words"},
		"WordCount(1234)":     {msg.WordCount(en, 1234), "1,234 words"},
		"DeletePostTitle":     {msg.DeletePostTitle(en, "Notes"), "Delete Notes"},
		"DeletePostIntro":     {msg.DeletePostIntro(en), "This deletes the post, its history and its share link, at once. It can't be undone."},
		"DeletePostButton":    {msg.DeletePostButton(en), "Delete"},
		"PostDeleted":         {msg.PostDeleted(en), "The post is deleted."},
		"ShareTitle":          {msg.ShareTitle(en), "Share this draft"},
		"ShareIntro(7)":       {msg.ShareIntro(en, 7), "Anyone with the link can read this draft, without signing in, for 7 days, or until you withdraw it or publish the post."},
		"ShareIntro(1)":       {msg.ShareIntro(en, 1), "Anyone with the link can read this draft, without signing in, for 1 day, or until you withdraw it or publish the post."},
		"MakeShareButton":     {msg.MakeShareButton(en), "Make a link"},
		"ShareReplaces":       {msg.ShareReplaces(en), "Making a new link stops the old one working."},
		"ShareActive":         {msg.ShareActive(en, "D"), "A link works until D."},
		"ShareNone":           {msg.ShareNone(en), "There's no link."},
		"ShareOnlyDrafts":     {msg.ShareOnlyDrafts(en), "Only a draft can be shared."},
		"PageScheduled":       {msg.PageScheduled(en), "A page can't be scheduled. Leave its date empty or in the past."},
		"SlugsExhausted":      {msg.SlugsExhausted(en), "Too many posts in this blog use that address. Choose another."},
		"TooDeep":             {msg.TooDeep(en), "The text nests too deeply to show. Use fewer quotes, lists or HTML elements inside each other."},
		// Reused from stage 1, unchanged.
		"InviteLinkShownOnce": {msg.InviteLinkShownOnce(en), "Copy this link now. It won't be shown again."},
		"WithdrawButton":      {msg.WithdrawButton(en), "Withdraw"},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

// TestWordCountForms: the word count's text for each plural form English
// has, by its CLDR name, as a script that counts in the browser picks
// one, is WordCount's with the number put in its place.
func TestWordCountForms(t *testing.T) {
	t.Parallel()

	en := msg.English
	got := msg.WordCountForms(en, "{N}")
	want := map[string]string{"one": "{N} word", "other": "{N} words"}
	if len(got) != len(want) {
		t.Fatalf("WordCountForms(English) = %q, want %q", got, want)
	}
	for form, text := range want {
		if got[form] != text {
			t.Errorf("WordCountForms(English)[%q] = %q, want %q", form, got[form], text)
		}
	}
	for n, c := range map[int]struct{ form, shown string }{
		1: {"one", "1"}, 0: {"other", "0"}, 2: {"other", "2"}, 1234: {"other", "1,234"},
	} {
		if a, b := msg.WordCount(en, n), strings.Replace(got[c.form], "{N}", c.shown, 1); a != b {
			t.Errorf("WordCount(%d) = %q, and its form %q gives %q", n, a, c.form, b)
		}
	}
}

// TestHistoryTextsApproved: the lines of a post's history, its
// comparison and its restore, as the approved table words them.
func TestHistoryTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"HistoryTitle":      {msg.HistoryTitle(en, "Notes"), "History of Notes"},
		"HistoryKept(50)":   {msg.HistoryKept(en, 50), "The newest 50 saved versions are kept, and the published one."},
		"HistoryKept(1)":    {msg.HistoryKept(en, 1), "The newest 1 saved version is kept, and the published one."},
		"HistoryKept(1000)": {msg.HistoryKept(en, 1000), "The newest 1,000 saved versions are kept, and the published one."},
		"RevisionSaved":     {msg.RevisionSaved(en, "D"), "Saved D"},
		"RevisionPublished": {msg.RevisionPublished(en, "D"), "Published D"},
		"RevisionScheduled": {msg.RevisionScheduled(en, "D"), "Scheduled D"},
		"CompareLink":       {msg.CompareLink(en), "Compare with now"},
		"CompareTitle":      {msg.CompareTitle(en, "D"), "Changes since D"},
		"DiffRemoved":       {msg.DiffRemoved(en), "Removed"},
		"DiffAdded":         {msg.DiffAdded(en), "Added"},
		"OnlySpacingChanged": {
			msg.OnlySpacingChanged(en), "Only blank lines or line endings are different. The words are the same.",
		},
		"NoChanges":     {msg.NoChanges(en), "This version is the same as the current text."},
		"RestoreButton": {msg.RestoreButton(en), "Restore this version"},
		"RestoreHint":   {msg.RestoreHint(en), "Restoring puts this text in the editor. Nothing changes for readers until you publish."},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

// TestSiteTextsApproved: the lines of the site's own parts around a
// reading page, as the approved table words them.
func TestSiteTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"PoweredFooter":    {msg.PoweredFooter(en, "Riverside"), "Published on Riverside"},
		"LandingSignIn":    {msg.LandingSignIn(en), "Sign in"},
		"LandingSignUp":    {msg.LandingSignUp(en), "Sign up"},
		"LandingReader":    {msg.LandingReader(en), "Read what people here publish"},
		"ReaderTitle":      {msg.ReaderTitle(en), "Reader"},
		"SitePageAbout":    {msg.SitePageAbout(en), "About"},
		"SitePagePrivacy":  {msg.SitePagePrivacy(en), "Privacy"},
		"ReaderEmpty":      {msg.ReaderEmpty(en), "No one has published anything yet."},
		"ReaderIn":         {msg.ReaderIn(en, "Uma's notes"), "in Uma's notes"},
		"ReaderBy":         {msg.ReaderBy(en, "uma"), "by uma"},
		"ReaderTagHeading": {msg.ReaderTagHeading(en, "rain"), "Posts tagged #rain"},
		"FeedReadTheRest":  {msg.FeedReadTheRest(en), "Read the rest"},
		"ReaderFeedTitle":  {msg.ReaderFeedTitle(en, "Riverside"), "Riverside: new posts"},
		"SiteBarAccount":   {msg.SiteBarAccount(en), "Your account"},
		"SiteBarLabel":     {msg.SiteBarLabel(en), "Site"},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

// TestReadingTextsApproved: the lines of a blog's reading pages, and of the page
// that asks a reader to come back in a moment, as the approved table
// words them.
func TestReadingTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"ReadMore":        {msg.ReadMore(en), "Read more"},
		"ReadMoreOf":      {msg.ReadMoreOf(en, "Rain"), "Read more of \u201cRain\u201d"},
		"PagingLabel":     {msg.PagingLabel(en), "Pages"},
		"NewerPosts":      {msg.NewerPosts(en), "Newer posts"},
		"OlderPosts":      {msg.OlderPosts(en), "Older posts"},
		"PageNumber":      {msg.PageNumber(en, 2), "Page 2"},
		"NoPostsYet":      {msg.NoPostsYet(en), "Nothing has been published here yet."},
		"TagHeading":      {msg.TagHeading(en, "Rain"), "Posts tagged #Rain"},
		"ArchiveLink":     {msg.ArchiveLink(en), "Archive"},
		"ArchiveHeading":  {msg.ArchiveHeading(en), "Archive"},
		"PreviousInNovel": {msg.PreviousInNovel(en), "Previous"},
		"NextInNovel":     {msg.NextInNovel(en), "Next"},
		"PostNavLabel":    {msg.PostNavLabel(en), "Previous and next"},
		"EditThisPost":    {msg.EditThisPost(en), "Edit this post"},
		"OpenPostsList":   {msg.OpenPostsList(en), "Posts"},
		"FeedLinkAtom":    {msg.FeedLinkAtom(en, "Notes"), "Notes (Atom)"},
		"FeedLinkRSS":     {msg.FeedLinkRSS(en, "Notes"), "Notes (RSS)"},
		"BusyTitle":       {msg.BusyTitle(en), "Try again in a moment"},
		"BusyBody":        {msg.BusyBody(en), "This page is being prepared. Reload it in a few seconds."},
		"SearchLabel":     {msg.SearchLabel(en), "Search"},
		"SearchButton":    {msg.SearchButton(en), "Search"},
		"UnlockTitle":     {msg.UnlockTitle(en, "uma"), "uma is protected"},
		"UnlockBody":      {msg.UnlockBody(en), "This blog asks for a password."},
		"UnlockLabel":     {msg.UnlockPasswordLabel(en), "Password"},
		"UnlockButton":    {msg.UnlockButton(en), "Open the blog"},
		"UnlockWrong":     {msg.UnlockWrong(en), "That password is not right."},
		"UnlockWait":      {msg.UnlockWait(en, 1), "Too many tries. Try again in 1 second."},
		"UnlockWaitMany":  {msg.UnlockWait(en, 20), "Too many tries. Try again in 20 seconds."},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

// TestSearchTextsApproved: the lines of the search pages and of the
// posts list's search and paging, as the approved table words them; a
// line that names the query keeps it apart, so that a page can isolate
// it, and reads whole as the table words it.
func TestSearchTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"SearchBlogTitle":      {msg.SearchBlogTitle(en, "Uma's notes"), "Search Uma's notes"},
		"SearchSiteTitle":      {msg.SearchSiteTitle(en, "Riverside"), "Search Riverside"},
		"SearchOwnTitle":       {msg.SearchOwnTitle(en), "Search your posts"},
		"SearchPrompt":         {msg.SearchPrompt(en), `Type one or more words. Put a phrase in "double quotes".`},
		"SearchNone":           {msg.SearchNone(en, "herons").String(), "Nothing matches “herons”."},
		"SearchTooLong":        {msg.SearchTooLong(en), "That search is too long. Use at most 10 words and 200 characters."},
		"SearchTooSlow":        {msg.SearchTooSlow(en), "That search took too long. Try fewer or longer words."},
		"SearchResultsHeading": {msg.SearchResultsHeading(en, "herons").String(), "Results for “herons”"},
		"SearchKindPage":       {msg.SearchKindPage(en), "Page"},
		"SearchStateDraft":     {msg.SearchStateDraft(en), "Draft"},
		"SearchStateScheduled": {msg.SearchStateScheduled(en), "Scheduled"},
		"SearchStatePublished": {msg.SearchStatePublished(en), "Published"},
		"PostsSearchLabel":     {msg.PostsSearchLabel(en), "Search your posts"},
		"PostsNewer":           {msg.PostsNewer(en), "Newer"},
		"PostsOlder":           {msg.PostsOlder(en), "Older"},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
	for name, f := range map[string]msg.Framed{
		"SearchNone":           msg.SearchNone(en, "herons"),
		"SearchResultsHeading": msg.SearchResultsHeading(en, "herons"),
	} {
		if f.Value != "herons" || f.Before+f.Value+f.After != f.String() {
			t.Errorf("%s(English) = %+v, want the query apart from the words around it", name, f)
		}
	}
}

// TestTextIsTheApprovedTable: the followers page's lines, and the
// fediverse and Gopher lines of a blog's settings and the blogs list, as
// the approved table words them.
func TestTextIsTheApprovedTable(t *testing.T) {
	t.Parallel()

	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"FollowersTitle":         {msg.FollowersTitle(en, "Notes"), "Followers of Notes"},
		"FollowersCount(0)":      {msg.FollowersCount(en, 0), "0 followers on the fediverse"},
		"FollowersCount(1)":      {msg.FollowersCount(en, 1), "1 follower on the fediverse"},
		"FollowersCount(101)":    {msg.FollowersCount(en, 101), "101 followers on the fediverse"},
		"FollowersEmpty":         {msg.FollowersEmpty(en), "No one follows this blog yet."},
		"FollowerAccount":        {msg.FollowerAccount(en), "Account"},
		"FollowerServer":         {msg.FollowerServer(en), "Server"},
		"FollowerActions":        {msg.FollowerActions(en), "Actions"},
		"FollowerRemove":         {msg.FollowerRemove(en), "Remove"},
		"FollowerRemoveLabel":    {msg.FollowerRemoveLabel(en, "@a@b.example"), "Remove @a@b.example from followers"},
		"FollowerBlock":          {msg.FollowerBlock(en), "Block"},
		"FollowerBlockLabel":     {msg.FollowerBlockLabel(en, "@a@b.example"), "Block @a@b.example"},
		"BlockedHeading":         {msg.BlockedHeading(en), "Blocked accounts"},
		"BlockedEmpty":           {msg.BlockedEmpty(en), "This blog blocks no one."},
		"FollowerUnblock":        {msg.FollowerUnblock(en), "Unblock"},
		"FollowerUnblockLabel":   {msg.FollowerUnblockLabel(en, "@a@b.example"), "Unblock @a@b.example"},
		"FollowerRemoved":        {msg.FollowerRemoved(en, "@a@b.example"), "@a@b.example no longer follows this blog. They can follow it again."},
		"FollowerBlocked":        {msg.FollowerBlocked(en, "@a@b.example"), "@a@b.example is blocked. They can't follow this blog, and their likes and boosts are gone."},
		"FollowerUnblocked":      {msg.FollowerUnblocked(en, "@a@b.example"), "@a@b.example is no longer blocked."},
		"BlocksFull":             {msg.BlocksFull(en), "This blog already blocks 1,000 accounts. Unblock one first."},
		"FollowersNewer":         {msg.FollowersNewer(en), "Newer"},
		"FollowersOlder":         {msg.FollowersOlder(en), "Older"},
		"FediverseHeading":       {msg.FediverseHeading(en), "Fediverse"},
		"GopherHeading":          {msg.GopherHeading(en), "Gopher"},
		"GopherLabel":            {msg.GopherLabel(en), "Offer this blog over Gopher"},
		"GopherHint":             {msg.GopherHint(en), "Gopher is an older, text-only way to read. It is not encrypted."},
		"GopherAddress":          {msg.GopherAddress(en, "gopher://example.org/1/mia/"), "Gopher address: gopher://example.org/1/mia/"},
		"GopherNotSetUp":         {msg.GopherNotSetUp(en), "Gopher is not set up on this site, so this has no effect yet."},
		"GopherNotServed":        {msg.GopherNotServed(en), "This blog is not available over Gopher, because not everyone may read it."},
		"FediverseAddress":       {msg.FediverseAddress(en, "@notes@blog.example"), "This blog's fediverse address is @notes@blog.example. People can follow it from Mastodon and other servers."},
		"FediverseOffSite":       {msg.FediverseOffSite(en), "This blog is not on the fediverse: federation is off on this site."},
		"FediverseOffVisibility": {msg.FediverseOffVisibility(en), "This blog is not on the fediverse: only public blogs are."},
		"FediverseHidden":        {msg.FediverseHidden(en), "It keeps its followers. They get what it publishes once it is on the fediverse again."},
		"FollowersLink":          {msg.FollowersLink(en, 12), "Followers (12)"},
		"FediverseHandle":        {msg.FediverseHandle(en, "@a@b.example"), "On the fediverse: @a@b.example"},
		"FollowLabel":            {msg.FollowLabel(en), "Your fediverse address"},
		"FollowHint":             {msg.FollowHint(en), "Such as @you@your.server. Your server will ask you to confirm."},
		"FollowButton":           {msg.FollowButton(en), "Follow"},
		"FollowInvalid":          {msg.FollowInvalid(en), "Type your address as @name@server, such as @you@your.server."},
		"FollowNotFound":         {msg.FollowNotFound(en), "Your server could not be found, or did not answer. Check the address and try again."},
		"FollowTooMany(1)":       {msg.FollowTooMany(en, 1), "Too many tries. Try again in 1 second."},
		"FollowTooMany(7)":       {msg.FollowTooMany(en, 7), "Too many tries. Try again in 7 seconds."},
		"FollowManualTitle":      {msg.FollowManualTitle(en, "Notes"), "Follow Notes from your app"},
		"FollowManualBody":       {msg.FollowManualBody(en, "@a@b.example"), "Your server does not say where to follow from. Search for @a@b.example in your app, then follow it there."},
		"FollowManualBack":       {msg.FollowManualBack(en), "Back to the blog"},
		"FollowContinue":         {msg.FollowContinue(en), "Continue to your server"},
		"ReactionsLabel":         {msg.ReactionsLabel(en), "On the fediverse"},
		"LikesCount(1)":          {msg.LikesCount(en, 1), "1 like"},
		"LikesCount(2)":          {msg.LikesCount(en, 2), "2 likes"},
		"BoostsCount(1)":         {msg.BoostsCount(en, 1), "1 boost"},
		"BoostsCount(3)":         {msg.BoostsCount(en, 3), "3 boosts"},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

// TestGopherTextsApproved: what Gopher shows a reader, in the approved
// words.
func TestGopherTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"GopherVisitWeb":      {msg.GopherVisitWeb(en), "Visit this site on the web"},
		"GopherSearchAll":     {msg.GopherSearchAll(en), "Search all blogs"},
		"GopherBlogs":         {msg.GopherBlogs(en), "Blogs"},
		"GopherMoreBlogs":     {msg.GopherMoreBlogs(en), "More blogs"},
		"GopherPreviousBlogs": {msg.GopherPreviousBlogs(en), "Previous blogs"},
		"GopherNoBlogs":       {msg.GopherNoBlogs(en), "No blogs are listed here yet."},
		"GopherNoBlogYet":     {msg.GopherNoBlogYet(en), "There is no blog here yet."},
		"GopherTags":          {msg.GopherTags(en), "Tags"},
		"GopherSearchBlog":    {msg.GopherSearchBlog(en), "Search this blog"},
		"GopherReadOnWeb":     {msg.GopherReadOnWeb(en), "Read this blog on the web"},
		"GopherTagCount":      {msg.GopherTagCount(en, "harbour", 3), "harbour (3)"},
		"GopherMoreTags":      {msg.GopherMoreTags(en), "More tags"},
		"GopherPreviousTags":  {msg.GopherPreviousTags(en), "Previous tags"},
		"GopherNoTags":        {msg.GopherNoTags(en), "This blog has no tags yet."},
		"GopherTagHeading":    {msg.GopherTagHeading(en, "harbour"), "Posts tagged harbour"},
		"GopherNoResults":     {msg.GopherNoResults(en), "No posts match your search."},
		"GopherMoreResults":   {msg.GopherMoreResults(en), "There are more results. Add a word to narrow the search."},
		"GopherNotFound":      {msg.GopherNotFound(en), "There is nothing at this address."},
		"GopherMembersOnly":   {msg.GopherMembersOnly(en), "This site is for members only. It is not available over Gopher."},
		"GopherBusy":          {msg.GopherBusy(en), "The server is busy. Try again in a minute."},
		"GopherFault":         {msg.GopherFault(en), "Something went wrong. Try again later."},
		"GopherMovedPlain":    {msg.GopherMovedPlain(en), "This post has moved. Its new address is:"},
		"GopherMoved":         {msg.GopherMoved(en), "This post has moved."},
		"GopherUnknownView":   {msg.GopherUnknownView(en), "This item is not available in that form."},
		"GopherData":          {msg.GopherData(en), "This server does not accept data."},
		"GopherMalformed":     {msg.GopherMalformed(en), "The server did not understand the request."},
		"GopherWebLinkTitle":  {msg.GopherWebLinkTitle(en), "Web link"},
		"GopherWebLinkLead":   {msg.GopherWebLinkLead(en), "This link leads to a web page:"},
		"GopherImage":         {msg.GopherImage(en), "Image"},
		"GopherImageOf":       {msg.GopherImageOf(en, "the harbour at dusk"), "Image: the harbour at dusk"},
		"GopherVideo":         {msg.GopherVideo(en), "Video"},
		"GopherAudio":         {msg.GopherAudio(en), "Audio"},
		"GopherEmbed":         {msg.GopherEmbed(en), "Embedded page"},
		"GopherDate": {
			msg.GopherDate(en, time.Date(2026, time.December, 14, 23, 30, 0, 0, time.UTC)), "14 December 2026",
		},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

// TestMailRelayTestTextApproved: the message pisati mail test sends, in
// the approved words.
func TestMailRelayTestTextApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"MailRelayTestSubject": {msg.MailRelayTestSubject(en), "Pisati test message"},
		"MailRelayTestBody": {
			msg.MailRelayTestBody(en, "Riverside"),
			"This message was sent by pisati mail test, to check that Riverside can send mail through its relay. You can delete it.",
		},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

// TestMailTextApproved: every subject and text of the mail Pisati sends,
// in the approved words, for fixed values: the account messages, each
// signed with the site's name and address, the blog confirmations, and
// the newsletter's and the admin message's own lines.
func TestMailTextApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	const (
		site     = "Riverside"
		base     = "https://riverside.example"
		user     = "ana"
		browser  = "Firefox"
		system   = "Linux"
		link     = "https://riverside.example/_/email/TOKEN"
		blog     = "Notes"
		blogURL  = "https://riverside.example/notes/"
		postURL  = "https://riverside.example/notes/a-post"
		unsubURL = "https://riverside.example/_/unsubscribe/TOKEN"
	)
	at := time.Date(2026, time.November, 26, 14, 5, 0, 0, time.FixedZone("CET", 3600))
	for name, c := range map[string]struct{ got, want string }{
		"MailMethodChangedSubject": {msg.MailMethodChangedSubject(en, site), "Riverside: a sign-in method on your account changed"},
		"MailMethodChangedBody": {
			msg.MailMethodChangedBody(en, user, at, base),
			"A sign-in method on your account ana changed at 26 November 2026, 13:05 (UTC).\n\n" +
				"If you did this, there is nothing to do. If not, sign in and check your account's security page now:\n" +
				"https://riverside.example/account\n\nIf you can't sign in, ask the site's admins for help.",
		},
		"MailRecoveryUsedSubject": {msg.MailRecoveryUsedSubject(en, site), "Riverside: a recovery code was used"},
		"MailRecoveryUsedBody(1)": {
			msg.MailRecoveryUsedBody(en, user, at, 1, base),
			"A recovery code for ana was used to sign in at 26 November 2026, 13:05 (UTC). You have 1 code left.\n\n" +
				"If this wasn't you, sign in and check your security page:\nhttps://riverside.example/account",
		},
		"MailRecoveryUsedBody(0)": {
			msg.MailRecoveryUsedBody(en, user, at, 0, base),
			"A recovery code for ana was used to sign in at 26 November 2026, 13:05 (UTC). You have 0 codes left.\n\n" +
				"If this wasn't you, sign in and check your security page:\nhttps://riverside.example/account",
		},
		"MailSecondStepFailedSubject": {msg.MailSecondStepFailedSubject(en, site), "Riverside: someone has your password"},
		"MailSecondStepFailedBody": {
			msg.MailSecondStepFailedBody(en, user, at, browser, system, base),
			"Someone typed the right password for ana at 26 November 2026, 13:05 (UTC), from Firefox on Linux, " +
				"but not the second step.\n\nIf this wasn't you, change your password now:\nhttps://riverside.example/account/password",
		},
		"MailNewBrowserSubject": {msg.MailNewBrowserSubject(en, site, browser, system), "Riverside: new sign-in from Firefox on Linux"},
		"MailNewBrowserBody": {
			msg.MailNewBrowserBody(en, user, browser, system, at, base),
			"Your account ana was signed in to from a browser we had not seen before:\n\n" +
				"Firefox on Linux, at 26 November 2026, 13:05 (UTC).\n\n" +
				"If this was you, there is nothing to do. If not, sign out everywhere and change your password:\n" +
				"https://riverside.example/account\n\nYour security log:\nhttps://riverside.example/account",
		},
		"MailAdminResetSubject": {msg.MailAdminResetSubject(en, site), "Riverside: an admin reset your sign-in"},
		"MailAdminResetBody": {
			msg.MailAdminResetBody(en, site, msg.MailAdminResetWhat(en, app.ResetPassword), user, at),
			"An admin of Riverside reset your password for ana at 26 November 2026, 13:05 (UTC), and signed you out " +
				"everywhere. They will send you a link to set it up again.\n\nIf you didn't ask for this, contact the site's admins.",
		},
		"MailAdminResetWhat(ResetPassword)": {msg.MailAdminResetWhat(en, app.ResetPassword), "your password"},
		"MailAdminResetWhat(ResetMethods)":  {msg.MailAdminResetWhat(en, app.ResetMethods), "your sign-in methods"},
		"MailAdminResetWhat(0)":             {msg.MailAdminResetWhat(en, 0), "your sign-in methods"},
		"MailResetSubject":                  {msg.MailResetSubject(en, site), "Riverside: reset your password"},
		"MailResetBody": {
			msg.MailResetBody(en, user, link),
			"Someone asked to reset the password of ana. To choose a new one, open this link within 30 minutes:\n\n" +
				link + "\n\nYou will also need your authenticator app, a recovery code or a passkey.\n\n" +
				"If you didn't ask, ignore this message. Your password has not changed.",
		},
		"MailAddressConfirmSubject": {msg.MailAddressConfirmSubject(en, site), "Riverside: confirm your email address"},
		"MailAddressConfirmBody": {
			msg.MailAddressConfirmBody(en, user, link),
			"Confirm that this address belongs to the account ana. Open this link within 24 hours:\n\n" + link +
				"\n\nIf you didn't ask for this, ignore this message.",
		},
		"MailAddressChangingSubject": {msg.MailAddressChangingSubject(en, site), "Riverside: your email address is changing"},
		"MailAddressChangingBody": {
			msg.MailAddressChangingBody(en, user, at, link),
			"Someone asked to change the email address of ana away from this address, at 26 November 2026, 13:05 (UTC). " +
				"Nothing else is needed from you if it was you.\n\nIf it wasn't you, report it within 7 days. We will undo " +
				"the change, sign every session out and tell the site's admins:\n\n" + link,
		},
		"MailAddressRemovedSubject": {msg.MailAddressRemovedSubject(en, site), "Riverside: this address was removed from your account"},
		"MailAddressRemovedBody": {
			msg.MailAddressRemovedBody(en, user, at, link),
			"This address is no longer the email address of ana (since 26 November 2026, 13:05, UTC).\n\n" +
				"If you didn't do this, report it:\n\n" + link,
		},
		"MailAddressTakenSubject": {msg.MailAddressTakenSubject(en, site), "Riverside: someone tried to add this address"},
		"MailAddressTakenBody": {
			msg.MailAddressTakenBody(en, site, at),
			"Someone tried to add this address to another account on Riverside, at 26 November 2026, 13:05 (UTC). " +
				"It stays with your account, and nothing has changed.\n\nYou don't need to do anything.",
		},
		"MailAddressReportedSubject": {msg.MailAddressReportedSubject(en, site), "Riverside: a user reported an email change"},
		"MailAddressReportedBody": {
			msg.MailAddressReportedBody(en, user),
			"The account ana reported a change of its email address that it says it did not make. The change is " +
				"undone, and the account was signed out everywhere.\n\nTo look at the account, run: pisati user show ana",
		},
		"MailSignature":               {msg.MailSignature(en, site, base), "-- \nRiverside\nhttps://riverside.example"},
		"MailSubscribeConfirmSubject": {msg.MailSubscribeConfirmSubject(en, blog), "Confirm your subscription to Notes"},
		"MailSubscribeConfirmBody": {
			msg.MailSubscribeConfirmBody(en, blog, link),
			"Someone asked to get new posts from Notes at this address. To confirm, open this link within 3 days:\n\n" +
				link + "\n\nIf it wasn't you, ignore this message: nothing will be sent.",
		},
		"MailReplyToConfirmSubject": {msg.MailReplyToConfirmSubject(en, blog), "Confirm the reply-to address of Notes"},
		"MailReplyToConfirmBody": {
			msg.MailReplyToConfirmBody(en, "Ana", blog, link),
			"Ana asked for replies to Notes's newsletter to come to this address. To agree, open this link within 3 days:\n\n" +
				link + "\n\nIf you don't know about this, ignore this message.",
		},
		"MailNewsletterUntitled": {msg.MailNewsletterUntitled(en, blog), "New post on Notes"},
		"MailTestSubject":        {msg.MailTestSubject(en, "A post"), "[Test] A post"},
		"MailReadFullPost":       {msg.MailReadFullPost(en), "Read the full post"},
		"MailReadFullPostText":   {msg.MailReadFullPostText(en, postURL), "Read the full post: " + postURL},
		"MailNewsletterWhy": {
			msg.MailNewsletterWhy(en, blog, blogURL).String(),
			"You're getting this because you subscribed to Notes at " + blogURL + ".",
		},
		"MailUnsubscribe":     {msg.MailUnsubscribe(en), "Unsubscribe"},
		"MailUnsubscribeText": {msg.MailUnsubscribeText(en, unsubURL), "Unsubscribe: " + unsubURL},
		"MailNewsletterFooter": {
			msg.MailNewsletterFooter(en, blog, blogURL, unsubURL, "1 Quay Street\nRiverside"),
			"—\nYou're getting this because you subscribed to Notes at " + blogURL + ".\nUnsubscribe: " + unsubURL +
				"\n1 Quay Street\nRiverside",
		},
		"MailNewsletterFooter(no postal)": {
			msg.MailNewsletterFooter(en, blog, blogURL, unsubURL, ""),
			"—\nYou're getting this because you subscribed to Notes at " + blogURL + ".\nUnsubscribe: " + unsubURL,
		},
		"MailAdminFooter": {
			msg.MailAdminFooter(en, site),
			"—\nThis is a service message from the admins of Riverside to every account with an email address. " +
				"It is not marketing, and you can't turn it off while you have an address here.",
		},
		"Dir": {en.Dir(), "ltr"},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
	why := msg.MailNewsletterWhy(en, blog, blogURL)
	if why.Value != blogURL {
		t.Errorf("MailNewsletterWhy's value = %q, want the blog's address %q", why.Value, blogURL)
	}
}

// TestAddressEventTextsApproved: the new security events and the
// address-changed notice, in the approved words.
func TestAddressEventTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	at := time.Date(2026, 11, 26, 14, 5, 59, 0, time.FixedZone("AEDT", 11*60*60))
	for name, c := range map[string]struct{ got, want string }{
		"NoticeAddressChanged":  {msg.NoticeAddressChanged(en, at), "Your email address changed on 26 November 2026, 03:05 UTC. If this wasn't you, sign out everywhere else, then contact the site's admin."},
		"EventAddressAdded":     {msg.EventAddressAdded(en), "Email address added"},
		"EventAddressChanged":   {msg.EventAddressChanged(en), "Email address changed"},
		"EventAddressRemoved":   {msg.EventAddressRemoved(en), "Email address removed"},
		"EventAddressReported":  {msg.EventAddressReported(en), "Email change reported as not yours, and undone"},
		"EventPasswordReset":    {msg.EventPasswordReset(en), "Password reset with an emailed link"},
		"EventNewBlogsAllowed":  {msg.EventNewBlogsAllowed(en), "New blogs allowed again"},
		"EventProviderReplaced": {msg.EventProviderReplaced(en, "Example ID"), "Link to the site's old sign-in provider removed, because the site now uses Example ID"},
		"EventUnproven":         {msg.EventUnproven(en), "Not proven"},
		"EventLogAcknowledged":  {msg.EventLogAcknowledged(en), "This log was changed outside Pisati. Entries before this one are not proven"},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

// TestEmailTextsApproved: the account's email page and its links' pages,
// in the approved words.
func TestEmailTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"EmailHeading":       {msg.EmailHeading(en), "Email"},
		"EmailNone":          {msg.EmailNone(en), "No email address. Add one to get security notices and to reset your password by email."},
		"EmailCurrent":       {msg.EmailCurrent(en, "a@b.example"), "Your email address is a@b.example."},
		"EmailPending":       {msg.EmailPending(en, "a@b.example"), "We sent a link to a@b.example. Your address changes when you open it."},
		"EmailLabel":         {msg.EmailLabel(en), "Email address"},
		"EmailHint":          {msg.EmailHint(en), "We send a link to confirm it. Only you and the site's admins see it."},
		"EmailCodeLabel":     {msg.EmailCodeLabel(en), "Code from your app, or a recovery code"},
		"EmailPasskeyHint":   {msg.EmailPasskeyHint(en), "Confirm with one of your passkeys."},
		"EmailSave":          {msg.EmailSave(en), "Add address"},
		"EmailChange":        {msg.EmailChange(en), "Change address"},
		"EmailRemove":        {msg.EmailRemove(en), "Remove address"},
		"EmailRemoveHint":    {msg.EmailRemoveHint(en), "You will no longer get security notices or reset links by email."},
		"EmailSent":          {msg.EmailSent(en), "Check your inbox. If the address can be used, a link to confirm it is on its way."},
		"EmailRemoved":       {msg.EmailRemoved(en), "Your email address is removed."},
		"EmailInvalid":       {msg.EmailInvalid(en), "Type an address such as you@example.org."},
		"EmailWrongCode":     {msg.EmailWrongCode(en), "That code is not right. Try again."},
		"EmailTooMany":       {msg.EmailTooMany(en), "You have asked for 5 confirmation links today. Try again tomorrow."},
		"EmailConfirmTitle":  {msg.EmailConfirmTitle(en), "Confirm your email address"},
		"EmailConfirmBody":   {msg.EmailConfirmBody(en, "a@b.example"), "Use a@b.example for this account?"},
		"EmailConfirmButton": {msg.EmailConfirmButton(en), "Confirm"},
		"EmailConfirmed":     {msg.EmailConfirmed(en, "a@b.example"), "Done. a@b.example is now your email address."},
		"LinkGoneTitle":      {msg.LinkGoneTitle(en), "This link no longer works"},
		"LinkGoneBody":       {msg.LinkGoneBody(en), "It may have expired, or been used already."},
		"ReportTitle":        {msg.ReportTitle(en), "Report an email change"},
		"ReportBody":         {msg.ReportBody(en), "If you did not change your email address, report it. We will undo the change, sign you out everywhere and tell the site's admins."},
		"ReportButton":       {msg.ReportButton(en), "Report it"},
		"Reported":           {msg.Reported(en), "Thank you. The change is undone and every session is signed out. Sign in again, and check your account's security page."},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

// TestResetTextsApproved: the password reset's pages, in the approved
// words.
func TestResetTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"ForgotLink":         {msg.ForgotLink(en), "Forgot your password?"},
		"ResetTitle":         {msg.ResetTitle(en), "Reset your password"},
		"ResetLabel":         {msg.ResetLabel(en), "Username or email address"},
		"ResetButton":        {msg.ResetButton(en), "Send me a link"},
		"ResetSent":          {msg.ResetSent(en), "If an account matches and has a confirmed email address, we've sent a link to it. It works for 30 minutes."},
		"ResetNoMail":        {msg.ResetNoMail(en), "No email? An admin can reset your sign-in."},
		"ResetFormTitle":     {msg.ResetFormTitle(en), "Choose a new password"},
		"ResetPasswordLabel": {msg.ResetPasswordLabel(en), "New password"},
		"ResetCodeLabel":     {msg.ResetCodeLabel(en), "Code from your app, or a recovery code"},
		"ResetPasskeyHint":   {msg.ResetPasskeyHint(en), "Then confirm with one of your passkeys."},
		"ResetPasskeyNoScript": {
			msg.ResetPasskeyNoScript(en),
			"Confirming with a passkey needs JavaScript. Turn it on, or ask an admin to reset your sign-in.",
		},
		"ResetSave":       {msg.ResetSave(en), "Save new password"},
		"ResetDone":       {msg.ResetDone(en), "Your password is changed and every session is signed out. Sign in with your new password."},
		"ResetWrong":      {msg.ResetWrong(en), "That code or passkey was not right. Try again."},
		"ResetTooMany 1":  {msg.ResetTooMany(en, 1), "Too many tries. Try again in 1 second."},
		"ResetTooMany 30": {msg.ResetTooMany(en, 30), "Too many tries. Try again in 30 seconds."},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

// TestNewsletterTextsApproved: the newsletter settings and the reply-to confirmation, in the approved words.
func TestNewsletterTextsApproved(t *testing.T) {
	t.Parallel()
	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"NewsletterHeading":          {msg.NewsletterHeading(en), "Email newsletter"},
		"NewsletterLink":             {msg.NewsletterLink(en), "Email newsletter"},
		"NewsletterOn":               {msg.NewsletterOn(en), "Let readers subscribe by email"},
		"NewsletterOnHint":           {msg.NewsletterOnHint(en), "Each new public post is emailed to subscribers once. You will see their addresses."},
		"NewsletterFormat":           {msg.NewsletterFormat(en), "Format"},
		"NewsletterFormatHTML":       {msg.NewsletterFormatHTML(en), "Simple HTML"},
		"NewsletterFormatHTMLHint":   {msg.NewsletterFormatHTMLHint(en), "Readable in every mail app, with a plain text copy."},
		"NewsletterFormatText":       {msg.NewsletterFormatText(en), "Plain text only"},
		"NewsletterFormatTextHint":   {msg.NewsletterFormatTextHint(en), "No styling at all."},
		"NewsletterContent":          {msg.NewsletterContent(en), "What to send"},
		"NewsletterFull":             {msg.NewsletterFull(en), "The whole post"},
		"NewsletterExcerpt":          {msg.NewsletterExcerpt(en), "The start, with a link to the rest"},
		"NewsletterHold":             {msg.NewsletterHold(en), "Wait before sending (minutes)"},
		"NewsletterHoldHint":         {msg.NewsletterHoldHint(en), "Time to fix a mistake. 0 sends at once; up to 1,440."},
		"NewsletterReplyTo":          {msg.NewsletterReplyTo(en), "Reply-to address"},
		"NewsletterReplyToHint":      {msg.NewsletterReplyToHint(en), "Replies to the newsletter go here, once you confirm it. Leave empty for none."},
		"NewsletterPostal":           {msg.NewsletterPostal(en), "Postal address (optional)"},
		"NewsletterPostalHint":       {msg.NewsletterPostalHint(en), "Shown at the end of each newsletter, if your country's law asks for one."},
		"NewsletterSave":             {msg.NewsletterSave(en), "Save"},
		"NewsletterSaved":            {msg.NewsletterSaved(en), "Saved."},
		"NewsletterPausedSite":       {msg.NewsletterPausedSite(en), "Paused: the site's admins have turned email subscriptions off. Your subscribers are kept."},
		"NewsletterPausedVisibility": {msg.NewsletterPausedVisibility(en), "Paused: only public blogs can send newsletters. Your subscribers are kept."},
		"NewsletterPausedOff":        {msg.NewsletterPausedOff(en), "Paused: subscriptions are off. Your subscribers are kept, and get the next post if you turn them on again."},
		"BlogSuspended":              {msg.BlogSuspended(en), "An admin of the site has suspended this blog. Nobody else can see it, and it sends nothing. You can still read, export and delete its posts, or delete the blog."},
		"NewsletterHoldInvalid":      {msg.NewsletterHoldInvalid(en), "Type a number of minutes from 0 to 1,440."},
		"NewsletterPostalInvalid":    {msg.NewsletterPostalInvalid(en), "Use at most 300 characters on at most 5 lines."},
		"NewsletterReplyToASCII":     {msg.NewsletterReplyToASCII(en), "Use an address whose part before the @ has no letters outside English: it appears in every newsletter's headers."},
		"NewsletterMembersOnly":      {msg.NewsletterMembersOnly(en), "This site is for members only, so only its members can subscribe, each with their own account's address."},
		"ReplyToConfirmTitle":        {msg.ReplyToConfirmTitle(en), "Confirm a reply-to address"},
		"ReplyToConfirmButton":       {msg.ReplyToConfirmButton(en), "Confirm"},
		"NewsletterReplyToPending":   {msg.NewsletterReplyToPending(en, "a@b.example"), "Waiting for a@b.example to be confirmed."},
		"NewsletterCount(0)":         {msg.NewsletterCount(en, 0), "0 subscribers will receive the next post."},
		"NewsletterCount(1)":         {msg.NewsletterCount(en, 1), "1 subscriber will receive the next post."},
		"NewsletterCount(101)":       {msg.NewsletterCount(en, 101), "101 subscribers will receive the next post."},
		"ReplyToConfirmBody":         {msg.ReplyToConfirmBody(en, "a@b.example", "Notes"), "Use a@b.example as the reply-to address of Notes's newsletter?"},
		"ReplyToConfirmed":           {msg.ReplyToConfirmed(en, "a@b.example"), "Done. Replies will go to a@b.example."},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

// TestSubscribeTextsApproved: the subscribe form, its answers and the
// confirmation link's page, members-only sites' included, in the approved
// words.
func TestSubscribeTextsApproved(t *testing.T) {
	t.Parallel()
	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"SubscribeHeading":          {msg.SubscribeHeading(en), "Get new posts by email"},
		"SubscribeLabel":            {msg.SubscribeLabel(en), "Your email address"},
		"SubscribeHint":             {msg.SubscribeHint(en, "ana"), "We send a link to confirm. ana will see your address. Unsubscribe any time."},
		"SubscribeButton":           {msg.SubscribeButton(en), "Subscribe"},
		"SubscribeInvalid":          {msg.SubscribeInvalid(en), "Type an address such as you@example.org."},
		"SubscribeTooMany(1)":       {msg.SubscribeTooMany(en, 1), "Too many tries. Try again in 1 second."},
		"SubscribeTooMany(10)":      {msg.SubscribeTooMany(en, 10), "Too many tries. Try again in 10 seconds."},
		"SubscribeSentTitle":        {msg.SubscribeSentTitle(en), "Check your inbox"},
		"SubscribeSentBody":         {msg.SubscribeSentBody(en, "Notes"), "If this address can subscribe to Notes, a link to confirm is on its way. Nothing is sent until you open it."},
		"SubscribeBack":             {msg.SubscribeBack(en, "Notes"), "Back to Notes"},
		"SubscriptionConfirmTitle":  {msg.SubscriptionConfirmTitle(en, "Notes"), "Subscribe to Notes?"},
		"SubscriptionConfirmBody":   {msg.SubscriptionConfirmBody(en, "a@b.example"), "New posts will be emailed to a@b.example."},
		"SubscriptionConfirmButton": {msg.SubscriptionConfirmButton(en), "Confirm subscription"},
		"SubscriptionConfirmed":     {msg.SubscriptionConfirmed(en, "Notes"), "You're subscribed to Notes. Every email has a link to unsubscribe."},
		"SubscribeAsMember":         {msg.SubscribeAsMember(en), "Subscribe with your account's address"},
		"SubscribedAsMember":        {msg.SubscribedAsMember(en), "You're subscribed. Each new post will reach your account's email address."},
		"SubscribeNeedsAddress":     {msg.SubscribeNeedsAddress(en), "To subscribe, add an email address to your account first."},
		"SubscribeMemberFull":       {msg.SubscribeMemberFull(en), "This blog can't take more subscribers right now."},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

// TestSubscribersTextsApproved: the subscribers page and the unsubscribe
// page, in the approved words.
func TestSubscribersTextsApproved(t *testing.T) {
	t.Parallel()
	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"SubscribersTitle":      {msg.SubscribersTitle(en, "Notes"), "Subscribers of Notes"},
		"SubscribersCount(0)":   {msg.SubscribersCount(en, 0), "0 confirmed subscribers"},
		"SubscribersCount(1)":   {msg.SubscribersCount(en, 1), "1 confirmed subscriber"},
		"SubscribersCount(101)": {msg.SubscribersCount(en, 101), "101 confirmed subscribers"},
		"SubscribersEmpty":      {msg.SubscribersEmpty(en), "No one subscribes yet."},
		"SubscriberColumn":      {msg.SubscriberColumn(en), "Subscriber"},
		"SubscribersLink":       {msg.SubscribersLink(en), "Subscribers"},
		"SubscriberSince":       {msg.SubscriberSince(en), "Subscribed"},
		"SubscriberActions":     {msg.SubscriberActions(en), "Actions"},
		"SubscriberRemove":      {msg.SubscriberRemove(en), "Remove"},
		"SubscriberRemoveLabel": {msg.SubscriberRemoveLabel(en, "a@b.example"), "Remove a@b.example"},
		"SubscriberRemoved":     {msg.SubscriberRemoved(en), "The subscriber is removed. They get no more posts."},
		"SubscribersExport":     {msg.SubscribersExport(en), "Download as CSV"},
		"SubscribersNewer":      {msg.SubscribersNewer(en), "Newer"},
		"SubscribersOlder":      {msg.SubscribersOlder(en), "Older"},
		"UnsubscribeTitle":      {msg.UnsubscribeTitle(en), "Unsubscribe"},
		"UnsubscribeBody":       {msg.UnsubscribeBody(en), "Stop getting new posts by email?"},
		"UnsubscribeButton":     {msg.UnsubscribeButton(en), "Unsubscribe"},
		"Unsubscribed":          {msg.Unsubscribed(en), "You're unsubscribed. You will get no more posts from this blog."},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

// TestPostEmailTextsApproved: a post's email page and the reasons a
// newsletter was not sent, in the approved words.
func TestPostEmailTextsApproved(t *testing.T) {
	t.Parallel()
	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"PostEmailLink":          {msg.PostEmailLink(en), "Email"},
		"PostEmailTitle":         {msg.PostEmailTitle(en, "Hello"), "Email: Hello"},
		"PostEmailWaiting":       {msg.PostEmailWaiting(en, "10 Dec 2026, 09:40"), "Goes out to subscribers at 10 Dec 2026, 09:40."},
		"PostEmailSending":       {msg.PostEmailSending(en, 3, 7), "Sending: 3 of 7."},
		"PostEmailSent(0)":       {msg.PostEmailSent(en, 0), "Emailed to 0 subscribers."},
		"PostEmailSent(1)":       {msg.PostEmailSent(en, 1), "Emailed to 1 subscriber."},
		"PostEmailSent(101)":     {msg.PostEmailSent(en, 101), "Emailed to 101 subscribers."},
		"PostEmailPartly":        {msg.PostEmailPartly(en, 5, 7, "Why."), "Partly emailed: 5 of 7. Why."},
		"PostEmailNot":           {msg.PostEmailNot(en, "Why."), "Not emailed. Why."},
		"PostEmailNotYet":        {msg.PostEmailNotYet(en), "Emailed to subscribers when it is first published."},
		"PostEmailNever":         {msg.PostEmailNever(en), "Not emailed: it was published before this blog had a newsletter."},
		"PostEmailSkip":          {msg.PostEmailSkip(en), "Don't email this post"},
		"PostEmailSkipSave":      {msg.PostEmailSkipSave(en), "Save"},
		"PostEmailTest":          {msg.PostEmailTest(en), "Send me a test"},
		"PostEmailTestSent":      {msg.PostEmailTestSent(en, "a@b.example"), "A test is on its way to a@b.example."},
		"PostEmailTestNoAddress": {msg.PostEmailTestNoAddress(en), "Add an email address to your account to send yourself a test."},
		"PostEmailTestTooMany":   {msg.PostEmailTestTooMany(en), "You have sent 5 tests this hour. Try again later."},
		"DropMailOff":            {msg.DropMailOff(en), "Mail was off when it was due."},
		"DropSiteOff":            {msg.DropSiteOff(en), "Email subscriptions were off on this site when it was due."},
		"DropBlogOff":            {msg.DropBlogOff(en), "The newsletter was off when it was due."},
		"DropNotPublic":          {msg.DropNotPublic(en), "The post or the blog was not public when it was due."},
		"DropWriterOff":          {msg.DropWriterOff(en), "Your account was turned off when it was due."},
		"DropSkipped":            {msg.DropSkipped(en), "You chose not to email it."},
		"DropRelayFailing":       {msg.DropRelayFailing(en), "The mail server kept failing for a day, so the rest was not sent."},
		"DropNoSMTPUTF8(1)":      {msg.DropNoSMTPUTF8(en, 1), "The mail server can't take addresses with letters outside English, so 1 subscriber got nothing."},
		"DropNoSMTPUTF8(2)":      {msg.DropNoSMTPUTF8(en, 2), "The mail server can't take addresses with letters outside English, so 2 subscribers got nothing."},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

// TestAdminTextsApproved: the admin panel's texts are the approved ones,
// each count in its plural forms.
func TestAdminTextsApproved(t *testing.T) {
	t.Parallel()
	en := msg.English
	mia, err := account.ParseUsername("mia")
	if err != nil {
		t.Fatal(err)
	}
	since := time.Date(2026, time.December, 14, 9, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct{ got, want string }{
		"AdminStaleForm":             {msg.AdminStaleForm(en), "It's been more than 10 minutes since you confirmed it's you. Your text is kept below. Confirm it's you, then send it again."},
		"AdminStaleLink":             {msg.AdminStaleLink(en), "Confirm it's you (opens a new tab)"},
		"AdminNavFederation":         {msg.AdminNavFederation(en), "Federation"},
		"AdminNavSettings":           {msg.AdminNavSettings(en), "Settings"},
		"AdminNavMessages":           {msg.AdminNavMessages(en), "Messages"},
		"AdminNavHistory":            {msg.AdminNavHistory(en), "History"},
		"AdminNavPages":              {msg.AdminNavPages(en), "Site pages"},
		"AdminPreviewButton":         {msg.AdminPreviewButton(en), "Preview"},
		"AdminSendToEvery":           {msg.AdminSendToEvery(en), "Send to every account"},
		"AdminSendTo":                {msg.AdminSendTo(en, "uma"), "Send to uma"},
		"AdminPageAbout":             {msg.AdminPageAbout(en), "About"},
		"AdminPagePrivacy":           {msg.AdminPagePrivacy(en), "Privacy"},
		"AdminPageHint":              {msg.AdminPageHint(en, "/about"), "Shown at /about. Leave empty to have no page."},
		"AdminPageConflict":          {msg.AdminPageConflict(en), "Someone else saved this page while you were editing. Their text and yours are both below."},
		"AdminBlockConfirm(14)":      {msg.AdminBlockConfirm(en, "example.social", 14), "Blocking example.social removes its 14 followers from every blog here. Block it?"},
		"AdminBlockConfirm(1)":       {msg.AdminBlockConfirm(en, "example.social", 1), "Blocking example.social removes its 1 follower from every blog here. Block it?"},
		"AdminLink":                  {msg.AdminLink(en), "Admin"},
		"AdminOverview":              {msg.AdminOverview(en), "Overview"},
		"AdminNavSignups(2)":         {msg.AdminNavSignups(en, 2), "Sign-ups (2)"},
		"AdminAccounts":              {msg.AdminAccounts(en), "Accounts"},
		"AdminWaiting":               {msg.AdminWaiting(en), "Waiting for you"},
		"AdminAttention":             {msg.AdminAttention(en), "Needs attention"},
		"AdminThisSite":              {msg.AdminThisSite(en), "This site"},
		"AdminSignupsWaiting(1)":     {msg.AdminSignupsWaiting(en, 1), "1 sign-up to review"},
		"AdminSignupsWaiting(2)":     {msg.AdminSignupsWaiting(en, 2), "2 sign-ups to review"},
		"AdminReportsOpen(1)":        {msg.AdminReportsOpen(en, 1), "1 open report"},
		"AdminReportsOpen(2)":        {msg.AdminReportsOpen(en, 2), "2 open reports"},
		"AdminNothingWaiting":        {msg.AdminNothingWaiting(en), "Nothing is waiting."},
		"AdminServersFailing(3)":     {msg.AdminServersFailing(en, 3, since), "3 servers haven't accepted deliveries since 14 December"},
		"AdminServersFailing(1)":     {msg.AdminServersFailing(en, 1, since), "1 server hasn't accepted deliveries since 14 December"},
		"AdminNothingNeedsAttention": {msg.AdminNothingNeedsAttention(en), "Nothing needs attention."},
		"AdminSiteCounts":            {msg.AdminSiteCounts(en, 41, 38, 1204, "0.9.0"), "41 accounts \u00b7 38 blogs \u00b7 1,204 published posts \u00b7 Pisati v0.9.0"},
		"AdminSiteCounts(1)":         {msg.AdminSiteCounts(en, 1, 1, 1, "dev"), "1 account \u00b7 1 blog \u00b7 1 published post \u00b7 Pisati dev"},
		"AdminNoReset": {msg.AdminNoReset(en), "Sign-ins can't be reset here. The person can reset a forgotten password from the sign-in page, " +
			"by email. If they lost their second factor, the server's operator can run pisati user reset."},
		"AdminDeleteIntro": {msg.AdminDeleteIntro(en), "Type the username to delete this account, its blogs and everything in them. " +
			"This can't be undone."},
		"AdminOwnershipIntro": {msg.AdminOwnershipIntro(en), "Type the username of the new owner. You'll become an admin."},
		"AdminBlogsHeld": {msg.AdminBlogsHeld(en), "This account can't make new blogs, because one of its blogs was deleted while " +
			"suspended."},
		"AdminAllowBlogs":              {msg.AdminAllowBlogs(en), "Allow new blogs again"},
		"AdminPrivateCounts":           {msg.AdminPrivateCounts(en, 12, 3), "Private: 12 posts, 3 drafts. Only its writer can read them."},
		"AdminHiddenCounts":            {msg.AdminHiddenCounts(en, 3, 1), "3 drafts and 1 scheduled post. Only its writer can read them."},
		"AdminHiddenCounts(0, 0)":      {msg.AdminHiddenCounts(en, 0, 0), ""},
		"StandingName(normal)":         {msg.StandingName(en, blog.StandingNormal), "Normal"},
		"StandingName(hidden)":         {msg.StandingName(en, blog.StandingHidden), "Hidden"},
		"StandingName(suspended)":      {msg.StandingName(en, blog.StandingSuspended), "Suspended"},
		"AdminHideText":                {msg.AdminHideText(en), "Hide from the reader, site-wide search, Gopher's list and search engines. Its address, feeds and followers keep working."},
		"AdminSuspendText":             {msg.AdminSuspendText(en), "Suspend: the blog answers \"not found\" everywhere and sends nothing. Its writer can still read, export and delete it."},
		"AdminLift":                    {msg.AdminLift(en), "Make normal again"},
		"AdminReasonLabel":             {msg.AdminReasonLabel(en), "Reason for the writer (optional)"},
		"AdminReasonTooLong":           {msg.AdminReasonTooLong(en, admin.MaxReason), "The reason can be at most 500 characters."},
		"AdminHideButton":              {msg.AdminHideButton(en), "Hide the blog"},
		"AdminSuspendButton":           {msg.AdminSuspendButton(en), "Suspend the blog"},
		"AdminReportSays":              {msg.AdminReportSays(en, "example.social"), "example.social says:"},
		"AdminReportNoReason":          {msg.AdminReportNoReason(en, "example.social"), "example.social gave no reason."},
		"AdminReportPosts":             {msg.AdminReportPosts(en), "Posts it names:"},
		"AdminReportUnreadable":        {msg.AdminReportUnreadable(en), "a post you can't read"},
		"AdminBlockButton":             {msg.AdminBlockButton(en, "example.social"), "Block example.social"},
		"AdminReportClose":             {msg.AdminReportClose(en), "Close"},
		"AdminReportReopen":            {msg.AdminReportReopen(en), "Open again"},
		"AdminNoReports":               {msg.AdminNoReports(en), "There are no open reports."},
		"AdminNavReports(1)":           {msg.AdminNavReports(en, 1), "Reports (1)"},
		"AdminSearchHintAccounts":      {msg.AdminSearchHintAccounts(en), "Part of a username, or a whole email address"},
		"AdminSearchHintBlogs":         {msg.AdminSearchHintBlogs(en), "Part of a blog's name or title"},
		"AdminSearchHintPosts":         {msg.AdminSearchHintPosts(en), "Words from published posts"},
		"AdminNothingMatches":          {msg.AdminNothingMatches(en), "Nothing matches."},
		"AdminSearchCut(50)":           {msg.AdminSearchCut(en, 50), "Only the first 50 are shown. Type more of the name to narrow the search."},
		"AdminSearchNav":               {msg.AdminSearchNav(en), "Search"},
		"AdminDoneEmbedHeld":           {msg.AdminDoneEmbedHeld(en), "Nothing changed: the list already holds that host."},
		"AdminDoneEmbedNotHeld":        {msg.AdminDoneEmbedNotHeld(en), "Nothing changed: the list doesn't hold that host."},
		"MailAdminDigestSubject(1, 0)": {msg.MailAdminDigestSubject(en, "Pisati", 1, 0), "Waiting on Pisati: 1 sign-up"},
		"MailAdminDigestSubject(0, 1)": {msg.MailAdminDigestSubject(en, "Pisati", 0, 1), "Waiting on Pisati: 1 report"},
		"MailAdminDigestSubject(2, 1)": {msg.MailAdminDigestSubject(en, "Pisati", 2, 1), "Waiting on Pisati: 2 sign-ups, 1 report"},
		"MailAdminDigestBody(1, 0)":    {firstLine(msg.MailAdminDigestBody(en, 1, 0, "https://b.example")), "1 sign-up is waiting."},
		"MailAdminDigestBody(0, 1)":    {firstLine(msg.MailAdminDigestBody(en, 0, 1, "https://b.example")), "1 report is waiting."},
		"MailAdminDigestBody(0, 3)":    {firstLine(msg.MailAdminDigestBody(en, 0, 3, "https://b.example")), "3 reports are waiting."},
		"MailAdminDigestBody(2, 1)":    {firstLine(msg.MailAdminDigestBody(en, 2, 1, "https://b.example")), "2 sign-ups and 1 report are waiting."},
		"History(page)": {historyLine(app.Entry{
			By: app.EntryBy{Username: mia}, Kind: admin.KindPageSaved,
			Target: app.EntryTarget{Kind: app.TargetPage, Name: "about"}, Old: "1", New: "2",
		}), "mia changed the page About"},
		"History(disallowed)": {historyLine(app.Entry{
			By: app.EntryBy{Username: mia}, Kind: admin.KindServerDisallowed,
			Target: app.EntryTarget{Kind: app.TargetServer, Name: "example.social"},
		}), "mia took example.social off the allowed servers"},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

// firstLine returns the first line of text.
func firstLine(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	return line
}

// historyLine returns the line the history page shows for e, without its
// time: who did what to what, then the detail.
func historyLine(e app.Entry) string {
	en := msg.English
	return msg.AdminHistoryWho(en, e) + " " + msg.AdminHistoryDid(en, e) + " " + msg.AdminHistoryTarget(en, e) +
		msg.AdminHistoryDetail(en, e)
}

// TestAdminSettingLabelsApproved: each of the site's settings has its
// approved label on the settings page, and either its choices, in the
// order shown, with the value each sends, or the hint of what to type;
// a refused value is said with the label.
func TestAdminSettingLabelsApproved(t *testing.T) {
	t.Parallel()
	en := msg.English
	onOff := "on=On · off=Off"
	want := map[string]struct{ label, choices, hint string }{
		"signup-mode":        {"Who can sign up", "closed=No one · approval=Anyone, once an admin approves · open=Anyone", ""},
		"invites":            {"Who can make invites", "admins=Admins only · everyone=Every account", ""},
		"blogs-per-account":  {"Blogs per account", "", "A whole number from 1 to 10."},
		"default-visibility": {"Who can read a new blog", "public=Anyone · unlisted=Anyone with the link · private=Only its writer", ""},
		"site-name":          {"Site name", "", "One line, 1 to 60 characters."},
		"site-description":   {"Site description", "", "One line, at most 200 characters."},
		"reader":             {"The reader: a page of the site's newest posts", onOff, ""},
		"chorus":             {"Chorus: the reader as the site's front page", onOff, ""},
		"members-only":       {"Only people with an account can read the site", onOff, ""},
		"subscriptions":      {"Readers can subscribe to blogs by email", onOff, ""},
		"apps":               {"Writers can approve writing apps", onOff, ""},
		"api":                {"Programs can use the API with a token", onOff, ""},
		"federation":         {"Blogs can be followed from the fediverse", onOff, ""},
		"federation-mode":    {"Which servers may connect", "open=Any server not blocked · allow-list=Only the allowed servers", ""},
		"nodeinfo-usage":     {"Tell other servers how many accounts and posts the site has", onOff, ""},
	}
	keys := app.SiteKeys()
	if len(keys) != len(want) {
		t.Errorf("the site has %d settings, want the %d with approved labels", len(keys), len(want))
	}
	for _, k := range keys {
		w, ok := want[k.Name]
		if !ok {
			t.Errorf("the setting %s has no approved label", k.Name)
			continue
		}
		var choices []string
		for _, c := range msg.AdminSettingChoices(en, k.Name) {
			choices = append(choices, c.Value+"="+c.Words)
		}
		got := struct{ label, choices, hint string }{
			msg.AdminSettingLabel(en, k.Name), strings.Join(choices, " · "), msg.AdminSettingTextHint(en, k.Name),
		}
		if got != w {
			t.Errorf("the setting %s shows %+v, want %+v", k.Name, got, w)
		}
	}
	for name, c := range map[string]struct{ got, want string }{
		"refused choice": {msg.AdminSettingRefused(en, "signup-mode", "maybe"), "\u201cmaybe\u201d is not one of the choices for Who can sign up."},
		"refused text":   {msg.AdminSettingRefused(en, "blogs-per-account", "0"), "\u201c0\u201d is not allowed for Blogs per account. A whole number from 1 to 10."},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", name, c.got, c.want)
		}
	}
}

// TestEveryHistoryKindSaysWhatWasDone: each kind of change the history
// keeps has a phrase of its own for what its admin did, and only a
// setting's is the general "changed".
func TestEveryHistoryKindSaysWhatWasDone(t *testing.T) {
	t.Parallel()
	for k := admin.Kind(1); k.String() != ""; k++ {
		did := msg.AdminHistoryDid(msg.English, app.Entry{Kind: k})
		if did == "" || (did == "changed") != (k == admin.KindSettingChanged) {
			t.Errorf("the change %s says %q it was done", k, did)
		}
	}
}

// TestTokenTextsApproved: the token pages' texts, and the mail that tells
// of a new token, are the approved ones, word for word.
func TestTokenTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	at := time.Date(2027, 3, 18, 9, 30, 0, 0, time.UTC)
	readCreate, err := apitoken.NewScopes(apitoken.ScopeCreate, apitoken.ScopeRead)
	if err != nil {
		t.Fatal(err)
	}
	name, err := apitoken.NewName("laptop")
	if err != nil {
		t.Fatal(err)
	}
	notes, err := blog.ParseName("notes")
	if err != nil {
		t.Fatal(err)
	}
	travel, err := blog.ParseName("travel")
	if err != nil {
		t.Fatal(err)
	}
	some := []app.TokenBlog{{Name: notes}, {Name: travel}}
	later, nextYear := at.AddDate(0, 2, 0), at.AddDate(1, 0, 0)
	newYearsEve := time.Date(2027, 12, 31, 23, 30, 0, 0, time.UTC)
	all := app.TokenInfo{Name: name, Scopes: readCreate, AllBlogs: true, Ends: at}
	none := app.TokenInfo{Name: name, Scopes: readCreate, Ends: at}
	const tail = "\n\nIf this wasn't you, revoke it and change your password:\nhttps://blog.example/account/tokens"
	for name, c := range map[string]struct{ got, want string }{
		"TokensTitle": {msg.TokensTitle(en), "Tokens"},
		"TokensIntro": {msg.TokensIntro(en), "A token lets a program or a writing app read your blogs and write your " +
			"posts. It can't change your account, and it never signs anyone in."},
		"TokensNone":             {msg.TokensNone(en), "You have no tokens."},
		"TokenScopes":            {msg.TokenScopes(en, readCreate), "read, create"},
		"TokenAllBlogs":          {msg.TokenAllBlogs(en), "all blogs"},
		"TokenBlogNames":         {msg.TokenBlogNames(en, some), "notes, travel"},
		"TokenBlogNames(0)":      {msg.TokenBlogNames(en, nil), "no blogs: its blogs were deleted"},
		"TokenMade":              {msg.TokenMade(en, at, later), "made 18 Mar"},
		"TokenMade(a year on)":   {msg.TokenMade(en, at, nextYear), "made 18 Mar 2027"},
		"TokenMade(at new year)": {msg.TokenMade(en, newYearsEve, newYearsEve.Add(40*time.Minute)), "made 31 Dec 2027"},
		"TokenMade(in the year)": {msg.TokenMade(en, newYearsEve, newYearsEve.Add(20*time.Minute)), "made 31 Dec"},
		"TokenNeverUsed":         {msg.TokenNeverUsed(en), "never used"},
		"TokenEnds":              {msg.TokenEnds(en, at, later), "ends 18 Mar"},
		"TokenEnds(next year)":   {msg.TokenEnds(en, at, at.AddDate(0, -6, 0)), "ends 18 Mar 2027"},
		"TokenRevoked":           {msg.TokenRevoked(en, at, later), "revoked 18 Mar"},
		"TokenEndedByReset":      {msg.TokenEndedByReset(en, at, later), "ended 18 Mar, when the account was recovered or reset"},
		"TokenExpired":           {msg.TokenExpired(en, at, later), "ended 18 Mar"},
		"RevokeButton":           {msg.RevokeButton(en), "Revoke"},
		"NewTokenTitle":          {msg.NewTokenTitle(en), "New token"},
		"TokenMayLegend":         {msg.TokenMayLegend(en), "May"},
		"TokenScope(read)":       {msg.TokenScope(apitoken.ScopeRead), "read"},
		"TokenScope(create)":     {msg.TokenScope(apitoken.ScopeCreate), "create"},
		"TokenScope(update)":     {msg.TokenScope(apitoken.ScopeUpdate), "update"},
		"TokenScope(delete)":     {msg.TokenScope(apitoken.ScopeDelete), "delete"},
		"TokenScopeHint(read)": {
			msg.TokenScopeHint(en, apitoken.ScopeRead), "list and read blogs, posts, pages and drafts",
		},
		"TokenScopeHint(create)": {
			msg.TokenScopeHint(en, apitoken.ScopeCreate), "make new posts and pages, published or not",
		},
		"TokenScopeHint(update)": {
			msg.TokenScopeHint(en, apitoken.ScopeUpdate), "change, publish and unpublish posts and pages",
		},
		"TokenScopeHint(delete)": {msg.TokenScopeHint(en, apitoken.ScopeDelete), "delete posts and pages"},
		"TokenBlogsLegend":       {msg.TokenBlogsLegend(en), "Blogs"},
		"TokenAllMyBlogs":        {msg.TokenAllMyBlogs(en), "all my blogs, now and later"},
		"TokenOnlyThese":         {msg.TokenOnlyThese(en), "only these:"},
		"TokenLifeLegend":        {msg.TokenLifeLegend(en), "Ends in"},
		"TokenLife(30)":          {msg.TokenLife(en, apitoken.Life30Days), "30 days"},
		"TokenLife(90)":          {msg.TokenLife(en, apitoken.Life90Days), "90 days"},
		"TokenLife(365)":         {msg.TokenLife(en, apitoken.Life1Year), "1 year"},
		"MakeTokenButton":        {msg.MakeTokenButton(en), "Make token"},
		"TokenShownTitle":        {msg.TokenShownTitle(en), "Your new token"},
		"TokenShownOnce":         {msg.TokenShownOnce(en), "Copy it now. It won't be shown again."},
		"TokenEndsOn":            {msg.TokenEndsOn(en, at), "Ends on 18 March 2027."},
		"BackToTokens":           {msg.BackToTokens(en), "Back to tokens"},
		"TokenNoScope":           {msg.TokenNoScope(en), "Tick at least one thing the token may do."},
		"TokenNoBlog":            {msg.TokenNoBlog(en), "Choose at least one blog, or all blogs."},
		"TokenBadName":           {msg.TokenBadName(en, apitoken.MaxNameChars), "Give the token a name of up to 60 characters."},
		"TokenTooMany":           {msg.TokenTooMany(en, apitoken.MaxLive), "You have 25 tokens. Revoke one before making another."},
		"TokenMadeAlready": {msg.TokenMadeAlready(en), "This form already made a token, so it didn't make another. " +
			"That token can't be shown again. If you didn't copy it, revoke it below and make a new one."},
		"TokensOff": {msg.TokensOff(en), "The API and writing apps are turned off on this site, so new tokens can't be made. " +
			"You can still revoke the ones below."},
		"MailTokenMadeSubject": {msg.MailTokenMadeSubject(en, "Notes"), "A new token was made on Notes"},
		"MailTokenMadeBody(all)": {msg.MailTokenMadeBody(en, all, "https://blog.example"), `A token named "laptop" was ` +
			"made on your account. It may: read, create. It reaches: all your blogs. It ends on 18 March 2027." + tail},
		"MailTokenMadeBody(none)": {msg.MailTokenMadeBody(en, none, "https://blog.example"), `A token named "laptop" ` +
			"was made on your account. It may: read, create. It reaches: no blogs: its blogs were deleted. It ends on " +
			"18 March 2027." + tail},
	} {
		if c.got != c.want {
			t.Errorf("%s(English) = %q, want %q", name, c.got, c.want)
		}
	}
}

// TestTokenLastUsedApproved: a token's last use is said as so long ago,
// in whole minutes under an hour, never less than one, whole hours under
// a day, then whole days, each in its plural form.
func TestTokenLastUsedApproved(t *testing.T) {
	t.Parallel()

	now := time.Date(2027, 3, 18, 9, 30, 0, 0, time.UTC)
	for ago, want := range map[time.Duration]string{
		-time.Minute:                    "last used 1 minute ago",
		0:                               "last used 1 minute ago",
		59 * time.Second:                "last used 1 minute ago",
		119 * time.Second:               "last used 1 minute ago",
		2 * time.Minute:                 "last used 2 minutes ago",
		59*time.Minute + 59*time.Second: "last used 59 minutes ago",
		time.Hour:                       "last used 1 hour ago",
		2*time.Hour + 59*time.Minute:    "last used 2 hours ago",
		24*time.Hour - time.Second:      "last used 23 hours ago",
		24 * time.Hour:                  "last used 1 day ago",
		47 * time.Hour:                  "last used 1 day ago",
		400 * 24 * time.Hour:            "last used 400 days ago",
	} {
		if got := msg.TokenLastUsed(msg.English, now.Add(-ago), now); got != want {
			t.Errorf("TokenLastUsed(%s before) = %q, want %q", ago, got, want)
		}
	}
}

// TestImportTextsApproved: the import page's texts are the approved
// ones, word for word.
func TestImportTextsApproved(t *testing.T) {
	t.Parallel()

	en := msg.English
	for name, c := range map[string]struct{ got, want string }{
		"ImportFilesLink":  {msg.ImportFilesLink(en), "Import files"},
		"ImportTitle":      {msg.ImportTitle(en, "notes"), `Import into "notes"`},
		"ImportFilesLabel": {msg.ImportFilesLabel(en), "Files"},
		"ImportFilesHint":  {msg.ImportFilesHint(en, 100), ".md, .markdown or .txt. Up to 100 files."},
		"ImportDraftsOnly": {msg.ImportDraftsOnly(en), "Each file becomes a draft. Nothing is published."},
		"ImportTimeLimit(30)": {
			msg.ImportTimeLimit(en, 30),
			"Sending the files can take at most 30 seconds. If it takes longer, nothing is imported. On a slow connection, send fewer files at a time.",
		},
		"ImportTimeLimit(1)": {
			msg.ImportTimeLimit(en, 1),
			"Sending the files can take at most 1 second. If it takes longer, nothing is imported. On a slow connection, send fewer files at a time.",
		},
		"ImportButton":      {msg.ImportButton(en), "Import"},
		"ImportResultTitle": {msg.ImportResultTitle(en, "notes", 3, 1), `Import into "notes": 3 made, 1 refused`},
		"ImportMade":        {msg.ImportMade(en), "made"},
		"ImportRefused":     {msg.ImportRefused(en), "refused"},
		"ImportEditDraft":   {msg.ImportEditDraft(en), "Edit draft"},
		"ImportEditPage":    {msg.ImportEditPage(en), "Edit draft (a page)"},
		"ImportKeysNotUsed": {msg.ImportKeysNotUsed(en, []string{"layout", "draft"}), "Not used: layout, draft."},
		"ImportTagsLeftOut": {msg.ImportTagsLeftOut(en, []string{"a-b", "c.d"}), "Tags left out: a-b, c.d."},
		"ImportFrontMatterUnread": {
			msg.ImportFrontMatterUnread(en), "Its front matter couldn't be read, so it is part of the text.",
		},
		"ImportNotText":  {msg.ImportNotText(en), "This file is not text."},
		"ImportTooLarge": {msg.ImportTooLarge(en), "This file is too large."},
		"ImportEnding":   {msg.ImportEnding(en), "Only .md, .markdown and .txt files can be imported."},
		"ImportExtraCopy": {msg.ImportExtraCopy(en), "This is an export's extra copy of a published or scheduled " +
			`text. Import the file without ".published" or ".scheduled" in its name.`},
		"ImportPostsLimit": {msg.ImportPostsLimit(en), "This blog has as many posts as it may have."},
		"ImportPagesLimit": {msg.ImportPagesLimit(en), "This blog has as many pages as it may have."},
		"ImportValueRefused": {
			msg.ImportValueRefused(en, "date", msg.DateMalformed(en)),
			"date: Use a date and time, such as 2026-12-24 18:30.",
		},
		"ImportTooMuch": {
			msg.ImportTooMuch(en, 100, 16), "Too many files, or too much at once. Send up to 100 files and 16 MB.",
		},
		"ImportNoFile": {msg.ImportNoFile(en), "Choose at least one file."},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", name, c.got, c.want)
		}
	}
}

func TestConsentTexts(t *testing.T) {
	t.Parallel()
	for why, want := range map[app.ConsentFault]string{
		app.AppFaultMissing:   "The app's request doesn't say which app it is, or where to return you.",
		app.AppFaultClientID:  "The app's address isn't one this site accepts.",
		app.AppFaultRedirect:  "The address the app wants to return you to isn't one it has shown to be its own.",
		app.AppFaultTooLong:   "The app's request is too long.",
		app.AppFaultNoBlog:    "None of your blogs can be used with apps. A blog can't be when it is private, behind a password, or on a site that only members can read.",
		app.AppFaultSuspended: "This blog is suspended, so no app can be approved for it.",
		app.AppFaultEnded:     "This request has ended. Go back to the app and start again.",
	} {
		if got := msg.ConsentProblem(msg.English, why); got != want {
			t.Errorf("fault %d: %q", why, got)
		}
	}
}
