// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { hasFiles, usablePaste } from "./paste.ts";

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
        // A spreadsheet puts a picture of the cells beside their text, and
        // the editor never reads the files. A copied file has no HTML, and
        // a copied picture no plain text.
        const cells =
          data !== null && data.getData("text/plain") !== "" && data.getData("text/html") !== "";
        if (!cells && reject(data, event)) return true;
        if (data && usablePaste(view, data)) return false;
      } catch {
        // The clipboard can be unavailable even when a transfer was supplied.
      }
      event.preventDefault();
      return true;
    },
    drop(
      view: { readonly dragging: unknown },
      event: Pick<Event, "preventDefault"> & { readonly dataTransfer: Transfer },
    ) {
      // The editor moves what was dragged from it itself. Chromium can add
      // the picture's file to an image's drag.
      return view.dragging === null && reject(event.dataTransfer, event);
    },
  };
}
