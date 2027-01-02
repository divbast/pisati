// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mailview

import (
	"fmt"
	"strings"

	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// BlogValues are the values a blog's confirmation names.
type BlogValues struct {
	// Blog is the blog's title, and Owner its owner's name, which a
	// reply-to confirmation names.
	Blog, Owner string
	// Link is the message's link, with its token.
	Link string
	// Palette is the blog's colours, for HTML.
	Palette mail.Palette
}

// Blog returns the blog confirmation of kind k, in l, in the blog's
// newsletter format f, from v: the confirmation of a subscription, or
// of a reply-to address. Its words are the catalogue's, so the HTML is
// in l's language, headed by its subject, its link standing alone in its
// paragraph, and its text part holds the same words. It returns ErrKind for a kind that is
// not a blog confirmation's, ErrFormat for a format that is not one of
// mail's, and ErrMissing for v without a value k's message names.
func Blog(l msg.Lang, k mail.Kind, f mail.Format, v BlogValues) (Parts, error) {
	subject, body, err := blogText(l, k, v)
	if err != nil {
		return Parts{}, err
	}
	parts := Parts{Subject: mail.CleanSubject(subject), Flowed: flowed(mail.Unquoted(body))}
	switch f {
	case mail.FormatText:
		return parts, nil
	case mail.FormatHTML:
		doc, err := render(page{
			lang: l.Code(), dir: l.Dir(), title: parts.Subject, style: stylesheet(v.Palette, "", ""),
		}, blogMain(parts.Subject, blocksOf(body, v.Link)))
		if err != nil {
			return Parts{}, err
		}
		parts.HTML = doc
		return parts, nil
	}
	return Parts{}, fmt.Errorf("%w: %d", ErrFormat, f)
}

// blogText returns the subject and the text of k's message, or the error
// Blog returns.
func blogText(l msg.Lang, k mail.Kind, v BlogValues) (subject, body string, err error) {
	switch k {
	case mail.KindSubscribeConfirm:
		return msg.MailSubscribeConfirmSubject(l, v.Blog), msg.MailSubscribeConfirmBody(l, v.Blog, v.Link),
			need(k, v.Blog != "", v.Link != "")
	case mail.KindReplyToConfirm:
		return msg.MailReplyToConfirmSubject(l, v.Blog), msg.MailReplyToConfirmBody(l, v.Owner, v.Blog, v.Link),
			need(k, v.Blog != "", v.Owner != "", v.Link != "")
	case mail.KindMethodChanged, mail.KindRecoveryUsed, mail.KindSecondStepFailed, mail.KindNewBrowser,
		mail.KindAdminReset, mail.KindReset, mail.KindAddressConfirm, mail.KindAddressChanging,
		mail.KindAddressRemoved, mail.KindAddressTaken, mail.KindAddressReported, mail.KindBlogStanding, mail.KindTest,
		mail.KindNewsletter, mail.KindAdminMessage, mail.KindAdminDigest, mail.KindTokenMade:
	}
	return "", "", fmt.Errorf("%w: %q is not a blog confirmation", ErrKind, k)
}

// blocksOf splits text into its paragraphs, separated by blank lines,
// each by its lines; a paragraph that is link alone is a link.
func blocksOf(text, link string) []block {
	var bs []block
	for p := range strings.SplitSeq(text, "\n\n") {
		bs = append(bs, block{lines: strings.Split(p, "\n"), link: p == link})
	}
	return bs
}
