import { render } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { signal } from "@preact/signals";
import { tick, auth, connState, activeId, lastError, state, findBuffer, getHistory, loadHistory,
	setActive, send, login, boot, markRead, noteMarker, setOnBufferNew, setOnOpen, jumpTarget, jumpLatest, newestId, typingIn, collapsed, guestMode, netSecrets, inFront } from "./state.js";
import { formatIRC, formatHost, formatRealname, nickColour, stripIRC, linksIn, linkTypes, nickSet, copyText } from "./format.jsx";
import { Avatar, myAvatar } from "./avatars.jsx";
import { initIOS } from "./ios.js";
import { initPWA, appBadge } from "./pwa.jsx";
import { FindPanel } from "./find.jsx";
import { HelpWindow } from "./help.jsx";
import { trySlap } from "./slap.js";
import { boast } from "./boast.js";
import { inputHistory, addInput, openDraft, saveDraft } from "./inputhist.js";
import { suggest, matchNicks, SuggestList } from "./complete.jsx";
import { Logo, LoginText, brand, applyBrand } from "./brand.jsx";
import { ColorPopup, applySticky, inputStyle, inputBack, stickyActive, stickyColour } from "./colors.jsx";
import { MenuButton } from "./menubutton.jsx";
import { Icon } from "./icons.jsx";
import { PasswordInput } from "./password.jsx";
import { Sidebar } from "./sidebar.jsx";
import { ContextMenu, ConfirmDialog, Oper, openMenu, channelMenu, userMenu, inlineChannelMenu, consumePendingQuery, expectJoin, expectQuery, ui } from "./contextmenu.jsx";
import "./style.css";
import { t, tn, tx, lineText, getLanguage, fmtDate, fmtDateTime } from "./i18n.js";
import { ThemePicker } from "./theme.jsx";
import { Previews, PreviewToggle, Viewer, initAppLinks } from "./preview.jsx";
import { EmojiPopup } from "./emoji.jsx";
import { PMWindow, pmWindow } from "./pmblock.jsx";
import { IgnoreWindow } from "./ignores.jsx";
import { BanListDialog } from "./banlist.jsx";
import { ExportDialog } from "./export.jsx";
import { RegisterDialog } from "./register.jsx";
import { RawSubs, RawView, openRaw } from "./rawlog.jsx";
import { insertAtCursor } from "./upload.jsx";
import { settings, formatTime, SettingsWindow, setSetting } from "./settings.jsx";
import { markup, closeFormat } from "./markup.js";
import { WhoisDialog, noteWhois } from "./whois.jsx";
import { mentions } from "./mention.js";
import { ThreadPanel, ThreadMark, ThreadSummary, Reactions, ReactButton, ReactPicker, openThread, reactPicker } from "./thread.jsx";
import { GuestConnect, GuestStart } from "./guestpage.jsx";
import { InvitePage, invitePage } from "./invite.jsx";
import { serverCfg, loadServerConfig, uploadFiles, UploadProgress, PasteDialog, pastePrompt } from "./upload.jsx";

function Login() {
	const [err, setErr] = useState("");
	const [busy, setBusy] = useState(false);
	const submit = async (e) => {
		e.preventDefault();
		const f = new FormData(e.target);
		setBusy(true);
		setErr("");
		try { await login(f.get("username"), f.get("password")); } catch (x) { setErr(x.message); }
		setBusy(false);
	};
	return (
		<div class="login-page"><form class="login" onSubmit={submit}>
			<Logo tag="h1" class="login-logo" />
			<input class="input" name="username" placeholder={t("Username")} autocomplete="username" required autofocus />
			<PasswordInput name="password" placeholder={t("Password")} autocomplete="current-password" required />
			{err && <p class="err">{err}</p>}
			<button class="btn" disabled={busy}>{t("Log in")}</button>
			<LoginText />
			{serverCfg.value.public && <p class="login-text"><a href="/public">{t("Chat as a guest")}</a></p>}
			<ThemePicker label onPick={(v) => setSetting("theme", v)} />
		</form></div>
	);
}

const time = formatTime;
// day separators: English keeps its "Wed Dec 09 2026"; other languages their own order
const day = (ms) => getLanguage() === "en-US" ? new Date(ms).toDateString()
	: new Date(ms).toLocaleDateString(getLanguage(), { weekday: "short", day: "2-digit", month: "short", year: "numeric" });

const colour = (nick) => (settings.value.coloredNicks ? { color: nickColour(nick) } : undefined);

// Previews load after the line renders; keep the view pinned to the bottom.
let onPreviewLoad = null;
let lineNet = null; // network of the buffer being rendered (for avatars)
let linePM = false; // and whether it's a private conversation
// Every private message counts as a highlight (badge, notification), but only
// those that mention you get the colour: otherwise it's half the conversation.
const standsOut = (m) => m.highlight && (!linePM || mentions(m.text, lineNet?.currentNick));
// peopleKey: changes whenever the network's opers, bots or real names do (each
// is replaced, never mutated, on update), so lines redraw with new badges.
const peopleKeys = new WeakMap();
function peopleKey(net) {
	if (!net) return null;
	const k = peopleKeys.get(net);
	if (k && k.o === net.opers && k.b === net.bots && k.r === net.realnames) return k;
	const nk = { o: net.opers, b: net.bots, r: net.realnames };
	peopleKeys.set(net, nk);
	return nk;
}
let lineRanks = new Map(); // folded nick → highest prefix symbol in the buffer being rendered
const RANK_OF = { "!": "ircop", "~": "owner", "&": "admin", "@": "operator", "%": "halfop", "+": "voice" };
// Rank: the nick's channel prefix (~ & @ % +) in its rank colour, as IRCCloud shows it.
function Rank({ nick }) {
	const p = lineRanks.get(nick?.toLowerCase());
	return p ? <span class="rank" data-rank={RANK_OF[p] || "other"}>{p}</span> : null;
}
// Material Symbols "robot_2" (google/material-design-icons, Apache-2.0)
// Bot: a robot icon for IRCv3 bot-mode users.
function Bot({ nick, net = lineNet }) {
	return net?.bots?.includes(nick?.toLowerCase()) ? <span class="bot-badge" title={t("Bot")}><Icon name="bot" size={16} /></span> : null;
}

const CHAT = ["message", "notice", "action"];
const FIELD_SIZING = typeof CSS !== "undefined" && CSS.supports("field-sizing", "content");

// people: the network's opers/bots/realnames lists. Unused here, but lines read
// signals, so @preact/signals redraws them only when their props change: a
// badge or real name learned after a line was drawn must reach it this way.
// STATUSMSG (@#chan, +#chan): a message, action or notice only some of the
// channel sees; marked like IRCCloud, with the rank's symbol, name and colour
// ("@Ops", "+Voiced"), so a reply in the open channel isn't a surprise. Same
// font as the text (IRCCloud switches notices to monospace; we don't).
function StatusTo({ m }) {
	if (!m.target) return null;
	const sym = m.target[0];
	if (/^[\w[\]\\`^{}|-]/.test(sym)) // a nick: a private message shown in the channel it's about (channel-context)
		return <span class="statusmsg-target" title={t("A private message, shown here because it's about this channel")}>{m.self ? "→ " + m.target : t("Only you")} </span>;
	return <span class="statusmsg-target rank" data-rank={RANK_OF[sym] || "other"} title={tx("Only members with {prefix} or higher see this", { prefix: sym })}>{sym}{RANK_NAMES[sym]?.[1] || ""} </span>;
}

// nicks for Tab and the @ popup: whoever spoke last first (newest first),
// then everyone else alphabetically; our own nick last
const FACES = { tableflip: "(╯°□°)╯︵ ┻━┻", unflip: "┬─┬ノ( º _ ºノ)", lenny: "( ͡° ͜ʖ ͡°)", shrug: "¯\\_(ツ)_/¯" };

// Fallback encodings for lines that aren't UTF-8 (core/encoding.go).
const N_ = (s) => s; // marks catalog keys (scripts/i18n.mjs); t() translates at display
const ENCODINGS = [
	["", N_("Western European (Windows-1252)")],
	["iso-8859-15", N_("Western European with € (ISO-8859-15)")],
	["windows-1250", N_("Central European (Windows-1250)")],
	["windows-1257", N_("Baltic (Windows-1257)")],
	["windows-1251", N_("Cyrillic (Windows-1251)")],
	["koi8-r", N_("Cyrillic (KOI8-R)")],
	["windows-1253", N_("Greek (Windows-1253)")],
	["windows-1254", N_("Turkish (Windows-1254)")],
	["windows-1255", N_("Hebrew (Windows-1255)")],
	["windows-1256", N_("Arabic (Windows-1256)")],
	["windows-1258", N_("Vietnamese (Windows-1258)")],
];

function completionOrder(buf, net) {
	const names = (buf.users || []).map((u) => u.nick).concat(buf.kind === "query" ? [buf.name] : []);
	const byKey = new Map(names.map((n) => [n.toLowerCase(), n]));
	const me = (net?.currentNick || "").toLowerCase();
	const out = [], seen = new Set([me]);
	const msgs = getHistory(buf.id)?.msgs || [];
	for (let i = msgs.length - 1; i >= 0 && seen.size <= byKey.size; i--) {
		const m = msgs[i];
		if (!m.nick || !CHAT.includes(m.type)) continue;
		const k = m.nick.toLowerCase();
		if (!seen.has(k) && byKey.has(k)) { seen.add(k); out.push(byKey.get(k)); }
	}
	const rest = names.filter((n) => !seen.has(n.toLowerCase())).sort((a, b) => a.localeCompare(b, undefined, { sensitivity: "base" }));
	return out.concat(rest, byKey.has(me) ? [byKey.get(me)] : []);
}

function Line({ m, cont, people }) {
	const chat = CHAT.includes(m.type);
	// a line without a sender (pre-registration server notices) is a plain "--" line
	if (chat && m.nick && settings.value.layout === "extended") return <ExtLine m={m} cont={cont} people={people} />;
	const fmt = (text) => formatIRC(text, chat ? { toggle: (url, key) => <PreviewToggle key={key} msgId={m.id} text={m.text} url={url} onLoad={onPreviewLoad} /> } : undefined);
	const nick = m.nick && <span class="nick" data-nick={m.nick} title={m.nick} style={colour(m.nick)}>{m.nick}</span>;
	let body;
	switch (m.type) {
		case "message": body = <><span class="from from-nick"><Avatar net={lineNet} nick={m.nick} size={18} /><Rank nick={m.nick} />{nick}<Oper nick={m.nick} net={lineNet} /><Bot nick={m.nick} /></span><span class="text"><StatusTo m={m} />{fmt(m.text)}</span></>; break;
		case "notice":
			// WeeChat 4.8+: -nick- / -nick:@#channel- in the prefix; server notices as "-- server: text"
			if (!m.nick || m.nick.includes(".")) { body = <><span class="from status-mark">--</span><span class="text">{m.nick ? m.nick + ": " : ""}{fmt(m.text)}</span></>; break; }
			body = <><span class="from from-nick notice-from" title={m.target ? `${m.nick} → ${m.target}` : m.nick}><Avatar net={lineNet} nick={m.nick} size={18} /><span class="nick-wrap">-{nick}-</span></span><span class="text"><StatusTo m={m} />{fmt(m.text)}</span></>; break;
		case "action": body = <><span class="from">*</span><span class="text"><StatusTo m={m} />{nick} {fmt(m.text)}</span></>; break;
		case "join": { // "host\x1faccount\x1frealname" (joinText in internal/core/ircconn.go), shown as WeeChat does
			const [host, account, ...rn] = (m.text || "").split("\x1f"), realname = stripIRC(rn.join("\x1f")).trim();
			const who = <>{account && <span class="host">[{account}] </span>}{realname && <>({formatRealname(realname)}) </>}<span class="host">({formatHost(host)})</span></>;
			body = <><span class="from join-mark">--&gt;</span><span class="text">{tx("{nick} {host} joined", { nick, host: who })}</span></>;
			break;
		}
		case "part": case "quit": {
			const i = (m.text || "").indexOf("\x1f"), host = i < 0 ? "" : m.text.slice(0, i), reason = i < 0 ? m.text : m.text.slice(i + 1);
			body = <><span class="from leave-mark">&lt;--</span><span class="text">{(() => { const v = { nick, host: host ? <span class="host">({formatHost(host)})</span> : "" }; return m.type === "part" ? tx("{nick} {host} left", v) : tx("{nick} {host} quit", v); })()}{reason && <> ({formatIRC(reason)})</>}</span></>; break;
		}
		case "kick": {
			const [victim, ...reason] = m.text.split(" ");
			body = <><span class="from leave-mark">&lt;--</span><span class="text">{tx("{nick} kicked {victim}", { nick, victim })}{reason.length > 0 && <> ({formatIRC(reason.join(" "))})</>}</span></>;
			break;
		}
		case "nick": body = <><span class="from">•</span><span class="text">{tx("{nick} is now known as {newnick}", { nick, newnick: <span class="nick" data-nick={m.text} style={colour(m.text)}>{m.text}</span> })}</span></>; break;
		case "topic": body = <><span class="from">•</span><span class="text">{m.text ? tx("{nick} changed the topic to: {topic}", { nick, topic: formatIRC(m.text) }) : tx("{nick} cleared the topic", { nick })}</span></>; break;
		case "whois": body = <><span class="from status-mark">--</span><span class="text">[<span class="nick" data-nick={m.nick} style={colour(m.nick)}>{m.nick}</span>] {formatIRC(m.text)}</span></>; break;
		case "motd": body = <><span class="from">•</span><span class="text f-m">{formatIRC(m.text)}</span></>; break;
		case "mode": body = <><span class="from">•</span><span class="text">{tx("{nick} sets mode {modes}", { nick, modes: formatHost(m.text) })}</span></>; break;
		case "chghost": {
			const [old, uh] = (m.text || "").split(" ");
			body = <><span class="from status-mark">--</span><span class="text">{tx("{nick} {host} changed host to {newhost}", { nick, host: <span class="host">({formatHost(old)})</span>, newhost: <span class="host">{formatHost(uh)}</span> })}</span></>;
			break;
		}
		case "account": body = <><span class="from status-mark">--</span><span class="text">{m.text ? tx("{nick} is now logged in as {account}", { nick, account: m.text }) : tx("{nick} logged out of their account", { nick })}</span></>; break;
		case "blocked": {
			const act = m.text.startsWith("\x01ACTION ");
			const txt = act ? m.text.slice(8) : m.text;
			body = <><span class="from">--</span><span class="text blocked">
				<span class="blocked-line">{tx("{nick} tried to start a query with you: {message}", { nick, message: <>{act && "* "}{fmt(txt)}</> })}</span>
				<span class="blocked-line">{tx("to allow the query: {cmd}", { cmd: <button class="link-btn mono" onClick={(e) => { e.stopPropagation(); send({ type: "input", bufferId: activeId.value, text: "/allow " + m.nick }); }} title={t("Run it")}>/allow {m.nick}</button> })}
					<button class="link-btn" onClick={(e) => { e.stopPropagation(); pmWindow.value = findBuffer(activeId.value)?.net?.id; }}>{t("Blocked users…")}</button></span>
			</span></>;
			break;
		}
		case "plugin": body = <><span class="from plugin-from" title={t("Shown by a plugin")}>{m.nick}</span><span class="text">{fmt(m.text)}</span></>; break;
		case "ctcp": body = <><span class="from">•</span><span class="text">{tx("CTCP from {nick}: {text}", { nick, text: m.text })}</span></>; break;
		case "error": body = <><span class="from err-mark" title={t("Error")}>=!=</span><span class="text">{formatIRC(lineText(m))}</span></>; break;
		default: body = <><span class="from status-mark">--</span><span class="text">{formatIRC(lineText(m))}</span></>; // WeeChat's prefixes
	}
	return (
		<div data-id={m.id} class={`line t-${m.type} ${standsOut(m) ? "highlight" : ""} ${m.self ? "self" : ""} ${m.ignored ? "ignored" : ""}`}
			title={m.ignored ? t("Ignored ({mask})", { mask: stripIRC(m.ignored) }) : undefined}>
			<time title={fmtDateTime(m.time)}>{time(m.time)}</time>
			{CHAT.includes(m.type) && <ThreadMark m={m} bufferId={m.bufferId} />}
			{body}
			{CHAT.includes(m.type) && <ReactButton m={m} bufferId={m.bufferId} />}
			{!m.ignored && <Previews msg={m} onLoad={onPreviewLoad} />}
			{CHAT.includes(m.type) && <Reactions m={m} bufferId={m.bufferId} />}
		</div>
	);
}

// copyLines: copying across lines gives one plain line per message,
// "12:34 <nick> text", whatever the layout (Extended puts the nick on its
// own row) and without preview cards. A selection inside one message's
// text is left to the browser.
function copyLines(e, msgs) {
	const sel = getSelection();
	if (!sel || sel.isCollapsed) return;
	const box = e.currentTarget;
	// a collapsed group copies as its summary line, as shown
	const lines = [...box.querySelectorAll(".line[data-id], .line[data-group]")].filter((l) => sel.containsNode(l, true));
	if (!lines.length) return;
	if (lines.length === 1) {
		// part of one line's text (a word, a link): copy just that. The
		// whole text (what selecting a line gives in the Extended layout,
		// where nick and time sit in a header) copies as a full line.
		const t = lines[0].querySelector(".text");
		const r = sel.getRangeAt(0);
		const whole = sel.toString().replace(/\s+/g, " ").trim() === (t?.textContent || "").replace(/\s+/g, " ").trim();
		if (t && t.contains(r.startContainer) && t.contains(r.endContainer) && !whole) return;
		// the same for the nick or real name in an Extended header (a triple
		// click on it ends at the start of the text below)
		const head = lines[0].querySelector(".ext-head");
		if (head?.contains(r.startContainer) && head.textContent.includes(sel.toString().trim())) return;
	}
	const byId = new Map(msgs.map((m) => [String(m.id), m]));
	const out = lines.map((l) => {
		const m = l.dataset.id && byId.get(l.dataset.id);
		// IRCCloud style, as in the text logs: "16:59:53 <@nick> message"
		const when = m ? m.time : Number(l.dataset.time);
		const ts = when ? new Date(when).toLocaleTimeString("en-GB", { hour12: false }) : "";
		const plain = (s) => stripIRC(s || "").replace(/\s*\n\s*/g, " ");
		let body;
		if (m && (m.type === "message" || m.type === "self")) body = `<${lineRanks.get((m.nick || "").toLowerCase()) || ""}${m.nick}> ${plain(m.text)}`;
		else if (m && m.type === "action") body = `* ${m.nick} ${plain(m.text)}`;
		else if (m && m.type === "notice") body = `-${m.nick}- ${plain(m.text)}`;
		else if (l.dataset.group) body = "-- " + [...l.querySelectorAll(".cond-part")].map((x) => x.textContent.replace(/\s+/g, " ").trim()).join(", ");
		else body = (l.querySelector(".from")?.textContent.trim() || "--") + " " + (l.querySelector(".text")?.textContent || "").replace(/\s+/g, " ").trim();
		return `${ts} ${body}`.trim();
	});
	e.clipboardData.setData("text/plain", out.join("\n"));
	e.preventDefault();
}

// ExtLine: Extended layout. A header (time, avatar, nick) starts each run of
// lines from one person; the lines themselves sit underneath.
// Realname: the sender's real name beside the nick (Extended layout only,
// as IRCCloud does), without colours, skipped when it only repeats the nick.
// name is a prop so that a change redraws it (see Line about people)
const realnameOf = (nick) => lineNet?.realnames?.[nick?.toLowerCase()] || "";
function Realname({ nick, name }) {
	if (settings.value.realnames === false || !nick) return null;
	const r = stripIRC(name).trim();
	if (!r || r.toLowerCase() === nick.toLowerCase()) return null;
	return <span class="realname" title={r}>{formatRealname(r)}</span>;
}

function ExtLine({ m, cont }) { // also gets people (see Line)
	const fmt = (text) => formatIRC(text, { toggle: (url, key) => <PreviewToggle key={key} msgId={m.id} text={m.text} url={url} onLoad={onPreviewLoad} /> });
	const nick = <span class="nick" data-nick={m.nick} style={colour(m.nick)}>{m.type === "notice" ? `-${m.nick}-` : m.nick}</span>;
	const stamp = <time title={fmtDateTime(m.time)}>{time(m.time)}</time>;
	// IRCCloud style: a bigger avatar beside the name and the messages under it;
	// /me is one line: small avatar — @nick action (italic), no header
	const act = m.type === "action";
	return (
		<div data-id={m.id} class={`line ext t-${m.type} ${cont && !act ? "cont" : ""} ${standsOut(m) ? "highlight" : ""} ${m.self ? "self" : ""} ${m.ignored ? "ignored" : ""}`}
			title={m.ignored ? t("Ignored ({mask})", { mask: stripIRC(m.ignored) }) : undefined}>
			{stamp}
			<span class="from" />
			<ThreadMark m={m} bufferId={m.bufferId} />
			<div class="ext-col">
				{!cont && !act && <div class="ext-head"><Avatar net={lineNet} nick={m.nick} size={18} /><Rank nick={m.nick} />{nick}<Oper nick={m.nick} net={lineNet} /><Bot nick={m.nick} /><Realname nick={m.nick} name={realnameOf(m.nick)} /></div>}
				<span class="text"><StatusTo m={m} />{act ? <><span class="ext-act"><Avatar net={lineNet} nick={m.nick} size={16} /> — <span><Rank nick={m.nick} /><span class="nick" data-nick={m.nick} style={colour(m.nick)}>{m.nick}</span></span><Oper nick={m.nick} net={lineNet} /><Bot nick={m.nick} /></span> {fmt(m.text)}</> : fmt(m.text)}</span>
				{!m.ignored && <Previews msg={m} onLoad={onPreviewLoad} />}
				<Reactions m={m} bufferId={m.bufferId} />
			</div>
			<ReactButton m={m} bufferId={m.bufferId} />
		</div>
	);
}

// Where each buffer was left scrolled up: its top visible line and that
// line's offset. Kept in this tab until the page reloads.
const spots = new Map(); // bufferId -> {id, top}
const spotOf = (el) => {
	const top = el.getBoundingClientRect().top;
	for (const x of el.querySelectorAll("[data-id]")) {
		const b = x.getBoundingClientRect();
		if (b.height && b.bottom > top) return { id: x.dataset.id, top: b.top - top };
	}
	return null;
};
// Keep a line in view: at its offset from the top, or centred.
const follow = (el, p) => {
	if (p.top === undefined) p.el.scrollIntoView({ block: "center" });
	else el.scrollTop += p.el.getBoundingClientRect().top - el.getBoundingClientRect().top - p.top;
};

function Messages({ bufferId, net, buf }) {
	lineNet = net;
	linePM = buf?.kind === "query";
	linkTypes.v = net?.chanTypes || "#&";
	nickSet.v = new Set([...(buf?.users || []).map((u) => u.nick.toLowerCase()), ...(buf?.kind === "query" ? [buf.name.toLowerCase()] : []), ...(net?.currentNick ? [net.currentNick.toLowerCase()] : [])]);
	lineRanks = new Map((buf?.users || []).filter((u) => u.prefix).map((u) => [u.nick.toLowerCase(), u.prefix[0]]));
	tick.value; // subscribe: lines can be added to this buffer without its props changing
	const ref = useRef();
	const [reveal, setReveal] = useState(false); // "Show" on an ignored-messages marker
	useEffect(() => setReveal(false), [bufferId]);
	const stick = useRef(true);
	const prevHeight = useRef(0);
	const anchor = useRef(null); // the line at the top while older history loads
	const inner = useRef();
	const [away, setAway] = useState(false); // scrolled up from the bottom
	const isFar = () => { const el = ref.current; return !!el && !stick.current && el.scrollHeight - el.scrollTop - el.clientHeight > el.clientHeight / 2; };
	useEffect(() => setAway(isFar()), [bufferId]);
	const pinLine = useRef(null); // {el, until, top?}: keep a jumped-to line in view while content loads
	const restore = useRef(null); // the spot to go back to, once its line is there
	const lastUser = useRef(0); // last wheel/touch/key/pointer on the list
	const h = getHistory(bufferId);

	// Leaving a buffer scrolled up: remember the spot as soon as another one
	// is chosen, while the page still shows this one at its usual width.
	const shownBuf = useRef(bufferId);
	const saveSpot = () => {
		const id = shownBuf.current, el = ref.current;
		if (restore.current) return; // left before its lines came: keep the old spot
		const spot = el && (!stick.current || getHistory(id).detached) ? spotOf(el) : null;
		if (spot) spots.set(id, spot); else spots.delete(id);
	};
	useLayoutEffect(() => {
		shownBuf.current = bufferId;
		restore.current = jumpTarget.value?.bufferId === bufferId ? null : spots.get(bufferId) || null;
		stick.current = !restore.current;
		pinLine.current = anchor.current = null;
		prevHeight.current = 0;
	}, [bufferId]);
	useLayoutEffect(() => {
		const stop = activeId.subscribe((id) => { if (id !== shownBuf.current) saveSpot(); });
		return () => { stop(); if (activeId.value === shownBuf.current) saveSpot(); };
	}, []);
	useEffect(() => {
		onPreviewLoad = () => requestAnimationFrame(() => { const el = ref.current; if (el && stick.current) el.scrollTop = el.scrollHeight; });
		return () => (onPreviewLoad = null);
	}, []);
	// Content that grows after rendering (avatars and images loading, web
	// fonts, the window resizing) must not leave us above the bottom.
	useEffect(() => {
		const el = ref.current;
		if (!el) return;
		let alive = true;
		const pin = () => {
			const t = pinLine.current;
			if (t && Date.now() < t.until && t.el.isConnected) follow(el, t);
			else if (stick.current) el.scrollTop = el.scrollHeight;
		};
		// the user taking over ends following a jumped-to line
		const userScroll = () => { pinLine.current = null; lastUser.current = Date.now(); };
		el.addEventListener("wheel", userScroll, { passive: true });
		el.addEventListener("touchstart", userScroll, { passive: true });
		el.addEventListener("touchmove", userScroll, { passive: true });
		el.addEventListener("keydown", userScroll);
		el.addEventListener("pointerdown", userScroll);
		el.addEventListener("load", pin, true); // img load events don't bubble: capture
		el.addEventListener("error", pin, true);
		document.fonts?.ready.then(() => alive && pin());
		// the list's own size (window, keyboard) and its content's: history
		// re-synced on reconnect, previews and avatars growing above the bottom
		const ro = new ResizeObserver(pin);
		ro.observe(el);
		if (inner.current) ro.observe(inner.current);
		return () => {
			alive = false;
			el.removeEventListener("load", pin, true); el.removeEventListener("error", pin, true); ro.disconnect();
			for (const ev of ["wheel", "touchstart", "touchmove", "keydown", "pointerdown"]) el.removeEventListener(ev, userScroll);
		};
	}, []);
	// Our own long-press (phones): Chrome's opens the keyboard-closing word
	// selection first, the page resizes under the finger and its contextmenu
	// never fires. Ours fires a bit earlier and swallows Chrome's.
	const latest = useRef();
	latest.current = { net, buf, msgs: h.msgs };
	useEffect(() => {
		const el = ref.current;
		if (!el) return;
		let timer = 0, fired = 0, held = false, x0 = 0, y0 = 0;
		const cancel = () => { clearTimeout(timer); timer = 0; };
		const start = (e) => {
			cancel();
			if (e.touches.length !== 1) return;
			const t = e.touches[0];
			x0 = t.clientX; y0 = t.clientY;
			const target = e.target;
			timer = setTimeout(() => {
				timer = 0;
				fired = Date.now(); held = true;
				const { net, buf, msgs } = latest.current;
				const fake = { type: "contextmenu", pointerType: "touch", target, clientX: x0, clientY: y0, shiftKey: false,
					preventDefault() {}, stopPropagation() {}, currentTarget: target };
				onMsgClick(fake, net, buf, msgs);
				getSelection()?.removeAllRanges();
			}, 450);
		};
		const move = (e) => {
			const t = e.touches[0];
			if (timer && Math.hypot(t.clientX - x0, t.clientY - y0) > 10) cancel();
		};
		const end = (e) => {
			cancel();
			if (held) { held = false; e.preventDefault(); } // no click (link open) after our menu
		};
		const ctx = (e) => {
			if (held || Date.now() - fired < 1000) { e.preventDefault(); e.stopImmediatePropagation(); getSelection()?.removeAllRanges(); }
		};
		el.addEventListener("touchstart", start, { passive: true });
		el.addEventListener("touchmove", move, { passive: true });
		el.addEventListener("touchend", end);
		el.addEventListener("touchcancel", cancel);
		el.addEventListener("contextmenu", ctx, true);
		return () => {
			cancel();
			el.removeEventListener("touchstart", start); el.removeEventListener("touchmove", move);
			el.removeEventListener("touchend", end); el.removeEventListener("touchcancel", cancel);
			el.removeEventListener("contextmenu", ctx, true);
		};
	}, []);
	useLayoutEffect(() => {
		const el = ref.current;
		if (!el) return;
		const jt = jumpTarget.value;
		if (jt && jt.bufferId === bufferId) {
			const line = el.querySelector(`[data-id="${jt.msgId}"]`);
			if (line) {
				jumpTarget.value = restore.current = null;
				stick.current = false;
				line.scrollIntoView({ block: "center" });
				pinLine.current = { el: line, until: Date.now() + 4000 }; // images loading above keep it centred
				line.classList.add("jumped");
				setTimeout(() => line.classList.remove("jumped"), 2500);
				prevHeight.current = el.scrollHeight;
				return;
			}
			jumpTarget.value = null; // not shown (e.g. hidden as ignored): don't jump later
		}
		const spot = restore.current;
		if (spot && h.loaded) {
			restore.current = null;
			const line = el.querySelector(`[data-id="${spot.id}"]`);
			if (line) pinLine.current = { el: line, top: spot.top, until: Date.now() + 4000 };
			else stick.current = true; // no longer loaded: open at the newest line
		}
		const pl = pinLine.current;
		if (pl && Date.now() < pl.until && pl.el.isConnected) { follow(el, pl); prevHeight.current = el.scrollHeight; return; }
		const an = anchor.current;
		if (stick.current) el.scrollTop = el.scrollHeight;
		else if (an && an.el.isConnected) { // older lines came in above: keep the same line where it was
			el.scrollTop += an.el.getBoundingClientRect().top - an.top;
			if (!h.waiting && !h.loading) anchor.current = null;
		} else if (prevHeight.current && el.scrollHeight > prevHeight.current && el.scrollTop < 50) {
			el.scrollTop += el.scrollHeight - prevHeight.current; // keep position after loading older
		}
		prevHeight.current = el.scrollHeight;
	});
	const onScroll = () => {
		const el = ref.current;
		if (pinLine.current && Date.now() < pinLine.current.until) return; // following a jumped-to line
		// The browser sometimes scrolls the list by itself (e.g. on the first
		// keystroke on phones). Only the user unsticks it from the bottom; a
		// fling's scroll events keep counting as theirs.
		const now = Date.now();
		if (now - lastUser.current < 800) lastUser.current = now;
		else if (stick.current) { el.scrollTop = el.scrollHeight; return; }
		stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 30;
		const far = el.scrollHeight - el.scrollTop - el.clientHeight > el.clientHeight / 2;
		if (far !== away) setAway(far);
		if (el.scrollTop < 100 && h.more && h.loaded) {
			const top = el.getBoundingClientRect().top;
			const line = [...el.querySelectorAll("[data-id]")].find((x) => x.getBoundingClientRect().bottom > top);
			if (line && !anchor.current) anchor.current = { el: line, top: line.getBoundingClientRect().top };
			loadHistory(bufferId);
		}
		if (stick.current && h.msgs.length && !h.detached) markRead(bufferId, newestId(h));
	};

	let lastDay = "";
	return (
		<div class="messages" ref={ref} onScroll={onScroll} onCopy={(e) => copyLines(e, h.msgs)} onClick={(e) => onMsgClick(e, net, buf)} onContextMenu={(e) => onMsgClick(e, net, buf, h.msgs)}>
			<div class="messages-inner" ref={inner}>
			{h.loaded && h.more && !h.waiting && <button class="more" onClick={(e) => { const l = ref.current?.querySelector("[data-id]"); if (l) anchor.current = { el: l, top: l.getBoundingClientRect().top }; loadHistory(bufferId); }}>{t("Load older messages")}</button>}
			{h.waiting && <p class="loading">{t("Fetching older messages from the server…")}</p>}
			{!h.loaded && <p class="loading">{t("Loading…")}</p>}
			{(() => {
				// one flat, keyed list
				const items = [];
				const people = peopleKey(net);
				let prev = null; // previous chat line, for Extended runs
				// Extended: each person's run of lines is one block, so its avatar
				// can stay in view (sticky) while you scroll through it.
				const ext = settings.value.layout === "extended";
				const collapseThreads = !!settings.value.collapseThreads;
				let run = null;
				const closeRun = () => {
					if (!run) return;
					items.push(<div class="ext-run" key={run.key}>
						<div class="run-av"><Avatar net={net} nick={run.nick} size={32} /></div>
						{run.kids}
					</div>);
					run = null;
				};
				const add = (el) => (run ? run.kids.push(el) : items.push(el));
				let marker = h.marker != null && h.msgs.some((x) => x.id > h.marker && !x.self && !AWAY.has(x.type)) ? h.marker : null;
				for (const g of groupMessages(h.msgs, reveal, net?.prefixModes)) {
					if (g.hiddenIgnored) {
						closeRun();
						const n = g.hiddenIgnored.length;
						items.push(<div class="ignored-marker" key={"i" + g.hiddenIgnored[0].id}>
							<span>{tn(n, "{n} ignored message", "{n} ignored messages")}</span>
							<button class="link-btn" onClick={() => setReveal(true)}>{t("Show")}</button>
						</div>);
						continue;
					}
					const first = g.msgs ? g.msgs[0] : g;
					if (marker != null && first.id > marker && !(g.msgs || [g]).every((x) => AWAY.has(x.type))) {
						marker = null;
						closeRun();
						items.push(<div class="unread-marker" key="unread"><span>{t("New messages")}</span></div>);
						prev = null;
					}
					const d = day(first.time);
					if (d !== lastDay) {
						lastDay = d;
						closeRun();
						items.push(<div class="day" key={"d" + first.id}><span>{d}</span></div>);
						prev = null;
					}
					if (collapseThreads && !g.msgs && g.thread && h.msgs.some((x) => x.msgid === g.thread)) continue; // shown in the thread
					const isChat = !g.msgs && CHAT.includes(g.type) && !!g.nick;
					const cont = isChat && prev && prev.type !== "action" && prev.nick === g.nick && g.time - prev.time < 5 * 60000 && !g.ignored === !prev.ignored;
					if (ext && isChat && g.type === "action") closeRun(); // /me: one line with its own small avatar, no gutter one
					else if (ext && isChat && !cont) { closeRun(); run = { key: "r" + g.id, nick: g.nick, kids: [] }; }
					else if (!isChat && !g.msgs) closeRun(); // a status line ends the run
					add(g.msgs ? <Condensed key={"c" + first.id} msgs={g.msgs} split={g.split} people={people} /> : <Line key={"m" + g.id} m={g} cont={cont} people={people} />);
					if (collapseThreads && !g.msgs && g.replies > 0) add(<ThreadSummary key={"t" + g.id} m={g} bufferId={bufferId} msgs={h.msgs} />);
					prev = isChat ? g : g.msgs ? prev : null; // a condensed row doesn't break a run (IRCCloud)
				}
				closeRun();
				return items;
			})()}
			</div>
			{h.detached
				? <button class="jump-latest" onClick={() => { stick.current = true; pinLine.current = null; jumpLatest(bufferId); }}>{t("Jump to latest messages ↓")}</button>
				: away && <button class="jump-latest" title={t("Jump to the bottom")} onClick={() => {
					const el = ref.current; stick.current = true; pinLine.current = null; setAway(false);
					el.scrollTo({ top: el.scrollHeight, behavior: "smooth" });
				}}>↓</button>}
		</div>
	);
}

const AWAY = new Set(["away", "back"]); // our own away changes: not news
const CONDENSABLE = new Set(["join", "part", "quit", "nick", "mode", "kick", "chghost", "account", "away", "back"]);

function isRankMode(text, rankModes) {
	const w = (text || "").split(" ")[0]; // "+ov a b"; in the server buffer "nick +iwx"
	return /^[+-]/.test(w) && [...w.replace(/[+-]/g, "")].every((c) => rankModes.includes(c));
}

// splitKind: "quit" or "join" of a netsplit (target has its servers)
const splitKind = (m) => (m.type === "quit" || m.type === "join") && m.target ? m.type + " " + m.target : "";

// groupMessages applies the status-message and MOTD settings: runs of 2+
// status lines become one condensed group (TheLounge's behaviour).
function groupMessages(msgs, revealIgnored, rankModes = "ov") {
	const s = settings.value;
	const out = [];
	let run = [];
	const flush = () => {
		if (run.length > 1) out.push({ msgs: run, split: !!splitKind(run[0]) });
		else out.push(...run);
		run = [];
	};
	const hideIgnored = !s.showIgnored && !revealIgnored;
	let ign = null; // current run of hidden ignored lines
	for (const m of msgs) {
		if (m.ignored && hideIgnored) {
			// ignored joins/parts/quits just disappear; chat lines collapse
			// into one "N ignored messages" marker per run
			if (CONDENSABLE.has(m.type)) continue;
			if (!ign) { flush(); ign = { hiddenIgnored: [] }; out.push(ign); }
			ign.hiddenIgnored.push(m);
			continue;
		}
		ign = null;
		if (!s.motd && m.type === "motd") continue;
		// modes as in IRCCloud: only ranks (+o, +v…) are condensed or hidden;
		// channel settings, bans and our own user modes always show
		const cond = CONDENSABLE.has(m.type) && (m.type !== "mode" || isRankMode(m.text, rankModes));
		if (cond && s.statusMessages === "hidden") continue;
		// our own away/back lines are condensed even with "Show all"
		const split = splitKind(m); // a netsplit: its own line, also with "Show all"
		const condense = cond && (split || s.statusMessages === "condensed" || AWAY.has(m.type));
		if (condense && run.length && splitKind(run[0]) !== split) flush();
		if (condense && day(m.time) === day((run[0] || m).time)) {
			run.push(m);
			continue;
		}
		flush();
		if (condense) run.push(m);
		else out.push(m);
	}
	flush();
	return out;
}

// condensedText: IRCCloud-style summary of a run of status lines, by name:
// "→ moonlight joined ← Bruno43, Beta and Alpha quit ↔ hugo popped in".
function condensedText(msgs) {
	const st = new Map(); // folded nick → { nick, first, last } of join/leave
	const nicks = [], kicks = [];
	let modes = 0, hosts = 0, accounts = 0, away = 0;
	for (const m of msgs) {
		if (m.type === "join" || m.type === "part" || m.type === "quit") {
			const k = (m.nick || "").toLowerCase();
			const e = st.get(k) || { nick: m.nick, first: m.type };
			e.last = m.type;
			st.set(k, e);
		} else if (m.type === "nick") nicks.push([m.nick, m.text]);
		else if (m.type === "kick") kicks.push(m.text.split(" ")[0]);
		else if (m.type === "mode") modes += Math.max(1, (m.text.split(" ")[0] || "").replace(/[+-]/g, "").length);
		else if (m.type === "chghost") hosts++;
		else if (m.type === "account") accounts++;
		else away++;
	}
	const joined = [], left = [], quit = [], popped = [], out = [];
	for (const e of st.values()) {
		const leftType = e.last === "part" ? left : quit;
		if (e.first === "join" && e.last === "join") joined.push(e.nick);
		else if (e.first === "join") popped.push(e.nick); // joined and left again
		else if (e.last === "join") popped.push(e.nick); // left and came back
		else leftType.push(e.nick);
	}
	const names = (list) => {
		const shown = list.length > 5 ? [...list.slice(0, 4), t("{n} others", { n: list.length - 4 })] : list;
		return shown.map((n, i) => <>{i > 0 && (i === shown.length - 1 ? t(" and ") : ", ")}{n.includes(" ") ? n : <span class="nick" data-nick={n} style={colour(n)}>{n}</span>}</>);
	};
	const part = (cls, mark, list, verb) => list.length > 0 && out.push(<span class="cond-part"><span class={cls}>{mark}</span> {names(list)} {verb}</span>);
	part("join-mark", "→", joined, t("joined"));
	part("leave-mark", "←", left, t("left"));
	part("leave-mark", "←", quit, t("quit"));
	part("status-mark", "↔", popped, t("popped in"));
	if (nicks.length) out.push(<span class="cond-part">{nicks.map(([a, b], i) => <>{i > 0 && ", "}{a} → <span class="nick" data-nick={b} style={colour(b)}>{b}</span></>)}</span>);
	if (kicks.length) out.push(<span class="cond-part"><span class="leave-mark">←</span> {kicks.length > 1 ? tx("{names} were kicked", { names: names(kicks) }) : tx("{names} was kicked", { names: names(kicks) })}</span>);
	if (modes) out.push(<span class="cond-part">{tn(modes, "{n} mode set", "{n} modes set")}</span>);
	if (hosts) out.push(<span class="cond-part">{tn(hosts, "{n} host change", "{n} host changes")}</span>);
	if (accounts) out.push(<span class="cond-part">{tn(accounts, "{n} login change", "{n} login changes")}</span>);
	if (away) out.push(<span class="cond-part">{tn(away, "{n} away change", "{n} away changes")}</span>);
	return out;
}

function SplitText({ m }) {
	const servers = m.target.startsWith("*.") ? "" : m.target.replace(" ", " ↔ "); // "*.net *.split": hidden
	return <span class="cond-part"><b>{m.type === "quit" ? t("Netsplit") : t("Netsplit over")}</b>{servers && <> {servers}</>}</span>;
}

function Condensed({ msgs, split, people }) {
	const [open, setOpen] = useState(false);
	const box = useRef();
	const atBottom = useRef(false);
	// show what was expanded: near the bottom (or with the phone keyboard
	// up) the new lines would otherwise stay out of sight. At the bottom, stay
	// there: "nearest" would only show the group and push any later lines
	// under the input.
	useLayoutEffect(() => {
		if (!open) return;
		const list = box.current?.closest(".messages");
		if (atBottom.current && list) list.scrollTop = list.scrollHeight;
		else box.current?.scrollIntoView({ block: "nearest" });
	}, [open]);
	const toggle = () => {
		const list = box.current?.closest(".messages");
		atBottom.current = !!list && list.scrollHeight - list.scrollTop - list.clientHeight < 30;
		setOpen(!open);
	};
	return (
		<div ref={box} class={`condensed ${open ? "open" : ""}`}>
			<div class="line t-condensed" data-group={open ? undefined : "1"} data-time={msgs[0].time} onClick={toggle}>
				<time>{time(msgs[0].time)}</time>
				<span class="from"><Icon name="caret" size={14} class="toggle" /></span>
				<span class="text">{split && <SplitText m={msgs[0]} />}{condensedText(msgs)}</span>
			</div>
			{open && msgs.map((m) => <Line key={m.id} m={m} people={people} />)}
		</div>
	);
}

function onMsgClick(e, net, buf, msgs) {
	const nickEl = e.target.closest("[data-nick]");
	if (nickEl) return openMenu(e, userMenu(buf, net, nickEl.dataset.nick));
	const chanEl = e.target.closest("[data-chan]");
	if (chanEl) return openMenu(e, inlineChannelMenu(net, buf, chanEl.dataset.chan));
	if (e.type === "contextmenu") lineMenu(e, buf, msgs);
}

// Select text: the message alone in a dialog, where the phone's own
// long-press selection (handles, Copy/Share bar) works as usual.
const selectText = signal(null);
function SelectText() {
	const sel = selectText.value;
	if (!sel) return null;
	const close = () => (selectText.value = null);
	return (
		<div class="modal" onClick={(e) => e.target === e.currentTarget && close()} onKeyDown={(e) => e.key === "Escape" && close()}>
			<div class="confirm select-text" role="dialog" aria-label={t("Select text")}>
				<h2>{sel.nick}</h2>
				<p class="select-text-body">{sel.text}</p>
				<div class="actions"><button type="button" onClick={close} autofocus>{t("Close")}</button></div>
			</div>
		</div>
	);
}

// quoteLine puts "[time] <nick> text" in the input box, after what's there,
// ready to keep typing.
function quoteLine(text) {
	const ta = document.querySelector(".chat-input textarea");
	if (!ta) return;
	// "> " quotes go on their own line, so what you type next isn't part of it
	const nl = text.startsWith("> ");
	ta.value = (ta.value ? ta.value.replace(/\s*$/, nl ? "\n" : " ") : "") + text + (nl ? "\n" : " ");
	ta.dispatchEvent(new Event("input", { bubbles: true }));
	ta.focus();
}

// linkItems: copy and share, for each link
function linkItems(urls) {
	const short = (u) => (u.length > 40 ? u.slice(0, 39) + "…" : u);
	return urls.flatMap((url) => [
		{ label: t("Copy link {url}", { url: short(url.replace(/^https?:\/\//, "")) }), icon: "list", action: () => copyText(url) },
		...(navigator.share ? [{ label: t("Share link…"), icon: "send", action: () => navigator.share({ url }).catch(() => {}) }] : []),
	]);
}

// lineMenu: right-click on a message, or a long-press on a phone (which the
// browser turns into a contextmenu event): Reply, React, Copy. Links and
// selected text keep the browser's own menu.
function lineMenu(e, buf, msgs) {
	const touch = e.pointerType === "touch" || e.sourceCapabilities?.firesTouchEvents;
	if (e.target.closest(touch ? "img, video" : "a[href], img, video") || (!touch && String(getSelection()).trim())) return;
	if (touch) getSelection()?.removeAllRanges(); // the long-press picked a word
	const lineEl = e.target.closest(".line");
	const id = lineEl?.dataset.id;
	const m = id && msgs?.find((x) => String(x.id) === id);
	if (lineEl && (!m || !CHAT.includes(m.type))) return eventMenu(e, lineEl, m);
	if (!m) return;
	// IRCCloud: who said it on top, then the links, then the message actions
	const host = buf.users?.find((u) => u.nick.toLowerCase() === (m.nick || "").toLowerCase())?.host;
	const items = [{ label: host ? `${m.nick} (${stripIRC(host)})` : m.nick, icon: "user", title: true, action: () => {} }];
	const inName = e.target.closest(".realname a[href]")?.href; // long-press on a link in the real name
	items.push(...linkItems(inName ? [inName] : linksIn(m.text).slice(0, 3)));
	items.push({ type: "divider" });
	if (m.msgid && ["message", "action"].includes(m.type) && !findBuffer(buf.id).net?.noReply)
		items.push({ label: t("Reply in thread"), icon: "reply", action: () => openThread(buf.id, m.thread || m.msgid) });
	if (m.msgid && !findBuffer(buf.id).net?.noReact) {
		const x = e.clientX, y = e.clientY;
		items.push({ label: t("React…"), icon: "smile", action: () => (reactPicker.value = { bufferId: buf.id, msgid: m.msgid, x, y }) });
	}
	const plain = stripIRC(m.text || "").replace(/\s*\n\s*/g, " ");
	const who = m.type === "action" ? `* ${m.nick}` : m.type === "notice" ? `-${m.nick}-` : `<${m.nick}>`;
	if (touch) items.push({ label: t("Select text"), icon: "edit", action: () => (selectText.value = { nick: m.nick, text: stripIRC(m.text || "") }) }); // desktop: drag to select
	items.push({ label: t("Copy message"), icon: "list", action: () => copyText(`[${time(m.time)}] ${who} ${plain}`) });
	items.push({ label: t("Quote"), icon: "list", action: () => quoteLine(`> ${who} ${plain}`) });
	openMenu(e, items);
}

// eventMenu: joins, parts, modes, server lines and condensed groups get
// the copy actions too, using the text as shown.
function eventMenu(e, lineEl, m) {
	const text = lineEl.innerText.replace(/\s*\n\s*/g, " ").trim();
	if (!text) return;
	const items = [];
	if (m?.nick) items.push({ label: m.nick, icon: "user", title: true, action: () => {} }, { type: "divider" });
	const link = e.target.closest("a[href]")?.href; // only on phones, see lineMenu
	if (link) items.push(...linkItems([link]));
	if (e.pointerType === "touch" || e.sourceCapabilities?.firesTouchEvents)
		items.push({ label: t("Select text"), icon: "edit", action: () => (selectText.value = { nick: m?.nick || "", text }) });
	items.push({ label: t("Copy message"), icon: "list", action: () => copyText(text) });
	items.push({ label: t("Quote"), icon: "list", action: () => quoteLine(`> ${text}`) });
	openMenu(e, items);
}

// HttpNotice: admins on a plain-HTTP instance learn why notifications,
// push and app install are missing. Once per browser.
const httpSeen = signal(localStorage.getItem("lc.httpNotice") === "1");
function HttpNotice() {
	tick.value; // state.admin arrives with the hello event
	if (window.isSecureContext || guestMode || !state.admin || httpSeen.value) return null;
	const close = () => { localStorage.setItem("lc.httpNotice", "1"); httpSeen.value = true; };
	return (
		<div class="banner">
			{t("This instance is served over plain HTTP, so browsers turn off notifications, push and installing as an app. See docs/webservers.")}
			{" "}<button type="button" class="btn btn-small btn-plain" onClick={close}>{t("Dismiss")}</button>
		</div>
	);
}

// The user list. On phones it slides (style.css), so once closed it stays on
// the page until it's out of sight.
function UserPanel({ open, buf, net, onClose }) {
	const [there, setThere] = useState(open);
	useEffect(() => {
		if (open) { setThere(true); return; }
		const id = setTimeout(() => setThere(false), 250);
		return () => clearTimeout(id);
	}, [open]);
	const slides = there && matchMedia("(max-width: 768px) and (prefers-reduced-motion: no-preference)").matches;
	if (!open && !slides) return null;
	return <><div class={open ? "userlist-overlay" : "userlist-overlay closing"} onClick={onClose} /><UserList buf={buf} net={net} closing={!open} /></>;
}

function UserList({ buf, net, closing }) {
	tick.value; // subscribe: "users" events change buf.users in place
	const [q, setQ] = useState("");
	const rank = (p) => (p ? "~&@%+".indexOf(p[0]) : 9);
	const users = [...(buf.users || [])].sort((a, b) => {
		const ra = rank(a.prefix) < 0 ? 8 : rank(a.prefix), rb = rank(b.prefix) < 0 ? 8 : rank(b.prefix);
		return ra - rb || a.nick.localeCompare(b.nick, undefined, { sensitivity: "base" });
	});
	const shown = q ? users.filter((u) => u.nick.toLowerCase().includes(q.toLowerCase())) : users;
	const item = (u) => (
		<button key={u.nick} class={u.away ? "user away" : "user"} data-nick={u.nick} title={(u.host ? `${u.nick} (${stripIRC(u.host)})` : u.nick) + (u.away ? t(" (away)") : "")}
			onClick={(e) => openMenu(e, userMenu(buf, net, u.nick))}
			onContextMenu={(e) => openMenu(e, userMenu(buf, net, u.nick))}>
			<Avatar net={net} nick={u.nick} size={20} /><span class="prefix rank" data-rank={RANK_OF[u.prefix?.[0]] || "other"}>{u.prefix?.[0]}</span><span class="u-nick">{u.nick}</span><Oper nick={u.nick} net={net} /><Bot nick={u.nick} net={net} />
		</button>
	);
	return (
		<aside class={closing ? "userlist closing" : "userlist"}>
			<div class="count">
				<input type="search" class="search" placeholder={tn(users.length, "Search {n} user…", "Search {n} users…")}
					value={q} onInput={(e) => setQ(e.target.value)} aria-label={t("Search users")} />
			</div>
			<div class={"names" + (settings.value.groupUsers === false ? "" : " grouped")}>
				{settings.value.groupUsers === false ? shown.map(item) : rankGroups(shown, net).map((g) => (
					<div class="user-group" data-rank={g.rank} key={g.rank + g.sym}>
						<div class="user-group-header"><span>{g.label}</span><span>{g.sym ? g.sym + " " : ""}{g.users.length}</span></div>
						{g.users.map(item)}
					</div>
				))}
			</div>
		</aside>
	);
}

// Rank groups for the user list (IRCCloud style, as in ptirc-webchat):
// one per prefix the network has (ISUPPORT PREFIX), highest first, then
// everyone else. Empty groups are left out.
const RANK_NAMES = { "!": ["ircop", "Opers"], "~": ["owner", t("Owners")], "&": ["admin", t("Admins")], "@": ["operator", t("Ops")], "%": ["halfop", t("Halfops")], "+": ["voice", t("Voiced")] };
function rankGroups(users, net) {
	const syms = net?.prefixSyms || "~&@%+";
	const groups = [...syms].map((sym) => ({ sym, rank: RANK_NAMES[sym]?.[0] || "other", label: RANK_NAMES[sym]?.[1] || sym, users: [] }));
	const rest = { sym: "", rank: "member", label: t("Members"), users: [] };
	for (const u of users) (groups.find((g) => g.sym === u.prefix?.[0]) || rest).users.push(u);
	return [...groups, rest].filter((g) => g.users.length);
}

// NickButton shows the current nick; click to edit it in place.
function NickButton({ nick, bufferId, onDone }) {
	const [editing, setEditing] = useState(false);
	if (editing) {
		const finish = (save, value) => {
			setEditing(false);
			const v = (value || "").trim();
			if (save && v && v !== nick && !/\s/.test(v)) send({ type: "input", bufferId, text: "/nick " + v });
			onDone?.();
		};
		return (
			<input class="input-nick editing" defaultValue={nick} maxLength="64" aria-label={t("New nick")} spellcheck={false}
				ref={(el) => el && !el.dataset.f && (el.dataset.f = "1", setTimeout(() => { el.focus(); el.select(); }))}
				onKeyDown={(e) => {
					if (e.key === "Enter") { e.preventDefault(); finish(true, e.currentTarget.value); }
					else if (e.key === "Escape") { e.preventDefault(); finish(false); }
				}}
				onBlur={(e) => finish(true, e.currentTarget.value)} />
		);
	}
	const rank = findBuffer(bufferId)?.buf?.users?.find((u) => u.nick.toLowerCase() === (nick || "").toLowerCase())?.prefix?.[0];
	return <button type="button" class="input-nick" title={t("Change nick")} style={colour(nick)} onClick={() => setEditing(true)}>
		{rank && <span class="rank" data-rank={RANK_OF[rank] || "other"}>{rank}</span>}{nick}</button>;
}

function Typing({ bufferId }) {
	tick.value; // re-render on typing changes
	const who = typingIn(bufferId);
	// always there (empty when nobody types), under the input bar like
	// IRCCloud, so it never covers the last message or makes the layout jump
	if (!who.length) return <div class="typing" aria-live="polite" />;
	const names = who.length > 3 ? t("{names} and {n} more", { names: who.slice(0, 3).join(", "), n: who.length - 3 })
		: who.length === 1 ? who[0] : who.slice(0, -1).join(", ") + t(" and ") + who[who.length - 1];
	return <div class="typing" aria-live="polite">{who.length === 1 ? t("{names} is typing…", { names }) : t("{names} are typing…", { names })}</div>;
}

// "Ignored" next to a private chat's name; reads the live buffer (the
// header itself doesn't redraw when only the buffer's info changes)
function IgnoredTag({ id }) {
	tick.value;
	const { buf } = findBuffer(id);
	if (!buf?.ignored) return null;
	return <span class="ignored-tag" title={t("You are ignoring {mask}", { mask: stripIRC(buf.ignored) })}><Icon name="eyeOff" size={14} /> {t("Ignored")}</span>;
}

// NickOverlay colours the nicks typed in the message box, like IRCCloud: a
// layer behind the textarea shows the same text with nick colours while the
// textarea's own text is transparent. Only used when the text has a known
// nick and nothing that could render with a different width (formatting
// codes, sticky formatting); otherwise the textarea shows as usual.
function NickOverlay({ input, nicks }) {
	const hl = useRef(null);
	const known = useRef(new Set());
	known.current = new Set((nicks || []).map((n) => n.toLowerCase()));
	useEffect(() => {
		const ta = input.current, el = hl.current;
		if (!ta || !el) return;
		let last = null;
		const esc = (s) => s.replace(/[&<>]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;" })[c]);
		const sync = () => {
			const v = ta.value;
			// a command: no nick button, like IRCCloud (a stray space before the / shows)
			ta.form?.classList.toggle("is-cmd", v.startsWith("/") && !v.startsWith("//"));
			const back = v && !/^\/(?!\/|me )/i.test(v) ? inputBack() : null; // commands aren't sent with it
			const key = (back ? back.fg + back.bg : "") + "|" + (ta.dataset.sty || "") + "|" + v + "|" + ta.offsetWidth + "|" + ta.offsetHeight + "|" + ta.scrollTop + "|" + ta.style.cssText + "|" + document.documentElement.dataset.theme;
			if (key === last) return;
			last = key;
			let any = false;
			const plain = !v || /[\x00-\x09\x0b-\x1f]/.test(v);
			const html = back && !plain ? `<span style="background:${back.bg}">${esc(v)}</span>` : settings.value.coloredNicks === false || plain || ta.style.getPropertyValue("--sty-fg")
				? "" : esc(v).replace(/[^\s,:;!?.'"()]+/g, (w) => {
					if (!known.current.has(w.toLowerCase())) return w;
					any = true;
					return `<span style="color:${nickColour(w)}">${w}</span>`;
				});
			if (back && html) any = true;
			ta.classList.toggle("hl-on", any);
			ta.classList.toggle("hl-back", any && !!back);
			if (!any) { el.hidden = true; return; }
			const cs = getComputedStyle(ta);
			Object.assign(el.style, {
				left: ta.offsetLeft + "px", top: ta.offsetTop + "px", width: ta.clientWidth + "px", height: ta.clientHeight + "px",
				padding: cs.padding,
				color: back?.fg || "", textDecorationLine: cs.textDecorationLine,
			});
			// one by one: cs.font is empty when ligatures are off (style.css)
			for (const k of ["fontFamily", "fontSize", "fontWeight", "fontStyle", "fontStretch", "fontVariantLigatures", "fontFeatureSettings", "letterSpacing", "wordSpacing", "lineHeight"]) el.style[k] = cs[k];
			el.innerHTML = html + (v.endsWith("\n") ? " " : "");
			el.hidden = false;
			el.scrollTop = ta.scrollTop;
		};
		ta.addEventListener("input", sync);
		ta.addEventListener("scroll", sync);
		const iv = setInterval(sync, 150); // values set from code (completion, history) fire no input event
		sync();
		return () => { clearInterval(iv); ta.removeEventListener("input", sync); ta.removeEventListener("scroll", sync); ta.classList.remove("hl-on", "hl-back"); };
	}, []);
	return <div class="input-hl" ref={hl} aria-hidden="true" hidden />;
}

function Input({ bufferId, nicks, nick, channels }) {
	const [sug, setSug] = useState(null); // autocomplete popup
	const [sugI, setSugI] = useState(0);
	const sugMoved = useRef(false); // Enter picks a suggestion only after ↑/↓
	const sugTimer = useRef();
	const closeSug = () => { clearTimeout(sugTimer.current); setSug(null); };
	const updateSug = (waited) => {
		clearTimeout(sugTimer.current);
		const el = ref.current;
		if (!el || !settings.value.autocomplete || el.selectionStart !== el.selectionEnd) { setSug(null); return; }
		const s = suggest(el.value, el.selectionStart, { nicks, channels, asYouType: settings.value.suggestNicks });
		if (s?.plain && !sug && !waited) { sugTimer.current = setTimeout(() => updateSug(true), 250); return; } // not at every word while typing fast
		setSug(s);
		setSugI(s?.plain ? -1 : 0); // plain: nothing is picked before ↓
		sugMoved.current = false;
	};
	const pickSug = (i) => {
		const el = ref.current, it = sug.items[i];
		el.value = el.value.slice(0, sug.start) + it.insert + el.value.slice(sug.end).replace(/^ /, "");
		const pos = sug.start + it.insert.length;
		el.setSelectionRange(pos, pos);
		setSug(null);
		resize();
		el.focus();
	};
	const ref = useRef();
	const histRef = useRef(null); // this buffer's sent lines (Up/Down), like WeeChat
	if (!histRef.current || histRef.current.id !== bufferId) {
		const { net, buf } = findBuffer(bufferId);
		histRef.current = inputHistory(guestMode ? "" : state.username, net, buf, bufferId);
	}
	const tabRef = useRef(null);
	useLayoutEffect(() => { const close = openDraft(bufferId, ref.current, histRef.current); resize(); return close; }, [bufferId]); // unsent text stays with its conversation
	useEffect(() => { ref.current?.focus(); }, [bufferId]);

	const fileRef = useRef();
	const [emojiOpen, setEmojiOpen] = useState(false);
	const [colorOpen, setColorOpen] = useState(false);
	useEffect(() => { setEmojiOpen(false); setColorOpen(false); closeSug(); return () => clearTimeout(sugTimer.current); }, [bufferId]);
	// emoji: insert as is; emoticons get spaces around them so they stay separate words
	const pickEmoji = (text, spaced) => insertAtCursor(ref.current, text, !spaced);
	const clear = () => { ref.current.value = ""; saveDraft(); resize(); };
	// IRCv3 typing: "active" at most every 3 s while there's text (not for
	// /commands), "done" when the input is emptied without sending.
	const typingRef = useRef({ last: 0, buf: 0 });
	const typed = () => {
		if (!settings.value.shareTyping) return;
		const t = typingRef.current, v = ref.current.value;
		if (v && !v.startsWith("/")) {
			if (Date.now() - t.last > 3000 || t.buf !== bufferId) {
				send({ type: "typing", bufferId, text: "active" });
				t.last = Date.now(); t.buf = bufferId;
			}
		} else if (t.last) {
			send({ type: "typing", bufferId: t.buf, text: "done" });
			t.last = 0;
		}
	};
	const submit = () => {
		typingRef.current.last = 0; // the message itself ends "typing" for everyone
		let text = ref.current.value;
		if (!text.trim()) return;
		const typedText = text; // for the input history
		if (/^\/boast\s*$/i.test(text)) { clear(); insertAtCursor(ref.current, boast()); return; } // to edit or send
		const fm = /^\/format(?:\s+(.*))?$/is.exec(text);
		if (fm) { // sent as text; only /me works inside it
			if (!fm[1]?.trim()) return;
			const [, me, body] = /^(\/me )?(.*)$/is.exec(fm[1]);
			text = markup(body, stickyColour());
			text = me ? me + text : text.startsWith("/") ? "/" + text : text;
		}
		const lines = text.split("\n").length;
		if (serverCfg.value.uploads && lines > serverCfg.value.pasteLines && (!text.startsWith("/") || fm)) {
			const h = histRef.current;
			pastePrompt.value = { bufferId, text: closeFormat(text), plain: fm?.[1] ?? text, onDone: clear, onLines: () => addInput(h, typedText) };
			return;
		}
		const jm = /^\/j(?:oin)?\s+(\S+)/i.exec(text);
		if (jm) {
			const net = state.networks.find((n) => n.buffers.some((b) => b.id === bufferId));
			if (net) expectJoin(net, jm[1]);
		}
		const qm = /^\/q(?:uery)?\s+([^\s#&+!,]+)/i.exec(text); // as WeeChat: go to the conversation
		if (qm) {
			const net = state.networks.find((n) => n.buffers.some((b) => b.id === bufferId));
			if (net) expectQuery(net, qm[1]);
		}
		if (/^\/server\s+raw\s*$/i.test(text) && !guestMode) { // WeeChat's /server raw
			const net = state.networks.find((n) => n.buffers.some((b) => b.id === bufferId));
			if (net) { openRaw(net.id); clear(); return; }
		}
		const flip = /^\/(tableflip|unflip|lenny|shrug)(?:\s+(.*))?$/is.exec(text); // send the emoticon, after any text
		if (flip) text = ((flip[2] || "").trim() + " " + FACES[flip[1].toLowerCase()]).trim();
		noteWhois(state.networks.find((n) => n.buffers.some((b) => b.id === bufferId)), text);
		if (!trySlap(bufferId, text)) send({ type: "input", bufferId, text: closeFormat(applySticky(text)) });
		setColorOpen(false);
		setEmojiOpen(false);
		closeSug();
		addInput(histRef.current, fm ? typedText : text);
		clear();
	};
	const resize = () => {
		const el = ref.current;
		if (FIELD_SIZING) return; // CSS sizes it; collapsing it here made the list above flicker
		el.style.height = "auto";
		const lh = parseFloat(getComputedStyle(el).lineHeight) || 21;
		el.style.height = Math.min(el.scrollHeight, Math.round(lh * 3 + 12)) + "px"; // grow to 3 lines, then scroll
	};
	const onKey = (e) => {
		const el = ref.current;
		clearTimeout(sugTimer.current);
		// suggested as you type: until ↓ picks one, the keys do what they always do
		const idle = sug?.plain && !sugMoved.current;
		if (idle && (e.key === "ArrowUp" || e.key === "Tab" || (e.key === "ArrowDown" && el.value.slice(el.selectionEnd).includes("\n")))) setSug(null);
		else if (sug) {
			if (e.key === "ArrowDown" || e.key === "ArrowUp") {
				e.preventDefault();
				setSugI((sugI + (e.key === "ArrowDown" ? 1 : sug.items.length - 1)) % sug.items.length);
				sugMoved.current = true;
				return;
			}
			// Enter on a half-typed command (/tab) completes it instead of sending
			// an unknown command; a whole command name is sent as typed
			const half = e.key === "Enter" && !e.shiftKey && /^\/\w+$/.test(el.value) && sug.items[0]?.label?.startsWith("/") &&
				!sug.items.some((x) => x.label.toLowerCase() === el.value.toLowerCase());
			if (e.key === "Tab" || (e.key === "Enter" && !e.shiftKey && (sugMoved.current || half))) { e.preventDefault(); pickSug(sugI); return; }
			if (e.key === "Escape") { e.preventDefault(); setSug(null); return; }
		}
		if (e.key === "Enter" && !e.shiftKey) {
			e.preventDefault();
			submit();
			return;
		}
		// Ctrl+B/I/U insert the mIRC toggles, as in other IRC clients
		const fmtKey = (e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && { b: "\x02", i: "\x1d", u: "\x1f" }[e.key.toLowerCase()];
		if (fmtKey) {
			e.preventDefault();
			insertAtCursor(el, fmtKey, true);
			return;
		}
		if (e.key === "Tab" && settings.value.autocomplete) {
			e.preventDefault();
			// nick completion; repeated Tab cycles
			const t = tabRef.current;
			if (t && el.value === t.result) {
				t.i = (t.i + 1) % t.matches.length;
			} else {
				const before = el.value.slice(0, el.selectionStart);
				const word = before.split(/\s/).pop();
				if (!word) return;
				const matches = matchNicks(nicks, word);
				if (!matches.length) return;
				tabRef.current = { matches, i: 0, base: before.slice(0, before.length - word.length), after: el.value.slice(el.selectionStart) };
			}
			const tt = tabRef.current;
			const suffix = tt.base === "" ? (settings.value.nickPostfix || "") + " " : " ";
			const head = tt.base + tt.matches[tt.i] + suffix;
			el.value = head + tt.after.trimStart();
			el.setSelectionRange(head.length, head.length); // caret stays after the nick
			tt.result = el.value;
			return;
		}
		const hh = histRef.current;
		if (e.key === "ArrowUp" && !el.value.slice(0, el.selectionStart).includes("\n") && hh.list.length) {
			e.preventDefault();
			if (hh.pos < 0) hh.unsent = el.value; // ArrowDown brings it back
			hh.pos = hh.pos < 0 ? hh.list.length - 1 : Math.max(0, hh.pos - 1);
			el.value = hh.list[hh.pos];
		} else if (e.key === "ArrowDown" && hh.pos >= 0) {
			e.preventDefault();
			hh.pos++;
			el.value = hh.pos < hh.list.length ? hh.list[hh.pos] : hh.unsent || "";
			if (hh.pos >= hh.list.length) hh.pos = -1;
		}
	};
	return (
		<>
		<form class="chat-input" onSubmit={(e) => { e.preventDefault(); submit(); }}>
			{nick && <NickButton nick={nick} bufferId={bufferId} onDone={() => ref.current?.focus()} />}
			{sug && <SuggestList sug={sug} index={sugI} onPick={pickSug} />}
			<NickOverlay input={ref} nicks={nicks} />
			<textarea ref={ref} rows="1" onKeyDown={onKey} onInput={() => { resize(); updateSug(); typed(); }} onBlur={closeSug} placeholder={t("Message… (/help for commands)")} enterkeyhint="send" {...inputStyle()}
				onPaste={(e) => {
					// screenshots (Windows Print Screen / Snipping Tool, macOS, Linux) arrive as
					// clipboard files; some browsers only list them under items
					let files = [...(e.clipboardData?.files || [])];
					if (!files.length) files = [...(e.clipboardData?.items || [])].filter((i) => i.kind === "file").map((i) => i.getAsFile()).filter(Boolean);
					if (files.length && serverCfg.value.uploads) { e.preventDefault(); uploadFiles(files, bufferId); }
				}} />
			{serverCfg.value.uploads && (
				<>
					<input ref={fileRef} type="file" multiple hidden onChange={(e) => { uploadFiles([...e.target.files], bufferId); e.target.value = ""; }} />
					<button type="button" class="attach" title={t("Upload files")} aria-label={t("Upload files")} onClick={() => fileRef.current.click()}><Icon name="attach" size={18} /></button>
				</>
			)}
			<button type="button" class={`color-btn ${colorOpen ? "active" : ""} ${stickyActive() ? "sticky" : ""}`} title={stickyActive() ? t("Colours and formatting (kept for your messages)") : t("Colours and formatting")}
				aria-label={t("Colours and formatting")} aria-expanded={colorOpen}
				onMouseDown={(e) => e.preventDefault()} onClick={() => { setColorOpen(!colorOpen); setEmojiOpen(false); }}><Icon name="palette" size={18} /></button>
			{colorOpen && <ColorPopup textarea={ref.current} onClose={() => setColorOpen(false)} />}
			<button type="button" class={`emoji-btn ${emojiOpen ? "active" : ""}`} title={t("Emoji")} aria-label={t("Emoji")} aria-expanded={emojiOpen}
				onMouseDown={(e) => e.preventDefault()} onClick={() => { setEmojiOpen(!emojiOpen); setColorOpen(false); }}><Icon name="smile" size={18} /></button>
			{emojiOpen && <EmojiPopup onPick={pickEmoji} onClose={() => setEmojiOpen(false)} onFocusInput={() => ref.current?.focus()} />}
			<button type="submit" class="send" aria-label={t("Send")}><Icon name="send" size={16} /></button>
		</form>
		<Typing bufferId={bufferId} />
		</>
	);
}

// CertBox: generate / upload (ZNC .pem) / remove a client certificate.
// The private key never comes back to the browser, only fingerprints.
// the network's STS policy (internal/core/sts.go), if it has one
function StsBox({ net }) {
	tick.value;
	if (!(net.stsUntil > Date.now())) return null;
	return (
		<div class="connect-row sts-box"><label>{t("STS policy")}</label>
			<div class="stack">
				<p class="hint">{t("This network asked to be reached only over TLS, until {date} for now. LoungeChat does so whatever is set here, and always checks the server's certificate, even with \"Skip server certificate verification\" on.", { date: fmtDate(net.stsUntil) })}</p>
				<div class="inline"><button type="button" class="btn btn-small btn-plain" title={t("If the network still asks for it, it's set again the next time you connect.")} onClick={() => send({ type: "network_sts_clear", networkId: net.id })}>{t("Clear STS policy for this network")}</button></div>
			</div>
		</div>
	);
}

function CertBox({ net }) {
	tick.value;
	const fileRef = useRef();
	const upload = async (file) => {
		if (!file) return;
		const pem = await file.text();
		send({ type: "network_cert", networkId: net.id, pem });
	};
	return (
		<div class="stack cert-box">
			{net.certFP ? (
				<>
					<div class="fp"><span>SHA-256</span><code>{net.certFP}</code></div>
					<div class="fp"><span>SHA-512</span><code>{net.certFP512}</code></div>
					<p class="hint">{tx("Register it once with {cmd} (the services may want the SHA-512 one). With a certificate, SASL EXTERNAL is tried first and the SASL password stays as a fallback.", { cmd: <code>/NS CERT ADD {net.certFP}</code> })}</p>
				</>
			) : <p class="hint">{tx("No certificate. Generate one, or upload the {pem} you used with ZNC: certificate and unencrypted key concatenated in one file, in either order.", { pem: <code>.pem</code> })}</p>}
			<div class="inline">
				<button type="button" class="btn btn-small" onClick={() => send({ type: "network_cert", networkId: net.id, generate: true })}>{net.certFP ? t("Regenerate") : t("Generate")}</button>
				<button type="button" class="btn btn-small btn-plain" onClick={() => fileRef.current.click()}>{t("Upload .pem…")}</button>
				{net.certFP && <button type="button" class="btn btn-small btn-plain danger" onClick={() => send({ type: "network_cert", networkId: net.id, pem: "" })}>{t("Remove")}</button>}
				<input ref={fileRef} type="file" accept=".pem,.crt,.key,text/plain" hidden onChange={(e) => { upload(e.currentTarget.files[0]); e.currentTarget.value = ""; }} />
			</div>
		</div>
	);
}

const NET_PANES = [["connection", t("Connection")], ["identity", t("Identity")], ["onconnect", t("On connect")], ["pm", t("Blocked users")]];

// password box: the eye shows what's typed or, for a saved password, fetches
// and shows it (sent only on that click); [Clear password] removes a saved one
function PassField({ name, saved, netId }) {
	const [clear, setClear] = useState(false);
	const [wanted, setWanted] = useState(false);
	const box = useRef();
	const secret = netSecrets.value[netId]?.[name];
	useEffect(() => {
		if (wanted && secret !== undefined && box.current && !box.current.value) box.current.value = secret;
	}, [wanted, secret]);
	const toggle = (show) => {
		if (show && saved && !clear && !box.current.value) { const { [netId]: _, ...rest } = netSecrets.value; netSecrets.value = rest; setWanted(true); send({ type: "network_secret", networkId: netId }); }
	};
	return (
		<div class="pass-field">
			<PasswordInput inputRef={box} onToggle={toggle} name={name} autocomplete="new-password" disabled={clear}
				placeholder={clear ? t("(will be removed)") : saved ? t("(unchanged)") : ""} />
			{clear && <input type="hidden" name={name} value={"\u0000clear"} />}
			{saved && <button type="button" class="btn btn-small btn-plain" onClick={() => { if (!clear) box.current.value = ""; setClear(!clear); }}>{clear ? t("Keep password") : t("Clear password")}</button>}
		</div>
	);
}

function NetworkForm({ net, onClose }) {
	const [pane, setPane] = useState("connection");
	const [wsScheme, setWsScheme] = useState(((net?.host || "").match(/^(wss?):\/\//i) || [])[1]?.toLowerCase() || "");
	const [defaults, setDefaults] = useState(null);
	const [locked, setLocked] = useState(null); // admin's allowed networks when locked
	useEffect(() => {
		fetch("/api/config").then((r) => r.json()).then((c) => {
			const ln = c.lockedNetworks || null;
			setLocked(ln);
			if (net) setDefaults(net);
			else setDefaults({ ...(ln ? ln[0] : c.defaultNetwork || {}), nick: state.username, tls: (ln ? ln[0] : c.defaultNetwork)?.tls ?? true });
		});
	}, [net]);
	if (!defaults) return null;
	if (!net && state.maxNetworks && state.networks.length >= state.maxNetworks) {
		return (
			<div class="window" role="tabpanel">
				<div class="header">
					<MenuButton />
					<span class="title">{t("Connect to network")}</span>
				</div>
				<div class="container">
					<p>{t("Your account allows {n} network(s) and has them all. Ask an admin for more, or delete one to add another.", { n: state.maxNetworks })}</p>
					<button class="btn" onClick={onClose}>{t("Close")}</button>
				</div>
			</div>
		);
	}
	const submit = (e) => {
		e.preventDefault();
		const f = Object.fromEntries(new FormData(e.target));
		const network = {
			id: net?.id, name: f.name, host: (f.host || "").trim(), port: Number(f.port) || 0, tls: f.tls === "on", tlsInsecure: f.tlsInsecure === "on",
			nick: net && f.nick === net.nick ? "" : f.nick, username: f.username, realname: f.realname,
			serverPass: f.serverPass, saslUser: f.saslUser, saslPass: f.saslPass,
			servicesPass: f.servicesPass,
			perform: f.perform || "", joinDelay: Number(f.joinDelay) || 0, autoRejoin: f.autoRejoin === "on",
			encoding: f.encoding || "", encodeOut: f.encodeOut === "on",
			pmBlock: f.pmBlock === "on", pmAllow: f.pmAllow || "", pmReply: f.pmReply || "", pmReplyOff: f.pmReplyOn !== "on",
		};
		send({ type: net ? "network_edit" : "network_add", network });
		onClose();
	};
	return (
		<div class="window" role="tabpanel">
			<div class="header">
				<MenuButton />
				<span class="title">{net ? t("Edit {name}", { name: net.name }) : t("Connect to network")}</span>
			</div>
			<form class="network-form" onSubmit={submit} autocomplete="off">
				<div class="settings-body">
					<nav class="settings-tabs">
						{NET_PANES.map(([id, label]) => <button type="button" key={id} class={pane === id ? "active" : ""} onClick={() => setPane(id)}>{label}</button>)}
					</nav>
					<div class="settings-content">
						{/* every pane stays mounted (hidden) so one Save submits them all */}
						<section hidden={pane !== "connection"}>
							<h2>{t("Connection")}</h2>
				{locked ? <>
				<div class="connect-row"><label>{t("Network")}</label>
					<div class="stack">
						<select class="input" name="name" defaultValue={locked.find((l) => l.name.toLowerCase() === (defaults.name || "").toLowerCase())?.name || locked[0].name}>
							{locked.map((l) => <option key={l.name} value={l.name}>{l.name} ({l.host}{/^wss?:/i.test(l.host) ? "" : (l.tls ? " +" : " ") + l.port})</option>)}
						</select>
						<p class="hint">{t("This server only connects to the networks above; the server, port and TLS are set by the admin.")}</p>
					</div>
				</div>
				</> : <>
				<div class="connect-row"><label>{t("Name")}</label><input class="input" name="name" defaultValue={defaults.name} maxLength="100" /></div>
				<div class="connect-row"><label>{t("Server")}</label>
					<div class="input-wrap">
						<input class="input" name="host" defaultValue={defaults.host} required placeholder={t("irc.example.org or wss://irc.example.org")}
							onInput={(e) => setWsScheme((e.target.value.match(/^(wss?):\/\//i) || [])[1]?.toLowerCase() || "")} />
					</div>
				</div>
				<div class="connect-row"><label>{t("Port")}</label><input class="input port" name="port" type="number" min="1" max="65535" defaultValue={defaults.port || 6697}
					onInput={(e) => { // the usual ports decide TLS: 6697/443 on, 6667 off
						const tls = e.currentTarget.form?.elements.tls, p = e.currentTarget.value;
						if (tls && !tls.disabled) { if (p === "6697" || p === "443") tls.checked = true; else if (p === "6667") tls.checked = false; }
					}} /></div>
				<div class="connect-row"><label /><p class="hint">{tx("For WebSocket, enter {a} or {b} ({c} is unencrypted), without a port: the port goes in the Port box.", { a: <code>wss://host</code>, b: <code>wss://host/path</code>, c: <code>ws://</code> })}</p></div>
				<div class="connect-row"><label /><label class="tls"><input name="tls" type="checkbox" defaultChecked={defaults.tls}
					disabled={!!wsScheme} checked={wsScheme ? wsScheme === "wss" : undefined} /> {t("Use secure connection (TLS)")}</label></div>
				<div class="connect-row"><label /><label class="tls" title={t("For servers with a self-signed or otherwise invalid certificate. The connection is still encrypted, but anyone in the middle could impersonate the server.")}><input name="tlsInsecure" type="checkbox" defaultChecked={defaults.tlsInsecure} /> {t("Skip server certificate verification")}</label></div>
					<div class="connect-row"><label>{t("Fallback encoding")}</label>
						<div class="stack"><select class="input" name="encoding" defaultValue={defaults.encoding || ""}>
							{ENCODINGS.map(([v, l]) => <option value={v}>{t(l)}</option>)}
						</select>
							<p class="hint">{t("For lines that aren't UTF-8, from old clients using their local character set. UTF-8 is always read as UTF-8.")}</p>
							<label class="tls"><input name="encodeOut" type="checkbox" defaultChecked={defaults.encodeOut} /> {t("Also send in this encoding (only for networks where everyone uses it)")}</label></div>
					</div>
				</>}
				{net && <StsBox net={net} />}
				<div class="connect-row"><label>{t("Password")}</label><PassField name="serverPass" saved={net?.hasServerPass} netId={net?.id} /></div>
						</section>
						<section hidden={pane !== "identity"}>
							<h2>{t("Identity")}</h2>
				<div class="connect-row"><label>{t("Nick")}</label><input class="input" name="nick" defaultValue={defaults.nick} required maxLength="100" /></div>
				<div class="connect-row"><label>{t("Username")}</label><input class="input" name="username" defaultValue={defaults.username} maxLength="100" /></div>
				<div class="connect-row"><label>{t("Real name")}</label><input class="input" name="realname" defaultValue={defaults.realname} maxLength="300" /></div>
				<h3>{t("Authentication")}</h3>
				<div class="connect-row"><label>{t("SASL account")}</label><input class="input" name="saslUser" defaultValue={defaults.saslUser} /></div>
				<div class="connect-row"><label>{t("SASL password")}</label><PassField name="saslPass" saved={net?.hasSaslPass} netId={net?.id} /></div>
					<div class="connect-row"><label>{t("Services password")}</label>
						<div class="stack">
							<PassField name="servicesPass" saved={net?.hasServicesPass} netId={net?.id} />
							<p class="hint">{tx("Sent as {cmd} only when SASL isn't available or fails.", { cmd: <code>/NS IDENTIFY</code> })}</p>
						</div>
					</div>
					<div class="connect-row"><label>{t("Client certificate")}</label>{net ? <CertBox net={net} /> : <p class="hint">{t("Save the network first, then generate or upload a certificate.")}</p>}</div>
						</section>
						<section hidden={pane !== "onconnect"}>
							<h2>{t("On connect")}</h2>
					<div class="connect-row"><label>{t("Perform")}</label>
						<div class="stack">
							<textarea class="input" name="perform" rows="4" spellcheck={false} defaultValue={defaults.perform || ""} placeholder={"/mode $nick +x\n/oper name password"} />
							<p class="hint">{tx("Run after connecting, one per line. {cmds} work as typed; lines without {slash} are sent raw; {nickvar} is your current nick.", { cmds: <code>/commands</code>, slash: <code>/</code>, nickvar: <code>$nick</code> })}</p>
						</div>
					</div>
					<div class="connect-row"><label>{t("Join delay")}</label>
						<div class="stack"><div class="inline"><input class="input num" name="joinDelay" type="number" min="0" max="300" defaultValue={defaults.joinDelay || 0} /> {t("seconds")}</div>
							<p class="hint">{t("Wait before joining channels, e.g. until a vhost or perform applies.")}</p></div>
					</div>
					<div class="connect-row"><label /><label class="tls"><input name="autoRejoin" type="checkbox" defaultChecked={defaults.autoRejoin} /> {t("Rejoin channels after being kicked")}</label></div>
						</section>
						<section hidden={pane !== "pm"}>
							<h2>{t("Blocked users")}</h2>
					<div class="connect-row"><label>{t("PM blocker")}</label>
						<div class="stack">
							<label class="tls"><input name="pmBlock" type="checkbox" defaultChecked={defaults.pmBlock} /> {t("Hold back private messages from nicks without an open conversation")}</label>
							<textarea class="input" name="pmAllow" rows="3" spellcheck={false} defaultValue={defaults.pmAllow || ""} placeholder={t("Always allowed, one nick per line")} />
							<label class="tls"><input name="pmReplyOn" type="checkbox" defaultChecked={!defaults.pmReplyOff} /> {t("Reply once per nick and connection")}</label>
							<input class="input" name="pmReply" maxLength="300" defaultValue={defaults.pmReply || ""} placeholder={serverCfg.value.pmReply} />
							<p class="hint">{tx("Leave empty for the default shown; {var} is the sender's nick.", { var: <code>{"{nick}"}</code> })}</p>
							<p class="hint">{tx("Only the first message of each sender is kept (the rest are dropped, like query_blocker.pl) and shown in the server buffer and the buffer you're in. Writing to someone allows them; {allow}, {unallow} and {list} (list) work too. Also from the network's right-click menu.", { allow: <code>/allow nick</code>, unallow: <code>/unallow nick</code>, list: <code>/allow</code> })}</p>
						</div>
					</div>
							{net && <div class="connect-row"><label /><button type="button" class="btn btn-small btn-plain" onClick={() => (pmWindow.value = net.id)}>{t("Review blocked users…")}</button></div>}
						</section>
				<div class="connect-row"><label /><div><button type="submit" class="btn">{net ? t("Save") : t("Connect")}</button> <button type="button" class="btn btn-plain" onClick={onClose}>{t("Cancel")}</button></div></div>
					</div>
				</div>
			</form>
		</div>
	);
}

// not an inline ref: that one runs again on every redraw and would steal the focus back
const focusSoon = (el) => el && setTimeout(() => el.focus());

function Topic({ buf }) {
	const editing = ui.value.editTopic === buf.id;
	const [open, setOpen] = useState(null); // buffer id whose topic is shown in full
	const stop = () => (ui.value = { ...ui.value, editTopic: null });
	if (editing) {
		return (
			<input class="topic-input" defaultValue={buf.topic || ""} placeholder={t("Set channel topic")} autofocus
				ref={focusSoon}
				onKeyDown={(e) => {
					if (e.key === "Enter") { send({ type: "input", bufferId: buf.id, text: `/topic ${buf.name} ${e.target.value.trim() ? e.target.value : "-clear"}` }); stop(); }
					else if (e.key === "Escape") stop();
				}} onBlur={stop} />
		);
	}
	// a click shows a long topic in full (IRCCloud); double-click edits it
	return <span class={"topic" + (open === buf.id ? " open" : "")} title={open === buf.id ? undefined : stripIRC(buf.topic || "")}
		onClick={(e) => !e.target.closest("a") && setOpen(open === buf.id ? null : buf.id)} onDblClick={() => buf.kind === "channel" && (ui.value = { ...ui.value, editTopic: buf.id })}>{formatIRC(buf.topic)}</span>;
}

function App() {
	tick.value; // subscribe
	const [dragging, setDragging] = useState(false);
	const [showUsers, setShowUsers] = useState(localStorage.getItem("lc.userlist") !== "0" && window.innerWidth > 768);

	useEffect(() => {
		// Back at LoungeChat: what's on the screen is read. iPhones may give no
		// focus event, so becoming visible counts too (see inFront); once per return.
		let away = true;
		const leave = () => { if (!inFront()) away = true; };
		const onFocus = () => {
			if (!away || !inFront()) return;
			away = false;
			const h = getHistory(activeId.value);
			noteMarker(activeId.value, true);
			if (h.msgs.length && !h.detached) markRead(activeId.value, newestId(h));
		};
		const onVisible = () => { leave(); onFocus(); };
		window.addEventListener("focus", onFocus);
		window.addEventListener("pageshow", onFocus);
		window.addEventListener("blur", leave);
		document.addEventListener("visibilitychange", onVisible);
		const onKeys = (e) => {
			// Alt+↑/↓: previous/next buffer in the sidebar's order (TheLounge);
			// collapsed networks show only their server buffer
			if (e.altKey && !e.ctrlKey && !e.metaKey && !e.shiftKey && (e.key === "ArrowUp" || e.key === "ArrowDown") && auth.value === "loggedIn") {
				const order = state.networks.flatMap((n) => collapsed.has(n.id) ? n.buffers.filter((b) => b.kind === "server") : n.buffers);
				if (!order.length) return;
				e.preventDefault();
				const i = order.findIndex((b) => b.id === activeId.value);
				const down = e.key === "ArrowDown";
				const next = order[i < 0 ? (down ? 0 : order.length - 1) : (i + (down ? 1 : order.length - 1)) % order.length];
				setActive(next.id);
				return;
			}
			if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === "f" && auth.value === "loggedIn") {
				e.preventDefault();
				ui.value = { ...ui.value, settings: false, panel: { mode: "search", scope: e.shiftKey ? "all" : "buffer" } };
			}
		};
		window.addEventListener("keydown", onKeys);
		setOnBufferNew(consumePendingQuery);
		loadServerConfig();
		return () => {
			window.removeEventListener("focus", onFocus); window.removeEventListener("pageshow", onFocus);
			window.removeEventListener("blur", leave); document.removeEventListener("visibilitychange", onVisible);
		};
	}, []);

	// Phones: swipe right opens the channel list (or closes the user list),
	// swipe left opens the user list (or closes the channel list).
	const usersRef = useRef(showUsers);
	usersRef.current = showUsers;
	useEffect(() => {
		let x0 = 0, y0 = 0, t0 = 0, skip = false;
		const start = (e) => {
			const t = e.touches[0];
			x0 = t.clientX; y0 = t.clientY; t0 = Date.now();
			// let horizontal scrollers (code blocks, settings tabs) and text selection be
			skip = e.touches.length > 1 || !!e.target.closest("pre, .settings-tabs, textarea, input, .emoji-popup, .color-popup, .viewer");
		};
		const end = (e) => {
			if (skip || window.innerWidth > 768) return;
			const t = e.changedTouches[0];
			const dx = t.clientX - x0, dy = t.clientY - y0;
			if (Math.abs(dx) < 60 || Math.abs(dy) > Math.abs(dx) * 0.6 || Date.now() - t0 > 800) return;
			const menuOpen = document.body.classList.contains("menu-open");
			if (dx > 0) {
				if (usersRef.current) setShowUsers(false);
				else document.body.classList.add("menu-open");
			} else if (menuOpen) {
				document.body.classList.remove("menu-open");
			} else if (findBuffer(activeId.value).buf?.kind === "channel") {
				setShowUsers(true);
			}
		};
		document.addEventListener("touchstart", start, { passive: true });
		document.addEventListener("touchend", end, { passive: true });
		return () => { document.removeEventListener("touchstart", start); document.removeEventListener("touchend", end); };
	}, []);

	useEffect(applyBrand, [serverCfg.value]);
	if (auth.value === "unknown") return null;
	if (invitePage) return <InvitePage loggedIn={auth.value === "loggedIn"} />;
	if (auth.value === "loggedOut" && !guestMode) appBadge(0);
	if (auth.value === "loggedOut") return guestMode ? <GuestStart /> : <Login />;

	const { net, buf } = findBuffer(activeId.value);
	const total = state.networks.reduce((a, n) => a + n.buffers.reduce((x, b) => x + (b.muted ? 0 : b.highlights), 0), 0);
	if (!guestMode && state.username) appBadge(total); // not before the server has sent the counts
	document.title = (total ? `(${total}) ` : "") + (buf ? `${buf.kind === "server" ? net.name : buf.name} — ${brand().name}` : brand().name);

	const closeMenu = () => document.body.classList.remove("menu-open");
	const pick = (id) => { ui.value = { ...ui.value, connect: false, editNetwork: null, settings: false, help: false }; setActive(id); if (window.innerWidth <= 768) closeMenu(); };
	const togglePanel = (mode, scope) => (ui.value = { ...ui.value, panel: ui.value.panel?.mode === mode && !scope ? null : { mode, scope } });
	const toggleUsers = () => { localStorage.setItem("lc.userlist", showUsers ? "0" : "1"); setShowUsers(!showUsers); };
	const editNet = ui.value.editNetwork && state.networks.find((n) => n.id === ui.value.editNetwork);

	let main;
	if (ui.value.help) {
		main = <HelpWindow onClose={() => (ui.value = { ...ui.value, help: false })} />;
	} else if (ui.value.settings) {
		main = <SettingsWindow onClose={() => (ui.value = { ...ui.value, settings: false })} />;
	} else if (ui.value.connect || editNet) {
		main = guestMode ? <GuestConnect onClose={() => (ui.value = { ...ui.value, connect: false })} />
			: <NetworkForm key={editNet?.id || "new"} net={editNet} onClose={() => (ui.value = { ...ui.value, connect: false, editNetwork: null })} />;
	} else if (activeId.value < 0 && state.networks.some((n) => n.id === -activeId.value)) {
		main = <RawView net={state.networks.find((n) => n.id === -activeId.value)} />;
	} else if (buf) {
		const title = buf.kind === "server" ? net.name : buf.name;
		main = (
			<div class={`window chan-${buf.kind}`} role="tabpanel">
				<div class="header">
					<MenuButton />
					<span class="title" title={title}>{title}</span>
					{(buf.presence === "away" || buf.presence === "offline") && <span class="presence">{buf.presence === "away" ? t("Away") : t("Offline")}</span>}
					{buf.kind === "query" && <IgnoredTag id={buf.id} />}
					{buf.kind === "server"
						? <span class="topic">{net.connected ? t("Connected as {nick}", { nick: net.currentNick }) : t("Disconnected")}</span>
						: <Topic buf={buf} />}
					<button class={`hdr-btn ${ui.value.panel?.mode === "search" ? "active" : ""}`} title={t("Search (Ctrl+F, Ctrl+Shift+F everywhere)")} onClick={() => togglePanel("search")}><Icon name="search" size={18} /></button>
					<button class={`hdr-btn ${ui.value.panel?.mode === "highlights" ? "active" : ""}`} title={t("Highlights")} onClick={() => togglePanel("highlights")}><Icon name="at" size={18} /></button>
					<button class="hdr-btn" title={t("Open the context menu")} onClick={(e) => openMenu(e, channelMenu(buf, net))}><Icon name="more" size={18} /></button>
					{buf.kind === "channel" && <button class={`hdr-btn ${showUsers ? "active" : ""}`} title={t("Toggle user list")} onClick={toggleUsers}><Icon name="users" size={18} /></button>}
				</div>
				{connState.value !== "open" && <div class="banner">{t("Reconnecting to {name}…", { name: brand().name })}</div>}
				{lastError.value && <div class="banner err" onClick={() => (lastError.value = "")}>{lastError.value}</div>}
				<HttpNotice />
				<div class="chat-content">
					<div class={`chat ${dragging ? "dragging" : ""}`}
						onDragOver={(e) => { if (serverCfg.value.uploads && e.dataTransfer.types.includes("Files")) { e.preventDefault(); setDragging(true); } }}
						onDragLeave={(e) => { if (!e.currentTarget.contains(e.relatedTarget)) setDragging(false); }}
						onDrop={(e) => {
							setDragging(false);
							if (!e.dataTransfer.files.length || !serverCfg.value.uploads) return;
							e.preventDefault();
							uploadFiles([...e.dataTransfer.files], buf.id);
						}}>
						<Messages bufferId={buf.id} net={net} buf={buf} />
						<UploadProgress />
						<Input bufferId={buf.id} nick={net.currentNick} nicks={completionOrder(buf, net)}
							channels={net.buffers.filter((b) => b.kind === "channel").map((b) => b.name)} />
					</div>
					{ui.value.panel?.mode === "thread"
						? <ThreadPanel bufferId={ui.value.panel.bufferId} root={ui.value.panel.root} net={net} onClose={() => (ui.value = { ...ui.value, panel: null })} />
						: ui.value.panel
						? <FindPanel mode={ui.value.panel.mode} initialScope={ui.value.panel.scope} buf={buf} net={net} onClose={() => (ui.value = { ...ui.value, panel: null })} />
						: buf.kind === "channel" && <UserPanel open={showUsers} buf={buf} net={net} onClose={() => setShowUsers(false)} />}
				</div>
			</div>
		);
	} else {
		main = (
			<div class="window">
				<div class="header">
					<MenuButton />
					<span class="title">{t("Welcome")}</span>
				</div>
				{lastError.value && <div class="banner err" onClick={() => (lastError.value = "")}>{lastError.value}</div>}
				<p class="container">{t("You are not connected to any networks yet.")} <button class="btn" onClick={() => (ui.value = { ...ui.value, connect: true })}>{t("Connect to a network")}</button></p>
			</div>
		);
	}
	return (
		<div id="viewport">
			<Sidebar onPick={pick} onSettings={() => { ui.value = { ...ui.value, settings: !ui.value.settings, connect: false, editNetwork: null, help: false }; if (window.innerWidth <= 768) closeMenu(); }}
				onConnect={() => { ui.value = { ...ui.value, connect: true, editNetwork: null, settings: false, help: false }; if (window.innerWidth <= 768) closeMenu(); }} />
			<div id="sidebar-overlay" onClick={closeMenu} />
			<Viewer />
			<main id="main">{main}</main>
			<ContextMenu />
			<ConfirmDialog />
			<WhoisDialog />
			<BanListDialog />
			<ExportDialog />
			<RegisterDialog />
			<ReactPicker />
			<SelectText />
			<PMWindow />
			<IgnoreWindow />
			<RawSubs />
			<PasteDialog />
		</div>
	);
}

if (window.innerWidth > 768) document.body.classList.add("menu-open");
setOnOpen(initPWA());
initAppLinks();
initIOS();
boot();
// Keep the message box focused on desktop: when nothing has focus (page
// opened, a popup or menu closed, a click on empty space), put it back in
// the input; typing a character with nothing focused goes there too. Not on
// touch screens, where focusing pops up the keyboard.
if (matchMedia("(pointer: fine)").matches) {
	const input = () => document.querySelector(".chat-input textarea:not([disabled])");
	let down = false; // never while selecting with the mouse
	document.addEventListener("mousedown", () => { down = true; }, true);
	document.addEventListener("mouseup", () => { down = false; }, true);
	addEventListener("load", () => setTimeout(() => idle() && input()?.focus({ preventScroll: true }), 300));
	const idle = () => {
		const a = document.activeElement, sel = getSelection();
		return !down && (!a || a === document.body || a.id === "app") && !document.querySelector(".modal, .viewer, .settings-body, .color-popup, .emoji-popup") && (!sel || sel.isCollapsed);
	};
	let pend = 0;
	const refocus = () => { cancelAnimationFrame(pend); pend = requestAnimationFrame(() => { if (idle()) input()?.focus({ preventScroll: true }); }); };
	document.addEventListener("focusout", () => setTimeout(refocus));
	// popups and menus close on a click or Escape: look again just after
	document.addEventListener("mouseup", () => setTimeout(refocus, 50));
	document.addEventListener("keyup", (e) => e.key === "Escape" && setTimeout(refocus, 50));
	window.addEventListener("focus", refocus);
	document.addEventListener("keydown", (e) => {
		if (e.ctrlKey || e.metaKey || e.altKey || e.key.length !== 1 || !idle()) return;
		input()?.focus(); // the key then lands in the box
	});
}

render(<App />, document.getElementById("app"));
