// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { afterEach, beforeEach, expect, it, vi } from "vite-plus/test";

import {
  blog,
  copyKey,
  draft,
  element,
  Fake,
  field,
  gated,
  json,
  newCopyKey,
  panel,
  post,
  problem,
  render,
  saving,
  status,
  texts,
  type,
  unreachable,
  version,
} from "./padfixture.ts";
import { enhancePad } from "./padpage.ts";
import { autosaveDelay, resendEvery } from "./padtimer.ts";

let f: Fake;

beforeEach(() => {
  vi.useFakeTimers();
  render();
  f = new Fake();
});

afterEach(() => {
  vi.useRealTimers();
});

it("sends one request at a time", async () => {
  const slow = gated(saving());
  f.answer = slow.answer;
  enhancePad(document, f.browser);
  type("one");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(status()).toBe(texts.saving);
  type("two");
  await vi.advanceTimersByTimeAsync(autosaveDelay * 3);
  expect(f.sent).toHaveLength(1);
  slow.release();
  await vi.advanceTimersByTimeAsync(0);
  expect(f.sent).toHaveLength(2);
  expect(f.sent[1]?.fields).toMatchObject({ version: "4", text: "two" });
});

it("moves a new post to its address once saved, sending its draft key until then", async () => {
  render("new");
  enhancePad(document, f.browser);
  // A lost first answer: the copy goes again under the draft key.
  f.answer = unreachable;
  type("one");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(f.store.get(newCopyKey)).toContain("one");
  f.answer = () => json(200, { version: 2, saved: "1 December 2026, 10:02 UTC", post });
  type("one two");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  const sent: (string | undefined)[][] = [];
  for (const s of f.sent) {
    sent.push([s.url, s.fields["draft"], s.fields["version"]]);
  }
  expect(sent).toEqual([
    [`/blogs/${blog}/autosave`, draft, undefined],
    [`/blogs/${blog}/autosave`, draft, undefined],
  ]);
  expect(f.urls).toEqual([`/posts/${post}/edit`]);
  expect(element("form").getAttribute("action")).toBe(`/posts/${post}`);
  expect(version()).toBe("2");
  expect(document.querySelector("input[name=draft]")).toBeNull();
  expect(f.store.size).toBe(0);
  expect(f.lockHeld).toBe(true);

  f.answer = () => json(200, { version: 3, saved: "1 December 2026, 10:03 UTC", post });
  type("one two three");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(f.sent[2]?.url).toBe(`/posts/${post}/autosave`);
  expect(f.sent[2]?.fields).toMatchObject({ version: "2", text: "one two three" });
  expect(f.sent[2]?.fields["draft"]).toBeUndefined();
});

it("sends a copy left from an earlier visit on the version it was based on", async () => {
  f.store.set(copyKey, JSON.stringify({ version: "2", title: "Kept", text: "Left offline." }));
  enhancePad(document, f.browser);
  await vi.advanceTimersByTimeAsync(0);
  expect(field("text").value).toBe("Left offline.");
  expect(f.sent[0]?.fields).toMatchObject({
    version: "2",
    "post-title": "Kept",
    text: "Left offline.",
  });
});

it("drops a copy left from an earlier visit that the pad already holds", () => {
  f.store.set(copyKey, JSON.stringify({ version: "2", title: "", text: "Old text." }));
  enhancePad(document, f.browser);
  expect(f.store.has(copyKey)).toBe(false);
  expect(f.sent).toHaveLength(0);
});

it("keeps the other text when the writer chooses it", async () => {
  f.answer = () =>
    json(409, {
      version: 7,
      title: "Theirs",
      text: "Saved in the other tab.",
      saved: "1 December 2026, 09:59 UTC",
      settings: [],
      yours: [],
    });
  enhancePad(document, f.browser);
  type("Mine.");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  element("[data-pad-conflict] button[value=theirs]").click();
  expect(panel().hidden).toBe(true);
  expect(field("text").value).toBe("Saved in the other tab.");
  expect(field("post-title").value).toBe("Theirs");
  expect(version()).toBe("7");
  expect(f.store.has(copyKey)).toBe(false);
  expect(status()).toBe("Saved 1 December 2026, 09:59 UTC");
});

it("shows the refusal's line and keeps the copy", async () => {
  const line = "The text is too long. It can be at most 256 KB.";
  f.answer = () => json(400, { field: "text", problem: line });
  enhancePad(document, f.browser);
  type("far too long");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(problem()).toBe(line);
  expect(f.store.get(copyKey)).toContain("far too long");
  f.answer = saving();
  type("short");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(problem()).toBe("");
  expect(f.store.has(copyKey)).toBe(false);
});

// 0 is the sign-in's redirect, which the script does not follow.
it.each([429, 500, 413, 404, 0])(
  "keeps the copy when the answer is %d, no save, and says so until one is",
  async (code) => {
    f.answer = () =>
      Promise.resolve(
        code === 0 ? Response.error() : new Response("<!DOCTYPE html>", { status: code }),
      );
    enhancePad(document, f.browser);
    type(`answered ${String(code)}`);
    await vi.advanceTimersByTimeAsync(autosaveDelay);
    expect(status()).toBe(texts.notSavedYet);
    expect(f.store.get(copyKey)).toContain(`answered ${String(code)}`);
    await vi.advanceTimersByTimeAsync(resendEvery);
    expect(f.sent).toHaveLength(2);
    expect(status()).toBe(texts.notSavedYet);
    f.answer = saving();
    await vi.advanceTimersByTimeAsync(resendEvery);
    expect(status()).toBe("Saved 1 December 2026, 10:04 UTC");
    expect(f.store.has(copyKey)).toBe(false);
  },
);

it("stops sending again once the writer keeps the other text", async () => {
  enhancePad(document, f.browser);
  f.online = false;
  type("Mine.");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  f.online = true;
  f.answer = () =>
    json(409, {
      version: 7,
      title: "",
      text: "Theirs.",
      saved: "1 December 2026, 09:59 UTC",
      settings: [],
      yours: [],
    });
  await vi.advanceTimersByTimeAsync(resendEvery);
  expect(f.sent).toHaveLength(1);
  element("[data-pad-conflict] button[value=theirs]").click();
  f.answer = saving();
  await vi.advanceTimersByTimeAsync(resendEvery * 2);
  expect(f.sent).toHaveLength(1);
});

it("removes a new post's copy once the post is named", async () => {
  render("new");
  enhancePad(document, f.browser);
  f.answer = unreachable;
  type("one");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  const slow = gated(() => json(200, { version: 1, saved: "1 December 2026, 10:01 UTC", post }));
  f.answer = slow.answer;
  await vi.advanceTimersByTimeAsync(resendEvery);
  f.online = false;
  type("one two");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  slow.release();
  await vi.advanceTimersByTimeAsync(0);
  expect(f.store.has(newCopyKey)).toBe(false);
  expect(f.store.get(copyKey)).toContain("one two");
});

it("leaves another tab's new post where it is when this one's is named", async () => {
  render("new");
  enhancePad(document, f.browser);
  const theirs = JSON.stringify({ version: "", title: "", text: "Theirs.", tab: "another" });
  f.store.set(newCopyKey, theirs);
  f.answer = () => json(200, { version: 1, saved: "1 December 2026, 10:01 UTC", post });
  type("Mine.");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(f.urls).toEqual([`/posts/${post}/edit`]);
  expect(f.store.get(newCopyKey)).toBe(theirs);
  expect(f.store.has(copyKey)).toBe(false);
});

it("sends a new post's copy on the version a 409 gave, once the writer keeps it", async () => {
  render("new");
  f.answer = () =>
    json(409, {
      version: 2,
      title: "",
      text: "One. Two.",
      saved: "1 December 2026, 10:02 UTC",
      settings: [],
      yours: [],
    });
  enhancePad(document, f.browser);
  type("One. Two. Three.");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  f.answer = () => json(200, { version: 3, saved: "1 December 2026, 10:03 UTC", post });
  element("[data-pad-conflict] button[value=mine]").click();
  await vi.advanceTimersByTimeAsync(0);
  expect(f.sent[1]?.url).toBe(`/blogs/${blog}/autosave`);
  expect(f.sent[1]?.fields).toMatchObject({ draft, version: "2", text: "One. Two. Three." });
  expect(f.urls).toEqual([`/posts/${post}/edit`]);
});

it("waits for a save in flight before the form is sent", async () => {
  const slow = gated(saving());
  f.answer = slow.answer;
  enhancePad(document, f.browser);
  // Listening after the pad's script, this sees what it lets through.
  const submitted: string[] = [];
  element("form").addEventListener("submit", (event) => {
    if (!event.defaultPrevented) {
      submitted.push(version());
      event.preventDefault();
    }
  });
  type("one");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  element("button[value=save]").click();
  await vi.advanceTimersByTimeAsync(0);
  expect(submitted).toEqual([]);
  slow.release();
  await vi.advanceTimersByTimeAsync(0);
  expect(submitted).toEqual(["4"]);
});

it("leaves alone a copy another tab of the post keeps", async () => {
  enhancePad(document, f.browser);
  const theirs = JSON.stringify({ version: "3", title: "", text: "Kept by the other tab." });
  f.store.set(copyKey, theirs);
  f.goOnline();
  await vi.advanceTimersByTimeAsync(resendEvery);
  expect(f.sent).toHaveLength(0);
  type("This tab's own.");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(f.sent).toHaveLength(1);
  expect(f.store.get(copyKey)).toBe(theirs);
});

it("keeps a copy another tab keeps while this tab's save is out", async () => {
  enhancePad(document, f.browser);
  f.online = false;
  type("This tab's own.");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  const slow = gated(saving());
  f.answer = slow.answer;
  f.goOnline();
  await vi.advanceTimersByTimeAsync(0);
  const theirs = JSON.stringify({ version: "3", title: "", text: "Kept by the other tab." });
  f.store.set(copyKey, theirs);
  slow.release();
  await vi.advanceTimersByTimeAsync(0);
  expect(status()).toBe("Saved 1 December 2026, 10:04 UTC");
  expect(f.store.get(copyKey)).toBe(theirs);
});
