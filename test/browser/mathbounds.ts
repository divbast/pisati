// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// How preview.spec.ts measures where maths paints: whether an expression
// paints anything outside its box, from shots of the page with the maths
// shown and hidden; and how far its baseline sits from the text's.

import type { Locator, Page } from "@playwright/test";

import { shooting, shot } from "./cspwatch.ts";

/** Which side of a box a strip of the page is looked at on. */
export type Side = "above" | "below" | "right";

/** Sets box's clip as maths.css gives it, or, when clipped is false, takes it away. */
async function clip(box: Locator, clipped: boolean): Promise<void> {
  await box.evaluate((element: HTMLElement, on: boolean) => {
    element.style.overflow = on ? "" : "visible";
    element.style.contain = on ? "" : "none";
    element.style.clipPath = on ? "" : "none";
  }, clipped);
}

/**
 * Shows box's maths, or hides it, its place kept: made transparent, as
 * WebKit still paints MathML whose box is visibility: hidden.
 */
async function show(box: Locator, shown: boolean): Promise<void> {
  await box.evaluate((element: HTMLElement, on: boolean) => {
    element.style.opacity = on ? "" : "0";
  }, shown);
}

/** A rectangle of the viewport, in CSS pixels. */
interface Strip {
  readonly x: number;
  readonly y: number;
  readonly width: number;
  readonly height: number;
}

/**
 * Whether the pixels of strip differ between two shots of the whole
 * viewport, each a PNG in base64, read by the page's own image decoder.
 * Whole shots, not shots of the strip alone: WebKit draws a shot of part
 * of the page anew, and leaves out maths that spills past its box there.
 */
function differ(page: Page, shots: readonly [string, string], strip: Strip): Promise<boolean> {
  return page.evaluate(
    async ({ pngs, area }: Readonly<{ pngs: readonly [string, string]; area: Strip }>) => {
      const pixels = async (png: string): Promise<Uint8ClampedArray> => {
        const bytes = Uint8Array.from(atob(png), (c) => c.codePointAt(0) ?? 0);
        const bitmap = await createImageBitmap(new Blob([bytes], { type: "image/png" }));
        const scale = bitmap.width / innerWidth;
        const canvas = new OffscreenCanvas(bitmap.width, bitmap.height);
        const context = canvas.getContext("2d");
        if (context === null) {
          throw new Error("no 2D canvas to read a shot with");
        }
        context.drawImage(bitmap, 0, 0);
        const [x, y, w, h] = [area.x, area.y, area.width, area.height].map((n) =>
          Math.round(n * scale),
        );
        return context.getImageData(x ?? 0, y ?? 0, w ?? 1, h ?? 1).data;
      };
      const [a, b] = await Promise.all([pixels(pngs[0]), pixels(pngs[1])]);
      return a.some((value, i) => value !== b[i]);
    },
    { pngs: shots, area: strip },
  );
}

/**
 * Whether box's maths paints anything in the strip of the page on its
 * side, 10 px out, past its clip margin, and 50 px deep, 200 px wide on
 * its right: the strip, in shots with the maths shown and with it hidden,
 * differs. Its clip is taken away first when clipped is false, as a check
 * that the maths would reach the strip.
 */
export async function paintsOutside(
  page: Page,
  box: Locator,
  side: Side,
  clipped: boolean,
): Promise<boolean> {
  await box.scrollIntoViewIfNeeded();
  const r = await box.boundingBox();
  if (r === null) {
    throw new Error("the maths has no box");
  }
  const strips = {
    above: { x: r.x, y: r.y - 60, width: r.width, height: 50 },
    below: { x: r.x, y: r.y + r.height + 10, width: r.width, height: 50 },
    right: { x: r.x + r.width + 10, y: r.y, width: 200, height: r.height },
  };
  await clip(box, clipped);
  await shooting(page);
  try {
    const shown = (await page.screenshot()).toString("base64");
    await show(box, false);
    const hidden = (await page.screenshot()).toString("base64");
    return await differ(page, [shown, hidden], strips[side]);
  } finally {
    await shot(page);
    await show(box, true);
    await clip(box, true);
  }
}

/**
 * The distance, in px, between the baseline of the inline maths in box
 * and that of the text around it, box raised by raise: the maths' by a
 * 1 px mspace with no depth put beside its expression, whose bottom
 * sits on the maths' baseline, the text's by an empty
 * inline-block put before the box, whose bottom sits on the baseline.
 */
export function baselineGap(box: Locator, raise: string): Promise<number> {
  return box.evaluate((element: HTMLElement, by: string) => {
    const ns = "http://www.w3.org/1998/Math/MathML";
    element.style.verticalAlign = by;
    const probe = document.createElement("span");
    probe.style.display = "inline-block";
    element.before(probe);
    const semantics = element.querySelector("semantics");
    const expression = semantics?.firstElementChild;
    if (semantics === null || expression === null || expression === undefined) {
      throw new Error("the maths has no expression");
    }
    const row = document.createElementNS(ns, "mrow");
    const mark = document.createElementNS(ns, "mspace");
    mark.setAttribute("width", "1px");
    mark.setAttribute("height", "1px");
    mark.setAttribute("depth", "0");
    expression.replaceWith(row);
    row.append(expression, mark);
    const gap = Math.abs(
      mark.getBoundingClientRect().bottom - probe.getBoundingClientRect().bottom,
    );
    row.replaceWith(expression);
    probe.remove();
    element.style.verticalAlign = "";
    return gap;
  }, raise);
}
