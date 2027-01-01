// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mailview

import (
	"fmt"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/indieauth"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// AccountValues are the values an account message names. Each kind
// names some of them, and Account refuses one without them.
type AccountValues struct {
	// Site is the site's name, and Base its address, with no slash at
	// its end; every message names both.
	Site, Base string
	// Username is the account's username.
	Username string
	// Browser and System name the browser and its system, as
	// msg.BrowserName and msg.SystemName do.
	Browser, System string
	// What is what an admin reset, as msg.MailAdminResetWhat words it.
	What string
	// Link is the message's link, with its token.
	Link string
	// At is when it happened, written in UTC.
	At time.Time
	// CodesLeft is how many recovery codes the account has left.
	CodesLeft int
	// Blog is the name of the blog a standing's message is about,
	// Standing the standing an admin gave it, and Reason the reason they
	// gave, "" for none; At is when they gave it.
	Blog     string
	Standing blog.Standing
	Reason   string
	// Signups and Reports are how many sign-ups and reports an admin
	// digest tells are waiting.
	Signups, Reports int
	// Token is the token a token-made message tells of.
	Token app.TokenInfo
}

// Account returns the account message of kind k, in l, from v: plain
// text alone, in the words of msg's catalogue, ending with the site's
// signature (msg.MailSignature), with no line quoted (mail.Unquoted). It
// returns ErrKind for a kind that is
// not an account message's, and ErrMissing for v without a value k's
// message names.
func Account(l msg.Lang, k mail.Kind, v AccountValues) (Parts, error) {
	v.Base = strings.TrimSuffix(v.Base, "/")
	subject, body, err := accountText(l, k, v)
	if err != nil {
		return Parts{}, err
	}
	if err := need(k, v.Site != "", v.Base != ""); err != nil {
		return Parts{}, err
	}
	return Parts{
		Subject: mail.CleanSubject(subject),
		Flowed:  flowed(mail.Unquoted(body + "\n\n" + msg.MailSignature(l, v.Site, v.Base))),
	}, nil
}

// accountText returns the subject and the text of k's message, or the
// error Account returns, as securityText and serviceText write each
// group's.
func accountText(l msg.Lang, k mail.Kind, v AccountValues) (subject, body string, err error) {
	switch k.Group() {
	case mail.GroupSecurity:
		return securityText(l, k, v)
	case mail.GroupService:
		return serviceText(l, k, v)
	case mail.GroupBlog, mail.GroupBulk:
	}
	return "", "", fmt.Errorf("%w: %q is not an account message", ErrKind, k)
}

// securityText is accountText for a kind of mail.GroupSecurity.
func securityText(l msg.Lang, k mail.Kind, v AccountValues) (subject, body string, err error) {
	user, at, link := v.Username != "", !v.At.IsZero(), v.Link != ""
	switch k {
	case mail.KindMethodChanged:
		return msg.MailMethodChangedSubject(l, v.Site), msg.MailMethodChangedBody(l, v.Username, v.At, v.Base),
			need(k, user, at)
	case mail.KindRecoveryUsed:
		return msg.MailRecoveryUsedSubject(l, v.Site),
			msg.MailRecoveryUsedBody(l, v.Username, v.At, v.CodesLeft, v.Base), need(k, user, at)
	case mail.KindSecondStepFailed:
		return msg.MailSecondStepFailedSubject(l, v.Site),
			msg.MailSecondStepFailedBody(l, v.Username, v.At, v.Browser, v.System, v.Base),
			need(k, user, at, v.Browser != "", v.System != "")
	case mail.KindNewBrowser:
		return msg.MailNewBrowserSubject(l, v.Site, v.Browser, v.System),
			msg.MailNewBrowserBody(l, v.Username, v.Browser, v.System, v.At, v.Base),
			need(k, user, at, v.Browser != "", v.System != "")
	case mail.KindAdminReset:
		return msg.MailAdminResetSubject(l, v.Site), msg.MailAdminResetBody(l, v.Site, v.What, v.Username, v.At),
			need(k, user, at, v.What != "")
	case mail.KindAddressChanging:
		return msg.MailAddressChangingSubject(l, v.Site), msg.MailAddressChangingBody(l, v.Username, v.At, v.Link),
			need(k, user, at, link)
	case mail.KindAddressRemoved:
		return msg.MailAddressRemovedSubject(l, v.Site), msg.MailAddressRemovedBody(l, v.Username, v.At, v.Link),
			need(k, user, at, link)
	case mail.KindAddressTaken:
		return msg.MailAddressTakenSubject(l, v.Site), msg.MailAddressTakenBody(l, v.Site, v.At), need(k, at)
	case mail.KindTokenMade:
		return tokenText(l, k, v)
	case mail.KindReset, mail.KindAddressConfirm, mail.KindAddressReported, mail.KindBlogStanding,
		mail.KindAdminDigest, mail.KindSubscribeConfirm, mail.KindReplyToConfirm, mail.KindTest, mail.KindNewsletter,
		mail.KindAdminMessage:
	}
	return "", "", fmt.Errorf("%w: %q is not an account message about the account's security", ErrKind, k)
}

// serviceText is accountText for a kind of mail.GroupService.
func serviceText(l msg.Lang, k mail.Kind, v AccountValues) (subject, body string, err error) {
	user, link := v.Username != "", v.Link != ""
	switch k {
	case mail.KindReset:
		return msg.MailResetSubject(l, v.Site), msg.MailResetBody(l, v.Username, v.Link), need(k, user, link)
	case mail.KindAddressConfirm:
		return msg.MailAddressConfirmSubject(l, v.Site), msg.MailAddressConfirmBody(l, v.Username, v.Link),
			need(k, user, link)
	case mail.KindAddressReported:
		return msg.MailAddressReportedSubject(l, v.Site), msg.MailAddressReportedBody(l, v.Username), need(k, user)
	case mail.KindBlogStanding:
		return msg.MailBlogStandingSubject(l, v.Blog, v.Standing),
			msg.MailBlogStandingBody(l, v.Standing, v.Reason, v.At, v.Base),
			need(k, v.Blog != "", v.Standing.String() != "", !v.At.IsZero())
	case mail.KindAdminDigest:
		return msg.MailAdminDigestSubject(l, v.Site, v.Signups, v.Reports),
			msg.MailAdminDigestBody(l, v.Signups, v.Reports, v.Base), need(k, v.Signups+v.Reports > 0)
	case mail.KindMethodChanged, mail.KindRecoveryUsed, mail.KindSecondStepFailed, mail.KindNewBrowser,
		mail.KindAdminReset, mail.KindAddressChanging, mail.KindAddressRemoved, mail.KindAddressTaken,
		mail.KindTokenMade, mail.KindSubscribeConfirm, mail.KindReplyToConfirm, mail.KindTest, mail.KindNewsletter,
		mail.KindAdminMessage:
	}
	return "", "", fmt.Errorf("%w: %q is not an account service message", ErrKind, k)
}

// need returns ErrMissing, naming k, unless every one of have holds.
func need(k mail.Kind, have ...bool) error {
	for _, h := range have {
		if !h {
			return fmt.Errorf("%w for %s", ErrMissing, k)
		}
	}
	return nil
}

// Admin returns the message the site's admins send to every account
// with an address: subject, fit for the header, and text, the admin's
// own words, with the line that says what the message is after them
// (msg.MailAdminFooter), as plain text alone, with no line quoted: one
// that starts with ">" is space-stuffed (mail.Unquoted). It returns ErrMissing for
// no site, a subject with nothing but spaces, or text with nothing but
// spaces.
func Admin(l msg.Lang, site, subject, text string) (Parts, error) {
	subject, text = mail.CleanSubject(subject), cleanText(text)
	if site == "" || subject == "" || strings.TrimSpace(text) == "" {
		return Parts{}, fmt.Errorf("%w for %s", ErrMissing, mail.KindAdminMessage)
	}
	return Parts{Subject: subject, Flowed: flowed(mail.Unquoted(text + "\n\n" + msg.MailAdminFooter(l, site)))}, nil
}

func tokenText(l msg.Lang, k mail.Kind, v AccountValues) (string, string, error) {
	t := v.Token
	if err := need(k, t.Name.String() != "", len(t.Scopes.List()) > 0, !t.Ends.IsZero()); err != nil {
		return "", "", err
	}
	if t.App == (app.ClientRef{}) {
		return msg.MailTokenMadeSubject(l, v.Site), msg.MailTokenMadeBody(l, t, v.Base), nil
	}
	id, err := indieauth.ParseClientID(t.App.ClientID)
	if err := need(k, err == nil, !t.AllBlogs, len(t.Blogs) <= 1); err != nil {
		return "", "", err
	}
	return msg.MailAppSubject(l, v.Site), msg.MailAppBody(l, t, id.Host(), v.Base), nil
}
