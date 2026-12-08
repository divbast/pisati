// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// A site that federates must be at a name over https with no port, which
// no listener of the suite is: the listeners are plain HTTP on loopback
// ports. So the Pisati of a test that names an origin is set to that
// address, and the browser reaches it there through a front the test
// process runs: an HTTP proxy that tunnels the browser's https requests
// to a TLS server of the front's own, with a certificate made for the run,
// which the browser is told to accept, and that hands each request to
// Pisati as it came. The pages, their cookies, redirects and policies are
// what a browser gets from Pisati at that address.

import { execFileSync } from "node:child_process";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import {
  IncomingMessage,
  ServerResponse,
  createServer as createHTTP,
  request as sendHTTP,
  type Server,
} from "node:http";
import { createServer as createTLS } from "node:https";
import { Socket, connect } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";

/** A front: the proxy the browser is given, which stops with close. */
export interface Front {
  /** The proxy's address, as a browser's proxy setting takes it. */
  readonly proxy: string;
  /** Stops the front and drops what it holds open. */
  readonly close: () => Promise<void>;
}

/** Makes a self-signed certificate and its key for host in dir, as PEM text. */
async function certificate(
  dir: string,
  host: string,
): Promise<Readonly<{ key: string; cert: string }>> {
  execFileSync("openssl", [
    "req",
    "-x509",
    "-newkey",
    "ec",
    "-pkeyopt",
    "ec_paramgen_curve:prime256v1",
    "-nodes",
    "-days",
    "1",
    "-subj",
    `/CN=${host}`,
    "-addext",
    `subjectAltName=DNS:${host}`,
    "-keyout",
    join(dir, "key.pem"),
    "-out",
    join(dir, "cert.pem"),
  ]);
  return {
    key: await readFile(join(dir, "key.pem"), "utf8"),
    cert: await readFile(join(dir, "cert.pem"), "utf8"),
  };
}

/** Resolves once server listens on a free loopback port, with that port. */
async function listen(server: Server): Promise<number> {
  await new Promise<void>((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", resolve);
  });
  const address = server.address();
  if (address === null || typeof address === "string") {
    throw new Error("a server that listens has no port");
  }
  return address.port;
}

/** Resolves once server has stopped. */
async function stop(server: Server): Promise<void> {
  server.closeAllConnections();
  await new Promise<void>((resolve) => {
    server.close(() => {
      resolve();
    });
  });
}

/**
 * Returns the handler of the front's TLS server: it gives each request to
 * Pisati at target, as it came, and gives Pisati's answer back as it is.
 */
function forwarding(target: string): (incoming: unknown, answer: unknown) => void {
  const url = new URL(target);
  return (incoming, answer) => {
    if (!(incoming instanceof IncomingMessage) || !(answer instanceof ServerResponse)) {
      return;
    }
    const outgoing = sendHTTP(
      {
        host: url.hostname,
        port: url.port,
        method: incoming.method ?? "GET",
        path: incoming.url ?? "/",
        headers: incoming.headers,
      },
      (reply: unknown) => {
        if (reply instanceof IncomingMessage) {
          answer.writeHead(reply.statusCode ?? 502, reply.rawHeaders);
          reply.pipe(answer);
        }
      },
    );
    outgoing.on("error", () => {
      answer.destroy();
    });
    incoming.pipe(outgoing);
  };
}

/**
 * Starts a front for the site at origin, whose Pisati listens at target:
 * a URL such as http://127.0.0.1:8080.
 */
export async function startFront(origin: string, target: string): Promise<Front> {
  const dir = await mkdtemp(join(tmpdir(), "pisati-front-"));
  const sockets = new Set<Socket>();
  try {
    const { key, cert } = await certificate(dir, new URL(origin).hostname);
    const tls = createTLS({ key, cert }, forwarding(target));
    const tlsPort = await listen(tls);
    const proxy = createHTTP();
    proxy.on("connect", (_request: unknown, client: unknown, head: unknown) => {
      if (!(client instanceof Socket) || !(head instanceof Uint8Array)) {
        return;
      }
      const upstream = connect(tlsPort, "127.0.0.1", () => {
        client.write("HTTP/1.1 200 Connection Established\r\n\r\n");
        upstream.write(head);
        upstream.pipe(client);
        client.pipe(upstream);
      });
      sockets.add(client).add(upstream);
      const drop = (): void => {
        client.destroy();
        upstream.destroy();
        sockets.delete(client);
        sockets.delete(upstream);
      };
      client.on("error", drop).on("close", drop);
      upstream.on("error", drop).on("close", drop);
    });
    const proxyPort = await listen(proxy);
    return {
      proxy: `http://127.0.0.1:${proxyPort}`,
      close: async () => {
        for (const each of sockets) {
          each.destroy();
        }
        await Promise.all([stop(proxy), stop(tls)]);
        await rm(dir, { recursive: true, force: true });
      },
    };
  } catch (error) {
    await rm(dir, { recursive: true, force: true });
    throw error;
  }
}
