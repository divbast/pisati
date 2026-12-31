// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { afterEach, beforeEach, expect, it, vi } from "vite-plus/test";
import { Drawer, type Drawn } from "./draw.ts";
import { FakeBrowser, ok } from "./richfixture.ts";
import type { Answer } from "./browser.ts";

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
});
function drawing() {
  const browser = new FakeBrowser();
  const drawer = new Drawer(browser, () => "/blog/");
  const answers: Drawn[] = [];
  const ask = (source: string) => {
    drawer.ask("box", { source }, (result: Drawn) => {
      answers.push(result);
    });
  };
  return { browser, ask, answers, drawer };
}
it("asks 400 ms after the last change", async () => {
  const { browser, ask } = drawing();
  ask("x");
  await vi.advanceTimersByTimeAsync(399);
  expect(browser.sent).toEqual([]);
  await vi.advanceTimersByTimeAsync(1);
  expect(browser.sent).toEqual([{ url: "/blog/draw", fields: { source: "x" } }]);
});
it("a newer change replaces the older call", async () => {
  const { browser, ask } = drawing();
  ask("x");
  await vi.advanceTimersByTimeAsync(399);
  ask("y");
  await vi.advanceTimersByTimeAsync(399);
  expect(browser.sent).toEqual([]);
  await vi.advanceTimersByTimeAsync(1);
  expect(browser.sent.map((call) => call.fields["source"])).toEqual(["y"]);
});
it("an answer for an older source is dropped", async () => {
  const { browser, ask, answers } = drawing();
  const old = Promise.withResolvers<Answer>();
  browser.answers.push(old.promise);
  ask("a");
  await vi.advanceTimersByTimeAsync(400);
  ask("b");
  old.resolve(ok({ state: "drawn", html: "a" }));
  await vi.advanceTimersByTimeAsync(1);
  expect(answers).toEqual([]);
});
it("a failed drawing keeps the last one", async () => {
  const { browser, ask, answers } = drawing();
  browser.answers.push(
    { status: 503, retryAfter: 7, body: null },
    ok({ state: "plain", html: "" }),
  );
  ask("a");
  await vi.advanceTimersByTimeAsync(400);
  expect(answers).toEqual([{ state: "failed", retryAfter: 7 }]);
  await vi.advanceTimersByTimeAsync(6999);
  expect(browser.sent).toHaveLength(1);
  await vi.advanceTimersByTimeAsync(1);
  expect(answers.at(-1)).toEqual({ state: "plain", html: "" });
});
it.each([0, 200, 400, 403, 404, 413, 429, 500])(
  "leaves %i stale until another edit",
  async (status: number) => {
    const { browser, ask, answers } = drawing();
    browser.answers.push({ status, retryAfter: 7, body: { state: "drawn" } });
    ask("b");
    await vi.advanceTimersByTimeAsync(400);
    expect(answers.at(-1)).toEqual({ state: "failed", retryAfter: 0 });
    const count = browser.sent.length;
    await vi.advanceTimersByTimeAsync(7000);
    expect(browser.sent).toHaveLength(count);
  },
);

it("drops a busy reply received after its view was destroyed", async () => {
  const { browser, drawer, ask, answers } = drawing();
  const old = Promise.withResolvers<Answer>();
  browser.answers.push(old.promise);
  ask("x");
  await vi.advanceTimersByTimeAsync(400);
  drawer.cancel("box");
  old.resolve({ status: 503, retryAfter: 5, body: null });
  await vi.advanceTimersByTimeAsync(5000);
  expect(answers).toEqual([]);
  expect(browser.sent).toHaveLength(1);
});
