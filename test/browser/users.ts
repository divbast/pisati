// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The accounts a browser test's Pisati starts with, written into its
// database before pisati serve starts: each an active user, made as the
// operator makes one and set up, with its password hashed as Pisati
// hashes one, while no process has the database open; then pisati user
// show must read each back, so that a name Pisati refuses fails at once.
// Pisati has no command that makes an account yet: this gives way to
// pisati user create once that exists.

import { spawn } from "node:child_process";
import { argon2Sync, randomBytes } from "node:crypto";
import { once } from "node:events";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";

/** An account a test's Pisati starts with: an active user, set up. */
export interface User {
  readonly username: string;
  readonly password: string;
}

/** The user username, who signs in with password. */
export function user(username: string, password: string): User {
  return { username, password };
}

/** The argon2id settings Pisati hashes a password with. */
const argon2 = { memory: 65_536, passes: 3, parallelism: 4, tagLength: 32 } as const;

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

/** Drops base64's padding, as a PHC string holds no padding. */
function unpadded(base64: string): string {
  return base64.replace(/=+$/u, "");
}

/** password's argon2id hash, in the PHC form Pisati stores. */
function hashOf(password: string): string {
  const salt = randomBytes(16);
  const key = argon2Sync("argon2id", { message: password, nonce: salt, ...argon2 });
  const settings = `m=${argon2.memory},t=${argon2.passes},p=${argon2.parallelism}`;
  return `$argon2id$v=19$${settings}$${unpadded(salt.toString("base64"))}$${unpadded(key.toString("base64"))}`;
}

/**
 * Writes users into the database at path, which pisati migrate has made
 * and no process has open, and sets the site's MFA rule to relaxed, so
 * that a password alone signs a user in.
 */
function addUsers(path: string, users: readonly User[]): void {
  const db = new DatabaseSync(path);
  try {
    const insert = db.prepare(
      `INSERT INTO users (public_id, username, role, state, origin, webauthn_handle, password_hash, created_at,
        enrolled_at)
      VALUES (?, ?, 'user', 'active', 'cli', ?, ?, ?, ?)`,
    );
    const now = Date.now();
    for (const each of users) {
      insert.run(
        publicID([...randomBytes(16)]),
        each.username,
        randomBytes(32),
        hashOf(each.password),
        now,
        now,
      );
    }
    db.exec("UPDATE site_settings SET mfa_rule = 'relaxed'");
  } finally {
    db.close();
  }
}

/** How a pisati command ended, and what it wrote to its two streams. */
interface Ran {
  readonly code: number | null;
  readonly said: string;
}

/** Runs pisati with args, from binary with env alone, until it ends. */
async function run(
  binary: string,
  args: readonly string[],
  env: Readonly<Record<string, string>>,
): Promise<Ran> {
  const child = spawn(binary, [...args], { env, stdio: ["ignore", "pipe", "pipe"] });
  let said = "";
  child.stdout.setEncoding("utf8").on("data", (chunk: string) => {
    said += chunk;
  });
  child.stderr.setEncoding("utf8").on("data", (chunk: string) => {
    said += chunk;
  });
  // Close comes once the process has exited and both streams have ended.
  await once(child, "close");
  return { code: child.exitCode, said };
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
 * writes them into it, and has pisati user show read each back, each read
 * a command of its own, beside the others. Every command runs from binary
 * with env alone.
 */
export async function seed(
  binary: string,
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
  addUsers(join(state, "pisati.db"), users);
  await Promise.all(
    users.map(async (someone) => {
      await check(binary, env, someone);
    }),
  );
}
