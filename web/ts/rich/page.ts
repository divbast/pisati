// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import type { Node as PMNode } from "@tiptap/pm/model";
import type { RichBrowser } from "./browser.ts";
import { markdown, open, type Opened } from "./open.ts";
import { readBack } from "./readback.ts";
import { docVersion } from "./shape.ts";

export interface MountParts {
  readonly area: HTMLElement;
  readonly form: HTMLFormElement;
  readonly browser: RichBrowser;
  readonly endpoint: () => string;
}

export interface Mount {
  /** Starts a new undo history with this document. */
  setDoc(doc: PMNode, maths: boolean): void;
  onChange(run: (doc: PMNode) => void): void;
  focus(): void;
  destroy(): void;
}

/** Leave the pad in charge until the current text has checked and mounted. */
export function enhanceRich(
  doc: Document,
  browser: RichBrowser,
  mountOn: (parts: MountParts) => Mount,
): void {
  const form = doc.querySelector<HTMLFormElement>("form[data-pad][data-rich]");
  if (!form) return;
  const area = form.querySelector<HTMLElement>("[data-rich-area]");
  const note = form.querySelector<HTMLElement>("[data-rich-note]");
  const hint = form.querySelector<HTMLElement>("[data-rich-hint]");
  if (!area || !note || !hint) return;
  const { richEndpoint = "", richVersion, richFailed, richLabel = "" } = form.dataset;
  if (!richEndpoint || richVersion !== String(docVersion) || !richLabel) {
    note.textContent = richFailed ?? "";
    return;
  }

  const setting = (selector: string) =>
    form.querySelector<HTMLInputElement | HTMLSelectElement>(selector)?.value ?? "";
  const endpoint = () => richEndpoint.replace("{blog}", encodeURIComponent(setting("[name=blog]")));

  const language = () => {
    area.lang = setting("[name=lang]");
    area.dir = setting("[name=dir]:checked");
  };
  area.setAttribute("aria-label", richLabel);
  area.setAttribute("aria-describedby", hint.id);
  // Only the textarea's input event should reach the pad's autosave listener.
  area.addEventListener("input", (event: Pick<Event, "stopPropagation">) => {
    event.stopPropagation();
  });

  const parts = { area, form, browser, endpoint };
  const reopen = connect(parts, mountOn, note, hint, language);
  if (!reopen) return;
  for (const field of form.querySelectorAll("[name=font],[name=blog]")) {
    field.addEventListener("change", reopen);
  }
  form.querySelector("[name=lang]")?.addEventListener("input", language);
  for (const field of form.querySelectorAll("[name=dir]"))
    field.addEventListener("change", language);
  reopen();
}

function connect(
  parts: MountParts,
  mountOn: (parts: MountParts) => Mount,
  note: HTMLElement,
  hint: HTMLElement,
  language: () => void,
) {
  const { area, form } = parts;
  const box = form.querySelector<HTMLTextAreaElement>("#text");
  const wrote = form.querySelector<HTMLInputElement>("[name=wrote]");
  const toolbar = form.querySelector<HTMLElement>("[data-rich-toolbar]");
  if (!box || !wrote || !toolbar) return null;
  // The original textarea may differ from the checked Markdown until the first edit.
  let expected = box.value;
  const show = (rich: boolean) => {
    if (rich) expected = box.value;
    area.hidden = !rich;
    toolbar.hidden = !rich;
    hint.hidden = !rich;
    box.hidden = rich;
    // "Markdown works here." is about the text box, not the rich editor.
    form.querySelector("#text-hint")?.toggleAttribute("hidden", rich);
  };

  const reconcile = () => {
    if (box.hidden === true && box.value !== expected) {
      void load.start();
      return false;
    }
    return true;
  };
  const load = loader(parts, mountOn, {
    reconcile,
    note,
    language,
    show,
    focused: () => form.ownerDocument.activeElement === box,
    text: () => box.value,
    write(next) {
      box.value = next;
      expected = box.value;
      wrote.value = "rich";
      box.dispatchEvent(new Event("input", { bubbles: true }));
    },
  });
  watchHistory(parts, reconcile);
  return bindPad(form, box, load, () => {
    wrote.value = "pad";
  });
}

// Browsers may restore form values after both navigation events, silently.
function watchHistory({ form, browser }: MountParts, reconcile: () => boolean) {
  const queue = () => {
    browser.later(0, () => {
      if (form.isConnected) reconcile();
    });
  };
  const win = form.ownerDocument.defaultView;
  win?.addEventListener("pageshow", queue);
  win?.addEventListener("popstate", queue);
}

function bindPad(
  form: HTMLFormElement,
  box: HTMLElement,
  load: { readonly start: () => Promise<void>; readonly cancel: () => void },
  plain: () => void,
) {
  // A refused save can already contain rich Markdown. Only a replacement
  // or a plain edit gives the text a new source.
  box.addEventListener("input", () => {
    if (box.hidden === false) {
      plain();
      load.cancel();
    }
  });

  const start = () => {
    void load.start();
  };
  // The pad restores the writer marker with the text before announcing it.
  form.addEventListener("pisati-pad-filled", start);
  return start;
}

interface Controls {
  readonly reconcile: () => boolean;
  readonly show: (rich: boolean) => void;
  readonly language: () => void;
  readonly note: HTMLElement;
  readonly focused: () => boolean;
  readonly text: () => string;
  readonly write: (next: string) => void;
}

function loader(parts: MountParts, mountOn: (parts: MountParts) => Mount, controls: Controls) {
  const { form, browser, endpoint } = parts;
  const { richCodeFont, richFailed, richDifferent, richTyped } = form.dataset;
  const { show, note } = controls;
  const font = () => form.querySelector<HTMLInputElement>("[name=font]:checked")?.value ?? "";
  let generation = 0;
  // The opening still waiting for the blog's answers, by its generation.
  let opening = 0;
  let mount: Mount | undefined;
  const cancel = () => {
    // The pad stays for this visit. Without a word, the writer who chose
    // the rich editor would not know why, or that a reload brings it.
    if (opening === generation) note.textContent = richTyped ?? "";
    generation += 1;
  };
  const start = async () => {
    const current = ++generation;
    show(false);
    mount?.destroy();
    mount = undefined;
    note.textContent = "";
    const face = font();
    if (face === "code") {
      note.textContent = richCodeFont ?? "";
      return;
    }
    const text = controls.text();
    const url = endpoint();
    opening = current;
    const result = await open(browser, url, text, face);
    if (generation !== current) return;
    opening = 0;
    // A browser can restore the form with no event. Open what it holds now.
    if (controls.text() !== text || font() !== face || endpoint() !== url) {
      void start();
      return;
    }
    if (result.kind !== "opened") {
      note.textContent = (result.kind === "different" ? richDifferent : richFailed) ?? "";
      return;
    }
    const source = { url, font: face, live: () => generation === current };
    mount = place(parts, mountOn, result, source, controls) ?? undefined;
    if (mount) return;
    generation += 1;
    show(false);
    note.textContent = richFailed ?? "";
  };
  return { start, cancel };
}

function place(
  parts: MountParts,
  mountOn: (parts: MountParts) => Mount,
  result: Extract<Opened, { kind: "opened" }>,
  source: Source,
  controls: Controls,
) {
  let mount: Mount | null = null;
  try {
    controls.language();
    parts.area.className = "font-" + source.font;
    mount = mountOn(parts);
    mount.setDoc(result.doc, result.maths);
    mount.onChange(changes(parts, result, source, controls));
    const focused = controls.focused();
    controls.show(true);
    if (focused) mount.focus();
    return mount;
  } catch (error) {
    console.error(error);
    mount?.destroy();
    return null;
  }
}

interface Source {
  readonly url: string;
  readonly font: string;
  /** Whether the editor still shows the document opened from here. */
  readonly live: () => boolean;
}

function reading({ form, browser }: MountParts, { url, font, live }: Source, maths: boolean) {
  const note = form.querySelector("[data-rich-note]");
  const notice = form.dataset["richReadBack"] ?? "";
  const send = (text: string) => browser.post(url + "document", { text, font });
  return readBack(browser, send, maths, (differs) => {
    // A reading that agrees takes back only its own notice, and none
    // replaces the notice that the editor has stopped saving.
    const stopped = note?.textContent === form.dataset["richStopped"];
    if (note && live() && !stopped && (differs || note.textContent === notice))
      note.textContent = differs ? notice : "";
  });
}

function changes(
  parts: MountParts,
  result: Extract<Opened, { kind: "opened" }>,
  source: Source,
  controls: Controls,
) {
  const check = reading(parts, source, result.maths);
  const stopped = parts.form.dataset["richStopped"] ?? "";
  let last = result.written;
  return (node: PMNode) => {
    if (!source.live() || !controls.reconcile()) return;
    try {
      const next = markdown(node, result.maths);
      // The text is written again, so the box follows the screen.
      if (controls.note.textContent === stopped) controls.note.textContent = "";
      if (next === last) return;
      last = next;
      controls.write(next);
      check(next, node);
    } catch (error) {
      // The text box no longer follows the screen, and Save sends the box.
      console.error(error);
      controls.note.textContent = stopped;
    }
  };
}
