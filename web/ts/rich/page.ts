// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import type { Node as PMNode } from "@tiptap/pm/model";
import type { RichBrowser } from "./browser.ts";
import { markdown, open, type Opened } from "./open.ts";
import { hasFiles, usablePaste } from "./paste.ts";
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
      const source = { url, font: face, live: () => generation === current };
      mount.onChange(changes(parts, result, source, controls));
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
    // A reading that agrees takes back only its own notice.
    if (note && live() && (differs || note.textContent === notice))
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
  let last = result.written;
  return (node: PMNode) => {
    if (!source.live() || !controls.reconcile()) return;
    const next = markdown(node, result.maths);
    if (next !== last) {
      last = next;
      controls.write(next);
      check(next, node);
    }
  };
}

type Transfer = Parameters<typeof hasFiles>[0];

/** Intercept files before the editor reads any text that came with them. */
export function fileEvents(form: HTMLFormElement) {
  const reject = (data: Transfer, event: Pick<Event, "preventDefault">) => {
    if (!hasFiles(data)) return false;
    event.preventDefault();
    const note = form.querySelector("[data-rich-note]");
    if (note) note.textContent = form.dataset["richFiles"] ?? "";
    return true;
  };
  return {
    paste(
      view: { readonly composing: boolean; readonly dom: HTMLElement },
      event: Pick<Event, "preventDefault"> & {
        readonly clipboardData: (Transfer & Pick<DataTransfer, "getData">) | null;
      },
    ) {
      const data = event.clipboardData;
      try {
        if (reject(data, event)) return true;
        if (data && usablePaste(view, data)) return false;
      } catch {
        // The clipboard can be unavailable even when a transfer was supplied.
      }
      event.preventDefault();
      return true;
    },
    drop(
      _view: unknown,
      event: Pick<Event, "preventDefault"> & { readonly dataTransfer: Transfer },
    ) {
      return reject(event.dataTransfer, event);
    },
  };
}
