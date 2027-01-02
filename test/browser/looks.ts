// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// A page as each reader may see it: in the light theme and the dark, on a
// desktop's screen and a phone's, each with axe-core and the platform's
// baseline. The page is reached once and changed where it stands: its
// theme by the theme form, through the theme script, as theme.spec.ts
// checks that form, and its width by the viewport. So a page that answers
// a form is checked as it is, with nothing sent again.

import type { Locator, Page } from "@playwright/test";

import {
  expect,
  expectNoAxeViolations,
  expectScreenshot,
  settle,
  test,
  themeCookie,
} from "./fixtures.ts";

/** The themes a reader can pick whose colours differ. */
export const themes = ["light", "dark"] as const;

type Theme = (typeof themes)[number];

/** A common phone's screen, in CSS pixels, held upright. */
export const phone = { width: 390, height: 844 } as const;

/** One look at a page: its theme, and its width's suffix and size. */
interface Look {
  readonly theme: Theme;
  readonly suffix: "" | "-phone";
  readonly size: Readonly<{ width: number; height: number }>;
}

/**
 * The date and time every date on a page is shown as in its baselines,
 * with the zone each was shown with, as msg.DateTime writes one: UTC
 * after it, or (UTC), as a blog's pages show it.
 */
const shownDate = "26 November 2026, 14:05";

/** A date and time as msg.DateTime writes one. */
const dateTime =
  /\b\d{1,2} (?:January|February|March|April|May|June|July|August|September|October|November|December) \d{4}, \d{2}:\d{2} (?:UTC\b|\(UTC\))/gu;

/** A wait as SignInTryLater words it, whose seconds a slower run counts lower. */
const waitFor = /Try again in \d+ seconds?\./gu;

/**
 * Writes every date and time on page as shownDate, and every wait as
 * one of 2 seconds, so that a baseline holds no clock: the text is
 * Pisati's form either way, and only its numbers change.
 */
async function stillClock(page: Page): Promise<void> {
  await page.evaluate(
    ({
      date,
      dates,
      wait,
      waits,
    }: Readonly<Record<"date" | "dates" | "wait" | "waits", string>>) => {
      const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
      for (let node = walker.nextNode(); node !== null; node = walker.nextNode()) {
        node.textContent = (node.textContent ?? "")
          .replaceAll(new RegExp(dates, "gu"), (shown) =>
            shown.endsWith(")") ? `${date} (UTC)` : `${date} UTC`,
          )
          .replaceAll(new RegExp(waits, "gu"), wait);
      }
    },
    {
      date: shownDate,
      dates: dateTime.source,
      wait: "Try again in 2 seconds.",
      waits: waitFor.source,
    },
  );
}

/**
 * Gives page theme where it stands: the theme form's button for it,
 * submitted as a click would, through the theme script, with no pointer
 * over it and no focus on it. The system's colour scheme stays light, as
 * startLight sets it: a chosen theme fixes the page's color-scheme, so the
 * system's is not seen. It is not changed here either: in Playwright's
 * Firefox, a change of it after axe-core and a full-page screenshot have
 * run on a page crashes that page, now and then.
 */
export async function showTheme(page: Page, theme: Theme): Promise<void> {
  await page.evaluate((chosen: string) => {
    const button = document.querySelector<HTMLButtonElement>(
      `form[data-theme-form] button[name="theme"][value="${chosen}"]`,
    );
    if (button?.form === null || button === null) {
      throw new Error(`the page has no theme button for ${chosen}`);
    }
    button.form.requestSubmit(button);
  }, theme);
  await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
  await expect(page.locator(`form[data-theme-form] button[value="${theme}"]`)).toHaveAttribute(
    "aria-pressed",
    "true",
  );
}

/**
 * How a page is given each theme: "in place", where it stands, as
 * showTheme does, for a page that answers a form, which a reload would
 * send again; or, for a page reached by its address, by the theme cookie
 * and a reload, as the reader's next visit gets it, after which again
 * does to the page what the test did to it, such as filling a field.
 * In Playwright's Firefox, a theme changed in place, once axe-core and a
 * full-page screenshot have run, crashes a page that has a script and a
 * section named by its heading, as the enrolment and security pages have.
 * "attributes" is for a page with no script that answers a form whose
 * answer depends on the clock, which a reload would send again: the page
 * is never loaded again, and the attributes the theme form's answer
 * would give it, the theme on the page and the pressed button, are set
 * on it as they are.
 */
export type Retheme = "in place" | "attributes" | { readonly again: (page: Page) => Promise<void> };

/** A page reached by its address, with nothing to do to it after a reload. */
export const reload: Retheme = { again: async () => {} };

/** Gives page theme as the theme form's answer would, without sending it. */
async function showThemeAttributes(page: Page, theme: Theme): Promise<void> {
  await page.evaluate((chosen: string) => {
    document.documentElement.dataset["theme"] = chosen;
    for (const button of document.querySelectorAll("form[data-theme-form] button[name='theme']")) {
      button.setAttribute("aria-pressed", String(button.getAttribute("value") === chosen));
    }
  }, theme);
  await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
}

/** Gives page theme as retheme says, every date and wait then stilled. */
async function giveTheme(page: Page, theme: Theme, retheme: Retheme): Promise<void> {
  if (retheme === "in place") {
    await showTheme(page, theme);
    return;
  }
  if (retheme === "attributes") {
    await showThemeAttributes(page, theme);
    return;
  }
  // The site's own theme cookie is for every path. One named by the
  // page's address is for the page's folder alone, and which folder that
  // is changed in Playwright 1.66: a second theme cookie then reaches
  // some pages and not others, and a page a browser kept is asked for
  // again, as its cookies are no longer those it was kept with. So there
  // is one, for every path. The one before it is cleared first: WebKit
  // keeps a cookie the site set, which is HttpOnly, over one added here.
  await page.context().clearCookies({ name: themeCookie });
  await page
    .context()
    .addCookies([{ name: themeCookie, value: theme, url: new URL("/", page.url()).href }]);
  await page.reload();
  await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
  await retheme.again(page);
  await stillClock(page);
}

/** What expectEveryLook takes besides the page and its name. */
export interface LookOptions {
  /** The parts of the page that differ on each run, as a new key. */
  readonly masked?: readonly Locator[];
  /** How the page is given each theme; "in place" when not given. */
  readonly retheme?: Retheme;
}

/**
 * Takes each of looks of page, in turn, as name's baselines: its theme,
 * given as options say when it is not the last look's, its width, the
 * pointer in the page's top left corner, over nothing, then axe-core and
 * the screenshot, with options' masked parts hidden.
 */
async function takeLooks(
  page: Page,
  name: string,
  options: LookOptions,
  looks: readonly Look[],
  shown: Theme | "",
): Promise<void> {
  const [look, ...rest] = looks;
  if (look === undefined) {
    return;
  }
  if (look.theme !== shown) {
    await giveTheme(page, look.theme, options.retheme ?? "in place");
  }
  await page.setViewportSize(look.size);
  // Nothing is under the pointer: a click before the look can leave it
  // over a link or button, which Firefox may or may not show hovered
  // after the page loads again.
  await page.mouse.move(0, 0);
  await settle(page);
  await expectNoAxeViolations(page);
  await expectScreenshot(page, `${name}-${look.theme}${look.suffix}.png`, {
    fullPage: true,
    mask: options.masked ?? [],
  });
  await takeLooks(page, name, options, rest, look.theme);
}

/**
 * Fails unless page, as it stands, has no axe-core violation and looks as
 * name's baselines show it, in each theme, at a desktop's width and a
 * phone's: name-light.png, name-light-phone.png, name-dark.png and
 * name-dark-phone.png, each theme given as options' retheme says. Every
 * date and wait on the page is first shown as stillClock says. The page
 * is left in the light theme at a desktop's width. A page given its themes
 * in place is never reloaded; one given them by a reload, and started
 * light, as startLight starts it, is reloaded twice: for the dark theme,
 * and to come back to the light one.
 */
export async function expectEveryLook(
  page: Page,
  name: string,
  options: LookOptions = {},
): Promise<void> {
  const desktop = page.viewportSize();
  if (desktop === null) {
    throw new Error("the page has no viewport");
  }
  await stillClock(page);
  const looks = themes.flatMap((theme) => [
    { theme, suffix: "", size: desktop } as const,
    { theme, suffix: "-phone", size: phone } as const,
  ]);
  const shown = (await page.locator("html").getAttribute("data-theme")) === "light" ? "light" : "";
  await takeLooks(page, name, options, looks, shown);
  await page.setViewportSize(desktop);
  await giveTheme(page, "light", options.retheme ?? "in place");
}

/**
 * Types password into the new password's two fields on page, and waits
 * until its strength line has come to rest on its words, the focus gone
 * from the fields, as a page with a new password typed in looks.
 */
export async function typeNewPassword(page: Page, password: string): Promise<void> {
  await page.locator("#new-password").fill(password);
  await page.locator("#new-password-again").fill(password);
  // Firefox scrolls a field that got the focus into view a frame after
  // the focus, and not at all once the focus has gone. The page must be
  // where that scroll leaves it: Firefox draws a screenshot of the whole
  // page a part of a pixel apart at another place.
  await settle(page);
  await page.locator("#new-password-again").blur();
  await expect(page.locator("#new-password-strength")).toHaveText(/^Strength: [a-z ]+$/u);
}

/**
 * Starts each test of the file that calls it in the light theme, which
 * its system uses too, so that every page it reaches is served light
 * before expectEveryLook changes it where it stands.
 */
export function startLight(): void {
  test.use({ colorScheme: "light" });
  test.beforeEach(async ({ context, baseURL }) => {
    await context.addCookies([{ name: themeCookie, value: "light", url: baseURL ?? "" }]);
  });
}
