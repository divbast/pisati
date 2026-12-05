// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The blogs the reading specs look at, each made as a writer makes one:
// their posts, and the steps that write them.

import type { Page } from "@playwright/test";

import { drawMaths, giveRole, signedInWriter, type Writer } from "./blogs.ts";
import type { Pisati } from "./pisati.ts";
import { previewTexts, type Draft } from "./posts.ts";
import { dateOf, publishMany, setVisibility, type Dated } from "./reading.ts";

/** Each post of the full blog, which a blog's pages are looked at on. */
export const posts = {
  walk: {
    title: "A walk by the river",
    slug: "walk",
    text:
      "We walked along the river. #walking #river\n\nThe water was high, and the path was wet.\n\n" +
      "<!--more-->\n\nBy noon the sun was out, and we ate under the bridge.",
    date: dateOf(0),
  },
  maths: { title: "Circles", slug: "circles", text: previewTexts.maths, date: dateOf(1) },
  code: { title: "Hello", slug: "hello", text: previewTexts.code, date: dateOf(2) },
  embed: { title: "A video", slug: "video", text: previewTexts.embed, date: dateOf(3) },
  rich: { title: "Centred", slug: "centred", text: previewTexts.rich, date: dateOf(4) },
  rtl: {
    title: "مرحبا بالعالم",
    slug: "rtl",
    text: "هذا نص عربي يُقرأ من اليمين إلى اليسار.\n\nوهذه فقرة ثانية.",
    lang: "ar",
    dir: "rtl",
    date: dateOf(5),
  },
  about: {
    title: "About",
    slug: "about",
    text: "Who writes here, and why.",
    kind: "page",
    menu: "1",
    date: "",
  },
} as const satisfies Record<string, Draft>;

/** The six posts that fill the full blog's first page. */
export const filler: readonly Dated[] = [
  "Monday's notes",
  "Tuesday's notes",
  "Wednesday's notes",
  "Thursday's notes",
  "Friday's notes",
  "Saturday's notes",
].map((title, i) => ({ title, text: `What happened on day ${i + 1}.`, date: dateOf(6 + i) }));

/**
 * A trusted writer's blog, set up as a reader will see it: the writer
 * given the role that lets her posts carry styles, signed in, her blog
 * public and drawing maths, and holding every post of posts, then
 * filler: twelve posts, so that a page of ten has an older one, and a
 * page.
 */
export async function fullBlog(page: Page, pisati: Pisati): Promise<Writer> {
  await giveRole(pisati, "trusted");
  const writer = await signedInWriter(page);
  await drawMaths(page, writer.blog);
  await setVisibility(page, writer.blog, "public");
  await publishMany(page, writer.blog, [
    posts.walk,
    posts.maths,
    posts.code,
    posts.embed,
    posts.rich,
    posts.rtl,
    ...filler,
    posts.about,
  ]);
  return writer;
}

/** The address of the full blog's post whose slug is slug, in multi mode. */
export function postAddress(slug: string): string {
  return `/uma/${slug}`;
}

/**
 * A small blog for the specs that need a few posts: the writer signed
 * in, her blog public, with four posts a day apart, as plain text, that a
 * search finds by a word, a phrase, a character of Japanese and a part of
 * a word.
 */
export async function smallBlog(page: Page): Promise<Writer> {
  const writer = await signedInWriter(page);
  await setVisibility(page, writer.blog, "public");
  await publishMany(page, writer.blog, small);
  return writer;
}

/** The four posts of the small blog, oldest first. */
export const small: readonly Dated[] = [
  {
    title: "River walk",
    slug: "river",
    text: "We walked along the quiet river #walking\n\n<!--more-->\n\nand then we rested.",
    date: dateOf(0),
  },
  {
    title: "The old bridge",
    slug: "bridge",
    text: "Everyone crosses the old stone bridge on the way to market.",
    date: dateOf(1),
  },
  { title: "日本語の本", slug: "book", text: "日本語の本を読む。", date: dateOf(2) },
  {
    title: "Evening",
    slug: "evening",
    text: "Strolling home as the lamps came on.",
    date: dateOf(3),
  },
];

/**
 * A public blog of eleven posts, so that its home has an older page:
 * the small blog's four, "River walk", which has a tag and a "Read more"
 * mark, the newest of them, and seven more.
 */
export async function pagedBlog(page: Page): Promise<Writer> {
  const writer = await signedInWriter(page);
  await setVisibility(page, writer.blog, "public");
  const [river, ...rest] = small;
  if (river === undefined) {
    throw new Error("the small blog has no posts");
  }
  await publishMany(page, writer.blog, [
    ...rest,
    ...filler,
    { title: "Sunday's notes", text: "A day of rest.", date: dateOf(12) },
    { ...river, date: dateOf(30) },
  ]);
  return writer;
}
