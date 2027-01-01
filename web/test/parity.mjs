// What guests show for internal/core/testdata/parity.txt, which accounts run
// too (TestParity), so a change made on one side only is noticed.
//
//   npm run parity               check
//   npm run parity -- --update   write what both show now into the file
//                                (runs the Go side too); look at the diff!
import { build } from "vite";
import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const web = join(dirname(fileURLToPath(import.meta.url)), ".."), core = join(web, "../internal/core");
const file = join(core, "testdata/parity.txt");
const update = process.argv.includes("--update");
process.env.TZ = "UTC";
const tmp = mkdtempSync(join(tmpdir(), "parity-"));
process.on("exit", () => rmSync(tmp, { recursive: true, force: true }));

// guest.js alone: the page around it is replaced by globalThis.page
const STUBS = {
	"state.js": `const p = globalThis.page; export const deliver = (e) => p.deliver(e); export const setTransport = (r) => { p.router = r; };
		export const auth = {}, connState = {}, activeId = {}; export const setActive = () => {}, getHistory = () => {}; export const findBuffer = (id) => ({ buf: { id } });`,
	"settings.jsx": `export const settings = { value: {} };`,
	"brand.jsx": `export const brand = () => ({ name: "LoungeChat" });`,
};
await build({
	root: web, configFile: false, logLevel: "error",
	oxc: { jsx: { runtime: "automatic", importSource: "preact" } },
	plugins: [{
		name: "stubs", enforce: "pre",
		resolveId: (id) => (STUBS[id.replace("./", "")] ? "\0" + id.replace("./", "") : null),
		load: (id) => STUBS[id.slice(1)],
	}],
	build: { ssr: join(web, "src/guest.js"), outDir: tmp, emptyOutDir: false, copyPublicDir: false, rollupOptions: { output: { entryFileNames: "guest.mjs" } } },
	ssr: { noExternal: true },
});

let events = [], sent = [];
const page = globalThis.page = { deliver: (e) => events.push(e), router: null };
globalThis.window = { addEventListener() {} };
globalThis.WebSocket = class { static OPEN = 1; readyState = 1; send(l) { sent.push(l); } };
const { startGuest } = await import(pathToFileURL(join(tmp, "guest.mjs")));

const byKey = (_, v) => (v && typeof v === "object" && !Array.isArray(v) ? Object.fromEntries(Object.entries(v).sort(([a], [b]) => (a < b ? -1 : 1))) : v);
const sorted = (o) => JSON.stringify(Object.fromEntries(Object.entries(o).filter(([, v]) => v)), byKey);
const byBytes = (a, b) => Buffer.compare(Buffer.from(a), Buffer.from(b)); // like Go

class Rig {
	constructor(name, caps) {
		this.name = name; this.tab = "#c"; this.label = ""; this.seen = {};
		this.g = startGuest({ network: { name: "Net", address: "irc.example.org", url: "ws://irc.example.org" }, nick: "me", channels: [], sasl: null });
		this.g.ws.onopen();
		for (const l of [`:s CAP * LS :${caps.join(" ")}`, `:s CAP * ACK :${caps.join(" ")}`, ":s 001 me :hi", ":s 005 me CHANTYPES=# PREFIX=(ov)@+ :are supported", ":me!u@h JOIN #c", ":s 353 me = #c :@bob me alice", ":s 366 me #c :End"]) this.step("< " + l);
	}

	step(l) {
		const g = this.g, text = l.slice(2).replaceAll("{label}", this.label).replaceAll("\\x01", "\x01");
		events = []; sent = [];
		let out = [];
		try {
			if (l[0] === "<") g.ws.onmessage({ data: text });
			else page.router.send({ type: "input", bufferId: g.buffers.get(this.tab.toLowerCase()).id, text });
		} catch (e) { out.push("CRASH " + e.message); }
		for (let s of sent) {
			const r = /^@label=(\S+) (.*)$/s.exec(s);
			if (r) [, this.label, s] = r;
			out.push("-> " + s);
		}
		const name = (id) => { const b = g.byId(id); return b?.kind === "server" ? "*" : b?.name ?? ""; };
		const state = (k, v) => { v = String(v ?? ""); if ((this.seen[k] ?? "") !== v || !(k in this.seen) && v === "" && k.startsWith("tab ")) { this.seen[k] = v; out.push(`${k} ${v}`.trim()); } };
		for (const e of events) {
			const tab = e.bufferId ? name(e.bufferId) : "";
			switch (e.type) {
				case "msg": {
					const m = e.msg;
					out.push(`[${name(m.bufferId)}] ${m.type}${m.nick ? ` <${m.nick}>` : ""} ${m.text ?? ""}` + [m.self && "self", m.highlight && "highlight", m.target && "target=" + m.target, m.msgid && "msgid=" + m.msgid, m.thread && "thread=" + m.thread].filter(Boolean).map((f) => ` {${f}}`).join(""));
					break;
				}
				case "users": state("users " + tab, e.users.map((u) => u.prefix + u.nick + (u.away ? "(away)" : "")).sort(byBytes).join(" ")); break;
				case "buffer_new": state("tab " + e.buffer.name, e.buffer.joined ? "joined" : ""); break;
				case "error": out.push("error " + e.error); break;
				case "topic": state("topic " + tab, e.topic); break;
				case "network_status": state("nick", e.nick); break;
				case "realname": case "presence": state(`${e.type} ${e.nick ?? ""}${tab}`, (e.realname ?? "") + (e.topic ?? "")); break;
				case "bot": case "oper": state(`${e.type} ${e.nick}`, e.connected ?? true); break;
				case "chan_modes": out.push(`chan_modes ${tab} ${e.modes}`); break;
				case "typing": out.push(`typing ${tab} ${e.nick} ${e.topic}`); break;
				case "react": out.push(`react ${tab} ${e.ref} ${e.nick} ${e.emoji} ${!!e.remove}`); break;
				case "bans": out.push(`bans ${tab} ${sorted(e.bans)}`); break;
				case "whois": out.push("whois " + sorted(e.whois)); break;
			}
		}
		return out.map((s) => s.replaceAll("\x01", "\\x01").replaceAll("\x1f", "\\x1f")).sort(byBytes);
	}
}

const lines = readFileSync(file, "utf8").split("\n");
let accounts = null;
if (update) {
	const dump = join(tmp, "go.json");
	execFileSync("go", ["test", "-count=1", "-run", "^TestParity$", "."], { cwd: core, env: { ...process.env, PARITY_OUT: dump }, stdio: ["ignore", "ignore", "inherit"] });
	accounts = JSON.parse(readFileSync(dump, "utf8"));
}

const out = [];
let rig, n = 0, bad = 0;
const fail = (i, text) => { bad++; console.error(`parity.txt line ${i + 1} (${rig.name}): ${text}`); };
for (let i = 0; i < lines.length; i++) {
	const l = lines[i];
	if (l.startsWith("    ") || /^  [AG] /.test(l)) continue; // read with their step
	out.push(l);
	if (l.startsWith("== ")) { const [name, ...caps] = l.slice(3).split(" +"); rig = new Rig(name, caps); }
	else if (l.startsWith("~ ")) rig.tab = l.slice(2);
	else if (/^[<>] /.test(l)) {
		const got = rig.step(l), want = [];
		const why = [];
		let reason = false, differs = false, j = i + 1;
		for (; /^(!|    |  [AG] )/.test(lines[j] ?? ""); j++) {
			if (lines[j][0] === "!") { reason = true; why.push(lines[j]); }
			else { if (/^  [AG]/.test(lines[j])) differs = true; if (!lines[j].startsWith("  A")) want.push(lines[j].slice(4)); }
		}
		if (update) {
			const a = [...(accounts[n].out || [])], g = [];
			const both = [];
			for (const x of got) { const k = a.indexOf(x); if (k >= 0) { a.splice(k, 1); both.push("    " + x); } else g.push(x); }
			if (a.length || g.length) out.push(...why); // else it's no longer needed
			out.push(...both, ...a.map((x) => "  A " + x), ...g.map((x) => "  G " + x));
			if ((a.length || g.length) && !reason) fail(out.length - 1, `${l}\n${[...a.map((x) => "  accounts: " + x), ...g.map((x) => "  guests:   " + x)].join("\n")}\nMake them the same, or say why not: "! reason" under that line.`);
		} else {
			if (got.join("\n") !== want.sort(byBytes).join("\n")) fail(i, `${l}\n got:  ${got.join("\n       ")}\n want: ${want.join("\n       ")}\nAccounts and guests should show the same; if it's meant to change: npm run parity -- --update`);
			if (differs && !reason) fail(i, `${l}: accounts and guests differ without a "! reason"`);
		}
		n++;
		i = j - 1;
	}
}
if (update) writeFileSync(file, out.join("\n"));
console.log(bad ? `parity: ${bad} of ${n} steps to look at` : `parity: ${n} steps, all good`);
process.exit(bad ? 1 : 0);
