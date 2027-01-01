import { settings } from "./settings.jsx";
import { t } from "./i18n.js";
import { slapOn } from "./slap.js";
// Autocomplete popup for the input: /commands at the start of the line,
// @nicks and #channels anywhere. (Tab still completes nicks inline.)

// N_("…") marks a key for scripts/i18n.mjs without translating it at load time; the English stays the value (help.jsx shows it too), t() translates at display.
const N_ = (s) => s;

export const COMMANDS = [
	["me", "<action>", N_("Send an action")],
	["format", "<text>", N_("Format: __bold__ _italic_ ~~strike~~ `mono` ||spoiler||")],
	["slap", "<nick>", N_("Slap someone, with a random phrase")],
	["msg", "<nick> <text>", N_("Private message")],
	["query", "<nick>", N_("Open a conversation")],
	["notice", "<target> <text>", N_("Send a notice")],
	["join", "<#channel> [key]", N_("Join a channel")],
	["part", "[reason]", N_("Leave this channel")],
	["close", "", N_("Close this buffer")],
	["topic", "[#channel] [text | -clear]", N_("Show, set or clear the topic")],
	["nick", "<new nick>", N_("Change your nick")],
	["whois", "<nick>", N_("User information")],
	["wi", "<nick>", N_("Alias of /whois")],
	["wii", "<nick>", N_("Whois with idle time (asks their server)")],
	["away", "[message]", N_("Set or clear away")],
	["back", "", N_("Clear away")],
	["invite", "<nick> [#channel]", N_("Invite someone")],
	["ban", "[#channel] [nick | mask]", N_("Ban someone (*!*@host when known); without a nick, list the bans")],
	["unban", "[#channel] <nick | mask>", N_("Remove a ban")],
	["kickban", "[#channel] <nick> [reason]", N_("Ban, then kick")],
	["cycle", "[#channel] [message]", N_("Leave and rejoin the channel")],
	["names", "[#channel]", N_("List the users in a channel")],
	["kick", "<nick> [reason]", N_("Kick from this channel")],
	["mode", "<modes>", N_("Set modes")],
	["umode", "[modes]", N_("Show or set your user modes")],
	["cap", "[ls|list|req <cap…>]", N_("Show or request IRCv3 capabilities")],
	["tableflip", "[text]", N_("Send (╯°□°)╯︵ ┻━┻")],
	["unflip", "[text]", N_("Send ┬─┬ノ( º _ ºノ)")],
	["lenny", "[text]", N_("Send ( ͡° ͜ʖ ͡°)")],
	["shrug", "[text]", N_("Send ¯\\_(ツ)_/¯")],
	["boast", "", N_("Count your networks, channels and conversations, to boast")],
	["markall", "[-network]", N_("Mark everything as read; with -network, only this network")],
	["op", "<nick…>", N_("Give operator")],
	["deop", "<nick…>", N_("Take operator")],
	["voice", "<nick…>", N_("Give voice")],
	["devoice", "<nick…>", N_("Take voice")],
	["banlist", "", N_("List bans")],
	["list", "[filter]", N_("List channels")],
	["ctcp", "<nick> <what>", N_("Send a CTCP")],
	["ignore", "[mask] [duration] [#chan]", N_("Ignore someone (alone: list)")],
	["unignore", "<nick|mask|number>", N_("Remove an ignore")],
	["allow", "[nick]", N_("PM blocker: allow (alone: list)")],
	["unallow", "<nick>", N_("PM blocker: revoke")],
	["quote", "<raw line>", N_("Send a raw IRC line")],
	["server", "raw", N_("Open this network's raw buffer")],
	["connect", "", N_("Connect this network")],
	["disconnect", "", N_("Disconnect this network")],
];

// matchNicks returns the nicks that start with word. Symbols before a nick's
// first letter or number are skipped, so "ko" finds [Koragg].
export function matchNicks(nicks, word) {
	const w = word.toLowerCase(), skip = /^[\p{L}\p{N}]/u.test(w);
	return nicks.filter((n) => {
		const l = n.toLowerCase();
		return l.startsWith(w) || (skip && l.replace(/^[^\p{L}\p{N}]+/u, "").startsWith(w));
	});
}

// suggest returns {start, end, items:[{label, insert, hint}]} for the word
// at the caret, or null. With asYouType, nicks also match a plain word from its
// 2nd letter; those have plain: true (the input leaves Enter, Tab and ↑ alone).
export function suggest(value, caret, { nicks = [], channels = [], plugins = [], asYouType = false } = {}) {
	const before = value.slice(0, caret);
	const m = before.match(/(^|\s)(\S*)$/);
	const word = m ? m[2] : "";
	const start = caret - word.length;
	if (!word) return null;
	const lw = word.toLowerCase();
	const nickItem = (n) => ({ label: n, insert: n + (start === 0 ? (settings.value.nickPostfix || "") + " " : " ") }); // like Tab: "nick: " starts a line
	let items = [], plain = false;
	if (start === 0 && word.startsWith("/") && !word.startsWith("//")) {
		const w = lw.slice(1);
		const seen = new Set();
		items = [...COMMANDS, ...plugins.map((c) => [c, "", N_("Plugin command")])]
			.filter(([c]) => c.startsWith(w) && (c !== "slap" || slapOn()) && !seen.has(c) && seen.add(c))
			.map(([c, usage, desc]) => ({ label: "/" + c, insert: "/" + c + " ", hint: `${usage}${usage ? " — " : ""}${t(desc)}` }));
		if (items.length === 1 && items[0].label === word) return null; // already typed in full
	} else if (word.startsWith("@") && word.length >= 1) {
		const w = lw.slice(1);
		if (nicks.some((n) => n.toLowerCase() === w)) return null; // already complete
		items = matchNicks(nicks, w).map(nickItem);
	} else if (/^[#&]/.test(word) && word.length >= 2) {
		if (channels.some((c) => c.toLowerCase() === lw)) return null; // already complete
		items = channels.filter((c) => c.toLowerCase().startsWith(lw)).map((c) => ({ label: c, insert: c + " " }));
	} else if (asYouType && [...word].length >= 2 && !word.startsWith("/")) {
		if (nicks.some((n) => n.toLowerCase() === lw)) return null; // already complete
		items = matchNicks(nicks, word).map(nickItem);
		plain = true;
	}
	if (!items.length) return null;
	return { start, end: caret, plain, items: items.slice(0, plain ? 5 : 8) }; // fewer: it opens by itself, over the chat
}

export function SuggestList({ sug, index, onPick }) {
	return (
		<ul class="suggest" role="listbox">
			{sug.items.map((it, i) => (
				<li key={it.label} role="option" aria-selected={i === index} class={i === index ? "on" : ""}
					onMouseDown={(e) => { e.preventDefault(); onPick(i); }}>
					<span class="sg-label">{it.label}</span>{it.hint && <span class="sg-hint">{it.hint}</span>}
				</li>
			))}
		</ul>
	);
}
