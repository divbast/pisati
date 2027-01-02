// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Free loopback ports for a test's Pisati, which its configuration takes
// by number.

import { randomInt } from "node:crypto";
import { once } from "node:events";
import { createServer, type Server } from "node:net";

/**
 * The ports listen draws from: below those Linux and macOS give to a
 * listener on port 0 and to each outgoing connection, by default, so that
 * no other process is given one between the draw and Pisati's listen.
 */
const firstPort = 20_000;
const endPort = 32_768;

/** How often listen draws before it gives up. */
const maxDraws = 100;

/**
 * Listens on a loopback port drawn at random, which the server holds
 * until closed. A port in use is drawn again; any other failure is the
 * caller's.
 */
async function listen(draw = 1): Promise<Server> {
  const server = createServer();
  server.listen(randomInt(firstPort, endPort), "127.0.0.1");
  try {
    await once(server, "listening");
  } catch (error) {
    if (
      draw < maxDraws &&
      error instanceof Error &&
      "code" in error &&
      error.code === "EADDRINUSE"
    ) {
      return listen(draw + 1);
    }
    throw error;
  }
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
 * Three loopback ports that were free a moment ago, none the same as
 * another: all are held while the others are found. Pisati's
 * configuration takes no port 0, so the suite picks its own, as the Go
 * tests do: the public and internal listeners', and Gopher's, when it is
 * on.
 */
export async function freePorts(): Promise<[number, number, number]> {
  const servers = [await listen(), await listen(), await listen()] as const;
  const ports: [number, number, number] = [
    portOf(servers[0]),
    portOf(servers[1]),
    portOf(servers[2]),
  ];
  await Promise.all(
    servers.map(async (server) => {
      server.close();
      await once(server, "close");
    }),
  );
  return ports;
}

/**
 * The settings that turn Gopher on, as environment variables: listening
 * on the loopback port given, as readers are told to reach it at
 * example.org, on port 70, with a contact address.
 */
export function gopherEnvironment(port: number): Readonly<Record<string, string>> {
  return {
    PISATI_GOPHER_LISTEN: `127.0.0.1:${port}`,
    PISATI_GOPHER_HOST: "example.org",
    PISATI_GOPHER_PORT: "70",
    PISATI_GOPHER_CONTACT: "me@example.org",
  };
}
