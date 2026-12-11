// /slap <nick>: a random phrase from the server's list (examples/slaps.toml
// or the admin's file), sent as an action. Done in the browser so accounts
// and guests share it.
import { state, send, deliver } from "./state.js";
import { serverCfg } from "./upload.jsx";
import { t } from "./i18n.js";

const same = (a, b) => (a || "").toLowerCase() === (b || "").toLowerCase();
const any = (l) => l[Math.floor(Math.random() * l.length)];

export const slapOn = () => !!serverCfg.value.slap;

// fill returns a phrase with its {substitutions}, or "" if none fits.
export function fill({ slaps, words }, vars) {
	const known = (k) => vars[k] || words[k];
	const usable = slaps.filter((p) => [...p.matchAll(/\{([^{}]*)\}/g)].every((m) => known(m[1])));
	if (!usable.length) return "";
	return any(usable).replace(/\{([^{}]*)\}/g, (_, k) => vars[k] || any(words[k]));
}

// trySlap handles the text if it's a /slap; false means it's something else.
export function trySlap(bufferId, text, replyTo) {
	const m = /^\/slap(?:\s+(\S+))?/i.exec(text.trim());
	if (!m || !slapOn() || /^\/slap\S/i.test(text.trim())) return false;
	const net = state.networks.find((n) => n.buffers.some((b) => b.id === bufferId));
	const buf = net?.buffers.find((b) => b.id === bufferId);
	const nick = m[1] || (buf?.kind === "query" ? buf.name : "");
	if (!buf || buf.kind === "server") { deliver({ type: "error", error: t("Use /slap in a channel or a private conversation.") }); return true; }
	if (!nick) { deliver({ type: "error", error: t("Who? Use /slap <nick>") }); return true; }
	const others = (buf.users || []).map((u) => u.nick).filter((n) => !same(n, nick) && !same(n, net.currentNick));
	fetch("/api/slaps").then((r) => r.json()).then((list) => {
		const line = fill(list, { nick, me: net.currentNick, network: net.name, channel: buf.kind === "channel" ? buf.name : "", randnick: others.length ? any(others) : "" });
		if (line) send({ type: "input", bufferId, text: "/me " + line, replyTo });
	}).catch(() => deliver({ type: "error", error: t("Couldn't load the slap phrases.") }));
	return true;
}
