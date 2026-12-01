// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The pad as the writer types. The pad is a plain form that saves when a
// button is pressed; with this script it also saves on its own: 2 s after
// the writer stops typing, and at most 20 s apart while typing goes on,
// one request at a time, to the form's data-autosave address, which
// answers in JSON. A new post is saved under its pad's draft key until the
// first answer names it; then the pad moves to the post's own address.
//
// A save that cannot go keeps the text in the browser (padcopy.ts), and
// goes again when the browser is back online, and every 30 s while the
// copy waits. A save based on an older version shows both texts, and the
// writer chooses (padconflict.ts). Other tabs of the post are warned of
// (padtabs.ts); the words are counted as the writer types (padwords.ts).
// Every word it shows is the page's own, in data- attributes, from the
// server's catalogue. Nothing here runs inline or evaluates a string.

import { bodyOf, isRefusal, isSaved, type Saved } from "./padanswer.ts";
import type { PadBrowser } from "./padbrowser.ts";
import { hideConflict, isTheirs, showConflict, type Choice, type Theirs } from "./padconflict.ts";
import { confirmed, copyKey, keep, kept, moveCopy, sameText, type Copy } from "./padcopy.ts";
import { copyOf, field, formBody, holdSubmits, setValue, setVersion, value } from "./padform.ts";
import { holdLock, newerThan, notes, type Note } from "./padtabs.ts";
import { Repeat } from "./padrepeat.ts";
import { SaveTimer } from "./padtimer.ts";
import { WordCount } from "./padwords.ts";

/** How long after the last key a save goes. */
export const autosaveDelay = 2000;
/** The longest a save waits while typing goes on. */
export const autosaveCap = 20_000;
/** How often a copy kept in the browser goes again. */
export const resendEvery = 30_000;

/** The event the form gets each time a save has ended. */
const settled = "pisati-pad-settled";

/** Enhances the pad's form in doc, as this module says, when it has one. */
export function enhancePad(doc: Document, browser: PadBrowser): void {
  const form = doc.querySelector<HTMLFormElement>("form[data-pad]");
  if (form !== null) {
    new Pad(doc, form, browser).start();
  }
}

/** The pad of one page. */
class Pad {
  private readonly doc: Document;
  private readonly form: HTMLFormElement;
  private readonly browser: PadBrowser;
  private readonly draft: string;
  private readonly words: WordCount | undefined;
  private readonly note: Note;
  private readonly timer: SaveTimer;
  // The post's public ID, "" until a new post's first save names it.
  private post: string;
  // The copy this tab keeps in the browser, until a save of it is
  // confirmed: another tab of the post may keep one under the same key,
  // which this tab never sends or replaces.
  private held: Copy | undefined;
  private inFlight = false;
  private queued = false;
  // Set while the writer chooses between two versions, when no save goes.
  private choosing = false;
  private readonly resend: Repeat;

  constructor(doc: Document, form: HTMLFormElement, browser: PadBrowser) {
    this.doc = doc;
    this.form = form;
    this.browser = browser;
    this.post = form.dataset["post"] ?? "";
    this.draft = value(form, "draft");
    this.note = notes((words) => {
      this.say("[data-pad-note]", words);
    });
    const save = (): void => {
      this.save();
    };
    this.timer = new SaveTimer(save, autosaveDelay, autosaveCap);
    this.resend = new Repeat(save, resendEvery);
    const shown = doc.querySelector<HTMLElement>("[data-word-count]");
    this.words = shown === null ? undefined : new WordCount(shown, form, doc.documentElement.lang);
  }

  start(): void {
    this.form.addEventListener("input", () => {
      this.count();
      this.timer.key();
    });
    this.form.addEventListener("submit", () => {
      this.timer.clear();
    });
    holdSubmits(this.form, () => this.inFlight, settled);
    this.browser.onOnline(() => {
      if (this.held !== undefined) {
        this.save();
      }
    });
    this.browser.channel.listen((message) => {
      if (newerThan(message, this.post, Number(value(this.form, "version")))) {
        this.note(this.phrase("newerElsewhere"), true);
      }
    });
    this.count();
    this.lock();
    this.restore();
  }

  /** The words of the form's data- attribute name, "" for none. */
  private phrase(name: string): string {
    return this.form.dataset[name] ?? "";
  }

  private say(selector: string, words: string): void {
    const found = this.doc.querySelector(selector);
    if (found !== null) {
      found.textContent = words;
    }
  }

  private status(words: string): void {
    this.say("[data-pad-status]", words);
  }

  private count(): void {
    this.words?.update(value(this.form, "text"), value(this.form, "lang"));
  }

  private lock(): void {
    if (this.post !== "") {
      holdLock(this.browser.requestLock, this.post, this.note, this.phrase("otherTab"));
    }
  }

  private key(): string {
    return copyKey(this.post, this.draft);
  }

  /** Keeps sent in the browser as this tab's copy. */
  private hold(sent: Copy): void {
    keep(this.browser.store, this.key(), sent);
    this.held = sent;
  }

  /** Saves the form as it stands, as this module says. */
  private save(): void {
    if (this.choosing) {
      return;
    }
    if (this.inFlight) {
      this.queued = true;
      return;
    }
    this.timer.clear();
    const body = formBody(this.form);
    const sent = copyOf(this.form);
    if (!this.browser.online()) {
      this.wait(sent, this.phrase("keptOffline"));
      return;
    }
    // A copy that waits is the newest text not yet saved: this one.
    if (this.held !== undefined) {
      this.hold(sent);
    }
    this.inFlight = true;
    this.status(this.phrase("saving"));
    void this.send(body, sent).finally(() => {
      this.inFlight = false;
      if (this.queued) {
        this.queued = false;
        this.save();
      }
      this.form.dispatchEvent(new Event(settled));
    });
  }

  /** Keeps sent until a save of it is confirmed, sending it again later. */
  private wait(sent: Copy, status: string): void {
    this.hold(sent);
    this.status(status);
    this.resend.start();
  }

  private async send(body: string, sent: Copy): Promise<void> {
    let response: Response;
    try {
      response = await this.browser.post(this.form.dataset["autosave"] ?? "", body);
    } catch {
      this.wait(sent, this.phrase("keptOffline"));
      return;
    }
    const answer = await bodyOf(response);
    if (response.status === 200 && isSaved(answer)) {
      this.saved(answer, sent);
    } else if (response.status === 409 && isTheirs(answer)) {
      this.hold(sent);
      this.status("");
      this.conflict(answer, sent);
    } else if (response.status >= 400 && response.status < 500 && isRefusal(answer)) {
      this.hold(sent);
      this.status("");
      this.say("[data-pad-problem]", answer.problem);
    } else {
      // Any other answer, the sign-in page's redirect or the server
      // failing among them, saved nothing: the copy waits, and goes again.
      this.wait(sent, "");
    }
  }

  private saved(answer: Saved, sent: Copy): void {
    if (this.post === "") {
      this.moveTo(answer.post);
    }
    setVersion(this.doc, this.form, String(answer.version));
    this.status(this.phrase("savedAt").replace("{date}", answer.saved));
    this.say("[data-pad-problem]", "");
    this.note(this.phrase("newerElsewhere"), false);
    if (this.held !== undefined && sameText(this.held, sent)) {
      confirmed(this.browser.store, this.key(), sent);
      this.held = undefined;
      this.resend.stop();
    }
    this.browser.channel.send({ post: this.post, version: answer.version });
  }

  /** Moves a new post's pad to the post's own address, as if loaded there. */
  private moveTo(post: string): void {
    const before = this.key();
    this.post = post;
    this.form.dataset["post"] = post;
    this.form.dataset["autosave"] = `/posts/${post}/autosave`;
    this.form.action = `/posts/${post}`;
    field(this.form, "draft")?.remove();
    moveCopy(this.browser.store, before, this.key());
    this.browser.replaceURL(`/posts/${post}/edit`);
    this.lock();
  }

  /** Sends a copy an earlier visit kept and never saw saved, on its version. */
  private restore(): void {
    const copy = kept(this.browser.store, this.key());
    if (copy === undefined || sameText(copy, copyOf(this.form))) {
      this.browser.store.remove(this.key());
      return;
    }
    this.held = copy;
    setValue(this.form, "post-title", copy.title);
    setValue(this.form, "text", copy.text);
    if (copy.version !== "") {
      setVersion(this.doc, this.form, copy.version);
    }
    this.count();
    this.save();
  }

  private conflict(theirs: Theirs, mine: Copy): void {
    const panel = this.doc.querySelector<HTMLElement>("[data-pad-conflict]");
    if (panel === null) {
      return;
    }
    this.choosing = true;
    this.timer.clear();
    showConflict(
      this.doc,
      panel,
      (name) => this.phrase(name),
      theirs,
      mine.text,
      (choice) => {
        hideConflict(panel);
        this.choose(theirs, choice);
      },
    );
  }

  /**
   * Keeps the writer's choice: theirs puts the server's text in the pad
   * and drops the copy; mine sends the pad's text on theirs's version.
   */
  private choose(theirs: Theirs, choice: Choice): void {
    this.choosing = false;
    setVersion(this.doc, this.form, String(theirs.version));
    if (choice === "theirs") {
      setValue(this.form, "post-title", theirs.title);
      setValue(this.form, "text", theirs.text);
      if (this.held !== undefined) {
        confirmed(this.browser.store, this.key(), this.held);
        this.held = undefined;
      }
      this.status(this.phrase("savedAt").replace("{date}", theirs.saved));
      this.count();
    }
    field(this.form, "text")?.focus();
    if (choice === "mine") {
      this.save();
    }
  }
}
