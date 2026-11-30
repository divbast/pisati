// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The script build's targets, from the browsers browserslist names.

// The engines build.target names, for each browser browserslist names
// that runs one. Opera and Samsung Internet run Chromium releases older
// than the Chrome of the same day, so they keep engines of their own.
const engines: Readonly<Record<string, string>> = {
  chrome: "chrome",
  and_chr: "chrome",
  edge: "edge",
  firefox: "firefox",
  and_ff: "firefox",
  safari: "safari",
  ios_saf: "ios",
  opera: "opera",
  samsung: "samsung",
};

// A browser version as major and minor numbers, compared as numbers, so
// that 17.10 comes after 17.4.
type Version = readonly [major: number, minor: number];

// The version browserslist writes, such as "132", "18.2" or the range
// "18.5-18.6", whose first version counts; none for one it gives no
// number, such as "TP".
function parseVersion(text: string): Version | undefined {
  const match = /^(\d+)(?:\.(\d+))?/u.exec(text);
  if (match === null) {
    return undefined;
  }
  return [Number(match[1]), Number(match[2] ?? "0")];
}

function older(a: Version, b: Version): boolean {
  return a[0] < b[0] || (a[0] === b[0] && a[1] < b[1]);
}

// The script build's targets, in the form build.target takes: the oldest
// version of each engine the browsers run.
export function scriptTargets(list: readonly string[]): string[] {
  const oldest = new Map<string, Version>();
  for (const browser of list) {
    const [name = "", text = ""] = browser.split(" ");
    const engine = engines[name];
    const version = parseVersion(text);
    if (engine === undefined || version === undefined) {
      continue;
    }
    const seen = oldest.get(engine);
    if (seen === undefined || older(version, seen)) {
      oldest.set(engine, version);
    }
  }
  return [...oldest]
    .map(
      ([engine, [major, minor]]: readonly [string, Version]) =>
        `${engine}${major}${minor === 0 ? "" : `.${minor}`}`,
    )
    .toSorted();
}
