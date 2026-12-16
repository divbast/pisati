// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// pisati serve, run for one browser test: started from the binary just
// browser builds, with an environment of its own, on free loopback ports,
// with the accounts the test asks for, given a setup token unless the
// test asks for none, and stopped as an engine stops the image.

import { spawn, type ChildProcess } from "node:child_process";
import { once } from "node:events";
import { mkdir, open, readFile, rm, stat } from "node:fs/promises";
import { join } from "node:path";

import { providerOf, type OIDC } from "./oidc.ts";
import { freePorts, gopherEnvironment } from "./ports.ts";
import { setupTokenOf, type SetUp } from "./setuptoken.ts";
import { run, seed, type Ran, type User } from "./users.ts";

/**
 * The host a test's Pisati is served at, which its base URL names:
 * "127.0.0.1", as most tests' is; or "localhost", a domain name, as a
 * passkey's ceremony needs, which a browser refuses on an address.
 */
export type Host = "127.0.0.1" | "localhost";

/** A Pisati serving one test. */
export interface Pisati {
  /** Where it serves its pages, and the base URL it is set to. */
  readonly url: string;
  /**
   * The setup token it was given, as the operator gives it to the
   * visitor: 32 random bytes in base64; "" when it was given none.
   */
  readonly setupToken: string;
  /**
   * Runs a pisati command with args, from the same binary and in the same
   * environment, beside the serve that runs, as the operator runs one,
   * and resolves once it ends.
   */
  readonly run: (args: readonly string[]) => Promise<Ran>;
  /** Resolves to what it has logged so far, one JSON record a line. */
  readonly logged: () => Promise<string>;
  /** The path of its database, which a test that seeds what no page makes writes to. */
  readonly database: string;
}

/** An environment Pisati runs in. */
type Env = Readonly<Record<string, string>>;

/** How long Pisati has to answer /healthz once started. */
const startWithin = 10_000;
/** How long Pisati has to stop once told: its 8 s drain, and a margin. */
const stopWithin = 15_000;
/** How often /healthz is asked while Pisati starts. */
const pollEvery = 25;
/** How many times serve draws ports for Pisati, as one may be taken. */
const portTries = 3;
/** What Pisati says when a port it was given to listen on is taken. */
const portTaken = "because another process already uses it";

/** Resolves once delay milliseconds have passed. */
async function sleep(delay: number): Promise<void> {
  await new Promise((resolve) => {
    setTimeout(resolve, delay);
  });
}

/** Whether child has exited. */
function exited(child: ChildProcess): boolean {
  return child.exitCode !== null || child.signalCode !== null;
}

/** Whether healthz answers 200 now. */
async function healthy(healthz: string): Promise<boolean> {
  try {
    const response = await fetch(healthz, { signal: AbortSignal.timeout(1000) });
    return response.status === 200;
  } catch {
    return false;
  }
}

/**
 * Waits until healthz answers 200 while child still runs, failing when
 * child exits first or the deadline, a time as Date.now() gives it,
 * passes. child is asked of before and after each answer: a port another
 * test's Pisati holds answers healthz too, and a child that lost the race
 * for it has exited.
 */
async function waitUntilHealthy(
  child: ChildProcess,
  healthz: string,
  deadline: number,
): Promise<void> {
  if (exited(child)) {
    throw new Error(`pisati serve exited before it was healthy, with ${describeExit(child)}`);
  }
  if ((await healthy(healthz)) && !exited(child)) {
    return;
  }
  if (exited(child)) {
    throw new Error(`pisati serve exited before it was healthy, with ${describeExit(child)}`);
  }
  if (Date.now() > deadline) {
    throw new Error(`pisati serve was not healthy within ${startWithin} ms`);
  }
  await sleep(pollEvery);
  await waitUntilHealthy(child, healthz, deadline);
}

/** pisati serve, started, and the error it reported since, if any. */
interface Started {
  readonly child: ChildProcess;
  readonly fault: () => unknown;
}

/**
 * Starts pisati serve from binary with env alone, writing to the file
 * descriptor log. It fails with what kept the process from starting,
 * such as a binary that is not there, which would otherwise be an error
 * event no one hears, and end the worker. Once started, the one error a
 * process reports is a signal it could not be sent: fault keeps it, so
 * that the stop that then fails can say why.
 */
async function start(
  binary: string,
  env: Readonly<Record<string, string>>,
  log: number,
): Promise<Started> {
  const child = spawn(binary, ["serve"], { env, stdio: ["ignore", log, log] });
  let fault: unknown;
  child.on("error", (error: unknown) => {
    fault = error;
  });
  try {
    await once(child, "spawn");
  } catch (error) {
    throw new Error(`pisati serve could not start from ${binary}`, { cause: error });
  }
  return { child, fault: () => fault };
}

/** How child ended, as a failure message names it. */
function describeExit(child: ChildProcess): string {
  return child.signalCode === null ? `exit code ${child.exitCode}` : `signal ${child.signalCode}`;
}

/**
 * Stops child with SIGTERM, as an engine stops the image, and fails
 * unless it exits 0 within stopWithin; one that does not is killed. A
 * child that has exited already has nothing to stop: whoever found it
 * gone said so.
 */
async function stop(child: ChildProcess): Promise<void> {
  if (exited(child)) {
    return;
  }
  const exit = once(child, "exit");
  child.kill("SIGTERM");
  const timer = AbortSignal.timeout(stopWithin);
  const late = once(timer, "abort");
  await Promise.race([exit, late]);
  if (!exited(child)) {
    child.kill("SIGKILL");
    await exit;
    throw new Error(`pisati serve did not stop within ${stopWithin} ms of SIGTERM`);
  }
  if (child.exitCode !== 0) {
    throw new Error(`pisati serve stopped with ${describeExit(child)}`);
  }
}

/** The Pisati use gets: at url, given token, running binary in env, logging in dir. */
function served(url: string, token: string, binary: string, env: Env, dir: string): Pisati {
  return {
    database: join(dir, "state", "pisati.db"),
    url,
    setupToken: token,
    run: (args) => run(binary, args, env),
    logged: () => readFile(join(dir, "pisati.log"), "utf8"),
  };
}

/**
 * What a test asks of its Pisati: its users, whether it is given a setup
 * token, the host its base URL names, the OIDC provider it signs in with,
 * if any, whether Gopher is on, and settings of its own, as environment
 * variables, such as PISATI_SITE_MODE.
 */
export type Given = Readonly<{
  users: readonly User[];
  setUp: SetUp;
  host: Host;
  oidc: OIDC | null;
  gopher: boolean;
  environment: Env;
}>;

/**
 * Runs pisati serve from binary in dir, for use, then stops it. Its
 * environment is only what it is given here: the base URL, both
 * listeners on loopback, the state directory, an empty configuration
 * directory, so that it reads nothing from /etc/pisati or the suite's
 * own environment, the setup token setUp gives it, if any, and the OIDC
 * provider oidc names, if any, Gopher on a third loopback port, drawn
 * with the other two, when gopher is set, and the settings environment
 * gives, such as PISATI_SITE_MODE. Its base URL names host, and it
 * listens on 127.0.0.1 whatever host is. What it logs goes to pisati.log
 * in dir. It starts with users, which seed writes into its database
 * first, with browserseed from seeder.
 */
export async function serve(
  binary: string,
  seeder: string,
  dir: string,
  given: Given,
  use: (p: Pisati) => Promise<void>,
): Promise<void> {
  const configuration = join(dir, "configuration");
  await mkdir(configuration, { mode: 0o700 });
  const setup = await setupTokenOf(given.setUp, dir);
  const provider = await providerOf(given.oidc, dir);
  const base = { CONFIGURATION_DIRECTORY: configuration, ...setup.env, ...provider };
  const log = await open(join(dir, "pisati.log"), "w", 0o600);
  try {
    const { child, fault, url, env } = await launch(binary, seeder, dir, given, base, log.fd, 1);
    try {
      await use(served(url, setup.token, binary, env, dir));
      if (exited(child)) {
        throw new Error(`pisati serve stopped during the test, with ${describeExit(child)}`);
      }
    } finally {
      await stop(child).catch((error: unknown) => {
        const reported = fault();
        throw reported === undefined
          ? error
          : new Error("pisati serve could not be stopped", { cause: reported });
      });
    }
  } finally {
    await log.close();
  }
}

/**
 * Draws three loopback ports, seeds a new state directory in dir with
 * given's users, and starts pisati serve with base and the settings that
 * name the ports, until it is healthy, logging to the descriptor log. Another process can take a port
 * between its draw and Pisati's listen, as Linux draws the source ports
 * of outgoing connections from the same range: Pisati then says so in
 * log and exits, and the ports are drawn again, up to portTries times.
 */
async function launch(
  binary: string,
  seeder: string,
  dir: string,
  given: Given,
  base: Env,
  log: number,
  attempt: number,
): Promise<Started & { readonly url: string; readonly env: Env }> {
  const [publicPort, internalPort, gopherPort] = await freePorts();
  const url = `http://${given.host}:${publicPort}`;
  const state = join(dir, "state");
  await rm(state, { recursive: true, force: true });
  await mkdir(state, { mode: 0o700 });
  const env = {
    ...base,
    PISATI_SERVER_BASE_URL: url,
    PISATI_SERVER_LISTEN: `127.0.0.1:${publicPort}`,
    PISATI_SERVER_INTERNAL_LISTEN: `127.0.0.1:${internalPort}`,
    PISATI_STORAGE_STATE_DIR: state,
    ...(given.gopher ? gopherEnvironment(gopherPort) : {}),
    ...given.environment,
  };
  await seed(binary, seeder, env, state, given.users);
  const from = (await stat(join(dir, "pisati.log"))).size;
  const started = await start(binary, env, log);
  try {
    await waitUntilHealthy(
      started.child,
      `http://127.0.0.1:${internalPort}/healthz`,
      Date.now() + startWithin,
    );
  } catch (error) {
    const said = (await readFile(join(dir, "pisati.log"))).subarray(from).toString("utf8");
    if (attempt < portTries && exited(started.child) && said.includes(portTaken)) {
      return launch(binary, seeder, dir, given, base, log, attempt + 1);
    }
    await stop(started.child).catch(() => null);
    throw error;
  }
  return { ...started, url, env };
}
