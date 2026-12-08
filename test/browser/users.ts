// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The accounts a browser test's Pisati starts with, written into its
// database before pisati serve starts, each made as the operator makes
// one, by browserseed, Pisati's own code, which begins its security log:
// a user who signs in with a password, hashed under the database's
// pepper, who must then set up a second factor, as every account must;
// or a newcomer, not yet set up, with the session a new account starts
// with, which may only set it up. pisati user show then reads each back.
// A newcomer's session stands in for the one a one-time link starts,
// which link.spec.ts follows from pisati user create itself, and for an
// applicant's, which no command makes; a full session comes only from a
// real enrolment and sign-in, in the browser.

import { spawn } from "node:child_process";
import { createHash, randomBytes } from "node:crypto";
import { once } from "node:events";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";

/** An account's state, as the users table spells it. */
export type State = "active" | "pending";

/** An account a test's Pisati starts with. */
export interface User {
  readonly username: string;
  /** The password it signs in with; "" for none. */
  readonly password: string;
  readonly state: State;
  /**
   * The value of a session cookie that names a session of the account
   * that may only set it up, as a new account starts with; "" for none.
   */
  readonly enrolment: string;
}

/**
 * The active user username, who signs in with password, set up under a
 * rule that let a password stand alone, so that a sign-in now sends it to
 * set up a second factor; with no session.
 */
export function user(username: string, password: string): User {
  return { username, password, state: "active", enrolment: "" };
}

/**
 * The account username, in state, not yet set up, with a new session
 * that may only set it up: the one a new account starts with, before any
 * sign-in method.
 */
export function newcomer(username: string, state: State = "active"): User {
  return { username, password: "", state, enrolment: randomBytes(32).toString("base64url") };
}

/**
 * What browserseed gives for a test's users: each one's password hashed
 * as Pisati hashes one, under the pepper of the test's database, in their
 * order, "" for one with none, and how long a session lives unused, as
 * Pisati's does.
 */
interface Seeded {
  readonly hashes: readonly string[];
  readonly sessionIdleMilliseconds: number;
}

/** The letters of RFC 4648 base32, in lower case, as a public ID is spelt. */
const base32 = "abcdefghijklmnopqrstuvwxyz234567";

/** Spells bytes as Pisati spells a public ID: base32, lower case, unpadded. */
export function publicID(bytes: readonly number[]): string {
  let out = "";
  let value = 0;
  let bits = 0;
  for (const byte of bytes) {
    // Only the bits not yet spelt are kept: at most 12 of them.
    value = ((value << 8) | byte) & 0xff_ff;
    bits += 8;
    while (bits >= 5) {
      bits -= 5;
      out += base32.charAt((value >>> bits) & 31);
    }
  }
  if (bits > 0) {
    out += base32.charAt((value << (5 - bits)) & 31);
  }
  return out;
}

/**
 * Finishes users in the database at path, which browserseed made them
 * in and no process has open, with no event of their security logs: each
 * gets its state; one with a password, the hash seeded gives it, and is
 * set up; a newcomer, its session, signed in for enrolment now, from a
 * browser and system Pisati does not know, kept by the SHA-256 of its
 * ID's 32 bytes, and expiring once unused as long as seeded says.
 */
function finishUsers(path: string, users: readonly User[], seeded: Seeded): void {
  const db = new DatabaseSync(path);
  try {
    const update = db.prepare(
      `UPDATE users SET state = ?, password_hash = ?, enrolled_at = ? WHERE username = ? RETURNING id`,
    );
    const session = db.prepare(
      `INSERT INTO sessions (public_id, id_hash, user_id, method, role_seen, agent_browser, agent_system,
        signed_in_at, created_at, last_seen_at, expires_at)
      VALUES (?, ?, ?, 'enrolment', 'user', 'other', 'other', ?, ?, ?, ?)`,
    );
    const now = Date.now();
    users.forEach((each, i) => {
      const setUp = each.password !== "";
      const row = update.get(
        each.state,
        setUp ? (seeded.hashes[i] ?? "") : null,
        setUp ? now : null,
        each.username,
      );
      if (row === undefined) {
        throw new Error(`browserseed made no account ${JSON.stringify(each.username)}`);
      }
      if (each.enrolment !== "") {
        const digest = createHash("sha256")
          .update(Buffer.from(each.enrolment, "base64url"))
          .digest();
        session.run(
          publicID([...randomBytes(16)]),
          digest,
          Number(row["id"]),
          now,
          now,
          now,
          now + seeded.sessionIdleMilliseconds,
        );
      }
    });
  } finally {
    db.close();
  }
}

/**
 * How a command ended, what it wrote to stdout, and what it wrote to its
 * two streams together.
 */
export interface Ran {
  readonly code: number | null;
  readonly stdout: string;
  readonly said: string;
}

/**
 * Runs binary with args and env alone, until it ends: with input on its
 * stdin, or, given none, with no stdin at all, as no pisati command the
 * suite runs reads one. A stdin is written after run returns, on a later
 * turn of the event loop, and a command can exit first, when the loop is
 * busy; writing to it then fails with EPIPE, which, with nothing
 * listening, would fail whichever test was running. So a command given
 * no input gets no stdin to break, and for one given input an EPIPE is
 * ignored: the command has exited, and its exit code and output say what
 * it made of its input. Any other error writing the input fails the run.
 */
export async function run(
  binary: string,
  args: readonly string[],
  env: Readonly<Record<string, string>>,
  input?: string,
): Promise<Ran> {
  const child = spawn(binary, [...args], {
    env,
    stdio: [input === undefined ? "ignore" : "pipe", "pipe", "pipe"],
  });
  let stdout = "";
  let said = "";
  child.stdout?.setEncoding("utf8").on("data", (chunk: string) => {
    stdout += chunk;
    said += chunk;
  });
  child.stderr?.setEncoding("utf8").on("data", (chunk: string) => {
    said += chunk;
  });
  let failed: Error | undefined;
  // Stdin closes once its end is written or fails, which may be after the command's
  // close, which waits for stdout and stderr alone: the run waits for both, so a late error counts.
  let written = Promise.resolve();
  const { stdin } = child;
  if (input !== undefined && stdin !== null) {
    written = new Promise((resolve) => {
      stdin.on("close", resolve);
    });
    stdin.on("error", (error: Readonly<NodeJS.ErrnoException>) => {
      if (error.code !== "EPIPE") {
        failed = error;
      }
    });
    stdin.end(input);
  }
  await Promise.all([once(child, "close"), written]);
  if (failed !== undefined) {
    throw new Error(`${binary} could not be given its input: ${failed.message}`, { cause: failed });
  }
  return { code: child.exitCode, stdout, said };
}

/**
 * Has browserseed, at seeder, make users in the database in state, for
 * the site at base, as pisati user create makes an account, and say
 * their hashes and how long a session lives unused, as Seeded holds them.
 */
async function made(
  seeder: string,
  state: string,
  base: string,
  users: readonly User[],
): Promise<Seeded> {
  const people = users.map(({ username, password }) => ({ username, password }));
  const { code, stdout, said } = await run(seeder, [state, base], {}, JSON.stringify(people));
  if (code !== 0) {
    throw new Error(`browserseed exited ${code}, saying: ${said.trim()}`);
  }
  const value: unknown = JSON.parse(stdout);
  if (
    typeof value === "object" &&
    value !== null &&
    "hashes" in value &&
    "sessionIdleMilliseconds" in value
  ) {
    const {
      hashes,
      sessionIdleMilliseconds,
    }: { hashes: unknown; sessionIdleMilliseconds: unknown } = value;
    if (
      Array.isArray(hashes) &&
      hashes.length === users.length &&
      hashes.every((hash: unknown) => typeof hash === "string") &&
      typeof sessionIdleMilliseconds === "number"
    ) {
      return { hashes, sessionIdleMilliseconds };
    }
  }
  throw new Error(
    `browserseed wrote ${stdout.trim()}, not a hash for each of ${users.length} users`,
  );
}

/**
 * Fails unless Pisati reads someone back as the account it was written
 * as, as pisati user show reads one: its state, and a password exactly
 * when it has one: a row it cannot read fails here, in Pisati's own
 * words, rather than as a wrong password later.
 */
async function check(
  binary: string,
  env: Readonly<Record<string, string>>,
  someone: User,
): Promise<void> {
  const { code, said } = await run(binary, ["user", "show", someone.username], env);
  const password = someone.password === "" ? "no" : "yes";
  if (
    code !== 0 ||
    !said.includes(`Username: ${someone.username}\n`) ||
    !said.includes(`State: ${someone.state}\n`) ||
    !said.includes(`Password: ${password}\n`)
  ) {
    throw new Error(
      `the test's user ${JSON.stringify(someone.username)} is not the account Pisati reads back: pisati user ` +
        `show exited ${code}, saying: ${said.trim()}`,
    );
  }
}

/**
 * When there are users, makes the database in state with pisati migrate,
 * has browserseed, at seeder, make them in it and hash their passwords,
 * writes what it leaves to the fixture,
 * and has pisati user show read each back, each read a command of its
 * own, beside the others. Every pisati command runs from binary with env
 * alone.
 */
export async function seed(
  binary: string,
  seeder: string,
  env: Readonly<Record<string, string>>,
  state: string,
  users: readonly User[],
): Promise<void> {
  if (users.length === 0) {
    return;
  }
  const migrated = await run(binary, ["migrate"], env);
  if (migrated.code !== 0) {
    throw new Error(`pisati migrate exited ${migrated.code}, saying: ${migrated.said.trim()}`);
  }
  const base = env["PISATI_SERVER_BASE_URL"] ?? "";
  finishUsers(join(state, "pisati.db"), users, await made(seeder, state, base, users));
  await Promise.all(
    users.map(async (someone) => {
      await check(binary, env, someone);
    }),
  );
}
