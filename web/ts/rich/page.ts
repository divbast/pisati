// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import type { Node as PMNode } from "@tiptap/pm/model";
import type { RichBrowser } from "./browser.ts";
import { markdown, open, type Opened } from "./open.ts";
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
  const show = (rich: boolean) => {
    area.hidden = !rich;
    toolbar.hidden = !rich;
    hint.hidden = !rich;
    box.hidden = rich;
  };

  const load = loader(parts, mountOn, {
    note,
    language,
    show,
    focused: () => form.ownerDocument.activeElement === box,
    text: () => box.value,
    write(next) {
      box.value = next;
      wrote.value = "rich";
      box.dispatchEvent(new Event("input", { bubbles: true }));
    },
  });
  // A refused save can already contain rich Markdown. Only a replacement
  // or a plain edit gives the text a new source.
  box.addEventListener("input", () => {
    if (box.hidden === false) {
      wrote.value = "pad";
      load.cancel();
    }
  });
  const start = () => {
    void load.start();
  };
  form.addEventListener("pisati-pad-filled", () => {
    wrote.value = "pad";
    start();
  });
  return start;
}

interface Controls {
  readonly show: (rich: boolean) => void;
  readonly language: () => void;
  readonly note: HTMLElement;
  readonly focused: () => boolean;
  readonly text: () => string;
  readonly write: (next: string) => void;
}

function loader(parts: MountParts, mountOn: (parts: MountParts) => Mount, controls: Controls) {
  const { area, form, browser, endpoint } = parts;
  const { richCodeFont, richFailed, richDifferent } = form.dataset;
  const { show, language, note } = controls;
  const font = () => form.querySelector<HTMLInputElement>("[name=font]:checked")?.value ?? "";
  let generation = 0;
  let mount: Mount | undefined;
  const cancel = () => {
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
    const result = await open(browser, url, text, face);
    if (generation !== current || controls.text() !== text || font() !== face || endpoint() !== url)
      return;
    if (result.kind !== "opened") {
      note.textContent = (result.kind === "different" ? richDifferent : richFailed) ?? "";
      return;
    }
    try {
      language();
      area.className = "font-" + face;
      mount = mountOn(parts);
      mount.setDoc(result.doc, result.maths);
      mount.onChange(changes(result, () => generation === current, controls.write));
      const focused = controls.focused();
      show(true);
      if (focused) mount.focus();
    } catch {
      cancel();
      show(false);
      note.textContent = richFailed ?? "";
      mount?.destroy();
      mount = undefined;
    }
  };

  return { start, cancel };
}

function changes(
  result: Extract<Opened, { kind: "opened" }>,
  current: () => boolean,
  send: (next: string) => void,
) {
  let last = result.written;
  return (node: PMNode) => {
    if (!current()) return;
    const next = markdown(node, result.maths);
    if (next !== last) {
      last = next;
      send(next);
    }
  };
}
