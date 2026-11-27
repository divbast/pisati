// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The accounts a browser test's Pisati starts with, written into its
// database before pisati serve starts: each an active user, made as the
// operator makes one and set up, with its password hashed by Pisati's own
// code, browserseed, under the database's pepper, and, when the test asks,
// a session it is signed in to, which lives unused as long as browserseed
// says Pisati's does, while no process has the database open; then pisati
// user show must read each back, so that a name Pisati refuses fails at
// once. Pisati has no command that makes an account yet, and no way yet
// for a browser to set up a second factor, which every full sign-in
// needs: this gives way to pisati user create and enrolment once they
// exist.

import { spawn } from "node:child_process";
import { createHash, randomBytes } from "node:crypto";
import { once } from "node:events";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";

/** An account a test's Pisati starts with: an active user, set up. */
export interface User {
  readonly username: string;
  readonly password: string;
  /**
   * The value of a session cookie that names a full session of the user,
   * as a passkey signs one in; "" for none.
   */
  readonly session: string;
}

/** The user username, who signs in with password, with no session. */
export function user(username: string, password: string): User {
  return { username, password, session: "" };
}

/**
 * someone, signed in to a full session that the cookie value session
 * names: a value that newSession made.
 */
export function signedIn(someone: User, session: string): User {
  return { ...someone, session };
}

/**
 * A new session cookie's value, as Pisati spells a session's ID: 32
 * random bytes, in base64url, unpadded.
 */
export function newSession(): string {
  return randomBytes(32).toString("base64url");
}

/**
 * What browserseed gives for a test's users: each one's password hashed
 * as Pisati hashes one, under the pepper of the test's database, in the
 * users' order, and how long a session lives unused, as Pisati's does.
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
 * and no process has open, each with the hash seeded gives its password,
 * and its session, if it has one: signed in with a passkey now, from a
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
      VALUES (?, ?, 'user', 'active', 'cli', ?, ?, ?, ?)`,
    );
    const session = db.prepare(
      `INSERT INTO sessions (public_id, id_hash, user_id, method, role_seen, agent_browser, agent_system,
        signed_in_at, created_at, last_seen_at, expires_at)
      VALUES (?, ?, ?, 'passkey', 'user', 'other', 'other', ?, ?, ?, ?)`,
    );
    const now = Date.now();
    for (const [i, each] of users.entries()) {
      const made = insert.run(
        publicID([...randomBytes(16)]),
        each.username,
        randomBytes(32),
        seeded.hashes[i] ?? "",
        now,
        now,
      );
      if (each.session !== "") {
        const digest = createHash("sha256").update(Buffer.from(each.session, "base64url")).digest();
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
interface Ran {
  readonly code: number | null;
  readonly stdout: string;
  readonly said: string;
}

/**
 * Runs binary with args and env alone, input on its stdin, until it
 * ends.
 */
async function run(
  binary: string,
  args: readonly string[],
  env: Readonly<Record<string, string>>,
  input = "",
): Promise<Ran> {
  const child = spawn(binary, [...args], { env, stdio: ["pipe", "pipe", "pipe"] });
  let stdout = "";
  let said = "";
  child.stdout.setEncoding("utf8").on("data", (chunk: string) => {
    stdout += chunk;
    said += chunk;
  });
  child.stderr.setEncoding("utf8").on("data", (chunk: string) => {
    said += chunk;
  });
  child.stdin.end(input);
  // Close comes once the process has exited and both streams have ended.
  await once(child, "close");
  return { code: child.exitCode, stdout, said };
}

/**
 * Has browserseed, at seeder, hash the users' passwords under the pepper
 * of the database in state, and say how long a session lives unused,
 * failing unless it gives a hash for each.
 */
async function hashed(seeder: string, state: string, users: readonly User[]): Promise<Seeded> {
  const passwords = users.map((someone) => someone.password);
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
 * Fails unless Pisati reads someone back as an account that can sign in,
 * as pisati user show reads one: a name Pisati refuses, such as a reserved
 * one, or a row it cannot read, fails here, saying why in Pisati's own
 * words, rather than as a wrong password later.
 */
async function check(
  binary: string,
  env: Readonly<Record<string, string>>,
  someone: User,
): Promise<void> {
  const { code, said } = await run(binary, ["user", "show", someone.username], env);
  if (
    code !== 0 ||
    !said.includes(`Username: ${someone.username}\n`) ||
    !said.includes("Password: yes")
  ) {
    throw new Error(
      `the test's user ${JSON.stringify(someone.username)} is not one Pisati can sign in: pisati user show ` +
        `exited ${code}, saying: ${said.trim()}`,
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
