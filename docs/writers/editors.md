<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<!-- SPDX-FileCopyrightText: 2027 Aryan Ameri <github@aryan.ameri.coffee> -->

# The two editors

This page is for a writer. Pisati has two editors for posts. It says how
to choose one, and why a post sometimes opens in the other.

- In the **plain editor**, you write Markdown as text.
- In the **rich editor**, you see the formatting while you write:
  headings, lists, tables, images and maths look as they do in the post.

Posts are stored as Markdown with either editor. You can move a post
from one editor to the other at any time.

## Choose an editor

Open your account page and find **Writing**. Under **Editor**, choose
the plain editor or the rich editor, and save. Pisati then opens your
posts in that editor.

On a post's writing page, **Open in the rich editor** and **Open in the
plain editor** save the post and open it in the other editor. This
changes the editor for that page only. Your choice under **Writing**
stays as it was.

Two things to know about switching:

- **Save first if you changed the post's settings.** When you have
  changed the post's address, date, kind, menu place or blog and not
  saved yet, Pisati refuses to switch, and says: "Save the post first.
  Switching editors now would lose your changes to the address, date,
  kind, menu place or blog."
- **The earlier text is kept.** When the rich editor saves a post whose
  newest text was written in the plain editor, Pisati first keeps that
  text in the post's history. **Open in the plain editor** also saves
  what you have written.

## When Pisati opens the plain editor

Sometimes you choose the rich editor and the post still opens in the
plain one. Pisati then says why.

**The post has Markdown the rich editor cannot keep exactly.** Before
the rich editor opens a post, Pisati checks that the rich editor would
write the same post back. When it would not, the post opens in the plain
editor, with the message "This post has Markdown the rich editor can't
keep exactly, so it is open in the plain editor." Your text is not
changed. Some ways of nesting bold and italic marks cause this. So does
a post that is too long, or nested too deeply, for the rich editor.

Most HTML and other blocks that the rich editor cannot show as
formatting do not cause it: they appear in the rich editor as source
text that you can edit.

**The blog's CSS shows white space.** When the blog's CSS sets
`white-space` so that line breaks and spaces are shown as written, a
post with line breaks inside a paragraph opens in the plain editor. The
rich editor writes such a paragraph as one line, which would change how
the post looks.

**The post uses the Code font.** "Posts in the Code font are always
written in the plain editor."

**You started writing before the rich editor was ready.** The plain
editor is on the page first, and the rich editor takes its place a
moment later. When you type in that moment, the plain editor stays, so
that nothing you typed is lost: "The plain editor stays open because you
started writing. Load the page again to use the rich editor."

**The rich editor could not open.** "The rich editor couldn't open this
post just now, so it is open in the plain editor. Load the page again to
try once more."

**JavaScript is off.** The rich editor needs JavaScript. Without it, you
write in the plain editor.

## Notices in the rich editor

**"Some formatting here can't be saved exactly as shown."** While you
write, Pisati reads the Markdown that the rich editor saves, and checks
that it gives the same post as the one on your screen. When it does not,
this notice appears. Open the post in the plain editor to see the saved
text, and correct it there.

**"The rich editor's changes couldn't be saved…"** Pisati could not keep
the post's earlier text in its history, so it did not save. Your text is
still on the page. Choose **Open in the plain editor** to save it.

**"The editor has stopped saving your changes."** Copy your text, then
load the page again.

## Working in the rich editor

- **Formulas.** The Maths button puts a formula in the text, and **Maths
  block**, in the **More** menu, a formula on lines of its own. A
  formula inside the text must be on one line. A formula box that you
  leave empty is no formula: nothing is saved for it. When maths is
  turned off for the blog, the buttons say so.
- **Undo** takes back your last changes, at most 100 of them, and never
  goes further back than the text that was opened. Earlier versions are
  in the post's history.
- **Files cannot be pasted or dropped** into the rich editor. Add an
  image by its address, with the Image button.
- **Leaving the text with the keyboard.** The Tab key works inside the
  text. To move on to the next button or field, press Escape, then Tab.

## How much Markdown the rich editor keeps

The project checks the rich editor against the 652 examples of the
CommonMark specification, version 0.31.2. 628 of them open in the rich
editor. 24 open in the plain editor, because the rich editor would not
write them back exactly:

| Section of the specification | Open in the plain editor | Examples in the section |
|---|---|---|
| Emphasis and strong emphasis | 20 | 132 |
| Backslash escapes | 1 | 13 |
| Entity and numeric character references | 1 | 17 |
| Setext headings | 1 | 27 |
| HTML blocks | 1 | 44 |

These examples are made to test the edges of Markdown. Text that people
write rarely looks like them.
