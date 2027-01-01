// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package federation

import "github.com/pisati-platform/pisati/internal/core/account"

// PostState is what federation needs to know of a post at one moment, on
// either side of a change. Its zero value is a post that is not public:
// one that is a draft, deleted, or not there.
type PostState struct {
	// Federating is whether the post's blog federates at that moment.
	Federating bool
	// Public is whether readers can see the post: published, or
	// scheduled and due. A page is never public here: pages are not
	// sent.
	Public bool
	// Blog is the post's blog.
	Blog account.PublicID
	// Number is the post's object number. A public post's is never the
	// zero ObjectNumber.
	Number ObjectNumber
	// Revision names the post's public revision, such as its save time.
	Revision int64
	// Slug is the post's address within its blog.
	Slug string
}

// Send is an activity a post's change sends: a SendCreate, a SendUpdate
// or a SendDelete.
//
//sumtype:decl
type Send interface {
	isSend()
}

// SendCreate sends the Create of the post's object Number, from Blog.
type SendCreate struct {
	Blog   account.PublicID
	Number ObjectNumber
}

// SendUpdate sends the Update of the post's object Number, from Blog.
type SendUpdate struct {
	Blog   account.PublicID
	Number ObjectNumber
}

// SendDelete sends the Delete of the post's object Number, from Blog.
type SendDelete struct {
	Blog   account.PublicID
	Number ObjectNumber
}

func (SendCreate) isSend() {}
func (SendUpdate) isSend() {}
func (SendDelete) isSend() {}

// PostChange returns what changing a post from before to after sends, in
// the order to send it:
//   - a post that becomes public sends a SendCreate, when its blog
//     federates;
//   - a public post that stays public in the same blog sends a SendUpdate
//     when its revision or its slug changed and its blog federates;
//   - a public post that stops being public sends a SendDelete, when its
//     blog federated before the change;
//   - a public post that moves to another blog is a SendDelete from the
//     first blog, when that one federated, then a SendCreate from the
//     second, when this one federates.
//
// A blog that does not federate sends nothing, and nothing is caught up
// when it federates again: a post published meanwhile is next sent as an
// Update, when it is edited.
func PostChange(before, after PostState) []Send {
	var out []Send
	moved := before.Public && after.Public && before.Blog != after.Blog
	if before.Public && (!after.Public || moved) && before.Federating {
		out = append(out, SendDelete{Blog: before.Blog, Number: before.Number})
	}
	switch {
	case !after.Public || !after.Federating:
	case !before.Public || moved:
		out = append(out, SendCreate{Blog: after.Blog, Number: after.Number})
	case before.Revision != after.Revision || before.Slug != after.Slug:
		out = append(out, SendUpdate{Blog: after.Blog, Number: after.Number})
	}
	return out
}
