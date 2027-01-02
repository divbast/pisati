<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<!-- SPDX-FileCopyrightText: 2027 Aryan Ameri <github@aryan.ameri.coffee> -->

# Blogs on the fediverse

This page is for a writer. It says when people on other servers can
follow your blog, what they receive, and what they do not.

The fediverse is a network of servers, such as Mastodon, whose users can
follow each other across servers. When your blog is on the fediverse, a
person there can follow it from their own account. Your new posts then
appear in their timeline, as the posts of any account they follow.

## When a blog is on the fediverse

All of these must hold:

- the site's admins have turned federation on, and the site is not for
  members only;
- the blog is public;
- an admin has not suspended the blog, and your account is active.

The admins can also let only servers on a list connect. Then only
people on those servers can follow the blog.

The blog's settings say which it is, under **Fediverse**: either "This
blog's fediverse address is @name@host. People can follow it from
Mastodon and other servers.", or the reason why the blog is not on the
fediverse.

A blog that leaves the fediverse, for example because you make it not
public, keeps its followers. They get what it publishes once it is on
the fediverse again.

## What followers receive

| You do this | Followers' servers receive |
|---|---|
| Publish a post | The post. |
| Change a published post | The changed post. |
| Unpublish a post, or make it a page | A message that the post is deleted. |
| Delete a published post | A message that the post is deleted. |
| Move a published post to another blog | A message from the first blog that the post is deleted. Then the post, from the second blog, to that blog's followers. |

Pages of a blog are never sent. Only posts are.

The message that a post is deleted is sent only when the blog was on the
fediverse just before. When you first make the blog not public and then
delete or unpublish a post, followers' servers are not told, and Pisati
sends nothing about that post later either.

What the other server does with a message is its own matter. Pisati
cannot take a post back from a server that has it.

## A post published while the blog was off the fediverse

**Such a post is not announced by itself.** Pisati sends a post to
followers at the moment it becomes public, and only when the blog is on
the fediverse at that moment. When the blog comes onto the fediverse
later, Pisati sends nothing for the posts that were published before.

When you edit such a post later, Pisati sends the edit as a change of a
post. A server that never received the post can ignore that change. So
an edit is not a sure way to bring an older post to your followers.

To send such a post as a new post, unpublish it and publish it again
while the blog is on the fediverse.

The same holds for the posts a blog had before the site turned
federation on.

## How a post looks on other servers

- A post **with a title** is sent as an article, with its whole text.
  For servers that show only short text, Pisati adds a preview: the
  title and the summary. The post's address on your blog is sent with
  it.
- A post **without a title** is sent as a note, like a post written on
  Mastodon, with its whole text.

The text is sent in a simpler form than your blog shows. An image
becomes a link to the image. A table becomes lines of text. A formula
becomes its TeX source. Other special formatting is dropped, and the
words stay.

Hashtags in the post are sent as hashtags. Other servers may ask
whether they may quote the post; Pisati refuses each such request.

## Mentions

Write `@name@host` in a post to mention an account on another server.
When the post is published, Pisati looks the account up. An account it
finds becomes a link in the post, and gets the post as a mention.

Pisati looks up the first 10 mentions of a post. Further ones stay
plain text, and mention no one.

## The blog's profile

Other servers show your blog as an account: the blog's title as its
name, its description, and its fediverse address. When you change the
title, the description or the verification link in the blog's settings,
Pisati sends the new profile to the followers' servers.

The verification link is shown as a field of the profile, marked with
`rel="me"`. A server such as Mastodon can show the link as verified when
the page at that address links back to the blog.

## Followers

Everyone who asks to follow the blog becomes a follower at once: Pisati
does not ask you first.

The blog's settings link to **Followers**, with their number. That page
lists each follower's account and server, 100 on a page. For each one:

- **Remove** takes the account off the followers. It can follow again.
- **Block** removes the account and refuses it from then on. Blocked
  accounts are listed on the same page, with **Unblock**. A blog can
  block up to 1,000 accounts.

The site's admins can block a whole server. That removes its followers
from every blog on the site.

A reader can follow from a blog's page: they type their own fediverse
address, such as `@you@your.server`, choose **Follow**, and confirm on
their own server.

## Likes, boosts and replies

A post's page shows how many likes and boosts the post has from the
fediverse.

**Replies are not shown.** When someone on another server replies to
your post, Pisati does not keep the reply, and shows it nowhere.
