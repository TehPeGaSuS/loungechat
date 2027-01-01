// WHOIS popup (IRCCloud style), and the query switch for the "query" mode.
// Where WHOIS replies go is the "whoisOutput" setting: popup (default),
// query or server; the server puts the lines in the right buffer.
import { state, whoisPopup, send, setActive } from "./state.js";
import { settings } from "./settings.jsx";
import { formatIRC, formatHost, formatRealname } from "./format.jsx";
import { expectQuery, expectJoin } from "./contextmenu.jsx";
import { t, getLanguage, fmtDateTime } from "./i18n.js";

// a function: t() needs the catalog, which loads after the modules
const RANKS = () => [["~", t("Owner in")], ["&", t("Admin in")], ["@", t("Operator in")], ["%", t("Half-operator in")], ["+", t("Voiced in")]];

// noteWhois: called before sending a /whois; in "query" mode the query the
// lines go to becomes the active buffer.
export function noteWhois(net, text) {
	const m = /^\/(?:whois|wi|wii)\s+([^\s,]+)/i.exec(text);
	if (m && net && settings.value.whoisOutput === "query") expectQuery(net, m[1]);
}

function dur(s) {
	const d = Math.floor(s / 86400), h = Math.floor(s % 86400 / 3600), m = Math.floor(s % 3600 / 60);
	return [d && d + "d", (d || h) && h + "h", m + "m", !d && !h && (s % 60) + "s"].filter(Boolean).join(" ");
}

export function WhoisDialog() {
	const w = whoisPopup.value;
	if (!w) return null;
	const net = state.networks.find((n) => n.id === w.netId);
	const close = () => (whoisPopup.value = null);
	const syms = net?.prefixSyms || "~&@%+";
	const ranks = RANKS();
	const groups = new Map();
	for (const c of w.channels || []) {
		let i = 0;
		while (i < c.length && syms.includes(c[i])) i++;
		const top = i ? c[0] : "";
		const label = ranks.find(([s]) => s === top)?.[1] || (top ? t("{mode} in", { mode: top }) : t("Member of"));
		if (!groups.has(label)) groups.set(label, []);
		groups.get(label).push(c.slice(i));
	}
	const order = [...ranks.map(([, l]) => l), t("Member of")];
	const sorted = [...groups].sort((a, b) => (order.indexOf(a[0]) + 1 || 99) - (order.indexOf(b[0]) + 1 || 99));
	const join = (ch) => {
		close();
		const srv = net?.buffers.find((b) => b.kind === "server");
		if (!net || !srv) return;
		expectJoin(net, ch);
		if (!net.buffers.some((b) => b.kind === "channel" && b.name.toLowerCase() === ch.toLowerCase())) send({ type: "input", bufferId: srv.id, text: "/join " + ch });
	};
	const who = w.nick;
	return (
		<div class="modal" onClick={(e) => e.target === e.currentTarget && close()} onKeyDown={(e) => e.key === "Escape" && close()}>
			<div role="dialog" class="whois-dialog" tabIndex={-1} ref={(el) => el && !el.contains(document.activeElement) && el.focus()}>
				<h2>{t("{cmd} response for {nick}", { cmd: w.was ? "WHOWAS" : "WHOIS", nick: who })}</h2>
				{w.noSuch && !w.user && <p>{t("No such nick.")}</p>}
				{(w.realname || w.account) && <section><h3>{t("Name")}</h3><p>{formatRealname(w.realname || who)}{w.account && <span class="muted"> {t("(authed as {account})", { account: w.account })}</span>}</p></section>}
				{w.user && <section><h3>{t("User mask")}</h3><p>{formatHost(`${w.user}@${w.host}`)}</p></section>}
				{w.server && <section><h3>{t("IRC server")}</h3><p>{w.server}{w.serverInfo && <span class="muted"> ({w.serverInfo})</span>}</p></section>}
				{w.away && <section><h3>{t("Away")}</h3><p>{w.away === "*" ? t("No reason given") : formatIRC(w.away)}</p></section>}
				{(w.bot || w.secure || w.oper || w.lines?.length) && (
					<section class="whois-facts">
						{w.bot && <p>{net ? t("{nick} is a bot on {network}", { nick: who, network: net.name }) : t("{nick} is a bot", { nick: who })}</p>}
						{w.oper && <p>{formatIRC(who + " " + w.oper)}</p>}
						{(w.lines || []).map((l, i) => <p key={i}>{formatIRC(who + " " + l)}</p>)}
						{w.secure && <p>{t("{nick} is using a secure connection", { nick: who })}</p>}
					</section>
				)}
				{sorted.map(([label, chans]) => (
					<section key={label}><h3>{label}</h3>
						<ul>{chans.map((c) => <li key={c}><button type="button" class="link-btn" onClick={() => join(c)}>{c}</button></li>)}</ul>
					</section>
				))}
				{w.idle > 0 && <section><h3>{t("Idle")}</h3><p>{dur(w.idle)}{w.signon > 0 && <span class="muted"> · {t("signed on {date}", { date: fmtDateTime(w.signon * 1000) })}</span>}</p></section>}
				<div class="actions"><button type="button" class="primary" onClick={close} autofocus>{t("Close")}</button></div>
			</div>
		</div>
	);
}
