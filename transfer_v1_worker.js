// Small adapter for an installed, approved PC reader. No network, session
// store or module discovery here. Keys and attachment data use stdin only.
"use strict";
const readline = require("node:readline");
const fs = require("node:fs");
const path = require("node:path");
const reader = require(process.argv[1]);
const result = (payload) => {
  const line = JSON.stringify(payload) + "\n";
  if (Buffer.byteLength(line) > 8 * 1024 * 1024) {
    process.stdout.write('{"error":"size"}\n');
  } else {
    process.stdout.write(line);
  }
};
let opened = false;
function unpack(req) {
  if (opened || ![0, 1].includes(req.format)) throw new Error();
  opened = true;
  const input = path.resolve(req.input);
  const output = path.resolve(req.output);
  if (!path.isAbsolute(req.input) || !path.isAbsolute(req.output) ||
      path.dirname(input) !== path.dirname(output) || fs.existsSync(output)) {
    throw new Error();
  }
  const key = Buffer.from(req.key, "base64");
  try {
    if (!key.length || key.length > 64) throw new Error();
    let state, count = 0;
    if (req.format === 1) {
      fs.mkdirSync(output, {mode: 0o700});
      state = reader.decompressAndDecryptDb_V2(
        input, output + path.sep, key.toString("hex").toUpperCase(),
        () => { if (++count === 1 || count % 16 === 0) result({progress: count}); }
      );
    } else {
      state = reader.decompressAndDecryptDb(input, output, key.toString("base64"));
    }
    if (!state || state.result !== 0) {
      result({error: "open", code: Number.isSafeInteger(state?.result) ? state.result : -1});
      return;
    }
    result({ok: true, count});
  } finally {
    key.fill(0);
  }
}
function parse(req) {
  if (!opened || !Array.isArray(req.blobs) || req.blobs.length > 256) throw new Error();
  const items = req.blobs.map((item) => {
    if (!item) return null;
    const raw = Buffer.from(item, "base64");
    try {
      const item = reader.parseBinNet(raw);
      // A rejected BinNet belongs only to its own row. Preserve its
      // position so no later attachment can slide into another message.
      if (Number.isInteger(item?.result) && item.result > 0) return null;
      if (!item || item.result !== 0 || !item.data) throw new Error();
      return item.data;
    } finally {
      raw.fill(0);
    }
  });
  result({ok: true, items});
}
if (["decompressAndDecryptDb", "decompressAndDecryptDb_V2", "parseBinNet"]
      .some(k => typeof reader[k] !== "function")) process.exit(2);
result({ok: true});
readline.createInterface({input: process.stdin, crlfDelay: Infinity}).on("line", line => {
  try {
    const req = JSON.parse(line);
    if (req.op === "open") unpack(req);
    else if (req.op === "parse") parse(req);
    else throw new Error();
  } catch {
    result({error: "reader"});
  }
});
