<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<!-- SPDX-FileCopyrightText: 2027 Aryan Ameri <github@aryan.ameri.coffee> -->

# Custom CSS for a blog

This page is for a writer who styles a blog with CSS of their own. It
says where the CSS applies, which class names you can rely on, and which
parts of your CSS Pisati removes.

You write the CSS under **Custom CSS** in the blog's settings. It can be
at most 64 KB.

The CSS applies to the blog's own pages on the web, and to the preview
of a post. It does not apply anywhere else: not to the site's other
pages, and not to your posts in the reader, in feeds, in newsletters, on
the fediverse or over Gopher.

## How your CSS is changed

Pisati does not serve your CSS as you wrote it. It rewrites it so that
every rule reaches only your blog's area of the page, and never the
site's own header, footer or forms. The blog's area is one element with
the class `blog-area`.

- Every selector gets `.blog-area` in front of it.
- `html`, `body` and `:root` at the start of a selector mean the blog's
  area, when they stand alone there and a space or `>` follows: `body`,
  `body p`, `body > p`. So you can write `body` as you would on a site
  of your own. With anything joined to them, as in `body.dark p`,
  `body:hover` or `body + p`, the selector is kept but matches nothing.
- Comments are dropped.

| You write | Pisati serves |
|---|---|
| `.post-title { color: teal; }` | `.blog-area .post-title{color:teal}` |
| `body { background: #fdf6e3; }` | `.blog-area{background:#fdf6e3}` |
| `:root { --accent: teal; }` | `.blog-area{--accent:teal}` |
| `a:hover { text-decoration: underline; }` | `.blog-area a:hover{text-decoration:underline}` |

## Class names you can rely on

Any selector works inside the blog's area. These class names are a
promise: Pisati keeps them, so CSS that uses them keeps working.

| Where | Classes |
|---|---|
| The area and the blog's header | `blog-area`, `blog-header`, `blog-title`, `blog-description`, `blog-menu` |
| A post | `post`, `post-header`, `post-title`, `post-date`, `post-body`, `post-signature`, `post-tags` |
| Inside a post's text | `hashtag`, `mention`, `task`, `done`, `footnotes`, `footnote-ref`, `footnote-backref`, `chroma`, `math-failed` |
| The post's font | `font-serif`, `font-sans`, `font-mono`, `font-wrap`, `font-code` |
| Lists of posts | `post-list`, `post-excerpt`, `read-more`, `paging`, `paging-newer`, `paging-older`, `tag-heading` |
| The archive | `archive`, `archive-year`, `archive-list` |
| Search | `search-form`, `search-input`, `search-results`, `search-result`, `search-snippet` |
| Links to the post before and after | `post-nav`, `post-nav-previous`, `post-nav-next` |

`chroma` is the class of a block of highlighted code. The coloured parts
inside it have short class names of the highlighter, such as `k` for a
keyword. Those short names are not part of the promise.

## What is removed

Pisati removes what could reach outside the blog's area, and what could
tell another server about your readers. It removes each such rule or
declaration alone and keeps the rest.

### Selectors

A selector is removed when it holds a pseudo-class or a pseudo-element
that is not on this list. In a list of selectors with commas, only that
selector goes: `a:hover, p:has(img) { … }` is served as a rule for
`a:hover` alone. A rule with no selector left is removed.

- state: `:hover`, `:active`, `:focus`, `:focus-visible`,
  `:focus-within`, `:link`, `:visited`, `:any-link`, `:target`,
  `:checked`, `:disabled`, `:enabled`, `:required`, `:optional`,
  `:valid`, `:invalid`, `:in-range`, `:out-of-range`,
  `:placeholder-shown`, `:read-only`, `:read-write`, `:default`,
  `:indeterminate`, `:open`;
- language and direction: `:lang()`, `:dir()`;
- lists of selectors: `:is()`, `:where()`, `:not()`, `:matches()`, each
  with simple selectors inside and no combinator;
- place: `:nth-child()`, `:nth-last-child()`, `:nth-of-type()`,
  `:nth-last-of-type()`, `:first-child`, `:last-child`, `:only-child`,
  `:first-of-type`, `:last-of-type`, `:only-of-type`, `:empty`, `:root`,
  `:scope`;
- pseudo-elements: `::before`, `::after`, `::marker`, `::placeholder`,
  `::selection`, `::first-line`, `::first-letter`, `::backdrop`,
  `::file-selector-button`, and the old forms `:before`, `:after`,
  `:first-line`, `:first-letter`.

So `:has()` is removed, and so is every pseudo-class or pseudo-element
that starts with `-webkit-` or `-moz-`. Two more forms are removed: the
`of` form of `:nth-child()`, as in `:nth-child(2 of .x)`, and a nested
rule on `body` itself that uses a place pseudo-class or `+` or `~`, as
in `body { &:first-child { … } }`:

| You write | Pisati serves |
|---|---|
| `.post:has(img) { padding: 0; }` | Nothing |
| `.post::-webkit-scrollbar { width: 0; }` | Nothing |

### Nested rules

Nested rules are kept. But a nested selector with something before the
`&` is removed, because what stands before `&` can match an element
outside the blog's area:

| You write | Pisati serves |
|---|---|
| `.post { :hover & { color: red; } }` | `.blog-area .post{}` |
| `.post { .dark & { color: red; } }` | `.blog-area .post{}` |

Write the same rule with `&` first, or without nesting. Both are kept:

| You write | Pisati serves |
|---|---|
| `.post { &:hover { color: red; } }` | `.blog-area .post{&:hover{color:red}}` |
| `.post:hover { color: red; }` | `.blog-area .post:hover{color:red}` |

### Addresses: `url()`

A declaration that loads something from an address is removed.

- For most writers, every `url()` is removed.
- A writer whom the site's admins gave the role "trusted", and the
  site's admins and owner, may use `url()` with a full `https` address.
  Any other address is still removed: `http`, or a path such as
  `/a.png`.
- `url()` in a custom property, such as `--bg: url(…)`, is removed for
  everyone.

| You write | Pisati serves to most writers | To a trusted writer |
|---|---|---|
| `.blog-header { background: url(https://example.org/a.png); }` | `.blog-area .blog-header{}` | `.blog-area .blog-header{background:url(https://example.org/a.png)}` |
| `.blog-header { background: url(/a.png); color: teal; }` | `.blog-area .blog-header{color:teal}` | `.blog-area .blog-header{color:teal}` |

### Functions

A declaration is removed for everyone when its value holds one of these:

- `image()`, `image-set()`, `cross-fade()`, `element()`, `src()`,
  `paint()`;
- `if()`, `style()`;
- `expression()`, and the properties `behavior` and `-moz-binding`;
- `light-dark()`, except in `color`, `fill`, `stroke` and a property
  whose name ends in `-color`, such as `background-color`, with no
  `url()` beside it. It is removed from `background`, from `border` and
  from a custom property;
- `var()`, `attr()` or `env()` together with `url()` in one value.

`var()` alone is kept: `a { color: var(--accent); }` works.

### At-rules

| At-rule | What happens |
|---|---|
| `@media`, `@supports`, `@layer`, `@starting-style`, `@scope` | Kept. The rules inside are rewritten like any other. |
| `@container` | Kept when it asks only for the size of the nearest container, such as `@container (min-width: 40em)`. Removed when it names a container or uses `style()`, `scroll-state()` or `anchored()`. |
| `@keyframes`, `@counter-style`, `@font-palette-values` | Kept, unless the name starts with `pisati-`. A `@counter-style` is also removed when its name is one that CSS already has, such as `decimal` or `disc`. |
| `@font-face` | Kept, with the limits below. |
| `@import`, `@property`, `@namespace`, `@page` and every other | Removed. |

`@font-face`:

- Its `src` with a `url()` is kept only for a trusted writer, and only
  with a full `https` address. For other writers the `src` is removed,
  so the rule loads no font.
- The rule is removed when its `font-family` is a name that Pisati's own
  pages use, such as `Georgia`, `Helvetica Neue` or `Menlo`, or one of
  CSS's general names, such as `serif` or `monospace`. Give your font a
  name of its own.

## Nothing tells you what was removed

When you save, the settings page refuses CSS that it cannot read, and
names the line: "The CSS can't be read at line 1. Fix it and save
again." It also refuses CSS that is too long.

But it does not tell you which rules or declarations it removed. The
page shows only one fixed hint: "It styles this blog's pages only.
url(), @import and @property are taken out." For a trusted writer the
hint says instead that `url()` may load `https` addresses.

To see the CSS that Pisati serves:

1. Open a page of your blog in a browser.
2. Open the page's source, and find the stylesheet whose address starts
   with `/_/blog-css/`.
3. Open that address. It shows your CSS after the rewrite, inside
   `@layer custom{…}`.

A rule that is missing there was removed. The address changes each time
the served CSS changes.
