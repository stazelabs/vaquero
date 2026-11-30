#!/bin/sh
# Builds the vendored Markdown editor, internal/web/static/vendor/editor.min.js,
# from entry.js and the exact CodeMirror versions package-lock.json pins, and
# writes the licence of every npm package in the bundle to
# internal/legal/vendor/codemirror/{package}.txt (an @scope/name package as
# @scope/name.txt). Run it only to update the bundle: `make editor`, which
# needs npm and the network (npm ci). Nothing else runs it; the gate uses the
# committed files. After a rebuild, list any new package in scripts/notices
# and run make gen (TestEditorBundleListed says which).
set -eu
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
out="$root/internal/web/static/vendor/editor.min.js"
lic="$root/internal/legal/vendor/codemirror"
meta=$(mktemp)
trap 'rm -f "$meta"' EXIT

cd "$here"
# No install scripts run: esbuild's binary comes from its platform package
# (an optional dependency), and its postinstall only checks it.
npm ci --no-audit --no-fund --ignore-scripts
./node_modules/.bin/esbuild entry.js --bundle --minify --format=iife --global-name=vqCM \
  --target=es2020 --legal-comments=none --metafile="$meta" \
  --banner:js="/*! Vaquero editor: CodeMirror 6 (MIT); licences at /about/licenses */" \
  --outfile="$out"

# The packages with code in the bundle, from esbuild's metafile.
rm -rf "$lic"
mkdir -p "$lic"
node -e '
const fs = require("fs"), path = require("path");
const [meta, lic] = process.argv.slice(1);
const m = JSON.parse(fs.readFileSync(meta, "utf8"));
// name -> its directory; the last node_modules in a path names the
// package, so a nested copy is credited to itself, not to its parent.
const used = new Map();
for (const o of Object.values(m.outputs))
  for (const [file, v] of Object.entries(o.inputs)) {
    const r = file.match(/^(.*node_modules\/((@[^/]+\/)?[^/]+))\//);
    if (!r || v.bytesInOutput === 0) continue;
    if (used.has(r[2]) && used.get(r[2]) !== r[1])
      throw new Error("two copies of " + r[2] + " bundled: " + used.get(r[2]) + " and " + r[1]);
    used.set(r[2], r[1]);
  }
for (const name of [...used.keys()].sort()) {
  const dir = used.get(name);
  const file = fs.readdirSync(dir).find((f) => /^licen[cs]e/i.test(f));
  if (!file) throw new Error("no licence file in " + dir);
  const dest = path.join(lic, name + ".txt");
  fs.mkdirSync(path.dirname(dest), { recursive: true });
  fs.writeFileSync(dest, fs.readFileSync(path.join(dir, file), "utf8").replace(/\r\n/g, "\n"));
  const v = JSON.parse(fs.readFileSync(path.join(dir, "package.json"), "utf8")).version;
  console.log(name + " " + v);
}
' "$meta" "$lic"
