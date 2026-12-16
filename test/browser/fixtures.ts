// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// What every browser test runs against: a Pisati of its own, from the
// binary just browser builds from the tree, serving the production build
// of the front end that go:embed compiled into it. Each test gets a new
// one, with a state directory of its own and free loopback ports, so that
// no two tests share a database, a limiter's buckets or a port, and the
// browser visits the base URL Pisati is set to. Each is given a setup
// token, so that its pages serve while it has no owner, unless the test
// asks for none.

import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";

import AxeBuilder from "@axe-core/playwright";
import { expect, type BrowserContext, type Locator, type Page } from "@playwright/test";

import { gopherEnvironment } from "./ports.ts";
import { shooting, shot, violationsOf, watchViolations } from "./cspwatch.ts";

import { retryHungNavigation } from "./navigation.ts";
import { startFront, type Front } from "./front.ts";
import { attachLog, expectChainsHeld } from "./serverlog.ts";
import { test as base, type MailOptions } from "./mailfixture.ts";
import { serve, type Host, type Pisati, type SetUp } from "./pisati.ts";
import { startProvider, type Provider, type User as ProviderUser } from "./provider.ts";
import type { User } from "./users.ts";

/** What a test may ask of a context it opens with newContext. */
export interface ContextWish {
  /** Whether the context runs JavaScript; it does when not given. */
  readonly javaScriptEnabled?: boolean;
}

/** The options the configuration sets for every test. */
export interface Options extends MailOptions {
  /** The pisati binary to serve, which just browser builds. */
  readonly pisatiBinary: string;
}

/**
 * The browser tests' test: each gets a Pisati of its own, pisati, whose
 * URL is the test's baseURL, so that page.goto("/login") visits it, and
 * which starts with the users the test asks for, with test.use, none by
 * default, and a setup token, unless the test asks for setUp "none". It
 * is served at 127.0.0.1, unless the test asks for host "localhost", as a
 * test of passkeys does. newContext opens another browser context at it,
 * as a second browser, watched for content-security-policy violations as
 * the test's own context is.
 */
export const test = base.extend<
  {
    pisati: Pisati;
    users: readonly User[];
    setUp: SetUp;
    host: Host;
    providerUser: ProviderUser | null;
    provider: Provider | null;
    environment: Readonly<Record<string, string>>;
    gopher: boolean;
    origin: string;
    front: Front | null;
    newContext: (options?: ContextWish) => Promise<BrowserContext>;
  },
  { pisatiBinary: string }
>({
  pisatiBinary: ["", { option: true, scope: "worker" }],
  users: [[], { option: true }],
  setUp: ["token", { option: true }],
  host: ["127.0.0.1", { option: true }],
  providerUser: [null, { option: true }],
  // Settings of the test's Pisati, as environment variables, besides the
  // ones every test's has: a test of single mode sets PISATI_SITE_MODE.
  environment: [{}, { option: true }],
  // Whether the test's Pisati serves Gopher, as example.org, on a free loopback port.
  gopher: [false, { option: true }],
  // The https address a test's Pisati is set to be at and the browser visits,
  // "" for none: a site that federates must be at a name over https with no
  // port, which no listener of the suite is (reach.ts).
  origin: ["", { option: true }],
  // A fake OIDC provider on loopback, when the test asks for one with
  // providerUser, which its Pisati signs in with; none otherwise.
  provider: async ({ providerUser }, use) => {
    if (providerUser === null) {
      await use(null);
      return;
    }
    const provider = await startProvider(providerUser);
    try {
      await use(provider);
    } finally {
      await provider.close();
    }
  },
  pisati: async (
    { pisatiBinary, seedBinary, users, setUp, host, provider, environment, gopher, origin, mail },
    use,
    testInfo,
  ) => {
    if (pisatiBinary === "" || seedBinary === "") {
      throw new Error(
        "no pisati or browserseed binary: run the suite with just browser, which builds both",
      );
    }
    const dir = await mkdtemp(join(tmpdir(), "pisati-browser-"));
    try {
      await serve(
        pisatiBinary,
        seedBinary,
        dir,
        {
          users,
          setUp,
          host,
          oidc: provider,
          environment: {
            ...(origin === "" ? {} : { PISATI_SERVER_BASE_URL: origin }),
            ...mail?.environment,
            ...(gopher ? await gopherEnvironment() : {}),
            ...environment,
          },
        },
        use,
      );
      if (testInfo.status !== testInfo.expectedStatus) {
        await attachLog(testInfo, dir);
      }
      await expectChainsHeld(testInfo, dir);
    } catch (error) {
      // Pisati failed, starting or stopping, and the test's own status
      // does not show that yet: what Pisati logged says why.
      await attachLog(testInfo, dir);
      throw error;
    } finally {
      await rm(dir, { recursive: true, force: true });
    }
  },
  // The front that gives the browser the test's origin, when it names one.
  front: async ({ pisati, origin }, use) => {
    if (origin === "") {
      await use(null);
      return;
    }
    const front = await startFront(origin, pisati.url);
    try {
      await use(front);
    } finally {
      await front.close();
    }
  },
  proxy: async ({ front }, use) => {
    await use(front === null ? undefined : { server: front.proxy });
  },
  ignoreHTTPSErrors: async ({ front }, use) => {
    await use(front !== null);
  },
  baseURL: async ({ pisati, origin }, use) => {
    await use(origin === "" ? pisati.url : origin);
  },
  // Every page of the test's context reports each content-security-policy
  // violation the browser raises (cspwatch.ts), and the test fails if there
  // was one, so that a script, style or other load the policy refuses
  // shows here.
  // Each page opened in it, the test's own page among them, retries a
  // navigation that hangs in WebKit on Linux (retryHungNavigation).
  context: async ({ context, browserName }, use, testInfo) => {
    await watchViolations(context);
    context.on("page", (page) => {
      retryHungNavigation(page, browserName, testInfo);
    });
    await use(context);
    expect(await violationsOf(context), "content-security-policy violations").toEqual([]);
  },
  // Each further context the test opens, as a second browser, at the
  // test's Pisati, watched as the test's own context is; any the test left
  // open is closed after.
  newContext: async ({ browser, browserName, baseURL, front }, use, testInfo) => {
    const opened: BrowserContext[] = [];
    await use(async (options?: ContextWish) => {
      const context = await browser.newContext({
        javaScriptEnabled: options?.javaScriptEnabled ?? true,
        baseURL: baseURL ?? "",
        ...(front === null ? {} : { proxy: { server: front.proxy }, ignoreHTTPSErrors: true }),
      });
      await watchViolations(context);
      context.on("page", (page) => {
        retryHungNavigation(page, browserName, testInfo);
      });
      opened.push(context);
      return context;
    });
    const seen = await Promise.all(opened.map((context) => violationsOf(context)));
    await Promise.all(opened.map((context) => context.close()));
    expect(seen.flat(), "content-security-policy violations in another context").toEqual([]);
  },
});

export { expect };

/**
 * Fails the test unless page looks as the baseline named image shows it,
 * the whole page when options say fullPage, with the elements options
 * mask hidden. The violations the browser raises meanwhile are not
 * counted: WebKit reports the style element Playwright adds to hide the
 * text caret.
 */
export async function expectScreenshot(
  page: Page,
  image: string,
  options?: { readonly fullPage: boolean; readonly mask?: readonly Locator[] },
): Promise<void> {
  await shooting(page);
  try {
    await expect(page).toHaveScreenshot(image, {
      fullPage: options?.fullPage ?? false,
      mask: [...(options?.mask ?? [])],
    });
  } finally {
    await shot(page);
  }
}

/** The theme cookie's name, which the theme switch sets. */
export const themeCookie = "pisati-theme";

/**
 * Waits until no animation or transition runs on page, so that what is
 * checked is the page at rest, once something a test did has set
 * something moving: a button under the pointer changes its colour as the
 * pointer arrives, and a navigation fades to the new page. It fails once
 * expect's timeout has passed with something still moving.
 *
 * The fade, the navigation's view transition, starts in the new page's
 * first frame, which can come after its content is already in place, so
 * a look at the page before that frame finds nothing moving yet. Each
 * look therefore waits for two frames first, by which time whatever
 * drawing the page started is running, then for that to finish, and
 * settle looks again until a look finds nothing.
 */
export async function settle(page: Page): Promise<void> {
  await expect
    .poll(
      () =>
        page.evaluate(async () => {
          await new Promise((resolve) => {
            requestAnimationFrame(() => {
              requestAnimationFrame(resolve);
            });
          });
          const moving = document.getAnimations();
          await Promise.allSettled(moving.map((animation) => animation.finished));
          return moving.length;
        }),
      { message: "the page never came to rest" },
    )
    .toBe(0);
}

/**
 * Fails the test unless nothing on page moves: no animation or transition
 * runs. A page appears in its final colours, from its first paint, so a
 * test can check it as soon as it has loaded, with nothing to wait for.
 */
export async function expectAtRest(page: Page): Promise<void> {
  const moving = await page.evaluate(() =>
    document.getAnimations().map((animation) => {
      const target = animation.effect instanceof KeyframeEffect ? animation.effect.target : null;
      return `${animation.constructor.name} on ${target?.nodeName ?? "nothing"}`;
    }),
  );
  expect(moving).toEqual([]);
}

/**
 * Fails the test on any axe-core violation on page, naming each rule and
 * the elements that break it, once it has checked that page is at rest
 * (expectAtRest): a colour axe-core measures mid-change is no colour the
 * reader sees. Every rule axe-core runs by default is checked: WCAG 2.2 A
 * and AA, and its best practices.
 */
export async function expectNoAxeViolations(page: Page): Promise<void> {
  await expectAtRest(page);
  const results = await new AxeBuilder({ page }).analyze();
  const found = results.violations.map(({ id, nodes }) => ({
    id,
    nodes: nodes.map(({ target, failureSummary }) => ({
      target: target.join(" "),
      summary: failureSummary ?? "",
    })),
  }));
  expect(found).toEqual([]);
}
