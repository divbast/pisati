// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { Plugin, TextSelection, type EditorState, type Transaction } from "@tiptap/pm/state";
import { addRow } from "./panels.ts";

interface TableView {
  readonly state: EditorState;
  readonly dispatch: (tr: Transaction) => void;
}

// Leave ordinary cell navigation to the table keymap. At the end,
// build the same row as the panel and enter its first cell.
function nextRow(view: TableView) {
  const { $from } = view.state.selection;
  if (
    !["tableCell", "tableHeader"].includes($from.parent.type.name) ||
    $from.index(-1) + 1 !== $from.node(-1).childCount ||
    $from.index(-2) + 1 !== $from.node(-2).childCount
  )
    return false;
  const tr = addRow(view.state);
  view.dispatch(
    tr.setSelection(TextSelection.near(tr.doc.resolve($from.after(-1)))).scrollIntoView(),
  );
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
