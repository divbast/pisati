// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// A fake OpenID Connect provider for one browser test, on a loopback port:
// discovery, its key, an authorize endpoint that signs its one user in at
// once, and a token endpoint that exchanges each code once, for the
// client secret and the PKCE verifier its challenge was made from. It
// signs ES256 with node:crypto, so the suite adds no dependency. It is a
// test's alone, and never leaves the machine.

import {
  createHash,
  generateKeyPairSync,
  randomBytes,
  sign,
  timingSafeEqual,
  type KeyObject,
} from "node:crypto";
import { once } from "node:events";
import { createServer, type Server } from "node:http";

/** The client the fake knows Pisati as. */
export const clientID = "pisati";

/** The fake's one user: its subject, the username it suggests, its amr. */
export interface User {
  readonly subject: string;
  readonly preferred: string;
  readonly amr: readonly string[];
}

/** A fake provider, serving. */
export interface Provider {
  /** Its issuer, which discovery names and every ID token holds. */
  readonly issuer: string;
  /** The client secret it gave Pisati. */
  readonly secret: string;
  /** The name Pisati shows for it. */
  readonly name: string;
  /** How many codes it has exchanged. */
  readonly exchanged: () => number;
  /** Stops it. */
  readonly close: () => Promise<void>;
}

/**
 * A request, as the fake reads it: the part of Node's IncomingMessage it
 * uses, readonly, so that the handler takes no mutable type.
 */
interface Request {
  readonly method?: string | undefined;
  readonly url?: string | undefined;
  readonly headers: Readonly<Record<string, string | readonly string[] | undefined>>;
  readonly on: (event: "data" | "end" | "error", listener: (chunk: unknown) => void) => unknown;
}

/** An answer, as the fake writes it: the part of ServerResponse it uses. */
interface Answer {
  readonly writeHead: (status: number, headers: Readonly<Record<string, string>>) => unknown;
  readonly end: (body?: string) => unknown;
}

/** What an authorize request asked for, kept until its code is exchanged. */
interface Grant {
  readonly redirect: string;
  readonly challenge: string;
  readonly nonce: string;
}

/** base64url without padding, as JOSE writes it. */
function b64url(data: string): string {
  return Buffer.from(data).toString("base64url");
}

/** Reads req's body, at most 64 KiB, as text. */
function bodyOf(req: Request): Promise<string> {
  return new Promise((resolve, reject) => {
    let body = "";
    req.on("data", (chunk) => {
      body += String(chunk);
      if (body.length > 65_536) {
        reject(new Error("a request's body is too large"));
      }
    });
    req.on("end", () => {
      resolve(body);
    });
    req.on("error", reject);
  });
}

/** Whether a and b are the same, in constant time. */
function same(a: string, b: string): boolean {
  const x = Buffer.from(a);
  const y = Buffer.from(b);
  return x.length === y.length && timingSafeEqual(x, y);
}

/** Answers res with status and the JSON of body, which no cache keeps. */
function json(res: Answer, status: number, body: unknown): void {
  res.writeHead(status, { "content-type": "application/json", "cache-control": "no-store" });
  res.end(JSON.stringify(body));
}

/** The fake provider, as its server's handler sees it. */
class Fake {
  readonly #user: User;
  readonly #key: KeyObject;
  readonly #jwk: Readonly<Record<string, unknown>>;
  readonly secret = randomBytes(24).toString("base64url");
  readonly #grants = new Map<string, Grant>();
  issuer = "";
  exchanged = 0;

  constructor(user: User) {
    const { privateKey, publicKey } = generateKeyPairSync("ec", { namedCurve: "P-256" });
    this.#user = user;
    this.#key = privateKey;
    this.#jwk = {
      ...publicKey.export({ format: "jwk" }),
      kid: "fake-key",
      alg: "ES256",
      use: "sig",
    };
  }

  /** Answers one request. */
  serve(req: Request, res: Answer): void {
    const url = new URL(req.url ?? "/", this.issuer);
    const route = `${req.method ?? ""} ${url.pathname}`;
    if (route === "GET /.well-known/openid-configuration") {
      json(res, 200, this.#discovery());
    } else if (route === "GET /keys") {
      json(res, 200, { keys: [this.#jwk] });
    } else if (route === "GET /authorize") {
      this.#authorize(url, res);
    } else if (route === "POST /token") {
      this.#token(req, res).catch(() => {
        json(res, 500, { error: "server_error" });
      });
    } else {
      json(res, 404, { error: "not_found" });
    }
  }

  /** The discovery document. */
  #discovery(): Readonly<Record<string, unknown>> {
    return {
      issuer: this.issuer,
      authorization_endpoint: `${this.issuer}/authorize`,
      token_endpoint: `${this.issuer}/token`,
      jwks_uri: `${this.issuer}/keys`,
      response_types_supported: ["code"],
      subject_types_supported: ["public"],
      id_token_signing_alg_values_supported: ["ES256"],
      code_challenge_methods_supported: ["S256"],
      token_endpoint_auth_methods_supported: ["client_secret_basic"],
      authorization_response_iss_parameter_supported: true,
    };
  }

  /** Signs the user in at once, and sends the browser back with a code. */
  #authorize(url: URL, res: Answer): void {
    const q = url.searchParams;
    if (q.get("response_type") !== "code" || q.get("code_challenge_method") !== "S256") {
      json(res, 400, { error: "invalid_request" });
      return;
    }
    const code = randomBytes(16).toString("base64url");
    const redirect = q.get("redirect_uri") ?? "";
    this.#grants.set(code, {
      redirect,
      challenge: q.get("code_challenge") ?? "",
      nonce: q.get("nonce") ?? "",
    });
    const back = new URL(redirect);
    back.searchParams.set("code", code);
    back.searchParams.set("state", q.get("state") ?? "");
    back.searchParams.set("iss", this.issuer);
    res.writeHead(302, { location: back.toString() });
    res.end();
  }

  /** Whether req authenticates as Pisati, with the client secret. */
  #client(req: Request): boolean {
    const header = req.headers["authorization"];
    const basic = (typeof header === "string" ? header : "").replace(/^Basic /u, "");
    const [id, key] = Buffer.from(basic, "base64").toString("utf8").split(":");
    return id === clientID && key !== undefined && same(decodeURIComponent(key), this.secret);
  }

  /** Exchanges a code once, for the verifier its challenge was made from. */
  async #token(req: Request, res: Answer): Promise<void> {
    if (!this.#client(req)) {
      json(res, 401, { error: "invalid_client" });
      return;
    }
    const form = new URLSearchParams(await bodyOf(req));
    const code = form.get("code") ?? "";
    const grant = this.#grants.get(code);
    this.#grants.delete(code);
    const challenge = createHash("sha256")
      .update(form.get("code_verifier") ?? "")
      .digest("base64url");
    if (
      grant === undefined ||
      form.get("grant_type") !== "authorization_code" ||
      form.get("redirect_uri") !== grant.redirect ||
      challenge !== grant.challenge
    ) {
      json(res, 400, { error: "invalid_grant" });
      return;
    }
    this.exchanged += 1;
    json(res, 200, {
      access_token: randomBytes(16).toString("base64url"),
      token_type: "Bearer",
      expires_in: 300,
      id_token: this.#idToken(grant.nonce),
    });
  }

  /** The user's ID token, for nonce, signed ES256. */
  #idToken(nonce: string): string {
    const now = Math.floor(Date.now() / 1000);
    const header = b64url(JSON.stringify({ alg: "ES256", kid: "fake-key", typ: "JWT" }));
    const payload = b64url(
      JSON.stringify({
        iss: this.issuer,
        aud: clientID,
        sub: this.#user.subject,
        exp: now + 300,
        iat: now,
        auth_time: now,
        nonce,
        preferred_username: this.#user.preferred,
        amr: this.#user.amr,
      }),
    );
    const signature = sign("sha256", Buffer.from(`${header}.${payload}`), {
      key: this.#key,
      dsaEncoding: "ieee-p1363",
    });
    return `${header}.${payload}.${signature.toString("base64url")}`;
  }
}

/** The loopback port server listens on. */
function portOf(server: Server): number {
  const address = server.address();
  if (address === null || typeof address === "string") {
    throw new Error("the fake provider has no port");
  }
  return address.port;
}

/** Starts a fake provider on a free loopback port, whose one user is user. */
export async function startProvider(user: User): Promise<Provider> {
  const fake = new Fake(user);
  const server = createServer(fake.serve.bind(fake));
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  fake.issuer = `http://127.0.0.1:${portOf(server)}`;
  return {
    issuer: fake.issuer,
    secret: fake.secret,
    name: "Example ID",
    exchanged: () => fake.exchanged,
    close: async () => {
      server.closeAllConnections();
      server.close();
      await once(server, "close");
    },
  };
}
