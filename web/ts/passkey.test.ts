// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { beforeEach, expect, it } from "vite-plus/test";

import { browserWebAuthn, enhancePasskeyForms, type Browser, type WebAuthn } from "./ceremony.ts";

const failed = "The passkey didn't work. Try again, or sign in another way.";
const unsupported = "This browser can't use passkeys. Sign in another way.";

// A passkey's form as the server renders it: the button and the status
// hidden, the credential's field empty, and the heading the script shows
// beside it.
function render(ceremony: "get" | "create", autofill: "autofill" | "" = ""): void {
  document.body.innerHTML = `
    <h2 hidden data-passkey-shown>Or use your username and password</h2>
    <form method="post" action="/login/passkey" data-passkey="${ceremony}" data-options="/login/passkey/options"
      data-failed="${failed}" data-unsupported="${unsupported}"
      ${autofill === "" ? "" : 'data-autofill="/login/passkey/autofill-options"'}>
      <input type="hidden" name="next" value="/account">
      <input type="hidden" name="credential" value="">
      <button type="submit" hidden data-passkey-button>Sign in with a passkey</button>
      <p id="status" data-passkey-status hidden></p>
    </form>`;
}

beforeEach(() => {
  render("get");
});

function form(): HTMLFormElement {
  const found = document.querySelector<HTMLFormElement>("form[data-passkey]");
  if (found === null) {
    throw new Error("the fixture has no form");
  }
  return found;
}

function button(): HTMLButtonElement {
  const found = document.querySelector<HTMLButtonElement>("[data-passkey-button]");
  if (found === null) {
    throw new Error("the fixture has no button");
  }
  return found;
}

function element(selector: string): HTMLElement {
  const found = document.querySelector<HTMLElement>(selector);
  if (found === null) {
    throw new Error(`the fixture has no ${selector}`);
  }
  return found;
}

const status = (): HTMLElement => element("[data-passkey-status]");
const heading = (): HTMLElement => element("[data-passkey-shown]");

function field(): HTMLInputElement {
  const found = document.querySelector<HTMLInputElement>('input[name="credential"]');
  if (found === null) {
    throw new Error("the fixture has no credential field");
  }
  return found;
}

// What a fake browser was asked: each options post, each get, with its
// options and whether it was conditional, each create, and each form it
// submitted.
type Get = { readonly options: string; readonly signal: AbortSignal | undefined };

type Calls = {
  readonly posted: string[];
  readonly gets: Get[];
  readonly creates: string[];
  readonly submitted: HTMLFormElement[];
};

// The options every fake post answers with.
const options = JSON.stringify({ challenge: "c" });

type Answers = {
  readonly get?: (call: Get) => Promise<unknown>;
  readonly create?: () => Promise<unknown>;
  readonly ok?: boolean;
  readonly conditional?: boolean;
};

// A fake browser with WebAuthn: get and create answer as answers says, or
// with a passkey's JSON; the options post answers with ok, and with
// options; and conditional mediation is there as answers says. Its calls
// record what it was asked.
function fakeBrowser(answers: Answers = {}): { browser: Browser; calls: Calls } {
  const calls: Calls = { posted: [], gets: [], creates: [], submitted: [] };
  const webauthn: WebAuthn = {
    get: (given, signal) => {
      const call = { options: given, signal };
      calls.gets.push(call);
      return answers.get === undefined ? Promise.resolve({ id: "abc" }) : answers.get(call);
    },
    create: (given) => {
      calls.creates.push(given);
      return answers.create === undefined ? Promise.resolve({ id: "new" }) : answers.create();
    },
    conditional: () => Promise.resolve(answers.conditional ?? false),
  };
  const browser: Browser = {
    webauthn,
    post: (input) => {
      calls.posted.push(input);
      return Promise.resolve(new Response(options, { status: answers.ok === false ? 400 : 200 }));
    },
    submit: (f) => {
      calls.submitted.push(f);
    },
  };
  return { browser, calls };
}

// Lets the promises the script waits on settle: a few turns of the event
// loop, each after every microtask before it.
async function settle(turns = 5): Promise<void> {
  if (turns === 0) {
    return;
  }
  await new Promise((resolve) => {
    setTimeout(resolve, 0);
  });
  await settle(turns - 1);
}

it("finds no WebAuthn in a browser without PublicKeyCredential", () => {
  expect(browserWebAuthn()).toBeUndefined();
});

it("keeps the buttons hidden, and says so, without WebAuthn", () => {
  enhancePasskeyForms(document, { ...fakeBrowser().browser, webauthn: undefined });
  expect(button().hidden).toBe(true);
  expect(heading().hidden).toBe(true);
  expect(status().hidden).toBe(false);
  expect(status().textContent).toBe(unsupported);
  expect(status().getAttribute("role")).toBe("alert");
});

it("shows the buttons with WebAuthn", () => {
  enhancePasskeyForms(document, fakeBrowser().browser);
  expect(button().hidden).toBe(false);
  expect(heading().hidden).toBe(false);
  expect(status().hidden).toBe(true);
});

it("posts a passkey's toJSON() to the form's endpoint", async () => {
  const { browser, calls } = fakeBrowser();
  enhancePasskeyForms(document, browser);
  button().click();
  await settle();
  expect(calls.posted).toEqual(["/login/passkey/options"]);
  expect(calls.gets).toEqual([{ options, signal: undefined }]);
  expect(JSON.parse(field().value)).toEqual({ id: "abc" });
  expect(calls.submitted).toEqual([form()]);
  expect(form().action).toContain("/login/passkey");
});

it("makes a passkey and posts its toJSON() for a form that creates one", async () => {
  render("create");
  const { browser, calls } = fakeBrowser();
  enhancePasskeyForms(document, browser);
  button().click();
  await settle();
  expect(calls.creates).toEqual([options]);
  expect(calls.gets).toHaveLength(0);
  expect(JSON.parse(field().value)).toEqual({ id: "new" });
  expect(calls.submitted).toHaveLength(1);
});

it("shows the data-failed text on a rejected promise, and submits nothing", async () => {
  const { browser, calls } = fakeBrowser({
    get: () => Promise.reject(new DOMException("The user cancelled.", "NotAllowedError")),
  });
  enhancePasskeyForms(document, browser);
  button().click();
  await settle();
  expect(status().hidden).toBe(false);
  expect(status().textContent).toBe(failed);
  expect(status().getAttribute("role")).toBe("alert");
  expect(calls.submitted).toHaveLength(0);
  expect(field().value).toBe("");
});

it("shows the data-failed text when the browser gives no passkey", async () => {
  const { browser, calls } = fakeBrowser({ get: () => Promise.resolve() });
  enhancePasskeyForms(document, browser);
  button().click();
  await settle();
  expect(status().textContent).toBe(failed);
  expect(calls.submitted).toHaveLength(0);
});

it("shows the data-failed text when the options are refused", async () => {
  const { browser, calls } = fakeBrowser({ ok: false });
  enhancePasskeyForms(document, browser);
  button().click();
  await settle();
  expect(calls.gets).toHaveLength(0);
  expect(status().textContent).toBe(failed);
  expect(calls.submitted).toHaveLength(0);
});

it("starts conditional mediation only when it is available", async () => {
  render("get", "autofill");
  const off = fakeBrowser({ conditional: false });
  const unavailable = off.calls;
  enhancePasskeyForms(document, off.browser);
  await settle();
  expect(unavailable.posted).toHaveLength(0);
  expect(unavailable.gets).toHaveLength(0);

  render("get", "autofill");
  const on = fakeBrowser({ conditional: true });
  const available = on.calls;
  enhancePasskeyForms(document, on.browser);
  await settle();
  // The autofill asks for its options where data-autofill says, which the
  // page's own limit judges, apart from the sign-in's.
  expect(available.posted).toEqual(["/login/passkey/autofill-options"]);
  expect(available.gets).toHaveLength(1);
  expect(available.gets[0]?.signal).toBeInstanceOf(AbortSignal);
  expect(available.submitted).toHaveLength(1);
});

it("starts no conditional mediation on a form that does not ask for it", async () => {
  const { browser, calls } = fakeBrowser({ conditional: true });
  enhancePasskeyForms(document, browser);
  await settle();
  expect(calls.gets).toHaveLength(0);
});

it("says nothing when the autofill fails", async () => {
  render("get", "autofill");
  const { browser, calls } = fakeBrowser({
    conditional: true,
    get: () => Promise.reject(new DOMException("Not allowed.", "NotAllowedError")),
  });
  enhancePasskeyForms(document, browser);
  await settle();
  expect(status().hidden).toBe(true);
  expect(calls.submitted).toHaveLength(0);
});

it("aborts the pending conditional request when the button is pressed", async () => {
  render("get", "autofill");
  const { browser, calls } = fakeBrowser({
    conditional: true,
    get: (call) => {
      const { signal } = call;
      if (signal === undefined) {
        return Promise.resolve({ id: "button" });
      }
      return new Promise((_resolve, reject) => {
        signal.addEventListener("abort", () => {
          reject(new DOMException("Aborted.", "AbortError"));
        });
      });
    },
  });
  enhancePasskeyForms(document, browser);
  await settle();
  const pending = calls.gets[0]?.signal;
  expect(pending?.aborted).toBe(false);
  button().click();
  await settle();
  expect(pending?.aborted).toBe(true);
  expect(calls.gets).toHaveLength(2);
  expect(JSON.parse(field().value)).toEqual({ id: "button" });
  expect(calls.submitted).toHaveLength(1);
  expect(status().hidden).toBe(true);
});

it("runs one ceremony at a time", async () => {
  const held: ((json: unknown) => void)[] = [];
  const { browser, calls } = fakeBrowser({
    get: () =>
      new Promise((resolve) => {
        held.push(resolve);
      }),
  });
  enhancePasskeyForms(document, browser);
  button().click();
  await settle();
  button().click();
  await settle();
  expect(calls.gets).toHaveLength(1);
  held[0]?.({ id: "abc" });
  await settle();
  expect(calls.submitted).toHaveLength(1);
});
