// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { once } from "node:events";
import { createServer, type ServerResponse } from "node:http";
import { randomBytes } from "node:crypto";
import { DatabaseSync } from "node:sqlite";
import { publicID } from "./users.ts";

/** Seeds the live personal tokens a writer at the app approval limit already owns. */
export function fillTokenQuota(path: string, username: string): void {
  const db = new DatabaseSync(path);
  try {
    const insert = db.prepare(`INSERT INTO api_tokens
      (public_id, user_id, name, digest, may_read, may_create, may_update, may_delete,
       all_blogs, created_at, expires_at)
      SELECT ?, id, ?, ?, 1, 0, 0, 0, 1, ?, ? FROM users WHERE username = ?`);
    const now = Date.now();
    db.exec("BEGIN");
    for (let i = 0; i < 25; i++) {
      insert.run(
        publicID([...randomBytes(16)]),
        `Personal token ${i + 1}`,
        randomBytes(32),
        now,
        now + 86_400_000,
        username,
      );
    }
    db.exec("COMMIT");
  } finally {
    db.close();
  }
}

/** Serves the external document on a distinct, kernel-assigned loopback origin. */
export async function withLoopbackPage(
  html: string,
  visit: (origin: string) => Promise<void>,
): Promise<void> {
  const server = createServer(
    (_request: unknown, reply: Pick<ServerResponse, "end" | "writeHead">) => {
      reply.writeHead(200, { "Content-Type": "text/html; charset=utf-8" });
      reply.end(html);
    },
  );
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  try {
    const address = server.address();
    if (address === null || typeof address === "string") throw new Error("missing loopback port");
    await visit(`http://127.0.0.1:${address.port}`);
  } finally {
    server.closeAllConnections();
    server.close();
    await once(server, "close");
  }
}
