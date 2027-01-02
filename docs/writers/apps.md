<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<!-- SPDX-FileCopyrightText: 2027 Aryan Ameri <github@aryan.ameri.coffee> -->

# Apps and the API

This page is for a writer who wants to post from another program: a
writing app on a phone or a computer, or a program of their own.

There are two ways, and the site's admins turn each on or off with a
setting of its own. On a new site, writing apps are off and the API is
on. See
[Settings](../operators/settings.md#settings-in-the-database).

| Way | Setting | For |
|---|---|---|
| Writing apps | `apps` | An app that speaks Micropub. You approve it in the browser. |
| The API with a token | `api` | Your own programs and scripts. You make a token by hand. |

Either way, the program gets a **token**. A token lets a program read
your blogs and write your posts. It cannot change your account, and it
never signs anyone in.

## Personal tokens

Open **Tokens** from your account page, at `/account/tokens`, and choose
**New token**. You choose:

- **a name**, so that you can tell your tokens apart;
- **what the token may do**, one or more of:

  | Scope | The token may |
  |---|---|
  | `read` | list and read blogs, posts, pages and drafts |
  | `create` | make new posts and pages, published or not |
  | `update` | change, publish and unpublish posts and pages |
  | `delete` | delete posts and pages |
  | `draft` | make new posts and pages as drafts only |

- **which blogs**: all your blogs, now and later, or only the ones you
  tick;
- **when it ends**: in 30 days, 90 days or 1 year.

An account can hold at most 25 tokens that still work.

Pisati shows the new token once: "Copy it now. It won't be shown again."
Keep it like a password. Pisati also sends you an email that a token was
made, if your account has an email address.

## Writing apps

A writing app finds your blog by its address.

1. In the app, type the address of your blog as your web address.
2. The app sends you to your site. Sign in if you are not signed in.
3. The page **Approve an app** shows the app's name or address and what
   it asks to do, under **Allow it to**. Choose **Allow** or **Refuse**.
4. The site sends you back to the app, which now has a token.

What an approved app can do, as far as you allowed it:

- make a post, with a title, text, tags, a date and an address;
- change a post, and delete a post.

An app cannot change a published post while the post has changes of
yours that are not published yet. Publish them first. The one change an
app can still make then is to unpublish the post.

Things to know:

- **Drafts.** An app whose token may not `create` can still make posts
  if it may `draft`: they are saved as drafts, and you publish them
  yourself.
- **No files.** An app cannot upload images or other files. Files and
  photo addresses that an app sends with a post are dropped, and the
  post is made without them. A post that then has neither a title nor
  text is refused.
- **Tags.** The categories an app sends become hashtags on the post's
  last line. **A category that cannot be a hashtag is dropped, and
  nothing says so.** `C++` is one. Check the post's tags after you
  publish from an app.
- **Which blogs.** A blog cannot be used with apps when it is private,
  behind a password, suspended by an admin, or on a site that only
  members can read.
- Some apps ask only to learn that a blog is yours. Such an app gets no
  token and can read or change nothing.

## Remove access

Open **Tokens**, at `/account/tokens`. The page lists every token, your
own and each app's, with when it was made, when it was last used and
when it ends. Revoke the one you want to end. It stops working at once.

Every token also ends when your account is recovered or reset.

## The API for your own programs

The API is under `/api/v1` on your site. Its full description, in the
OpenAPI format, is served at `/api/v1/openapi.yaml` on the site, and is
in the repository as [`api/openapi.yaml`](../../api/openapi.yaml).

A program sends the token with each request, in the `Authorization`
header:

```text
Authorization: Bearer YOUR-TOKEN
```
