// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { afterEach, beforeEach, expect, it, vi } from "vite-plus/test";
import type { Answer } from "./browser.ts";
import { pause, readBack } from "./readback.ts";
import { FakeBrowser, ok, post } from "./richfixture.ts";

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
});

const read = (text: string) => ok({ doc: post(text).toJSON() as unknown });

function reader() {
  const browser = new FakeBrowser();
  const told: boolean[] = [];
  const check = readBack(
    browser,
    (text) => browser.post("document", { text }),
    true,
    (differs) => {
      told.push(differs);
    },
  );
  const change = (text: string, status = 200) => {
    if (status !== 200) browser.answers.push({ status, body: null, retryAfter: 0 });
    check(text, post(text));
    return vi.advanceTimersByTimeAsync(pause);
  };
  return { browser, told, change };
}

it("says nothing about a blog too busy to read, or a failed request", async () => {
  const { browser, told, change } = reader();
  await change("a", 429);
  await change("b", 500);
  await change("c", 0);
  expect(browser.sent).toHaveLength(3);
  expect(told).toStrictEqual([]);
  await change("d", 413);
  expect(told).toStrictEqual([]);
  await change("e", 400);
  expect(told).toStrictEqual([true]);
});

it("asks once at a time and drops the reading of text since changed", async () => {
  const { browser, told, change } = reader();
  const first = Promise.withResolvers<Answer>();
  browser.answers.push(first.promise, read("newer"));
  await change("new");
  await change("newer");
  expect(browser.sent).toHaveLength(1);
  first.resolve(read("other"));
  await vi.advanceTimersByTimeAsync(pause);
  expect(browser.sent.map(({ fields }) => fields["text"])).toStrictEqual(["new", "newer"]);
  expect(told).toStrictEqual([false]);
});
