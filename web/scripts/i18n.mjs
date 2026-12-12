// Collects every translatable string into src/i18n/en-US.json, the base
// catalog translators copy, and reports what each language is missing.
//
//   npm run i18n           update en-US.json, list missing/unused keys
//   npm run i18n -- --check  fail if en-US.json is stale or a complete
//                            language (COMPLETE below) misses a key
//
// Strings are found in the web client (t("…"), tn(n, "…", "…"), tx("…"))
// and in the Go server (statusL("…"), msgL(type, "…"), tr("…")). Only plain
// double-quoted literals are collected, so keep translatable text in them.
import { readFileSync, writeFileSync, readdirSync, statSync, existsSync } from "node:fs";
import { join, dirname } from "node:path";
import { fileURLToPath } from "node:url";

const web = join(dirname(fileURLToPath(import.meta.url)), "..");
const root = join(web, "..");
const dir = join(web, "src/i18n");
// languages kept complete: CI fails when one misses a key
const COMPLETE = ["pt-PT"];

const STR = String.raw`"((?:[^"\\\n]|\\.)*)"`;
const JS = [
	new RegExp(String.raw`\b(?:t|tx|N_)\(\s*` + STR, "g"),
	new RegExp(String.raw`\btn\([^,()]*(?:\([^()]*\))?[^,()]*,\s*` + STR + String.raw`\s*,\s*` + STR, "g"),
];
const GO = [
	new RegExp(String.raw`\b(?:statusL|tr|errL|i18n\.T)\(\s*` + STR, "g"),
	new RegExp(String.raw`\bmsgL\(\s*"[^"]*"\s*,\s*` + STR, "g"),
	new RegExp(String.raw`\bmsgL\(\s*\w+\s*,\s*` + STR, "g"),
];

function walk(d, ext, out = []) {
	for (const f of readdirSync(d)) {
		const p = join(d, f);
		if (f === "node_modules" || f === "dist") continue;
		if (statSync(p).isDirectory()) walk(p, ext, out);
		else if (ext.some((e) => f.endsWith(e)) && !f.endsWith("_test.go") && !/^i18n\.(js|go)$/.test(f)) out.push(p);
	}
	return out;
}

const keys = new Set();
const grab = (files, res) => {
	for (const f of files) {
		const src = readFileSync(f, "utf8");
		for (const re of res) for (const m of src.matchAll(re)) for (const g of m.slice(1)) if (g !== undefined) keys.add(JSON.parse(`"${g}"`));
	}
};
grab(walk(join(web, "src"), [".js", ".jsx"]), JS);

// t(x ? "a" : "b") hides both texts from the extractor (they'd never be
// translated, and nothing would notice): write t(...) in each branch.
const hidden = [];
for (const f of walk(join(web, "src"), [".js", ".jsx"])) {
	readFileSync(f, "utf8").split("\n").forEach((line, i) => {
		if (/\b(?:t|tx)\(\s*[^"`'\s)][^()]*?\?\s*["`']/.test(line)) hidden.push(`${f.slice(root.length + 1)}:${i + 1}`);
	});
}
for (const h of hidden) console.error(`  ${h}: t(cond ? "a" : "b") — use t("a") and t("b") instead`);
grab(walk(join(root, "internal"), [".go"]), GO);

const base = Object.fromEntries([...keys].sort((a, b) => a.localeCompare(b, "en")).map((k) => [k, k]));
const baseText = JSON.stringify(base, null, "\t") + "\n";
const basePath = join(dir, "en-US.json");
const check = process.argv.includes("--check");
let fail = hidden.length > 0;

if (check) {
	if (!existsSync(basePath) || readFileSync(basePath, "utf8") !== baseText) {
		console.error("en-US.json is out of date: run `npm run i18n` in web/ and commit it");
		fail = true;
	}
} else {
	writeFileSync(basePath, baseText);
	console.log(`en-US.json: ${keys.size} strings`);
}

for (const f of readdirSync(dir).filter((f) => f.endsWith(".json") && f !== "en-US.json").sort()) {
	const code = f.slice(0, -5);
	const cat = JSON.parse(readFileSync(join(dir, f), "utf8"));
	const missing = [...keys].filter((k) => typeof cat[k] !== "string" || cat[k] === "");
	const unused = Object.keys(cat).filter((k) => !keys.has(k));
	const bad = [...keys].filter((k) => typeof cat[k] === "string" && cat[k] !== "" &&
		[...k.matchAll(/\{(\w+)\}/g)].some((m) => !cat[k].includes(m[0])));
	console.log(`${code}: ${keys.size - missing.length}/${keys.size} translated` +
		(unused.length ? `, ${unused.length} unused` : "") + (bad.length ? `, ${bad.length} with a missing {placeholder}` : ""));
	for (const k of missing.slice(0, check ? 50 : 20)) console.log(`  missing: ${JSON.stringify(k)}`);
	for (const k of unused.slice(0, 20)) console.log(`  unused:  ${JSON.stringify(k)}`);
	for (const k of bad) console.log(`  placeholder: ${JSON.stringify(k)}`);
	if (check && COMPLETE.includes(code) && (missing.length || bad.length)) fail = true;
}
process.exit(fail ? 1 : 0);
