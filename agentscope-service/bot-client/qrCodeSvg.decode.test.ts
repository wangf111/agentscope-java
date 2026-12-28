import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { createRequire } from "node:module";
import { fileURLToPath, pathToFileURL } from "node:url";
import ts from "typescript";

const here = path.dirname(fileURLToPath(import.meta.url));
const require = createRequire(import.meta.url);

function loadDecoder() {
  const jsQRMod = require("jsqr");
  return jsQRMod.default || jsQRMod;
}

async function loadQrComponent() {
  const src = fs.readFileSync(path.join(here, "src/QrCodeSvg.tsx"), "utf8");
  const js = ts.transpileModule(src, {
    compilerOptions: {
      module: ts.ModuleKind.ESNext,
      target: ts.ScriptTarget.ES2022,
      jsx: ts.JsxEmit.ReactJSX,
    },
    fileName: "QrCodeSvg.tsx",
  }).outputText;
  const outDir = fs.mkdtempSync(path.join(os.tmpdir(), "qr-decode-"));
  // The transpiled module imports "react"; link this package's node_modules so
  // resolution stays inside bot-client instead of walking up from the temp dir.
  try {
    fs.symlinkSync(path.join(here, "node_modules"), path.join(outDir, "node_modules"), "dir");
    const out = path.join(outDir, "QrCodeSvg.mjs");
    fs.writeFileSync(out, js);
    const mod = await import(pathToFileURL(out).href + "?t=" + Date.now());
    return { mod, outDir };
  } catch (err) {
    fs.rmSync(outDir, { recursive: true, force: true });
    throw err;
  }
}

function svgToPixels(svg: string, scale = 8) {
  const view = svg.match(/viewBox="0 0 (\d+) (\d+)"/);
  if (!view) throw new Error("missing viewBox");
  const modules = Number(view[1]);
  const width = modules * scale;
  const pixels = new Uint8ClampedArray(width * width * 4);
  for (let i = 0; i < pixels.length; i += 4) {
    pixels[i] = 255;
    pixels[i + 1] = 255;
    pixels[i + 2] = 255;
    pixels[i + 3] = 255;
  }
  const pathMatch = svg.match(/ d="([^"]*)"/);
  if (!pathMatch) throw new Error("missing path");
  const re = /M(\d+) (\d+)h1v1h-1z/g;
  let m: RegExpExecArray | null;
  while ((m = re.exec(pathMatch[1]))) {
    const x = Number(m[1]);
    const y = Number(m[2]);
    for (let dy = 0; dy < scale; dy++) {
      for (let dx = 0; dx < scale; dx++) {
        const idx = ((y * scale + dy) * width + (x * scale + dx)) * 4;
        pixels[idx] = 0;
        pixels[idx + 1] = 0;
        pixels[idx + 2] = 0;
      }
    }
  }
  return { data: pixels, width, height: width, modules };
}

test("QrCodeSvg version 7 and 8 SVG decode back to the same placeholder link", async () => {
  const React = (await import("react")).default;
  const { renderToStaticMarkup } = await import("react-dom/server");
  const { mod, outDir } = await loadQrComponent();
  const { QrCodeSvg } = mod;
  try {
  const jsQR = loadDecoder();
  const cases = [
    { name: "version7", value: "https://example.invalid/oauth/device?code=" + "A".repeat(110), version: 7 },
    { name: "version8", value: "https://example.invalid/oauth/device?code=" + "B".repeat(140), version: 8 },
  ];
  for (const item of cases) {
    const svg = renderToStaticMarkup(React.createElement(QrCodeSvg, { value: item.value }));
    const img = svgToPixels(svg);
    const version = ((img.modules - 8) - 17) / 4;
    assert.equal(version, item.version, item.name + " version");
    const decoded = jsQR(img.data, img.width, img.height)?.data ?? null;
    assert.equal(decoded, item.value);
  }
  } finally {
    fs.rmSync(outDir, { recursive: true, force: true });
  }
});
