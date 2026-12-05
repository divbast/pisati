// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Free loopback ports for a test's Pisati, which its configuration takes
// by number.

import { once } from "node:events";
import { createServer, type Server } from "node:net";

/** Listens on a free loopback port, which the server holds until closed. */
async function listen(): Promise<Server> {
  const server = createServer();
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  return server;
}

/** The port server listens on. */
function portOf(server: Server): number {
  const address = server.address();
  if (address === null || typeof address === "string") {
    throw new Error("a loopback listener has no port");
  }
  return address.port;
}

/**
 * Two loopback ports that were free a moment ago, and are not the same:
 * both are held while the other is found. Pisati's configuration takes
 * no port 0, so the suite picks its own, as the Go tests do.
 */
export async function freePorts(): Promise<[number, number]> {
  const servers = [await listen(), await listen()] as const;
  const ports: [number, number] = [portOf(servers[0]), portOf(servers[1])];
  await Promise.all(
    servers.map(async (server) => {
      server.close();
      await once(server, "close");
    }),
  );
  return ports;
}
