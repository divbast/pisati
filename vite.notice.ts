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
  "NOTICE.md",
  "THIRD_PARTY_LICENSES.md",
] as const;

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

// The legal notice a bundle starts with, for the modules ids holds, read
// through read, which gives a file's text or nothing when there is none:
// for each package of node_modules the bundle holds, in the order of
// their names, its name, version and licence, and the text of each terms
// file it ships. A bundle of the repository's code alone has none. It is
// a comment the minifier never sees, as it is added after.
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
      return text === undefined ? [] : [`${file}:\n\n${text.trim()}`];
    });
    return [`${p.name} ${p.version}, licensed ${p.license}.`, ...terms].join("\n\n");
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
