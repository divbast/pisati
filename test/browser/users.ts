// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The accounts a browser test's Pisati starts with, written into its
// database before pisati serve starts: each an active user, made as the
// operator makes one and set up, with its password hashed as Pisati
// hashes one. Pisati has no command that makes an account yet.

import { argon2Sync, randomBytes } from "node:crypto";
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
export function addUsers(path: string, users: readonly User[]): void {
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
