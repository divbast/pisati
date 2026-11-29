// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The suite's command runner, run, with which every test's Pisati is set
// up: a command given no input has no stdin, and input a command leaves
// unread is no error once it has exited. Without either, a command that
// exits while the worker's event loop is busy elsewhere can break its
// stdin, and so whichever test is running, with an EPIPE nothing
// listens for. Each runs a child Node, and opens no page.

import { expect, test } from "./fixtures.ts";
import { run } from "./users.ts";

/** A script that prints "none" when its stdin is the null device, and "pipe" otherwise. */
const stdinKind =
  'const s = require("node:fs").fstatSync(0); process.stdout.write(s.isCharacterDevice() ? "none" : "pipe");';

/** More input than a pipe holds, so that a child that reads none exits while it is still being written. */
const unread = "x".repeat(4 * 1024 * 1024);

test("a command given no input has no stdin", async () => {
  const ran = await run(process.execPath, ["-e", stdinKind], {});
  expect(ran.code, ran.said).toBe(0);
  expect(ran.stdout).toBe("none");
});

test("input a command leaves unread is no error once it has exited", async () => {
  const ran = await run(process.execPath, ["-e", ""], {}, unread);
  expect(ran.code, ran.said).toBe(0);
});
