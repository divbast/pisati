// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { afterEach, beforeEach, expect, it, vi } from "vite-plus/test";

import {
  box,
  copyKey,
  element,
  Fake,
  field,
  gated,
  json,
  note,
  panel,
  post,
  render,
  saving,
  status,
  texts,
  type,
  unreachable,
  version,
  wordCount,
} from "./padfixture.ts";
import { enhancePad } from "./padpage.ts";
import { autosaveCap, autosaveDelay, resendEvery } from "./padtimer.ts";

let f: Fake;

beforeEach(() => {
  vi.useFakeTimers();
  render();
  f = new Fake();
});

afterEach(() => {
  vi.useRealTimers();
});

it("debounces to 2 s and caps at 20 s", async () => {
  expect(autosaveDelay).toBe(2000);
  expect(autosaveCap).toBe(20_000);
  enhancePad(document, f.browser);
  type("a");
  await vi.advanceTimersByTimeAsync(1900);
  type("ab");
  await vi.advanceTimersByTimeAsync(1999);
  expect(f.sent).toHaveLength(0);
  await vi.advanceTimersByTimeAsync(1);
  expect(f.sent).toEqual([
    {
      url: `/posts/${post}/autosave`,
      fields: {
        version: "3",
        editor: "",
        wrote: "pad",
        "post-title": "",
        text: "ab",
        lang: "en",
        do: "autosave",
      },
      timeout: 15_000,
    },
  ]);

  // Typing that never pauses is saved 20 s after the first unsaved key.
  let keys = 0;
  type("ab 0");
  const typing = setInterval(() => {
    keys += 1;
    type(`ab ${String(keys)}`);
  }, 1000);
  await vi.advanceTimersByTimeAsync(autosaveCap - 1);
  expect(f.sent).toHaveLength(1);
  await vi.advanceTimersByTimeAsync(1);
  clearInterval(typing);
  expect(f.sent).toHaveLength(2);
  expect(f.sent[1]?.fields["text"]).toBe("ab 19");
});

it("keeps the version field current", async () => {
  enhancePad(document, f.browser);
  type("one");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(version()).toBe("4");
  expect(status()).toBe("Saved 1 December 2026, 10:04 UTC");
  type("two");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(f.sent[1]?.fields["version"]).toBe("4");
  expect(version()).toBe("5");
  expect(f.messages).toEqual([
    { post, version: 4 },
    { post, version: 5 },
  ]);
});

it("stores offline and resends on online", async () => {
  expect(resendEvery).toBe(30_000);
  enhancePad(document, f.browser);
  f.online = false;
  type("written offline");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(f.sent).toHaveLength(0);
  expect(status()).toBe(texts.keptOffline);
  expect(JSON.parse(f.store.get(copyKey) ?? "null")).toEqual({
    version: "3",
    title: "",
    text: "written offline",
  });
  f.goOnline();
  await vi.advanceTimersByTimeAsync(0);
  expect(f.sent).toHaveLength(1);
  expect(f.sent[0]?.fields["text"]).toBe("written offline");
  expect(f.store.has(copyKey)).toBe(false);

  // A fetch that fails is offline too, and the copy goes again every
  // 30 s, with no online event, until it is saved.
  f.answer = unreachable;
  type("then the network went");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(status()).toBe(texts.keptOffline);
  expect(f.store.get(copyKey)).toContain("then the network went");
  f.answer = saving();
  await vi.advanceTimersByTimeAsync(resendEvery - 1);
  expect(f.sent).toHaveLength(2);
  await vi.advanceTimersByTimeAsync(1);
  expect(f.sent).toHaveLength(3);
  expect(f.store.has(copyKey)).toBe(false);
  await vi.advanceTimersByTimeAsync(resendEvery * 2);
  expect(f.sent).toHaveLength(3);
});

it("removes the copy once saved", async () => {
  enhancePad(document, f.browser);
  f.online = false;
  type("first");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  // The writer types on while the copy of the earlier text is out: the
  // answer confirms only the text sent, so the newer text is kept.
  const slow = gated(saving());
  f.answer = slow.answer;
  f.goOnline();
  await vi.advanceTimersByTimeAsync(0);
  f.online = false;
  type("first, then more");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  slow.release();
  await vi.advanceTimersByTimeAsync(0);
  expect(JSON.parse(f.store.get(copyKey) ?? "null")).toMatchObject({
    version: "4",
    text: "first, then more",
  });
  f.answer = saving();
  f.goOnline();
  await vi.advanceTimersByTimeAsync(0);
  expect(f.sent.at(-1)?.fields["text"]).toBe("first, then more");
  expect(f.store.has(copyKey)).toBe(false);
});

function otherCopy(): Promise<Response> {
  return json(409, {
    version: 7,
    title: "Theirs",
    text: "Saved in the other tab.",
    saved: "1 December 2026, 09:59 UTC",
    settings: [],
    yours: [],
  });
}

it("shows both texts on 409 and keeps the copy", async () => {
  f.answer = otherCopy;
  enhancePad(document, f.browser);
  type("Mine, typed here.");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(panel().hidden).toBe(false);
  expect(panel().getAttribute("aria-labelledby")).toBe("pad-conflict-title");
  const heading = panel().querySelector("h2");
  expect(heading?.textContent).toBe(texts.title);
  expect(document.activeElement).toBe(heading);
  const shown: string[] = [];
  for (const label of panel().querySelectorAll("label")) {
    shown.push(label.textContent, box(label.htmlFor).value, String(box(label.htmlFor).readOnly));
  }
  expect(shown).toEqual([
    "Saved elsewhere, 1 December 2026, 09:59 UTC",
    "Saved in the other tab.",
    "true",
    texts.yours,
    "Mine, typed here.",
    "true",
  ]);
  expect(JSON.parse(f.store.get(copyKey) ?? "null")).toMatchObject({ text: "Mine, typed here." });

  // No save goes while the writer chooses.
  type("Mine, typed here, and more.");
  await vi.advanceTimersByTimeAsync(autosaveCap);
  expect(f.sent).toHaveLength(1);

  // Keep mine returns to the still-mounted editing host.
  field("text").hidden = true;
  element("form[data-pad]").insertAdjacentHTML(
    "beforeend",
    '<div data-rich-area><div role="textbox" tabindex="0"></div></div>',
  );
  f.answer = () => json(200, { version: 8, saved: "1 December 2026, 10:08 UTC", post });
  element("[data-pad-conflict] button[value=mine]").click();
  await vi.advanceTimersByTimeAsync(0);
  expect(panel().hidden).toBe(true);
  expect(document.activeElement).toBe(element("[role=textbox]"));
  expect(panel().hasAttribute("aria-labelledby")).toBe(false);
  expect(f.sent[1]?.fields).toMatchObject({ version: "7", text: "Mine, typed here, and more." });
  expect(f.store.has(copyKey)).toBe(false);
});

it("warns when the lock is held", async () => {
  f.lockHeld = true;
  enhancePad(document, f.browser);
  await vi.advanceTimersByTimeAsync(0);
  expect(note()).toBe(texts.otherTab);
  f.releaseLock();
  await vi.advanceTimersByTimeAsync(0);
  expect(note()).toBe("");
  expect(f.lockHeld).toBe(true);
});

it("marks itself stale on a newer version from another tab", () => {
  enhancePad(document, f.browser);
  f.hear({ post: "cccccccccccccccccccccccccc", version: 9 });
  f.hear({ post, version: 3 });
  f.hear("not a message");
  expect(note()).toBe("");
  f.hear({ post, version: 4 });
  expect(note()).toBe(texts.newerElsewhere);
});

it("counts words in English, Persian and Japanese", async () => {
  render("post", "Hello, world! It’s a fine day.");
  enhancePad(document, f.browser);
  expect(wordCount().hidden).toBe(false);
  expect(wordCount().textContent).toBe("6 words");
  const lang = field("lang");
  lang.value = "fa";
  type("سلام دنیا، امروز روز خوبی است.");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(wordCount().textContent).toBe("6 words");
  lang.value = "ja";
  type("今日はいい天気です。");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(wordCount().textContent).toBe("5 words");
  lang.value = "en";
  type("One.");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(wordCount().textContent).toBe("1 word");
  type(Array.from({ length: 1234 }, () => "word").join(" "));
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(wordCount().textContent).toBe("1,234 words");
  // A language tag the browser refuses counts as the page's language.
  lang.value = "not a tag!";
  type("Still counted.");
  await vi.advanceTimersByTimeAsync(autosaveDelay);
  expect(wordCount().textContent).toBe("2 words");
});

it("counts the words once typing pauses, not at each key", async () => {
  render("post", "One.");
  enhancePad(document, f.browser);
  expect(wordCount().textContent).toBe("1 word");
  type("One two.");
  await vi.advanceTimersByTimeAsync(autosaveDelay / 2);
  type("One two three.");
  await vi.advanceTimersByTimeAsync(autosaveDelay - 1);
  expect(wordCount().textContent).toBe("1 word");
  await vi.advanceTimersByTimeAsync(1);
  expect(wordCount().textContent).toBe("3 words");
});

it("a fill tells the page", async () => {
  const seen: string[] = [];
  const form = element("form[data-pad]");
  form.addEventListener(
    "pisati-pad-filled",
    (event: Readonly<{ bubbles: boolean; target: unknown }>) => {
      expect(event.bubbles).toBe(true);
      expect(event.target).toBe(form);
      seen.push(field("text").value);
    },
  );
  const copy = { version: "2", title: "", text: "Restored", wrote: "rich" };
  f.store.set(copyKey, JSON.stringify(copy));
  f.answer = otherCopy;
  enhancePad(document, f.browser);
  await vi.advanceTimersByTimeAsync(0);
  expect(seen).toEqual(["Restored"]);
  expect(field("wrote").value).toBe("rich");
  element("[data-pad-conflict] button[value=theirs]").click();
  expect(seen).toEqual(["Restored", "Saved in the other tab."]);
  expect(field("wrote").value).toBe("pad");
});
