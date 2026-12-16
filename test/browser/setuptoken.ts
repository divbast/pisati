// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The setup token a test's Pisati is given, if any.

import { randomBytes } from "node:crypto";
import { writeFile } from "node:fs/promises";
import { join } from "node:path";

/**
 * Whether a test's Pisati is given a setup token: "token", a new one, in
 * a file setup.token_file names, so that its pages serve while it has no
 * owner, as every test's but one's do; or "none", so that, with no owner
 * set up, every page says the site is not set up yet.
 */
export type SetUp = "token" | "none";

/**
 * The environment setUp gives Pisati, in dir, and the token it holds:
 * for "token", a new setup token in the file setup-token, mode 0600, as
 * openssl rand -base64 32 writes one, which PISATI_SETUP_TOKEN_FILE names;
 * for "none", nothing.
 */
export async function setupTokenOf(
  setUp: SetUp,
  dir: string,
): Promise<{ readonly env: Readonly<Record<string, string>>; readonly token: string }> {
  if (setUp === "none") {
    return { env: {}, token: "" };
  }
  const token = randomBytes(32).toString("base64");
  const file = join(dir, "setup-token");
  await writeFile(file, `${token}\n`, { mode: 0o600 });
  return { env: { PISATI_SETUP_TOKEN_FILE: file }, token };
}
