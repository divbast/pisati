// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The accounts a browser test's Pisati starts with, written into its
// database before pisati serve starts, each made as the operator makes
// one: a user who signs in with a password, hashed by Pisati's own code,
// browserseed, under the database's pepper, and who must then set up a
// second factor, as every account must; or a newcomer, an account not yet
// set up, and the session a new account starts with, which may only set
// it up. Then pisati user show must read each back, so that a name Pisati
// refuses fails at once. A newcomer's session stands in for the one a
// one-time link starts, which link.spec.ts follows from pisati user
// create itself, and for an applicant's, which no command makes; a full
// session comes only from a real enrolment and sign-in, in the browser.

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
 * What browserseed gives for a test's passwords: each one hashed as
 * Pisati hashes one, under the pepper of the test's database, in their
 * order, and how long a session lives unused, as Pisati's does.
 */
interface Seeded {
  readonly hashes: readonly string[];
  readonly sessionIdleMilliseconds: number;
}

/** The letters of RFC 4648 base32, in lower case, as a public ID is spelt. */
const base32 = "abcdefghijklmnopqrstuvwxyz234567";

/** Spells bytes as Pisati spells a public ID: base32, lower case, unpadded. */
function publicID(bytes: readonly number[]): string {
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
 * Writes users into the database at path, which pisati migrate has made
 * and no process has open: each user with the hash seeded gives its
 * password, in the users' order, set up; each newcomer with no method,
 * not set up, and its session, signed in for enrolment now, from a
 * browser and system Pisati does not know, kept, as Pisati keeps one, by
 * the SHA-256 of its ID's 32 bytes, and expiring once unused as long as
 * seeded says.
 */
function addUsers(path: string, users: readonly User[], seeded: Seeded): void {
  const db = new DatabaseSync(path);
  try {
    const insert = db.prepare(
      `INSERT INTO users (public_id, username, role, state, origin, webauthn_handle, password_hash, created_at,
        enrolled_at)
      VALUES (?, ?, 'user', ?, 'cli', ?, ?, ?, ?)`,
    );
    const session = db.prepare(
      `INSERT INTO sessions (public_id, id_hash, user_id, method, role_seen, agent_browser, agent_system,
        signed_in_at, created_at, last_seen_at, expires_at)
      VALUES (?, ?, ?, 'enrolment', 'user', 'other', 'other', ?, ?, ?, ?)`,
    );
    const now = Date.now();
    let nextHash = 0;
    for (const each of users) {
      const setUp = each.password !== "";
      const made = insert.run(
        publicID([...randomBytes(16)]),
        each.username,
        each.state,
        randomBytes(32),
        setUp ? (seeded.hashes[nextHash] ?? "") : null,
        now,
        setUp ? now : null,
      );
      if (setUp) {
        nextHash += 1;
      }
      if (each.enrolment !== "") {
        const digest = createHash("sha256")
          .update(Buffer.from(each.enrolment, "base64url"))
          .digest();
        session.run(
          publicID([...randomBytes(16)]),
          digest,
          made.lastInsertRowid,
          now,
          now,
          now,
          now + seeded.sessionIdleMilliseconds,
        );
      }
    }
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
 * Has browserseed, at seeder, hash the passwords of those of users that
 * have one, under the pepper of the database in state, and say how long a
 * session lives unused, failing unless it gives a hash for each.
 */
async function hashed(seeder: string, state: string, users: readonly User[]): Promise<Seeded> {
  const passwords = users.map((someone) => someone.password).filter((password) => password !== "");
  const { code, stdout, said } = await run(seeder, [state], {}, JSON.stringify(passwords));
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
      hashes.length === passwords.length &&
      hashes.every((hash: unknown) => typeof hash === "string") &&
      typeof sessionIdleMilliseconds === "number"
    ) {
      return { hashes, sessionIdleMilliseconds };
    }
  }
  throw new Error(
    `browserseed wrote ${stdout.trim()}, not a hash for each of ${passwords.length} passwords`,
  );
}

/**
 * Fails unless Pisati reads someone back as the account it was written
 * as, as pisati user show reads one: its state, and a password exactly
 * when it has one. A name Pisati refuses, such as a reserved one, or a
 * row it cannot read, fails here, saying why in Pisati's own words,
 * rather than as a wrong password later.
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
 * has browserseed, at seeder, hash their passwords, writes them into it,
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
  addUsers(join(state, "pisati.db"), users, await hashed(seeder, state, users));
  await Promise.all(
    users.map(async (someone) => {
      await check(binary, env, someone);
    }),
  );
}
