import { readThemeColors, readThemePreset } from "../src/scripts/theme-colors.ts";
import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import test from "node:test";

test("a dark rule before the light rule keeps each preset color in its own mode", () => {
  const css = `
    .dark:root[data-theme-preset="ocean"] { --primary: #111; }
    :root[data-theme-preset="ocean"] { --primary: #fff; }
  `;
  assert.deepEqual(readThemeColors(css, "ocean"), { light: "#fff", dark: "#111" });
});

test("preset colors accept single quotes and unquoted identifiers with optional whitespace", () => {
  const css = `
    :root[data-theme-preset='soft-pop'] { --primary: #abc; }
    .dark:root[ data-theme-preset = soft-pop ] { --primary: #def; }
    :root[data-theme-preset=soft-pop-extra] { --primary: red; }
    .preview :root[data-theme-preset='soft-pop'] { --primary: orange; }
  `;
  assert.deepEqual(readThemeColors(css, "soft-pop"), { light: "#abc", dark: "#def" });
});

test("quoted preset values can contain punctuation and unquoted identifiers can contain non-ASCII letters", () => {
  const css = `
    :root[data-theme-preset='soft.pop'] { --primary: #abc; }
    .dark:root[data-theme-preset = "soft.pop"] { --primary: #def; }
    :root[data-theme-preset='海洋'] { --primary: #123; }
    .dark:root[data-theme-preset=海洋] { --primary: #456; }
  `;
  assert.deepEqual(readThemeColors(css, "soft.pop"), { light: "#abc", dark: "#def" });
  assert.deepEqual(readThemeColors(css, "海洋"), { light: "#123", dark: "#456" });
});

test("a nonbreaking space belongs to the preset identifier", () => {
  const css = ":root[data-theme-preset=\u00a0soft-pop] { --primary: #abc; }";
  assert.deepEqual(readThemeColors(css, "soft-pop"), { light: "", dark: "" });
  assert.deepEqual(readThemeColors(css, "\u00a0soft-pop"), { light: "#abc", dark: "" });
});

test("escaped quotes and hexadecimal escapes match the decoded preset value", () => {
  const css = String.raw`
    /* label: Soft Pop */
    /* value: soft'pop */
    :root[data-theme-preset='soft\'pop'] { --primary: #abc; }
    .dark:root[data-theme-preset="soft\27 pop"] { --primary: #def; }
  `;
  assert.deepEqual(readThemePreset(css, "different.css").primary, { light: "#abc", dark: "#def" });
  assert.deepEqual(readThemeColors(css, "soft\\'pop"), { light: "", dark: "" });
});

test("preset metadata keeps nonbreaking spaces at both ends of a name", () => {
  const css = `
    /* label: Soft Pop */
    /* value: \u00a0soft-pop\u00a0 */
    :root[data-theme-preset='\u00a0soft-pop\u00a0'] { --primary: #abc; }
    .dark:root[data-theme-preset=soft-pop] { --primary: red; }
  `;
  const preset = readThemePreset(css, "different.css");
  assert.equal(preset.value, "\u00a0soft-pop\u00a0");
  assert.deepEqual(preset.primary, { light: "#abc", dark: "" });
});

test("invalid selectors cannot override a preset or stop its remaining colors from loading", () => {
  const css = String.raw`
    :root[data-theme-preset=soft\.pop] { --primary: #abc; }
    :root[data-theme-preset=soft.pop] { --primary: red; }
    :root[data-theme-preset="other"]! { --primary: orange; }
    .dark:root[data-theme-preset="soft.pop"] { --primary: #def; }
  `;
  assert.deepEqual(readThemeColors(css, "soft.pop"), { light: "#abc", dark: "#def" });
});

test("CSS string continuations and ASCII case flags work without folding non-ASCII letters", () => {
  const css = `
    :root[data-theme-preset='SOFT\\\r\n-É' i] { --primary: #abc; }
    .dark:root[data-theme-preset="soft\\\n-É"] { --primary: #def; }
    :root[data-theme-preset="soft-é" i] { --primary: red; }
    .dark:root[data-theme-preset="SOFT-É"] { --primary: orange; }
  `;
  assert.deepEqual(readThemeColors(css, "soft-É"), { light: "#abc", dark: "#def" });
});

test("root preset selectors allow reordered parts and HTML attribute names in either case", () => {
  const css = `
    [DATA-THEME-PRESET=neon]:root { --primary: #abc; }
    :root[data-theme-preset=neon].dark { --primary: #def; }
    .dark :root[data-theme-preset=neon] { --primary: red; }
    :root[data-theme-preset=neon].other { --primary: orange; }
    :root[data-theme-preset=NEON] { --primary: green; }
  `;
  assert.deepEqual(readThemeColors(css, "neon"), { light: "#abc", dark: "#def" });
});

test("a missing light color stays empty even with a comment and a later dark color", () => {
  const css = `
    :root[data-theme-preset="ocean"] { /* --primary: red; */ --primary-foreground: black; }
    .dark:root[data-theme-preset="ocean"] { --primary: #111; }
  `;
  assert.deepEqual(readThemeColors(css, "ocean"), { light: "", dark: "#111" });
});

test("a missing dark color cannot come from another rule or preset", () => {
  const css = `
    :root[data-theme-preset="ocean"] { --primary: #fff; }
    .dark:root[data-theme-preset="ocean"] { --background: black; }
    .swatch { --primary: red; }
    .dark:root[data-theme-preset="forest"] { --primary: green; }
  `;
  assert.deepEqual(readThemeColors(css, "ocean"), { light: "#fff", dark: "" });
});

test("print rules cannot override a top-level color or supply a missing one", () => {
  const css = `
    :root { --primary: #fff; }
    .dark:root[data-theme-preset="ocean"] { --primary: #111; }
    @media print {
      :root { --primary: black; }
      .dark { --primary: white; }
      :root[data-theme-preset="ocean"] { --primary: red; }
      .dark:root[data-theme-preset="ocean"] { --primary: green; }
    }
  `;
  assert.deepEqual(readThemeColors(css), { light: "#fff", dark: "" });
  assert.deepEqual(readThemeColors(css, "ocean"), { light: "", dark: "#111" });
});

test("the default colors come from the global :root and .dark rules", () => {
  const css = `
    :root { --primary: oklch(0.205 0 0); }
    .dark { --primary: oklch(0.922 0 0); }
    .dark:root[data-theme-preset="ocean"] { --primary: #111; }
  `;
  assert.deepEqual(readThemeColors(css), { light: "oklch(0.205 0 0)", dark: "oklch(0.922 0 0)" });
});

test("blank metadata fields fall back to the filename without consuming the next line", () => {
  const css = `
    /*
    label:
    value:
    */
    :root[data-theme-preset="ocean"] { --primary: #fff; }
    .dark:root[data-theme-preset="ocean"] { --primary: #111; }
  `;
  assert.deepEqual(readThemePreset(css, "ocean.css"), {
    label: "ocean",
    value: "ocean",
    primary: { light: "#fff", dark: "#111" },
  });
});

test("declarations and comments inside rules cannot supply preset metadata", () => {
  const css = `
    :root[data-theme-preset="forest"] {
      --chart-label: #123;
      --chart-value: #456;
      /* value: unrelated */
      --primary: #aca;
    }
    .dark:root[data-theme-preset="forest"] { --primary: #393; }
  `;
  assert.deepEqual(readThemePreset(css, "forest.css"), {
    label: "forest",
    value: "forest",
    primary: { light: "#aca", dark: "#393" },
  });
});

test("explicit comment metadata selects the preset independently of the filename", () => {
  const css = `
    /* label: Soft Pop */
    /* value: soft-pop */
    :root[data-theme-preset="soft-pop"] { --primary: #abc; }
    .dark:root[data-theme-preset="soft-pop"] { --primary: #def; }
  `;
  assert.deepEqual(readThemePreset(css, "different.css"), {
    label: "Soft Pop",
    value: "soft-pop",
    primary: { light: "#abc", dark: "#def" },
  });
});

// ── semantic status tokens ──────────────────────────────────────────────────

const read = (file) => readFileSync(new URL(`../src/${file}`, import.meta.url), "utf8");

/** The custom properties of one top-level rule, by its exact selector. */
function properties(css, selector) {
  const start = css.replace(/\r/g, "").indexOf(`\n${selector} {`);
  if (start < 0) return {};
  const body = css.slice(css.indexOf("{", start) + 1, css.indexOf("\n}", start));
  return Object.fromEntries([...body.matchAll(/--([\w-]+):\s*([^;]+);/g)].map((m) => [m[1], m[2].trim()]));
}

/** oklch() or #rrggbb to linear sRGB, clipped to the gamut. */
function linear(color) {
  const hex = /^#([\da-f]{6})$/i.exec(color);
  if (hex) {
    return [0, 2, 4].map((i) => {
      const c = Number.parseInt(hex[1].slice(i, i + 2), 16) / 255;
      return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
    });
  }
  const [L, C, H] = /^oklch\(([^)/]+)\)$/.exec(color)[1].trim().split(/\s+/).map(Number);
  const a = C * Math.cos((H * Math.PI) / 180);
  const b = C * Math.sin((H * Math.PI) / 180);
  const l = (L + 0.3963377774 * a + 0.2158037573 * b) ** 3;
  const m = (L - 0.1055613458 * a - 0.0638541728 * b) ** 3;
  const s = (L - 0.0894841775 * a - 1.291485548 * b) ** 3;
  return [
    4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
    -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
    -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s,
  ].map((c) => Math.min(1, Math.max(0, c)));
}

const encode = (c) => (c <= 0.0031308 ? c * 12.92 : 1.055 * c ** (1 / 2.4) - 0.055);
const decode = (c) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4);
/** `alpha` of `over` painted on `under`, blended in sRGB as browsers do. */
const blend = (over, under, alpha) => over.map((c, i) => decode(encode(c) * alpha + encode(under[i]) * (1 - alpha)));
const luminance = ([r, g, b]) => 0.2126 * r + 0.7152 * g + 0.0722 * b;
function contrast(a, b) {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

test("status colors read at 4.5:1 on a card, on a page and over their own tint in every preset", () => {
  const globals = read("app/globals.css");
  const base = { light: properties(globals, ":root"), dark: properties(globals, ".dark") };
  const themes = [["default", base.light, base.dark]];
  for (const file of readdirSync(new URL("../src/styles/presets/", import.meta.url))) {
    const css = read(`styles/presets/${file}`);
    const { value } = readThemePreset(css, file);
    themes.push([
      value,
      { ...base.light, ...properties(css, `:root[data-theme-preset="${value}"]`) },
      { ...base.dark, ...properties(css, `.dark:root[data-theme-preset="${value}"]`) },
    ]);
  }
  assert.equal(themes.length, 5);
  const low = [];
  for (const [name, ...modes] of themes) {
    modes.forEach((vars, i) => {
      const mode = i ? "dark" : "light";
      const check = (label, fg, bg) => {
        const ratio = contrast(fg, bg);
        if (ratio < 4.5) low.push(`${name}/${mode} ${label}: ${ratio.toFixed(2)}`);
      };
      for (const token of ["success", "warning", "danger", "info", "agent", "data"]) {
        const fg = linear(vars[token]);
        for (const surface of ["card", "background"]) {
          const bg = linear(vars[surface]);
          check(`${token} on ${surface}`, fg, bg);
          check(`${token} on its tint over ${surface}`, fg, blend(fg, bg, 0.12));
        }
      }
      check("critical", linear(vars["critical-foreground"]), linear(vars.critical));
    });
  }
  assert.deepEqual(low, []);
});

test("components take their colors from theme tokens and stay at 12px or larger", () => {
  const hues =
    "slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose";
  const palette = new RegExp(`(?<![\\w])[a-z]+-(?:${hues})-(?:50|[1-9]00|950)(?!\\w)`, "g");
  const tiny = /(?<![\w-])text-\[(?:\d|1[01])(?:\.\d+)?px\]/g;
  const src = new URL("../src/", import.meta.url);
  const found = [];
  for (const file of readdirSync(src, { recursive: true })) {
    if (!/\.tsx?$/.test(file)) continue;
    const code = readFileSync(new URL(file.split("/").map(encodeURIComponent).join("/"), src), "utf8");
    for (const [match] of [...code.matchAll(palette), ...code.matchAll(tiny)]) found.push(`${file}: ${match}`);
  }
  assert.deepEqual(found, []);
});
