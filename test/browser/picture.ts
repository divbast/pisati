// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The image a mailed post carries in the mail specs: made here, so that
// no file holds it and every run shows the same pixels.

import { crc32, deflateSync } from "node:zlib";

/** A chunk of a PNG file: its length, kind, data and checksum. */
function chunk(kind: string, data: readonly number[]): Buffer {
  const head = Buffer.alloc(4);
  head.writeUInt32BE(data.length);
  const body = Buffer.concat([Buffer.from(kind, "latin1"), Buffer.from(data)]);
  const tail = Buffer.alloc(4);
  tail.writeUInt32BE(crc32(body));
  return Buffer.concat([head, body, tail]);
}

/** A 240 by 120 PNG: a blue field with a yellow disc, the same on every run. */
export function picture(): Buffer {
  const [width, height] = [240, 120];
  const header = Buffer.alloc(13);
  header.writeUInt32BE(width, 0);
  header.writeUInt32BE(height, 4);
  header.set([8, 2, 0, 0, 0], 8);
  const rows = Buffer.alloc((width * 3 + 1) * height);
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      const inside = (x - 120) ** 2 + (y - 60) ** 2 < 40 ** 2;
      rows.set(inside ? [0xfb, 0xd3, 0x8d] : [0x2b, 0x6c, 0xb0], y * (width * 3 + 1) + 1 + x * 3);
    }
  }
  return Buffer.concat([
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
    chunk("IHDR", [...header]),
    chunk("IDAT", [...deflateSync(rows)]),
    chunk("IEND", []),
  ]);
}
