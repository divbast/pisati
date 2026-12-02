// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { afterEach, beforeEach, expect, it, vi } from "vite-plus/test";

import {
  account,
  copyKey,
  draft,
  element,
  Fake,
  field,
  gated,
  json,
  newCopyKey,
  panel,
  render,
  saving,
  stalled,
  status,
  texts,
  type,
  unreachable,
} from "./padfixture.ts";
import { enhancePad } from "./padpage.ts";
import { autosaveDelay, resendEvery, saveTimeout } from "./padtimer.ts";

let f: Fake;

beforeEach(() => {
  vi.useFakeTimers();
  render();
  f = new Fake();
});

afterEach(() => {
  vi.useRealTimers();
});

it("ends a save the server never answers after saveTimeout, keeps the copy, and sends it again", async () => {
  f.answer = stalled;
  enhancePad(document, f.browser);
  type("stalled");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(f.sent[0]?.timeout).toBe(saveTimeout);
  await vi.advanceTimersByTimeAsync(saveTimeout);
  expect(status()).toBe(texts.keptOffline);
  expect(f.store.get(copyKey)).toContain("stalled");
  // The save has ended, so a submit goes at once.
  const form = element("form[data-pad]");
  if (!(form instanceof HTMLFormElement)) {
    throw new TypeError("the pad has no form");
  }
  let submitted = 0;
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    submitted += 1;
  });
  form.requestSubmit();
  expect(submitted).toBe(1);
  f.answer = saving();
  await vi.advanceTimersByTimeAsync(resendEvery);
  expect(status()).toBe("Saved 1 December 2026, 10:04 UTC");
  expect(f.store.has(copyKey)).toBe(false);
});

it.each([
  ["a refusal", () => json(400, { field: "text", problem: "Too long." }), false],
  [
    "two versions",
    () =>
      json(409, { version: 7, title: "", text: "Theirs.", saved: "now", settings: [], yours: [] }),
    true,
  ],
  ["no network", unreachable, false],
  ["no answer in time", stalled, false],
])("says it is saving again once %s follows a failed save", async (_name, next, choose) => {
  f.answer = () => Promise.resolve(new Response("<!DOCTYPE html>", { status: 500 }));
  enhancePad(document, f.browser);
  type("one");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(status()).toBe(texts.notSavedYet);
  f.answer = next;
  type("one two");
  await vi.advanceTimersByTimeAsync(autosaveDelay + saveTimeout);
  if (choose) {
    element("[data-pad-conflict] button[value=theirs]").click();
  }
  const slow = gated(saving());
  f.answer = slow.answer;
  type("one two three");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(status()).toBe(texts.saving);
  slow.release();
});

/** A stale answer's settings: a title and a font, each with its label. */
function shownSet(title: string, font: string): { label: string; value: string }[] {
  return [
    { label: "Title", value: title },
    { label: "Font", value: font },
  ];
}

it("shows each side's title and settings, read only, beside its text", async () => {
  enhancePad(document, f.browser);
  f.answer = () =>
    json(409, {
      version: 7,
      title: "Their title",
      text: "Same text.",
      saved: "1 December 2026, 09:59 UTC",
      settings: shownSet("Their title", "Serif"),
      yours: shownSet("My title", "Monospace"),
    });
  type("Same text.");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  const ids: string[] = [];
  const shown: string[][] = [];
  for (const dl of panel().querySelectorAll("dl")) {
    ids.push(dl.id);
    const items: string[] = [];
    for (const e of dl.querySelectorAll("dt, dd")) {
      items.push(`${e.tagName}:${e.textContent}`);
    }
    shown.push(items);
  }
  expect(ids).toEqual(["pad-theirs-settings", "pad-mine-settings"]);
  expect(shown).toEqual([
    ["DT:Title", "DD:Their title", "DT:Font", "DD:Serif"],
    ["DT:Title", "DD:My title", "DT:Font", "DD:Monospace"],
  ]);
  expect(element("#pad-theirs").getAttribute("aria-describedby")).toBe("pad-theirs-settings");
  expect(element("#pad-mine").getAttribute("aria-describedby")).toBe("pad-mine-settings");
});

it("refuses a stale answer whose settings are not labels and values", async () => {
  enhancePad(document, f.browser);
  f.answer = () =>
    json(409, {
      version: 7,
      title: "",
      text: "Theirs.",
      saved: "now",
      settings: [{ label: 1 }],
      yours: [],
    });
  type("Mine.");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(panel().hidden).toBe(true);
  expect(status()).toBe(texts.notSavedYet);
});

/** The notice of a new post this browser kept. */
const keptNotice = (): HTMLElement => element("[data-pad-kept]");

/** Keeps, as an earlier visit would, a new post's copy under key. */
function keptNew(key: string, title: string, text: string): void {
  f.store.set(key, JSON.stringify({ version: "", title, text }));
}

it("offers a new post this browser kept, and sends nothing until the writer chooses", () => {
  render("new", "");
  keptNew(newCopyKey, "A walk", "Written, never saved.");
  enhancePad(document, f.browser);
  expect(keptNotice().hidden).toBe(false);
  expect(keptNotice().querySelector("p")?.textContent).toBe(texts.newKept);
  const buttons = [...keptNotice().querySelectorAll("button")].map((b) => b.textContent);
  expect(buttons).toEqual([texts.useIt, texts.discardIt]);
  expect(field("text").value).toBe("");
  expect(f.sent).toHaveLength(0);
});

it("puts a kept new post's title and text in the pad on Use it, and saves them", async () => {
  render("new", "");
  keptNew(newCopyKey, "A walk", "Written, never saved.");
  enhancePad(document, f.browser);
  element("[data-pad-kept] button[value=use]").click();
  expect(keptNotice().hidden).toBe(true);
  expect(field("post-title").value).toBe("A walk");
  expect(field("text").value).toBe("Written, never saved.");
  await vi.advanceTimersByTimeAsync(0);
  expect(f.sent).toHaveLength(1);
  expect(f.sent[0]?.fields).toMatchObject({
    draft,
    "post-title": "A walk",
    text: "Written, never saved.",
  });
  expect(f.store.has(newCopyKey)).toBe(false);
});

it("deletes a kept new post's copy on Discard it", async () => {
  render("new", "");
  keptNew(newCopyKey, "A walk", "Written, never saved.");
  enhancePad(document, f.browser);
  element("[data-pad-kept] button[value=discard]").click();
  expect(keptNotice().hidden).toBe(true);
  expect(f.store.has(newCopyKey)).toBe(false);
  expect(field("text").value).toBe("");
  await vi.advanceTimersByTimeAsync(resendEvery);
  expect(f.sent).toHaveLength(0);
});

it("never offers another account's kept new post", () => {
  render("new", "");
  const other = "pisati-pad:new:dddddddddddddddddddddddddd";
  keptNew(other, "Theirs", "Another account's words.");
  enhancePad(document, f.browser);
  expect(keptNotice().hidden).toBe(true);
  expect(f.store.get(other)).toContain("Another account's words.");
  expect(account).not.toBe("dddddddddddddddddddddddddd");
});

it("keeps a new post's copy under the account, whatever the page's draft key", async () => {
  render("new", "");
  enhancePad(document, f.browser);
  f.online = false;
  type("Offline words.");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(f.store.get(newCopyKey)).toContain("Offline words.");
  expect(f.store.has(`pisati-pad:new:${draft}`)).toBe(false);
});
