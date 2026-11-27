// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { expect, it, vi } from "vite-plus/test";

import type { ConfigEnv } from "vite-plus";

import paths from "./internal/config/testdata/dev-certificate-paths.json";
import viteURLs from "./internal/config/testdata/dev-vite-urls.json";

import { certificateFiles, devCertificate, devHTTPS, scriptTargets } from "./vite.config.ts";
import { devServerURL } from "./vite.devserver.ts";
import { legalNotice } from "./vite.notice.ts";

it("targets the oldest version of each engine, comparing versions as numbers", () => {
  expect(
    scriptTargets([
      "chrome 157",
      "chrome 132",
      "and_chr 157",
      "safari 17.10",
      "safari 17.4",
      "ios_saf 18.5-18.6",
      "ios_saf 18.2",
      "opera 115",
      "samsung 28",
      "safari TP",
      "op_mini all",
    ]),
  ).toEqual(["chrome132", "ios18.2", "opera115", "safari17.4", "samsung28"]);
});

it("finds the dev server where PISATI_DEV_VITE_URL points, an empty one counting as unset", () => {
  expect(devServerURL({}).href).toBe("http://localhost:5173/");
  expect(devServerURL({ PISATI_DEV_VITE_URL: "" }).href).toBe("http://localhost:5173/");
  expect(devServerURL({ PISATI_DEV_VITE_URL: "https://[::1]:5174" }).href).toBe(
    "https://[::1]:5174/",
  );
});

// A case of the table Pisati's config test reads too: its URL whole, or,
// when it holds user information, in parts, so that no credential-shaped
// string sits in the table; base is the base URL beside it, and a case
// whose verdict hangs on that is pisatiOnly, as Vite never reads it.
interface DevViteURL {
  readonly url?: string | undefined;
  readonly scheme?: string | undefined;
  readonly user?: string | undefined;
  readonly password?: string | undefined;
  readonly host?: string | undefined;
  readonly base?: string | undefined;
  readonly pisatiOnly?: boolean | undefined;
  readonly valid: boolean;
}

const devViteURLs: readonly DevViteURL[] = viteURLs;

// The URL a case gives, assembled from its parts when it has them.
function assembled({ url, scheme, user, password, host }: DevViteURL): string {
  if (user === undefined) {
    return url ?? "";
  }
  return `${scheme ?? ""}://${user}${password === undefined ? "" : `:${password}`}@${host ?? ""}`;
}

// What of a case's user information an error must not hold: the user,
// the password and the two as a URL joins them, for each it has.
function userInfo({ user, password }: DevViteURL): string[] {
  return [
    ...(user === undefined || user === "" ? [] : [user]),
    ...(password === undefined ? [] : [password, `${user ?? ""}:${password}`]),
  ];
}

// Each URL of the table, but for those whose verdict hangs on the base
// URL, so that Vite refuses PISATI_DEV_VITE_URL exactly when Pisati
// refuses dev.vite_url, and never repeats it, as it may hold a password.
it.each(devViteURLs.filter(({ pisatiOnly }) => pisatiOnly !== true))(
  "takes PISATI_DEV_VITE_URL %j as Pisati takes dev.vite_url",
  (testCase: DevViteURL) => {
    const url = assembled(testCase);
    const check = (): URL => devServerURL({ PISATI_DEV_VITE_URL: url });
    if (testCase.valid) {
      expect(check).not.toThrow();
      return;
    }
    expect(check).toThrow("PISATI_DEV_VITE_URL: ");
    for (const part of [url, ...userInfo(testCase)]) {
      expect(check).not.toThrow(part);
    }
  },
);

// The rule holds for every command: vp check, vp build and Vitest load
// this configuration as vp dev does, so it refuses to load with each URL
// of the table Vite refuses, and its error holds none of the value. An
// environment variable cannot hold a NUL byte, so a URL with one is
// checked through devServerURL alone, above.
it.each(
  devViteURLs.filter(
    (testCase) =>
      !testCase.valid && testCase.pisatiOnly !== true && !assembled(testCase).includes("\u0000"),
  ),
)("refuses to load the configuration with PISATI_DEV_VITE_URL %j", async (testCase: DevViteURL) => {
  const url = assembled(testCase);
  vi.stubEnv("PISATI_DEV_VITE_URL", url);
  vi.resetModules();
  try {
    const loading = import("./vite.config.ts");
    await expect(loading).rejects.toThrow("PISATI_DEV_VITE_URL: ");
    const message = await loading.then(() => "", String);
    for (const part of [url, ...userInfo(testCase)]) {
      expect(message).not.toContain(part);
    }
  } finally {
    vi.unstubAllEnvs();
    vi.resetModules();
  }
});

it("serves https from the certificate and key the variables name", () => {
  const https = new URL("https://localhost:5174");
  const both = {
    PISATI_DEV_VITE_CERT_FILE: "/certs/c.pem",
    PISATI_DEV_VITE_KEY_FILE: "/certs/k.pem",
  };
  expect(devCertificate(https, both)).toEqual({ cert: "/certs/c.pem", key: "/certs/k.pem" });
  // Used only with https, and otherwise left alone.
  expect(devCertificate(new URL("http://localhost:5173"), both)).toBeUndefined();
  expect(devCertificate(new URL("http://localhost:5173"), {})).toBeUndefined();
});

it.each<[string, Readonly<Record<string, string>>, RegExp]>([
  [
    "no key",
    { PISATI_DEV_VITE_CERT_FILE: "/certs/c.pem" },
    /^(?!.*CERT_FILE).*PISATI_DEV_VITE_KEY_FILE/u,
  ],
  [
    "an empty certificate",
    { PISATI_DEV_VITE_CERT_FILE: "", PISATI_DEV_VITE_KEY_FILE: "/k.pem" },
    /PISATI_DEV_VITE_CERT_FILE/u,
  ],
  ["neither", {}, /PISATI_DEV_VITE_CERT_FILE.*PISATI_DEV_VITE_KEY_FILE/u],
])("refuses an https dev server with %s, naming what is missing", (_case, env, message) => {
  expect(() => devCertificate(new URL("https://localhost:5174"), env)).toThrow(message);
});

// Each path of the table Pisati's config test reads too, so that Pisati and
// Vite agree on what a certificate or key path may be: a valid one is
// accepted in either variable, and any other refused, whenever it is set
// and whatever the dev server, without its value in the error, since it
// may be the key itself, pasted by mistake.
it.each(paths)("takes %j as Pisati does", ({ path, valid }: Readonly<(typeof paths)[number]>) => {
  for (const name of ["PISATI_DEV_VITE_CERT_FILE", "PISATI_DEV_VITE_KEY_FILE"]) {
    const check = (): void => {
      certificateFiles({ [name]: path });
    };
    if (valid) {
      expect(check).not.toThrow();
      continue;
    }
    expect(check).toThrow(name);
    if (path !== "") {
      expect(check).not.toThrow(path);
    }
  }
});

it("accepts no certificate variables at all", () => {
  expect(() => {
    certificateFiles({});
  }).not.toThrow();
});

// Only vp dev starts the dev server, so only it needs the certificate
// files and reads them: vp build, Vitest's test mode and vp preview never do.
it.each<[string, ConfigEnv]>([
  ["vp build", { command: "build", mode: "production" }],
  ["vp test", { command: "serve", mode: "test" }],
  ["vp preview", { command: "serve", mode: "production", isPreview: true }],
])("never needs or reads the certificate for %s", (_case, configEnv) => {
  const reads: string[] = [];
  const record = (path: string): string => {
    reads.push(path);
    return path;
  };
  expect(devHTTPS(configEnv, new URL("https://localhost:5174"), {}, record)).toBeUndefined();
  expect(reads).toEqual([]);
});

function read(path: string): string {
  return `read ${path}`;
}

it("reads the certificate for vp dev, and refuses to start without it", () => {
  const dev: ConfigEnv = { command: "serve", mode: "development" };
  const https = new URL("https://localhost:5174");
  expect(() => devHTTPS(dev, https, {}, read)).toThrow("PISATI_DEV_VITE_CERT_FILE");
  expect(
    devHTTPS(
      dev,
      https,
      { PISATI_DEV_VITE_CERT_FILE: "/c.pem", PISATI_DEV_VITE_KEY_FILE: "/k.pem" },
      read,
    ),
  ).toEqual({ cert: "read /c.pem", key: "read /k.pem" });
  expect(devHTTPS(dev, new URL("http://localhost:5173"), {}, read)).toBeUndefined();
});

// The rule holds for every command: the configuration itself, which vp
// check, vp test and vp build load as vp dev does, refuses to load.
it("refuses to load the configuration with a malformed certificate variable", async () => {
  vi.stubEnv("PISATI_DEV_VITE_KEY_FILE", "certs/localhost-key.pem");
  vi.resetModules();
  try {
    await expect(import("./vite.config.ts")).rejects.toThrow("PISATI_DEV_VITE_KEY_FILE");
  } finally {
    vi.unstubAllEnvs();
    vi.resetModules();
  }
});

// The files a fake node_modules holds, by path, as legalNotice reads them.
function files(entries: Readonly<Record<string, string>>): (path: string) => string | undefined {
  return (path) => entries[path];
}

it("gives a bundle of the repository's code alone no notice", () => {
  expect(legalNotice(["/src/web/ts/main.ts", "\0rolldown/runtime.js"], files({}))).toBe("");
});

it("starts a bundle with the terms of each package it holds, in the order of their names", () => {
  const nm = "/src/node_modules/.pnpm";
  const scoped = `${nm}/@scope+data@2.0.0/node_modules/@scope/data`;
  const plain = `${nm}/lev@1.0.0/node_modules/lev`;
  const notice = legalNotice(
    [
      "/src/web/ts/password.ts",
      `${scoped}/dist/index.mjs`,
      `${plain}/mod.js`,
      `${scoped}/dist/words.json.mjs`,
    ],
    files({
      [`${scoped}/package.json`]: '{"name": "@scope/data", "version": "2.0.0", "license": "MIT"}',
      [`${scoped}/NOTICE.md`]: "Data from a source that asks to be named.\n",
      [`${plain}/package.json`]: '{"name": "lev", "version": "1.0.0", "license": "MIT"}',
      [`${plain}/LICENSE.md`]: "MIT License\n\nCopyright (c) 2020 Someone\n",
    }),
  );
  expect(notice).toBe(
    [
      "/*!",
      "This file bundles these packages:",
      "",
      "@scope/data 2.0.0, licensed MIT.",
      "",
      "NOTICE.md:",
      "",
      "Data from a source that asks to be named.",
      "",
      "lev 1.0.0, licensed MIT.",
      "",
      "LICENSE.md:",
      "",
      "MIT License",
      "",
      "Copyright (c) 2020 Someone",
      "*/",
    ].join("\n"),
  );
});

it("keeps a terms file from ending the notice early", () => {
  const dir = "/src/node_modules/odd";
  const notice = legalNotice(
    [`${dir}/index.js`],
    files({
      [`${dir}/package.json`]: '{"name": "odd", "version": "1.0.0", "license": "MIT"}',
      [`${dir}/LICENSE`]: "a comment ends with */ here",
    }),
  );
  expect(notice.indexOf("*/")).toBe(notice.length - 2);
  expect(notice).toContain("a comment ends with * / here");
});

it("refuses a package without its package.json, or one that names no licence", () => {
  const dir = "/src/node_modules/bare";
  expect(() => legalNotice([`${dir}/index.js`], files({}))).toThrow(`${dir} holds no package.json`);
  expect(() =>
    legalNotice(
      [`${dir}/index.js`],
      files({ [`${dir}/package.json`]: '{"name": "bare", "version": "1.0.0"}' }),
    ),
  ).toThrow(`${dir}/package.json names no license`);
});
