// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { afterEach, beforeEach, expect, it, vi } from "vite-plus/test";

import {
  copyKey,
  Fake,
  field,
  gated,
  json,
  post,
  render,
  saving,
  status,
  texts,
  type,
} from "./padfixture.ts";
import { enhancePad } from "./padpage.ts";
import { autosaveDelay } from "./padtimer.ts";

let f: Fake;

beforeEach(() => {
  vi.useFakeTimers();
  render();
  f = new Fake();
});

afterEach(() => {
  vi.useRealTimers();
});

it("replays rich text across visits and retains its origin after refusal", async () => {
  f.online = false;
  enhancePad(document, f.browser);
  field("text").hidden = true;
  field("wrote").value = "rich";
  type("**Rich**");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(status()).toBe(texts.keptOffline);

  render();
  f.online = true;
  f.answer = () => json(409, { problem: "Could not keep the revision" });
  enhancePad(document, f.browser);
  await vi.advanceTimersByTimeAsync(0);
  expect(f.sent[0]?.fields).toMatchObject({ wrote: "rich", text: "**Rich**", version: "3" });
  expect(JSON.parse(f.store.get(copyKey) ?? "null")).toMatchObject({ wrote: "rich" });

  render();
  const pending = gated(saving());
  f.answer = pending.answer;
  enhancePad(document, f.browser);
  expect(f.sent[1]?.fields["wrote"]).toBe("rich");
  type("Plain again");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  f.answer = saving();
  pending.release();
  await vi.advanceTimersByTimeAsync(0);
  expect(f.sent[2]?.fields).toMatchObject({ wrote: "pad", text: "Plain again", version: "4" });
});

it.each([undefined, "pad", "future", 1])("restores ordinary copies as pad (%s)", (wrote) => {
  f.store.set(copyKey, JSON.stringify({ version: "2", title: "", text: "Restored", wrote }));
  field("wrote").value = "rich";
  enhancePad(document, f.browser);
  expect(f.sent[0]?.fields).toMatchObject({ wrote: "pad", text: "Restored" });
});

it("a new post's address keeps its explicit editor", async () => {
  render("new");
  field("editor").value = "rich";
  enhancePad(document, f.browser);
  type("First words");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(f.urls).toEqual([`/posts/${post}/edit?editor=rich`]);
});
