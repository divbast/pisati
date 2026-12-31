// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import {
  Plugin,
  Selection,
  TextSelection,
  type EditorState,
  type Transaction,
} from "@tiptap/pm/state";
import { goToNextCell, isInTable } from "@tiptap/pm/tables";
import { addRow } from "./panels.ts";

interface TableView {
  readonly state: EditorState;
  readonly dispatch: (tr: Transaction) => void;
}

// Leave ordinary cell navigation to the table keymap. At the end,
// build the same row as the panel and enter its first cell.
function nextRow(view: TableView) {
  // Stock navigation starts at the later cell of a range, even
  // when the writer dragged backwards from the final cell.
  if (!isInTable(view.state) || goToNextCell(1)(view.state)) return false;
  const { tr, at } = addRow(view.state);
  view.dispatch(tr.setSelection(TextSelection.near(tr.doc.resolve(at))).scrollIntoView());
  return true;
}

// Let the browser handle the next Tab before list and table keymaps
// can claim it. Returning true from handleDOMEvents does not cancel it.
export function keys(form: HTMLFormElement) {
  let escape = false;
  return new Plugin({
    props: {
      handleKeyDown(
        view: TableView,
        event: Pick<KeyboardEvent, "key" | "ctrlKey" | "metaKey" | "altKey" | "shiftKey">,
      ) {
        return (
          event.key === "Tab" &&
          !event.shiftKey &&
          !event.ctrlKey &&
          !event.metaKey &&
          !event.altKey &&
          nextRow(view)
        );
      },
      handleDOMEvents: {
        keydown(
          view: { readonly composing: boolean },
          event: Pick<KeyboardEvent, "key" | "metaKey" | "ctrlKey" | "preventDefault">,
        ) {
          // Shift+Tab sends two keys. The first must not undo the Escape.
          if (["Shift", "Control", "Alt", "Meta"].includes(event.key)) return false;
          const leave = escape && event.key === "Tab";
          escape = event.key === "Escape";
          if (leave) return true;
          if (
            !view.composing &&
            (event.metaKey || event.ctrlKey) &&
            event.key.toLowerCase() === "k"
          ) {
            event.preventDefault();
            form.querySelector<HTMLButtonElement>('[data-rich-do="link"]')?.click();
            return true;
          }
          return false;
        },
        blur() {
          escape = false;
          return false;
        },
      },
    },
  });
}

export function rove(group: HTMLElement, signal: AbortSignal) {
  const buttons = [...group.querySelectorAll<HTMLButtonElement>("button")];
  const enabled = () => buttons.filter((button) => !button.disabled);
  const activate = (target: HTMLButtonElement | undefined) => {
    for (const button of buttons) button.tabIndex = button === target ? 0 : -1;
  };
  group.addEventListener(
    "focusin",
    (event: { readonly target: unknown }) => {
      if (event.target instanceof HTMLButtonElement) activate(event.target);
    },
    { signal },
  );
  group.addEventListener(
    "keydown",
    (event: Pick<KeyboardEvent, "key" | "preventDefault"> & { readonly target: unknown }) => {
      const choices = enabled();
      const index = choices.findIndex((button) => button === event.target);
      let next;
      switch (event.key) {
        case "Home":
          next = 0;
          break;
        case "End":
          next = -1;
          break;
        case "ArrowDown":
        case "ArrowRight":
          next = (index + 1) % choices.length;
          break;
        case "ArrowUp":
        case "ArrowLeft":
          next = index - 1;
          break;
        default:
          return;
      }
      event.preventDefault();
      choices.at(next)?.focus();
    },
    { signal },
  );
  return () => {
    const choices = enabled();
    activate(choices.find((button) => button.tabIndex === 0) ?? choices[0]);
  };
}

/** Give a way back to the text from the fields of the node at pos. It
 * puts the cursor after the node first: with the node still selected,
 * the next letter typed would replace it. */
export function after(
  view: TableView & { readonly focus: () => void },
  pos: () => number | undefined,
) {
  return {
    focus() {
      const at = pos();
      const node = at === undefined ? null : view.state.doc.nodeAt(at);
      if (at !== undefined && node) {
        const next = view.state.doc.resolve(at + node.nodeSize);
        view.dispatch(view.state.tr.setSelection(Selection.near(next, 1)));
      }
      view.focus();
    },
  };
}

// Enter in a one-line field or on a checkbox would send the post's form.
export function exitKey(field: HTMLElement, view: { readonly focus: () => void }) {
  field.addEventListener(
    "keydown",
    (
      event: Pick<KeyboardEvent, "key" | "isComposing" | "preventDefault"> & {
        readonly target: unknown;
      },
    ) => {
      if (
        !event.isComposing &&
        (event.key === "Escape" ||
          (event.key === "Enter" && event.target instanceof HTMLInputElement))
      ) {
        event.preventDefault();
        view.focus();
      }
    },
  );
}

// A final input can fall on either side of compositionend. Use the
// committed field value once, including when no final input follows.
export function onCommittedInput(field: HTMLElement, edit: () => void) {
  let composing = false;
  let pending = false;
  field.addEventListener("compositionstart", () => {
    composing = true;
    pending = false;
  });
  field.addEventListener("compositionend", () => {
    composing = false;
    pending = true;
    queueMicrotask(() => {
      if (pending && field.isConnected) edit();
      pending = false;
    });
  });
  field.addEventListener("input", (event: unknown) => {
    if (composing || (event instanceof InputEvent && event.isComposing)) return;
    pending = false;
    edit();
  });
}
