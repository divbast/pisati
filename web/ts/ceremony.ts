// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The passkey ceremonies, with the browser's own WebAuthn. Each is a form
// the server renders, marked data-passkey with get or create, whose
// button is hidden: with WebAuthn, the script shows it, and on submit
// asks the server for the ceremony's options, at data-options, runs the
// ceremony, puts the credential's JSON in the form's credential field,
// and submits the form as a plain form is submitted, so that the server
// answers with a page, as for any other form. Its words are the page's
// own, in data- attributes, which the server writes from its catalogue.
//
// Nothing here runs inline or evaluates a string: it is a module the
// page's policy allows by its nonce, and it only adds listeners.

/** The fetch the options are asked for with, which tests replace. */
export type Fetch = (input: string, init?: RequestInit) => Promise<Response>;

/**
 * The browser's WebAuthn, as the ceremonies use it. get and create each
 * take a ceremony's options, the server's JSON as it came, run the
 * ceremony, get conditionally, for the browser's autofill, when it is
 * given a signal, and resolve to the credential's toJSON(), or undefined
 * when the browser gives none; conditional says whether the browser has
 * the autofill. The tests give one of their own.
 */
export interface WebAuthn {
  readonly get: (options: string, signal?: AbortSignal) => Promise<unknown>;
  readonly create: (options: string) => Promise<unknown>;
  readonly conditional: () => Promise<boolean>;
}

/**
 * What the ceremonies need of the browser: its WebAuthn, undefined when it
 * has none it can run them with; the fetch the options are asked for
 * with; and how a form is submitted, as the browser would submit it.
 */
export interface Browser {
  readonly webauthn: WebAuthn | undefined;
  readonly post: Fetch;
  readonly submit: (form: HTMLFormElement) => void;
}

/** The elements a passkey's form holds, and the page's that it shows. */
const button = "[data-passkey-button]";
const status = "[data-passkey-status]";
const shown = "[data-passkey-shown]";

/** Whether value is an object, so that its members can be read. */
function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

/** Whether value is a ceremony's request options, as the server writes them. */
function isRequestOptions(value: unknown): value is PublicKeyCredentialRequestOptionsJSON {
  return isObject(value) && typeof value["challenge"] === "string";
}

/** Whether value is a ceremony's creation options, as the server writes them. */
function isCreationOptions(value: unknown): value is PublicKeyCredentialCreationOptionsJSON {
  return (
    isObject(value) &&
    typeof value["challenge"] === "string" &&
    isObject(value["rp"]) &&
    isObject(value["user"]) &&
    Array.isArray(value["pubKeyCredParams"])
  );
}

/** The JSON of credential, a passkey the browser gave, or undefined for none. */
function jsonOf(credential: Readonly<Credential> | null): unknown {
  return credential instanceof PublicKeyCredential ? credential.toJSON() : undefined;
}

/**
 * The browser's own WebAuthn, or undefined when it lacks a part the
 * ceremonies need: PublicKeyCredential's JSON parsers among them.
 */
export function browserWebAuthn(): WebAuthn | undefined {
  const supported =
    "PublicKeyCredential" in globalThis &&
    "parseRequestOptionsFromJSON" in PublicKeyCredential &&
    "parseCreationOptionsFromJSON" in PublicKeyCredential &&
    "credentials" in navigator;
  return supported ? ownWebAuthn() : undefined;
}

/** The browser's own WebAuthn, which browserWebAuthn has found it has. */
function ownWebAuthn(): WebAuthn {
  return {
    get: (options, signal) => {
      const json: unknown = JSON.parse(options);
      if (!isRequestOptions(json)) {
        return Promise.reject(new TypeError("the server's options are not a ceremony's"));
      }
      const publicKey = PublicKeyCredential.parseRequestOptionsFromJSON(json);
      const request: CredentialRequestOptions =
        signal === undefined ? { publicKey } : { publicKey, mediation: "conditional", signal };
      return navigator.credentials.get(request).then(jsonOf);
    },
    create: (options) => {
      const json: unknown = JSON.parse(options);
      if (!isCreationOptions(json)) {
        return Promise.reject(new TypeError("the server's options are not a ceremony's"));
      }
      return navigator.credentials
        .create({ publicKey: PublicKeyCredential.parseCreationOptionsFromJSON(json) })
        .then(jsonOf);
    },
    conditional: () => PublicKeyCredential.isConditionalMediationAvailable(),
  };
}

/**
 * Enhances each passkey's form in doc. Without WebAuthn, each form's
 * status says its data-unsupported words, and its button stays hidden.
 * With it, each button and each element marked data-passkey-shown is
 * shown; a form's submit runs its ceremony, one at a time, and a
 * ceremony that fails, or whose options the server refuses, says the
 * form's data-failed words in its status, as an alert, and submits
 * nothing. A get form marked data-autofill also starts the browser's
 * autofill of passkeys as the page loads, when the browser has it, which
 * its button's ceremony cancels first.
 */
export function enhancePasskeyForms(doc: Document, browser: Browser): void {
  const forms = doc.querySelectorAll<HTMLFormElement>("form[data-passkey]");
  const { webauthn } = browser;
  if (webauthn === undefined) {
    for (const form of forms) {
      say(form, form.dataset["unsupported"] ?? "");
    }
    return;
  }
  for (const element of doc.querySelectorAll<HTMLElement>(shown)) {
    element.hidden = false;
  }
  for (const form of forms) {
    enhance(form, webauthn, browser);
  }
}

/** Enhances form, a passkey's form, as enhancePasskeyForms says. */
function enhance(form: HTMLFormElement, webauthn: WebAuthn, browser: Browser): void {
  const ceremony = form.dataset["passkey"];
  if (ceremony !== "get" && ceremony !== "create") {
    return;
  }
  for (const b of form.querySelectorAll<HTMLButtonElement>(button)) {
    b.hidden = false;
  }
  let busy = false;
  // The autofill's request, which the button's ceremony cancels.
  let autofill: AbortController | undefined;
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    if (busy) {
      return;
    }
    busy = true;
    autofill?.abort();
    autofill = undefined;
    void run(form, ceremony, webauthn, browser).then((outcome) => {
      busy = false;
      if (outcome === "failed") {
        say(form, form.dataset["failed"] ?? "");
      }
    });
  });
  if (ceremony === "get" && form.dataset["autofill"] !== undefined) {
    const controller = new AbortController();
    autofill = controller;
    void startAutofill(form, webauthn, browser, controller.signal);
  }
}

/** How a ceremony ended: its form submitted, failed, or cancelled. */
type Outcome = "submitted" | "failed" | "cancelled";

/**
 * Starts the browser's autofill for form, when the browser has it: a
 * ceremony of conditional mediation, which ends when the visitor picks a
 * passkey in the username field, or when signal cancels it. Nothing is
 * said of an autofill that fails: the visitor asked for nothing.
 */
async function startAutofill(
  form: HTMLFormElement,
  webauthn: WebAuthn,
  browser: Browser,
  signal: AbortSignal,
): Promise<void> {
  let available = false;
  try {
    available = await webauthn.conditional();
  } catch {
    return;
  }
  if (available && !signal.aborted) {
    await run(form, "get", webauthn, browser, signal);
  }
}

/**
 * Runs form's ceremony: asks for its options, runs it, conditionally when
 * signal is given, and submits form with the credential's JSON. An
 * autofill, which signal marks, that fails ends cancelled, as it says
 * nothing; a ceremony the visitor began, failed.
 */
async function run(
  form: HTMLFormElement,
  ceremony: "get" | "create",
  webauthn: WebAuthn,
  browser: Browser,
  signal?: AbortSignal,
): Promise<Outcome> {
  const failure: Outcome = signal === undefined ? "failed" : "cancelled";
  try {
    // An autofill asks for its options where data-autofill says, as the
    // page asks for them on every view, apart from what a person asks for.
    const at =
      signal === undefined || (form.dataset["autofill"] ?? "") === ""
        ? (form.dataset["options"] ?? "")
        : (form.dataset["autofill"] ?? "");
    const response = await browser.post(at, {
      method: "POST",
      // The options are this site's own, as the form's ceremony is.
      mode: "same-origin",
      credentials: "same-origin",
      ...(signal === undefined ? {} : { signal }),
    });
    if (!response.ok) {
      return failure;
    }
    const options = await response.text();
    if (signal?.aborted === true) {
      return "cancelled";
    }
    const json =
      ceremony === "get" ? await webauthn.get(options, signal) : await webauthn.create(options);
    const field = form.querySelector<HTMLInputElement>('input[name="credential"]');
    if (json === undefined || field === null) {
      return failure;
    }
    field.value = JSON.stringify(json);
    hush(form);
    browser.submit(form);
    return "submitted";
  } catch {
    return failure;
  }
}

/** Says words in form's status, as an alert. */
function say(form: HTMLFormElement, words: string): void {
  const line = form.querySelector<HTMLElement>(status);
  if (line === null || words === "") {
    return;
  }
  line.textContent = words;
  line.setAttribute("role", "alert");
  line.hidden = false;
}

/** Hides form's status again, as the ceremony goes on. */
function hush(form: HTMLFormElement): void {
  const line = form.querySelector<HTMLElement>(status);
  if (line === null) {
    return;
  }
  line.hidden = true;
  line.textContent = "";
  line.removeAttribute("role");
}
