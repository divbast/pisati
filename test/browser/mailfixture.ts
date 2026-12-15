// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The part of the browser tests' test that gives a Pisati its mail relay,
// which fixtures.ts builds on: a test asks for one with test.use({
// mailOn: true }), and reads the mail Pisati sent as mail.

import { test as base } from "@playwright/test";

import type { Mail } from "./mailbox.ts";
import { withMail, type Engine } from "./mailpit.ts";

/** The options the configuration sets for the mail relay. */
export interface MailOptions {
  /** The engine that runs the relay's container: docker, or podman. */
  readonly engine: Engine;
  /**
   * The browserseed binary, which just browser builds beside pisati, and
   * which hashes the test's users' passwords as Pisati does, and makes the
   * relay's authority.
   */
  readonly seedBinary: string;
}

/**
 * The test with a Mailpit of its own when it asks for one, which a test
 * of Pisati sends mail to, over implicit TLS, as every relay is reached
 * (mailpit.ts). Its worker options are the engine that runs it, docker or
 * podman, and the browserseed binary that makes its authority.
 */
export const test = base.extend<{ mailOn: boolean; mail: Mail | null }, MailOptions>({
  seedBinary: ["", { option: true, scope: "worker" }],
  engine: ["docker", { option: true, scope: "worker" }],
  mailOn: [false, { option: true }],
  mail: async ({ mailOn, engine, seedBinary }, use) => {
    await withMail(mailOn, engine, seedBinary, use);
  },
});
