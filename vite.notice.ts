// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The legal notice a script bundle starts with, which vite.config.ts adds
// to each bundle that holds a package's code or data: the terms each
// package's licence and its data's sources ask every copy to carry.

import { readFileSync } from "node:fs";

// A package a bundle holds code or data of, as its package.json names it.
interface BundledPackage {
  readonly name: string;
  readonly version: string;
  readonly license: string;
  readonly dir: string;
}

// The files beside a package.json that hold the terms a copy of the
// package must carry with it: its licence, and the notices its data's
// sources ask for.
const termsFiles = [
  "LICENSE",
  "LICENSE.md",
  "LICENSE.txt",
  "LICENSE-MIT.txt",
  "NOTICE.md",
  "THIRD_PARTY_LICENSES.md",
] as const;

// The folder of the licence texts that addedTerms names, which a package
// does not ship: from the repository's root, where the build runs, as the
// config's other paths are.
export const noticesDir = "web/notices/";

// A source of a package's data: the dictionaries, and keyboard graphs,
// the package ships from it, by the names it exports them under, and
// what the source asks a copy to say.
interface DataSource {
  readonly data: readonly string[];
  readonly says: string;
}

// The terms a package's own files leave out, which its notice adds after
// them: each source of its data, and the files of noticesDir that hold
// the text of each licence a copy must carry.
interface AddedTerms {
  readonly sources: readonly DataSource[];
  readonly texts: readonly string[];
}

// The MIT licence of zxcvbn-ts, whose packages ship none.
const zxcvbnLicence = "zxcvbn-ts.txt";

// The dictionaries of wordSequences.json, which @zxcvbn-ts/language-en
// ships each under its own name.
const wordSequences = [
  "cardinalNumbers-en",
  "ordinalNumbers-en",
  "daysOfWeek-en",
  "months-en",
  "seasons-en",
  "timePeriods-en",
  "rainbowColors-en",
  "directions-en",
  "intermediateDirections-en",
  "sizeProgression-en",
  "militaryAlphabet-en",
  "planets-en",
  "zodiacSigns-en",
  "chineseZodiac-en",
] as const;

// The added terms of each package that needs them, by its name.
export const addedTerms: Readonly<Record<string, AddedTerms>> = {
  "@zxcvbn-ts/core": { sources: [], texts: [zxcvbnLicence] },
  "@zxcvbn-ts/language-common": {
    sources: [
      {
        data: ["azerty", "dvorak", "jcuken", "keypad", "keypadMac", "qwerty", "qwertz"],
        says: "adjacencyGraphs.json: part of zxcvbn-ts, under the MIT licence of zxcvbn-ts.txt below.",
      },
      {
        data: ["passwords-common"],
        says:
          "passwords.json: from Mark Burnett's ten million passwords, which he placed in the public domain, " +
          "as NOTICE.md says.",
      },
      {
        data: ["diceware-common"],
        says:
          "diceware.json: the wordlist of the Electronic Frontier Foundation, under the Creative Commons " +
          "Attribution 4.0 International licence, https://creativecommons.org/licenses/by/4.0/, as NOTICE.md says, " +
          "taken from diceware, https://github.com/dmuth/diceware, by Douglas T. Muth, under the Apache License " +
          "2.0 of diceware.txt below, https://www.apache.org/licenses/LICENSE-2.0.",
      },
    ],
    texts: [zxcvbnLicence, "diceware.txt"],
  },
  "@zxcvbn-ts/language-en": {
    sources: [
      {
        data: ["commonWords-en"],
        says:
          "commonWords.json: from OpenSubtitles 2024, via OPUS, by Helsinki-NLP, as NOTICE.md says, under the " +
          "Open Data Commons Attribution License 1.0, https://opendatacommons.org/licenses/by/1-0/.",
      },
      {
        data: ["firstnames-en"],
        says:
          "firstnames.json: from random-name, https://github.com/dominictarr/random-name, by Dominic Tarr, " +
          "under the MIT licence of random-name.txt below. Its names are from the Moby Word Lists by Grady " +
          "Ward, which he placed in the public domain, https://www.gutenberg.org/ebooks/3201.",
      },
      {
        data: ["lastnames-en"],
        says:
          "lastnames.json: from lib/last-names.txt of arincli, https://github.com/arineng/arincli, by the " +
          "American Registry for Internet Numbers, under the Apache License 2.0 of arincli.txt below, " +
          "https://www.apache.org/licenses/LICENSE-2.0.",
      },
      {
        data: ["wikipedia-en"],
        says:
          "wikipedia.json: words counted in the English Wikipedia, https://en.wikipedia.org/, whose text is " +
          "by Wikipedia's contributors, under the Creative Commons Attribution-ShareAlike 4.0 International " +
          "licence, https://creativecommons.org/licenses/by-sa/4.0/.",
      },
      {
        data: wordSequences,
        says: "wordSequences.json: part of zxcvbn-ts, under the MIT licence of zxcvbn-ts.txt below.",
      },
    ],
    texts: [zxcvbnLicence, "random-name.txt", "arincli.txt"],
  },
};

// The package a module of a bundle comes from, by its id: the directory
// after its path's last node_modules/, a scope and a name, or a name;
// none for a module of the repository's own.
function packageDir(id: string): string | undefined {
  const at = id.lastIndexOf("/node_modules/");
  if (at < 0) {
    return undefined;
  }
  const start = at + "/node_modules/".length;
  const parts = id.slice(start).split("/");
  const length = parts[0]?.startsWith("@") === true ? 2 : 1;
  if (parts.length <= length) {
    return undefined;
  }
  return id.slice(0, start) + parts.slice(0, length).join("/");
}

// Whether value is a JSON object, as a package.json holds.
function isObject(value: unknown): value is Readonly<Record<string, unknown>> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

// The name, version and licence that a package.json's text gives.
function bundledPackage(dir: string, manifest: string): BundledPackage {
  const parsed: unknown = JSON.parse(manifest);
  const field = (key: string): string => {
    const value = isObject(parsed) ? parsed[key] : undefined;
    if (typeof value === "string") {
      return value;
    }
    throw new Error(`${dir}/package.json names no ${key}`);
  };
  return { name: field("name"), version: field("version"), license: field("license"), dir };
}

// The sections added gives a package's notice: what its data's sources
// ask, then each licence text it names, read from noticesDir through read.
// A text that is not there is refused: the notice would lack it.
function addedSections(
  name: string,
  added: AddedTerms | undefined,
  read: (path: string) => string | undefined,
): string[] {
  if (added === undefined) {
    return [];
  }
  const texts = added.texts.map((file) => {
    const text = read(`${noticesDir}${file}`);
    if (text === undefined || text.trim() === "") {
      throw new Error(`${noticesDir}${file} is not there, and the notice of ${name} needs it`);
    }
    return `${file}:\n\n${text.trim()}`;
  });
  const sources =
    added.sources.length === 0 ? [] : ["Its data's sources:", ...added.sources.map((s) => s.says)];
  return [...sources, ...texts];
}

// Refuses the dictionaries, and keyboard graphs, the package name ships,
// by the names in shipped, when addedTerms names no source of one of them:
// a release of the package that adds data would otherwise reach every
// visitor without its source or licence in the notice. The error names
// each such dictionary.
export function checkSourcesNamed(name: string, shipped: readonly string[]): void {
  const named = new Set(addedTerms[name]?.sources.flatMap((s) => s.data));
  const unnamed = shipped.filter((data) => !named.has(data));
  if (unnamed.length > 0) {
    throw new Error(
      `${name} ships ${unnamed.join(", ")}, which the bundle's notice names no source of: add the ` +
        "source and licence of each to addedTerms in vite.notice.ts",
    );
  }
}

// The legal notice a bundle starts with, for the modules ids holds, read
// through read, which gives a file's text or nothing when there is none:
// for each package of node_modules the bundle holds, in the order of
// their names, its name, version and licence, the text of each terms file
// it ships, and the terms addedTerms adds for it. A bundle of the
// repository's code alone has none. It is a comment the minifier never
// sees, as it is added after.
export function legalNotice(
  ids: readonly string[],
  read: (path: string) => string | undefined,
): string {
  const dirs = new Set(ids.map((id) => packageDir(id)).filter((dir) => dir !== undefined));
  const packages = [...dirs]
    .map((dir) => {
      const manifest = read(`${dir}/package.json`);
      if (manifest === undefined) {
        throw new Error(`${dir} holds no package.json`);
      }
      return bundledPackage(dir, manifest);
    })
    .toSorted((a, b) => a.name.localeCompare(b.name, "en"));
  if (packages.length === 0) {
    return "";
  }
  const sections = packages.map((p) => {
    const terms = termsFiles.flatMap((file) => {
      const text = read(`${p.dir}/${file}`);
      return text === undefined || text.trim() === "" ? [] : [`${file}:\n\n${text.trim()}`];
    });
    const added = addedSections(p.name, addedTerms[p.name], read);
    if (
      !terms.some((term) => term.startsWith("LICENSE")) &&
      (addedTerms[p.name]?.texts.length ?? 0) === 0
    ) {
      throw new Error(`${p.name} has no licence text`);
    }
    return [`${p.name} ${p.version}, licensed ${p.license}.`, ...terms, ...added].join("\n\n");
  });
  const body = ["This file bundles these packages:", ...sections].join("\n\n");
  // Nothing in the terms may end the comment early.
  return `/*!\n${body.replaceAll("*/", "* /")}\n*/`;
}

// A file's text, or nothing when there is no such file.
export function readIfThere(path: string): string | undefined {
  try {
    return readFileSync(path, "utf8");
  } catch {
    return undefined;
  }
}
