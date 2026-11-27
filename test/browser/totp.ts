// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// What an authenticator app does with the key a TOTP page shows: the
// 6-digit code of a 30-second step (RFC 6238, with RFC 4226's HOTP), so
// that a browser test can set an app up and sign in with it.

import { createHmac } from "node:crypto";

/** The letters of RFC 4648 base32, as a TOTP key is written. */
const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";

/** The bytes key spells in unpadded base32. */
function keyBytes(key: string): Buffer {
  const out: number[] = [];
  let value = 0;
  let bits = 0;
  for (const letter of key) {
    const digit = alphabet.indexOf(letter);
    if (digit < 0) {
      throw new Error("the key shown is not base32");
    }
    // Only the bits not yet read out are kept: at most 12 of them.
    value = ((value << 5) | digit) & 0xff_ff;
    bits += 5;
    if (bits >= 8) {
      bits -= 8;
      out.push((value >>> bits) & 0xff);
    }
  }
  return Buffer.from(out);
}

/**
 * The code an authenticator app shows for key, the key as the TOTP page
 * writes it, at the Unix time at, in milliseconds: HMAC-SHA-1 of the
 * 30-second step at is in, dynamically truncated to 6 digits.
 */
export function totpCode(key: string, at: number): string {
  const step = Buffer.alloc(8);
  step.writeBigUInt64BE(BigInt(Math.floor(at / 30_000)));
  const mac = createHmac("sha1", keyBytes(key)).update(step).digest();
  const offset = (mac.at(-1) ?? 0) & 0x0f;
  return String((mac.readUInt32BE(offset) & 0x7f_ff_ff_ff) % 1_000_000).padStart(6, "0");
}
