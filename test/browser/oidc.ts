// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The OIDC provider a test's Pisati is set up with, as its environment
// names it.

import { writeFile } from "node:fs/promises";
import { join } from "node:path";

/**
 * The OIDC provider a test's Pisati signs in with, as serve takes it: its issuer, the client
 * secret it gave Pisati, which Pisati reads from a file of its own, and
 * its name.
 */
export interface OIDC {
  readonly issuer: string;
  readonly secret: string;
  readonly name: string;
}

/**
 * The environment oidc gives Pisati, in dir: its issuer, the client ID,
 * the client secret in the file oidc-client-secret, mode 0600, which
 * PISATI_OIDC_CLIENT_SECRET_FILE names, its name, and the amr value mfa
 * trusted; nothing for no provider.
 */
export async function providerOf(
  oidc: OIDC | null,
  dir: string,
): Promise<Readonly<Record<string, string>>> {
  if (oidc === null) {
    return {};
  }
  const file = join(dir, "oidc-client-secret");
  await writeFile(file, `${oidc.secret}\n`, { mode: 0o600 });
  return {
    PISATI_OIDC_ISSUER: oidc.issuer,
    PISATI_OIDC_CLIENT_ID: "pisati",
    PISATI_OIDC_CLIENT_SECRET_FILE: file,
    PISATI_OIDC_NAME: oidc.name,
    PISATI_OIDC_MFA_AMR: "mfa",
  };
}
