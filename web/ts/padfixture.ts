// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The pad's tests' fixture: the pad as the server renders it, and a fake
// browser whose server, storage, network, locks and other tabs the tests
// drive.

import { expect } from "vite-plus/test";

import type { Channel, PadBrowser, PadMessage, RequestLock, Store } from "./padbrowser.ts";

export const texts = {
  saving: "Saving…",
  savedAt: "Saved {date}",
  keptOffline:
    "You're offline. Your text is kept in this browser until you sign out, and is sent when you're back online.",
  otherTab: "This post is open in another tab too. Saving in both can lead to two versions.",
  newerElsewhere: "A newer version was saved in another tab or on another device.",
  notSavedYet:
    "Your text couldn't be saved just now. It's kept in this browser until you sign out, and saving will be tried again.",
  wordsOne: "{N} word",
  wordsOther: "{N} words",
  title: "Two versions of this post",
  intro: "It was saved somewhere else after you started editing here. Choose which text to keep.",
  theirs: "Saved elsewhere, {date}",
  yours: "Yours, from this page",
  keepMine: "Keep mine",
  keepTheirs: "Keep the other one",
  newKept: "This browser kept a new post you hadn't saved.",
  useIt: "Use it",
  discardIt: "Discard it",
};

export const post = "aaaaaaaaaaaaaaaaaaaaaaaaaa";
export const blog = "bbbbbbbbbbbbbbbbbbbbbbbbbb";
export const draft = "0123456789abcdef0123456789abcdef";
/** The writer's public ID, which a new post's offline copy is kept under. */
export const account = "cccccccccccccccccccccccccc";
/** The key of the post's offline copy. */
export const copyKey = `pisati-pad:${post}`;
/** The key of the offline copy of a new post of the writer's. */
export const newCopyKey = `pisati-pad:new:${account}`;

/** The pad's form's data- attributes, as the server writes them. */
function data(which: "post" | "new"): string {
  return `data-pad
      data-autosave="${which === "post" ? `/posts/${post}/autosave` : `/blogs/${blog}/autosave`}"
      data-post="${which === "post" ? post : ""}"
      data-saving="${texts.saving}" data-saved-at="${texts.savedAt}" data-kept-offline="${texts.keptOffline}"
      data-other-tab="${texts.otherTab}" data-newer-elsewhere="${texts.newerElsewhere}"
      data-not-saved-yet="${texts.notSavedYet}"
      data-words-one="${texts.wordsOne}" data-words-other="${texts.wordsOther}"
      data-two-versions-title="${texts.title}" data-two-versions-intro="${texts.intro}"
      data-conflict-theirs="${texts.theirs}" data-conflict-yours="${texts.yours}"
      data-keep-mine="${texts.keepMine}" data-keep-theirs="${texts.keepTheirs}"${
        which === "new"
          ? ` data-account="${account}" data-new-kept="${texts.newKept}" data-use-it="${texts.useIt}"
      data-discard-it="${texts.discardIt}"`
          : ""
      }`;
}

/**
 * Renders the pad as the server does: a post's, at version 3, or a new
 * post's, with its draft key and no version, its text text.
 */
export function render(which: "post" | "new" = "post", text = "Old text."): void {
  const hidden =
    which === "post"
      ? `<input type="hidden" name="version" value="3">`
      : `<input type="hidden" name="draft" value="${draft}">`;
  document.documentElement.lang = "en";
  document.body.innerHTML = `
    <h1>Edit</h1>
    <p role="status" data-pad-status>${which === "post" ? "Saved 1 December 2026, 10:00 UTC" : ""}</p>
    <p aria-live="polite" data-pad-note></p>
    <p aria-live="assertive" data-pad-problem></p>
    <section hidden data-pad-conflict></section>
    <section hidden data-pad-kept></section>
    <form method="post" action="${which === "post" ? `/posts/${post}` : `/blogs/${blog}/write`}" ${data(which)}>
      ${hidden}
      <input type="hidden" name="editor" value="">
      <input type="hidden" name="wrote" value="pad">
      <input id="post-title" name="post-title" type="text" value="">
      <textarea id="text" name="text">${text}</textarea>
      <p hidden aria-live="polite" data-word-count></p>
      <input id="lang" name="lang" type="text" value="en">
      <button type="submit" name="do" value="save">Save</button>
    </form>`;
}

export function element(selector: string): HTMLElement {
  const found = document.querySelector<HTMLElement>(selector);
  if (found === null) {
    throw new Error(`the fixture has no ${selector}`);
  }
  return found;
}

/** The form's field named name: an input or the text box. */
export function field(name: string): HTMLInputElement | HTMLTextAreaElement {
  const found = document.querySelector(`[name="${name}"]`);
  if (found instanceof HTMLInputElement || found instanceof HTMLTextAreaElement) {
    return found;
  }
  throw new Error(`the fixture has no field ${name}`);
}

/** The element of the panel of two versions whose id is id: a box. */
export function box(id: string): HTMLTextAreaElement {
  const found = document.querySelector(`#${id}`);
  if (found instanceof HTMLTextAreaElement) {
    return found;
  }
  throw new Error(`the panel has no box ${id}`);
}

export const status = (): string => element("[data-pad-status]").textContent;
export const note = (): string => element("[data-pad-note]").textContent;
export const problem = (): string => element("[data-pad-problem]").textContent;
export const panel = (): HTMLElement => element("[data-pad-conflict]");
export const version = (): string => field("version").value;
export const wordCount = (): HTMLElement => element("[data-word-count]");

/** The writer types text into the text box. */
export function type(text: string): void {
  const textBox = field("text");
  textBox.value = text;
  textBox.dispatchEvent(new Event("input", { bubbles: true }));
}

/** One request the pad sent: where, its fields, and its timeout in ms. */
export interface Sent {
  readonly url: string;
  readonly fields: Readonly<Record<string, string>>;
  readonly timeout: number;
}

/** How the fake server answers a request. */
export type Answer = (sent: Sent) => Promise<Response>;

export function json(code: number, body: unknown): Promise<Response> {
  return Promise.resolve(
    new Response(JSON.stringify(body), {
      status: code,
      headers: { "Content-Type": "application/json" },
    }),
  );
}

/** A server that saves each request, counting the version up from 3. */
export function saving(): Answer {
  let n = 3;
  return () => {
    n += 1;
    return json(200, { version: n, saved: `1 December 2026, 10:0${String(n)} UTC`, post });
  };
}

/** A server that answers as then does, but only once released. */
export function gated(then: Answer): { readonly answer: Answer; readonly release: () => void } {
  const waiting: (() => void)[] = [];
  return {
    answer: (sent) =>
      new Promise((resolve) => {
        waiting.push(() => {
          resolve(then(sent));
        });
      }),
    release: () => {
      for (const go of waiting.splice(0)) {
        go();
      }
    },
  };
}

/** A network that fails, as fetch does offline. */
export const unreachable: Answer = () => Promise.reject(new TypeError("Failed to fetch"));

/**
 * A server that never answers: the request ends only when its timeout
 * passes, as fetch with AbortSignal.timeout ends.
 */
export const stalled: Answer = (sent) =>
  new Promise((_resolve, reject) => {
    setTimeout(() => {
      reject(new DOMException("The operation timed out.", "TimeoutError"));
    }, sent.timeout);
  });

/** The fake browser, whose parts the tests look at and drive. */
export class Fake {
  readonly sent: Sent[] = [];
  readonly store = new Map<string, string>();
  readonly urls: string[] = [];
  readonly messages: PadMessage[] = [];
  online = true;
  answer: Answer = saving();
  lockHeld = false;
  private readonly onOnline: (() => void)[] = [];
  private readonly hearers: ((message: unknown) => void)[] = [];
  private readonly waitingForLock: ((granted: boolean) => Promise<void>)[] = [];

  /** The browser comes back online. */
  goOnline(): void {
    this.online = true;
    for (const listener of this.onOnline) {
      listener();
    }
  }

  /** The other tab lets the lock go, and the next one waiting gets it. */
  releaseLock(): void {
    const next = this.waitingForLock.shift();
    this.lockHeld = next !== undefined;
    if (next !== undefined) {
      void next(true);
    }
  }

  /** Another tab says message. */
  hear(message: unknown): void {
    for (const on of this.hearers) {
      on(message);
    }
  }

  // How many tabs' browsers this fixture has given: each has its own ID.
  private tabs = 0;

  private readonly requestLock: RequestLock = (_name, options, held) => {
    if (!this.lockHeld) {
      this.lockHeld = true;
      return held(true);
    }
    if (options.ifAvailable === true) {
      return held(false);
    }
    this.waitingForLock.push(held);
    return Promise.resolve();
  };

  private storage(): Store {
    return {
      get: (key) => this.store.get(key) ?? null,
      set: (key, value) => {
        this.store.set(key, value);
      },
      remove: (key) => {
        this.store.delete(key);
      },
    };
  }

  private channel(): Channel {
    return {
      send: (message) => {
        this.messages.push(message);
      },
      listen: (on) => {
        this.hearers.push(on);
      },
    };
  }

  // The body is a form, URL-encoded, as the server reads one.
  private posted(url: string, body: string, timeout: number): Promise<Response> {
    expect(body).toBeTypeOf("string");
    const fields: Record<string, string> = {};
    for (const [name, value] of new URLSearchParams(body)) {
      fields[name] = value;
    }
    const sent = { url, fields, timeout };
    this.sent.push(sent);
    return this.answer(sent);
  }

  get browser(): PadBrowser {
    return {
      post: (url, body, timeout) => this.posted(url, body, timeout),
      store: this.storage(),
      tab: `tab-${String(++this.tabs)}`,
      online: () => this.online,
      onOnline: (listener) => {
        this.onOnline.push(listener);
      },
      replaceURL: (path) => {
        this.urls.push(path);
      },
      requestLock: this.requestLock,
      channel: this.channel(),
    };
  }
}
