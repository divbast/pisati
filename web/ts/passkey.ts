// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The script of the pages with a passkey ceremony, an entry of its own
// beside main.ts, so that only those pages load it. It shares no module
// with main.ts, so the build gives it a file of its own that loads
// nothing else, which the page checks by its integrity. A page works
// without it, but for its passkey ceremonies, which only it runs.

import { browserWebAuthn, enhancePasskeyForms } from "./ceremony.ts";

enhancePasskeyForms(document, {
  webauthn: browserWebAuthn(),
  post: (input, init) => fetch(input, init),
  submit: (form) => {
    form.submit();
  },
});
