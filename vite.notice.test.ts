// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { realpathSync } from "node:fs";

import { expect, it } from "vite-plus/test";

import { adjacencyGraphs, dictionary as commonData } from "@zxcvbn-ts/language-common";
import { dictionary as englishData } from "@zxcvbn-ts/language-en";

import {
  addedTerms,
  checkSourcesNamed,
  legalNotice,
  noticesDir,
  readIfThere,
} from "./vite.notice.ts";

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
      [`${scoped}/LICENSE.md`]: "MIT terms",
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
      "LICENSE.md:",
      "",
      "MIT terms",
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

it("adds the sources and the licence texts a package's own files leave out", () => {
  const dir = "/src/node_modules/@zxcvbn-ts/language-en";
  const notice = legalNotice(
    [`${dir}/dist/index.mjs`],
    files({
      [`${dir}/package.json`]:
        '{"name": "@zxcvbn-ts/language-en", "version": "4.1.2", "license": "MIT"}',
      [`${noticesDir}zxcvbn-ts.txt`]: "the MIT licence of zxcvbn-ts\n",
      [`${noticesDir}random-name.txt`]: "the MIT licence of random-name\n",
      [`${noticesDir}arincli.txt`]: "the Apache License 2.0\n",
    }),
  );
  const sources = (addedTerms["@zxcvbn-ts/language-en"]?.sources ?? []).map((s) => s.says);
  expect(sources).toHaveLength(5);
  expect(notice).toBe(
    [
      "/*!",
      "This file bundles these packages:",
      "",
      "@zxcvbn-ts/language-en 4.1.2, licensed MIT.",
      "",
      "Its data's sources:",
      "",
      sources.join("\n\n"),
      "",
      "zxcvbn-ts.txt:",
      "",
      "the MIT licence of zxcvbn-ts",
      "",
      "random-name.txt:",
      "",
      "the MIT licence of random-name",
      "",
      "arincli.txt:",
      "",
      "the Apache License 2.0",
      "*/",
    ].join("\n"),
  );
});

it("refuses a notice whose licence text is not there", () => {
  const dir = "/src/node_modules/@zxcvbn-ts/core";
  expect(() =>
    legalNotice(
      [`${dir}/dist/index.mjs`],
      files({
        [`${dir}/package.json`]:
          '{"name": "@zxcvbn-ts/core", "version": "4.3.0", "license": "MIT"}',
      }),
    ),
  ).toThrow(`${noticesDir}zxcvbn-ts.txt is not there, and the notice of @zxcvbn-ts/core needs it`);
});

// The id of a module of the installed package name, as the bundler gives
// it: under the real path pnpm keeps the package at, from the repository's
// root, where the tests run.
function installed(name: string): string {
  return `${realpathSync(`node_modules/${name}`)}/dist/index.mjs`;
}

it("gives the installed dictionaries the terms of each of their sources", () => {
  const notice = legalNotice(
    ["@zxcvbn-ts/core", "@zxcvbn-ts/language-common", "@zxcvbn-ts/language-en"].map((name) =>
      installed(name),
    ),
    readIfThere,
  );
  for (const says of [
    "https://opendatacommons.org/licenses/by/1-0/",
    "https://creativecommons.org/licenses/by/4.0/",
    "https://creativecommons.org/licenses/by-sa/4.0/",
    "https://www.apache.org/licenses/LICENSE-2.0",
    "https://www.gutenberg.org/ebooks/3201",
    "Copyright (c) 2012-2016 Dan Wheeler and Dropbox, Inc.\nCopyright (c) 2021 @zxcvbn-ts",
    "Copyright (c) 2012 'Dominic Tarr'",
    "https://github.com/dmuth/diceware, by Douglas T. Muth, under the Apache License 2.0 of diceware.txt below",
    "diceware.txt:\n",
    "Copyright 2015-2023 Douglas T. Muth",
    "Apache License\n                           Version 2.0, January 2004",
    "Any redistribution of this package must retain this notice.",
  ]) {
    expect(notice).toContain(says);
  }
  // zxcvbn-ts's licence, once for each of its three packages.
  expect(notice.split("zxcvbn-ts.txt:\n").length - 1).toBe(3);
});

it("names a source for every dictionary the installed language packages ship", () => {
  expect(() => {
    checkSourcesNamed("@zxcvbn-ts/language-common", [
      ...Object.keys(commonData),
      ...Object.keys(adjacencyGraphs),
    ]);
  }).not.toThrow();
  expect(() => {
    checkSourcesNamed("@zxcvbn-ts/language-en", Object.keys(englishData));
  }).not.toThrow();
});

it("refuses a dictionary the notice names no source of, naming it", () => {
  expect(() => {
    checkSourcesNamed("@zxcvbn-ts/language-en", ["commonWords-en", "dogBreeds-en"]);
  }).toThrow(
    "@zxcvbn-ts/language-en ships dogBreeds-en, which the bundle's notice names no source of: add the " +
      "source and licence of each to addedTerms in vite.notice.ts",
  );
  expect(() => {
    checkSourcesNamed("@zxcvbn-ts/language-xx", ["words-xx"]);
  }).toThrow("@zxcvbn-ts/language-xx ships words-xx");
});

it("refuses a package with no licence file and no added text", () => {
  const dir = "/src/node_modules/bare";
  const manifest = '{"name":"bare","version":"1","license":"MIT"}';
  expect(() =>
    legalNotice(
      [`${dir}/index.js`],
      files({ [`${dir}/package.json`]: manifest, [`${dir}/NOTICE.md`]: "Just an attribution." }),
    ),
  ).toThrow("bare has no licence text");
});

it("includes a package's LICENSE-MIT.txt in the bundle", () => {
  const dir = "/src/node_modules/punycode.js";
  const notice = legalNotice(
    [`${dir}/punycode.es6.js`],
    files({
      [`${dir}/package.json`]: '{"name":"punycode.js","version":"2.3.1","license":"MIT"}',
      [`${dir}/LICENSE-MIT.txt`]: "MIT terms",
    }),
  );
  expect(notice).toContain("LICENSE-MIT.txt:\n\nMIT terms");
});
