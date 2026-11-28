// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// WCAG 2.2's success criterion 3.3.1, Error Identification, checked on a
// form's answer as a screen reader meets it: the field at fault is marked
// invalid, and the text that says what is wrong sits beside it and is the
// field's description. axe-core cannot tell which field a page's error is
// about, so each form's error state is checked here, by the spec that
// reaches it.

import type { Locator } from "@playwright/test";

import { expect } from "./fixtures.ts";

/**
 * Fails unless each of fields is marked as at fault, as SC 3.3.1 asks:
 * aria-invalid="true", and described by the alert that says text, which
 * is beside it: in the same element as the field and its label, or, for
 * an error about more than one field, such as a username and password
 * that do not match, in the form that holds them all, before the first.
 */
export async function expectAtFault(fields: readonly Locator[], text: string): Promise<void> {
  const [first] = fields;
  if (first === undefined) {
    throw new Error("expectAtFault was given no field");
  }
  const beside =
    fields.length === 1 ? first.locator("xpath=..") : first.locator("xpath=ancestor::form[1]");
  const alert = beside.getByRole("alert");
  await expect(alert).toHaveCount(1);
  await expect(alert).toHaveText(text);
  await expect(alert).toBeVisible();
  const id = (await alert.getAttribute("id")) ?? "";
  expect(id, "the alert's id").not.toBe("");
  if (fields.length > 1) {
    const firstID = (await first.getAttribute("id")) ?? "";
    const before = await alert.evaluate((error, fieldID: string) => {
      const field = document.querySelector(`#${fieldID}`);
      return (
        field !== null && error.compareDocumentPosition(field) === Node.DOCUMENT_POSITION_FOLLOWING
      );
    }, firstID);
    expect(before, "the alert comes before the first field").toBe(true);
  }
  await Promise.all(
    fields.map(async (field) => {
      await expect(field).toHaveAttribute("aria-invalid", "true");
      const described = (await field.getAttribute("aria-describedby")) ?? "";
      expect(described.split(/\s+/u), "the field's aria-describedby").toContain(id);
      await expect(field).toHaveAccessibleDescription(new RegExp(escaped(text), "u"));
    }),
  );
}

/** Fails unless none of fields is marked as at fault. */
export async function expectNotAtFault(fields: readonly Locator[]): Promise<void> {
  await Promise.all(
    fields.map(async (field) => {
      await expect(field).not.toHaveAttribute("aria-invalid");
    }),
  );
}

/** text, with each character a regular expression gives meaning to escaped. */
function escaped(text: string): string {
  return text.replaceAll(/[$()*+.?[\\\]^{|}]/gu, String.raw`\$&`);
}
