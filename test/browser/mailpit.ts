// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The mail relay a browser test's Pisati sends through: Mailpit, run in a
// container under the engine, ENGINE, docker unless it says podman, with
// a certificate that an authority made for the run signs, so that Pisati
// connects as it does to any relay: over implicit TLS, signed in, with
// the authority named in smtp.ca_file. Nothing of the authority outlives
// the run. The messages Pisati sent are read back through Mailpit's API
// (mailbox.ts).

import { randomBytes } from "node:crypto";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { sleep, mailbox, type Mail } from "./mailbox.ts";
import { run } from "./users.ts";

/**
 * The Mailpit image the suite runs, by tag and digest. It is the one pin
 * of Mailpit in this repository: Renovate moves it (renovate.json), and
 * the acceptance suite reads it from here.
 */
export const mailpitImage =
  "axllent/mailpit:v1.34.1@sha256:1c0beb8db617aa61841cfcbb166529a6c246f606059038e3b0bf08d609fbfb3d";

/** The engine that runs the container: ENGINE, docker unless it says podman. */
export type Engine = "docker" | "podman";

/** Reads the engine from the value of ENGINE, "" or unset for docker. */
export function engineOf(value: string | undefined): Engine {
  if (value === undefined || value === "" || value === "docker") {
    return "docker";
  }
  if (value === "podman") {
    return "podman";
  }
  throw new Error(`ENGINE is ${JSON.stringify(value)}, not docker or podman`);
}

/** How long Mailpit has to answer once started, in milliseconds. */
const startWithin = 30_000;

/** The user name Pisati signs in to the relay with: Mailpit takes any. */
const relayUser = "pisati";

/** What this process's environment holds, as the engine's command needs it. */
function inherited(): Record<string, string> {
  const own: Record<string, string> = {};
  for (const [name, value] of Object.entries(process.env)) {
    if (value !== undefined) {
      own[name] = value;
    }
  }
  return own;
}

/** Runs the engine with args, and returns what it printed; it fails when the engine does. */
async function engineRuns(engine: Engine, args: readonly string[]): Promise<string> {
  const ran = await run(engine, args, inherited());
  if (ran.code !== 0) {
    throw new Error(`${engine} ${args.join(" ")} exited ${ran.code}, saying: ${ran.said.trim()}`);
  }
  return ran.stdout.trim();
}

/** The host port the engine mapped to port of container. */
async function mappedPort(engine: Engine, container: string, port: string): Promise<number> {
  const line = (await engineRuns(engine, ["port", container, port])).split("\n")[0] ?? "";
  const found = /:(\d+)$/u.exec(line);
  if (found?.[1] === undefined) {
    throw new Error(`the engine's port line ${JSON.stringify(line)} names no port`);
  }
  return Number(found[1]);
}

/** Waits until Mailpit's API at base answers, or fails once deadline, a time as Date.now() gives it, has passed. */
async function waitUntilReady(base: string, deadline: number): Promise<void> {
  const ready = await fetch(`${base}/livez`, { signal: AbortSignal.timeout(1000) }).then(
    (response) => response.ok,
    () => false,
  );
  if (ready) {
    return;
  }
  if (Date.now() > deadline) {
    throw new Error(`Mailpit did not answer within ${startWithin} ms`);
  }
  await sleep(100);
  await waitUntilReady(base, deadline);
}

/** The arguments of the engine's run that starts Mailpit named name, with the files of dir. */
function runArgs(name: string, dir: string): string[] {
  return [
    "run",
    "--detach",
    "--rm",
    "--name",
    name,
    "--publish",
    "127.0.0.1::1025",
    "--publish",
    "127.0.0.1::8025",
    "--volume",
    `${dir}:/certs:ro,z`,
    // Podman has no registry to search for a short name.
    `docker.io/${mailpitImage}`,
    "--smtp-tls-cert",
    "/certs/cert.pem",
    "--smtp-tls-key",
    "/certs/key.pem",
    "--smtp-require-tls",
    "--smtp-auth-accept-any",
    "--smtp-disable-rdns",
  ];
}

/** The settings that give Pisati the relay that listens on smtp, with the files of dir. */
function environmentOf(smtp: number, dir: string): Record<string, string> {
  return {
    PISATI_SMTP_HOST: "127.0.0.1",
    PISATI_SMTP_PORT: String(smtp),
    PISATI_SMTP_SECURITY: "tls",
    PISATI_SMTP_USERNAME: relayUser,
    PISATI_SMTP_PASSWORD_FILE: join(dir, "relay-password"),
    PISATI_SMTP_SENDER: "site@example.org",
    PISATI_SMTP_RATE: "6000",
    PISATI_SMTP_CA_FILE: join(dir, "ca.pem"),
  };
}

/**
 * Makes the authority and certificate Mailpit serves with, and the file
 * that holds the password Pisati signs in with, in dir, with seeder,
 * browserseed.
 */
async function prepare(seeder: string, dir: string): Promise<void> {
  const made = await run(seeder, ["ca", dir, "127.0.0.1"], {});
  if (made.code !== 0) {
    throw new Error(`browserseed ca exited ${made.code}, saying: ${made.said.trim()}`);
  }
  await writeFile(join(dir, "relay-password"), `${randomBytes(18).toString("base64url")}\n`, {
    mode: 0o600,
  });
}

/**
 * Starts Mailpit under engine, with what prepare made in dir, requiring
 * TLS from its first byte and taking any sign-in, on loopback ports the
 * engine picks, and returns the relay and the container to stop.
 */
async function start(
  engine: Engine,
  seeder: string,
  dir: string,
): Promise<{ readonly mail: Mail; readonly container: string }> {
  await prepare(seeder, dir);
  const name = `pisati-mailpit-${randomBytes(6).toString("hex")}`;
  const container = await engineRuns(engine, runArgs(name, dir));
  try {
    const [smtp, api] = await Promise.all([
      mappedPort(engine, container, "1025/tcp"),
      mappedPort(engine, container, "8025/tcp"),
    ]);
    const base = `http://127.0.0.1:${api}`;
    await waitUntilReady(base, Date.now() + startWithin);
    return { mail: mailbox(base, environmentOf(smtp, dir)), container };
  } catch (error) {
    await engineRuns(engine, ["rm", "--force", container]).catch(() => "");
    throw error;
  }
}

/**
 * Runs use with the relay a test with mail on sends through, started under
 * engine, with files made in a directory of its own by seeder; use gets
 * none for a test with mail off. The relay is stopped, and its directory
 * removed, once use ends.
 */
export async function withMail(
  on: boolean,
  engine: Engine,
  seeder: string,
  use: (mail: Mail | null) => Promise<void>,
): Promise<void> {
  if (!on) {
    await use(null);
    return;
  }
  const dir = await mkdtemp(join(tmpdir(), "pisati-mail-"));
  try {
    const { mail, container } = await start(engine, seeder, dir);
    try {
      await use(mail);
    } finally {
      await engineRuns(engine, ["rm", "--force", container]);
    }
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
}
