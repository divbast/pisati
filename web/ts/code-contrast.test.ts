// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Every colour code.css gives highlighted code, chroma's pre and each of
// its token classes, meets WCAG 2.2's 4.5:1 for text (1.4.3) on the
// background it is shown on, the token's own or the pre's, in both
// schemes, each colour measured as a screen draws it: in 8-bit sRGB, each
// channel rounded to the nearest of its 256 steps. Every colour is light-dark() of two oklch() colours: the test
// fails on any other value, currentcolor among them, whose colour would
// depend on the page around the code.

import { expect, it } from "vite-plus/test";

import code from "../css/code.css?raw";

type Scheme = "light" | "dark";
type Rgb = readonly [number, number, number];
// A colour as code.css writes it: oklch's lightness (0 to 1), chroma
// and hue.
type Colour = readonly [number, number, number];
type Pair = Readonly<Record<Scheme, Colour>>;
type Rule = {
  readonly selector: string;
  readonly color: Pair | undefined;
  readonly background: Pair | undefined;
};

const oklch = String.raw`oklch\(\s*([\d.]+)%\s+([\d.]+)\s+([\d.]+)\s*\)`;
const lightDark = new RegExp(String.raw`^light-dark\(\s*${oklch}\s*,\s*${oklch}\s*\)$`, "u");
const rulePattern = /(\.chroma(?: \.[a-z0-9]+)?) \{([^}]*)\}/gu;
const declarationPattern = /([a-z-]+):\s*([^;]+);/gu;

// The two colours of a light-dark() value.
function pair(text: string): Pair {
  const m = lightDark.exec(text.trim());
  if (m === null) {
    throw new Error(`${text} is not light-dark() of two oklch() colours`);
  }
  const [, l1 = "", c1 = "", h1 = "", l2 = "", c2 = "", h2 = ""] = m;
  return {
    light: [Number(l1) / 100, Number(c1), Number(h1)],
    dark: [Number(l2) / 100, Number(c2), Number(h2)],
  };
}

// Every rule of code.css, with its colour and background.
function rules(css: string): Rule[] {
  return [...css.matchAll(rulePattern)].map(([, selector = "", body = ""]) => {
    const declared = new Map(
      [...body.matchAll(declarationPattern)].map(([, property = "", text = ""]) => [
        property,
        text,
      ]),
    );
    const color = declared.get("color");
    const background = declared.get("background-color");
    return {
      selector,
      color: color === undefined ? undefined : pair(color),
      background: background === undefined ? undefined : pair(background),
    };
  });
}

const all = rules(code);
const pre = all.find((r) => r.selector === ".chroma");
const tokens = all.filter((r) => r.selector !== ".chroma");

function clamp(v: number): number {
  return Math.min(1, Math.max(0, v));
}

// Linear sRGB of an oklch colour, by Björn Ottosson's OKLab matrices,
// each channel clipped to sRGB, as browsers show it.
function rgb([l, c, h]: Colour): Rgb {
  const a = c * Math.cos((h * Math.PI) / 180);
  const b = c * Math.sin((h * Math.PI) / 180);
  const lms = [
    (l + 0.3963377774 * a + 0.2158037573 * b) ** 3,
    (l - 0.1055613458 * a - 0.0638541728 * b) ** 3,
    (l - 0.0894841775 * a - 1.291485548 * b) ** 3,
  ] as const;
  return [
    clamp(4.0767416621 * lms[0] - 3.3077115913 * lms[1] + 0.2309699292 * lms[2]),
    clamp(-1.2684380046 * lms[0] + 2.6097574011 * lms[1] - 0.3413193965 * lms[2]),
    clamp(-0.0041960863 * lms[0] - 0.7034186147 * lms[1] + 1.707614701 * lms[2]),
  ];
}

// sRGB's transfer function and its inverse.
function encode(v: number): number {
  return v <= 0.0031308 ? 12.92 * v : 1.055 * v ** (1 / 2.4) - 0.055;
}

function decode(v: number): number {
  return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
}

// The linear sRGB of an oklch colour as an 8-bit screen draws it.
function drawn(c: Colour): Rgb {
  const [r, g, b] = rgb(c).map((v) => decode(Math.round(encode(v) * 255) / 255));
  return [r ?? 0, g ?? 0, b ?? 0];
}

function luminance([r, g, b]: Rgb): number {
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function ratio(fore: Colour, back: Colour): number {
  const a = luminance(drawn(fore));
  const b = luminance(drawn(back));
  return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
}

const schemes: readonly Scheme[] = ["light", "dark"];

it("code.css has chroma's pre with a colour and a background, and token rules", () => {
  expect(pre?.color).toBeDefined();
  expect(pre?.background).toBeDefined();
  expect(tokens.length).toBeGreaterThan(0);
});

it.each(all.map((r) => [r.selector, r] as const))("%s meets 4.5:1", (_, rule) => {
  if (pre?.color === undefined || pre.background === undefined) {
    throw new Error("code.css has no .chroma rule with a colour and a background");
  }
  for (const scheme of schemes) {
    const fore = (rule.color ?? pre.color)[scheme];
    const back = (rule.background ?? pre.background)[scheme];
    expect(ratio(fore, back), `${rule.selector} in the ${scheme} scheme`).toBeGreaterThanOrEqual(
      4.5,
    );
  }
});
