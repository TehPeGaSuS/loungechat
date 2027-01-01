import { createContext } from "preact";
import { useState } from "preact/hooks";
import { settings } from "./settings.jsx";
import { t } from "./i18n.js";
// mIRC formatting (bold, italic, underline, strike, monospace, colours,
// hex colours, reverse, reset) and URL linkifying.
const PALETTE = ["#ffffff", "#000000", "#00007f", "#009300", "#ff0000", "#7f0000", "#9c009c", "#fc7f00",
	"#ffff00", "#00fc00", "#009393", "#00ffff", "#0000fc", "#ff00ff", "#7f7f7f", "#d2d2d2"];
const EXT = "470000 472100 474700 324700 004700 00472c 004747 002747 000047 2e0047 470047 47002a 740000 743a00 747400 517400 007400 007449 007474 004074 000074 4b0074 740074 740045 b50000 b56300 b5b500 7db500 00b500 00b571 00b5b5 0063b5 0000b5 7500b5 b500b5 b5006b ff0000 ff8c00 ffff00 b2ff00 00ff00 00ffa0 00ffff 008cff 0000ff a500ff ff00ff ff0098 ff5959 ffb459 ffff71 cfff60 6fff6f 65ffc9 6dffff 59b4ff 5959ff c459ff ff66ff ff59bc ff9c9c ffd39c ffff9c e2ff9c 9cff9c 9cffdb 9cffff 9cd3ff 9c9cff dc9cff ff9cff ff94d3 000000 131313 282828 363636 4d4d4d 656565 818181 9f9f9f bcbcbc e2e2e2 ffffff".split(" ").map((h) => "#" + h);

// copyText puts text on the clipboard. navigator.clipboard only exists on
// HTTPS (and localhost); on plain HTTP the older copy command still works.
export function copyText(text) {
	const old = () => {
		const ta = document.createElement("textarea");
		ta.value = text;
		ta.setAttribute("readonly", "");
		ta.style.cssText = "position:fixed;top:0;left:0;opacity:0;pointer-events:none";
		const prev = document.activeElement;
		document.body.appendChild(ta);
		ta.select();
		try { document.execCommand("copy"); } catch {}
		ta.remove();
		prev?.focus?.({ preventScroll: true });
	};
	if (navigator.clipboard && window.isSecureContext) navigator.clipboard.writeText(text).catch(old);
	else old();
}

export function colour(n) {
	n = Number(n);
	if (n < 16) return PALETTE[n];
	if (n < 99) return EXT[n - 16];
	return null;
}

// On dark themes, very dark text colours (mIRC navy, black, maroon…) on
// the theme's own background are lifted toward white so they stay
// readable; with an explicit background the sender's pair is kept.
const lifted = new Map();
export function readable(hex) {
	if (!/^#[0-9a-f]{6}$/i.test(hex) || document.documentElement.dataset.scheme !== "dark") return hex;
	if (lifted.has(hex)) return lifted.get(hex);
	const ch = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255).map((c) => (c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4));
	const lum = 0.2126 * ch[0] + 0.7152 * ch[1] + 0.0722 * ch[2];
	const out = lum >= 0.12 ? hex : `color-mix(in srgb, ${hex} ${Math.round(50 + lum * 200)}%, white)`;
	lifted.set(hex, out);
	return out;
}

const URL_RE = /\b((?:https?|ftp):\/\/[^\s<>"]+|www\.[^\s<>"]+)|(?<=^|[\s(,])([#&+!][^\s,\x07]{1,199})/gi;

// real names: also "linktr.ee/someone", without https://
const NAME_URL_RE = /\b((?:https?|ftp):\/\/[^\s<>"]+|www\.[^\s<>"]+)|(?<![\w@.:/-])(?<bare>(?:[a-z0-9-]+\.)+[a-z]{2,}\/[^\s<>"]+)/gi;

// channel types of the network being rendered (its CHANTYPES): only those
// become clickable channel names (+chan isn't a channel everywhere)
export const linkTypes = { v: "#&" };
// nicks of the buffer being rendered (lower-case): mentions in message text
// get the nick colour and open the nick menu, like IRCCloud
export const nickSet = { v: new Set() };

function nicksIn(text, key) {
	if (!nickSet.v.size || settings.value.coloredNicks === false) return [text];
	const out = [];
	let last = 0;
	for (const m of text.matchAll(/[^\s,:;!?.'"()<>]+/g)) {
		if (!nickSet.v.has(m[0].toLowerCase())) continue;
		if (m.index > last) out.push(text.slice(last, m.index));
		out.push(<span key={key + "-n" + m.index} class="nick inline-nick" data-nick={m[0]} style={{ color: nickColour(m[0]) }}>{m[0]}</span>);
		last = m.index + m[0].length;
	}
	if (!out.length) return [text];
	if (last < text.length) out.push(text.slice(last));
	return out;
}

// linksIn: the URLs in a message, as linkify would link them.
export function linksIn(text) {
	const out = [];
	for (const m of stripIRC(text || "").matchAll(URL_RE)) {
		if (m[2]) continue;
		let url = m[0];
		while (/[.,;:!?'")\]]$/.test(url) && !(url.endsWith(")") && url.includes("("))) url = url.slice(0, -1);
		out.push(url.startsWith("www.") ? "https://" + url : url);
	}
	return [...new Set(out)];
}

function linkify(text, key, opts, plain) {
	if (opts?.links === false) return [text];
	const out = [];
	let last = 0;
	for (const m of text.matchAll(opts?.realname ? NAME_URL_RE : URL_RE)) {
		if (m[2] && !m.groups?.bare) { // #channel
			let chan = m[2].replace(/[.,;:!?'")\]]+$/, "");
			if (chan.length < 2 || !linkTypes.v.includes(chan[0]) || /^[+!]\d*$/.test(chan)) continue;
			if (m.index > last) out.push(text.slice(last, m.index));
			out.push(<span key={key + "-c" + m.index} class="inline-channel" data-chan={chan}>{chan}</span>);
			last = m.index + chan.length;
			continue;
		}
		let url = m[0];
		// trim trailing punctuation that is usually not part of the URL
		while (/[.,;:!?'")\]]$/.test(url) && !(url.endsWith(")") && url.includes("("))) url = url.slice(0, -1);
		if (m.index > last) out.push(text.slice(last, m.index));
		const href = url.startsWith("www.") || m.groups?.bare ? "https://" + url : url;
		out.push(<a key={key + "-" + m.index} href={href} target="_blank" rel="noopener noreferrer">{url}</a>);
		if (opts?.toggle) out.push(opts.toggle(href, key + "-t" + m.index));
		last = m.index + url.length;
	}
	if (last < text.length) out.push(text.slice(last));
	const withNicks = plain && !opts?.realname ? out.flatMap((x, i) => (typeof x === "string" ? nicksIn(x, key + "-k" + i) : [x])) : out;
	return settings.value.funText === false ? withNicks : withNicks.flatMap((x, i) => (typeof x === "string" ? comic(x, key + "-f" + i) : [x]));
}

// fun: the words "comic sans" are shown in Comic Sans (IRCCloud does it too)
function comic(text, key) {
	const parts = text.split(/(comic sans)/i);
	return parts.length === 1 ? [text] : parts.map((p, i) => (i % 2 ? <span key={key + i} class="comic-sans">{p}</span> : p)).filter((p) => p !== "");
}

// Spoiler: text in its own background colour, shown and hidden with a click.
// Links, nicks and channels in it only work while it's shown (style.css).
export const SpoilerShown = createContext(true); // false inside a hidden one
function Spoiler({ children }) {
	const [shown, setShown] = useState(false);
	const toggle = (e) => { e.preventDefault(); e.stopPropagation(); setShown(!shown); };
	return <span class={shown ? "spoiler shown" : "spoiler"} role="button" tabIndex={0} aria-expanded={shown} title={t("Spoiler: click to show or hide")}
		onClick={(e) => {
			const hit = e.target.closest("a, button, [data-nick], [data-chan]");
			if (hit && e.currentTarget.contains(hit)) return;
			if (getSelection().toString()) return; // selecting text, not a click
			toggle(e);
		}}
		onKeyDown={(e) => { if (e.target === e.currentTarget && (e.key === "Enter" || e.key === " ")) toggle(e); }}><SpoilerShown.Provider value={shown}>{children}</SpoilerShown.Provider></span>;
}

// IRCCloud-style code: ```block``` (may span lines) and `inline`.
const CODE_RE = /```\n?([\s\S]+?)\n?```|`([^`\n]+)`/g;

// opts.toggle(url, key) may return an element placed right after each link
// (the link-preview toggle, as in TheLounge).
export function formatIRC(text, opts) {
	if (!text) return null;
	// IRCCloud-style quotes: a line starting with "> " (space required, so
	// >_> stays text) gets a bar instead of the ">". Display only.
	if (opts?.quote !== false && !text.includes("```") && /^([\x0f\x02\x1d\x1f\x1e\x11\x16]|\x03\d*(,\d+)?)*> /m.test(text)) {
		const lines = text.split("\n");
		return lines.map((l, i) => {
			const q = l.match(/^((?:[\x0f\x02\x1d\x1f\x1e\x11\x16]|\x03\d*(?:,\d+)?)*)> (.*)$/s);
			const o = { ...opts, quote: false };
			return q
				? <span key={i} class="md-quote">{formatIRC(q[1] + q[2], o)}</span>
				: <span key={i}>{formatIRC(l, o)}{i < lines.length - 1 && !/^(?:[\x0f\x02\x1d\x1f\x1e\x11\x16]|\x03\d*(?:,\d+)?)*> /.test(lines[i + 1]) ? "\n" : null}</span>;
		});
	}
	if (opts?.code !== false && settings.value.markdownCode !== false && text.includes("`")) {
		const out = [];
		let last = 0, n = 0;
		for (const m of text.matchAll(CODE_RE)) {
			if (m.index > last) out.push(<span key={"p" + n++}>{formatIRC(text.slice(last, m.index), { ...opts, code: false })}</span>);
			out.push(m[1] !== undefined
				? <pre key={"c" + n++} class="md-block">{stripIRC(m[1])}</pre>
				: <code key={"c" + n++} class="md-code">{stripIRC(m[2])}</code>);
			last = m.index + m[0].length;
		}
		if (n) {
			if (last < text.length) out.push(<span key={"p" + n++}>{formatIRC(text.slice(last), { ...opts, code: false })}</span>);
			return out;
		}
	}
	const parts = [];
	let st = { b: false, i: false, u: false, s: false, m: false, fg: null, bg: null, rev: false };
	let buf = "";
	let key = 0;
	// the pieces of one spoiler (it may have bold etc. inside) go together;
	// blocks of only spaces are colour art
	let hidden = [], blank = true;
	const endSpoiler = () => {
		if (hidden.length) parts.push(blank ? hidden : <Spoiler key={"s" + key}>{hidden}</Spoiler>);
		hidden = [];
		blank = true;
	};
	const flush = () => {
		if (!buf) return;
		const style = {};
		let fg = st.fg, bg = st.bg;
		if (st.rev) [fg, bg] = [bg || "var(--bg)", fg || "var(--fg)"];
		if (fg) style.color = bg ? fg : readable(fg);
		if (bg) style.backgroundColor = bg;
		const cls = [st.b && "f-b", st.i && "f-i", st.u && "f-u", st.s && "f-s", st.m && "f-m", fg && fg === bg && "f-spoiler"].filter(Boolean).join(" ");
		const content = linkify(buf, key, opts, !fg && !bg);
		const piece = cls || fg || bg ? <span key={key} class={cls} style={style}>{content}</span> : <>{content}</>;
		if (fg && fg === bg) {
			hidden.push(piece);
			if (buf.trim()) blank = false;
		} else {
			endSpoiler();
			parts.push(piece);
		}
		key++;
		buf = "";
	};
	for (let i = 0; i < text.length; i++) {
		const c = text[i];
		switch (c) {
			case "\x02": flush(); st.b = !st.b; break;
			case "\x1d": flush(); st.i = !st.i; break;
			case "\x1f": flush(); st.u = !st.u; break;
			case "\x1e": flush(); st.s = !st.s; break;
			case "\x11": flush(); st.m = !st.m; break;
			case "\x16": flush(); st.rev = !st.rev; break;
			case "\x0f": flush(); st = { b: false, i: false, u: false, s: false, m: false, fg: null, bg: null, rev: false }; break;
			case "\x03": {
				flush();
				const m = /^(\d{1,2})(?:,(\d{1,2}))?/.exec(text.slice(i + 1));
				if (!m) { st.fg = st.bg = null; break; }
				st.fg = colour(m[1]);
				if (m[2] !== undefined) st.bg = colour(m[2]);
				i += m[0].length;
				break;
			}
			case "\x04": {
				flush();
				const m = /^([0-9a-f]{6})(?:,([0-9a-f]{6}))?/i.exec(text.slice(i + 1));
				if (!m) { st.fg = st.bg = null; break; }
				st.fg = "#" + m[1];
				if (m[2]) st.bg = "#" + m[2];
				i += m[0].length;
				break;
			}
			default: buf += c;
		}
	}
	flush();
	endSpoiler();
	return parts;
}

// formatHost: a user@host or mask. Some networks give out vhosts with colours;
// nothing in it becomes a link, a channel or a nick.
export const formatHost = (text) => formatIRC(text, { quote: false, code: false, links: false });

// formatRealname: only links in it can be clicked, no channels or nicks
export const formatRealname = (text) => formatIRC(text, { quote: false, code: false, realname: true });

export function stripIRC(text) {
	return (text || "").replace(/\x03(\d{1,2}(,\d{1,2})?)?|\x04([0-9a-f]{6}(,[0-9a-f]{6})?)?|[\x02\x0f\x11\x16\x1d\x1e\x1f]/gi, "");
}

export function nickColour(nick) {
	let h = 0;
	for (const ch of (nick || "").toLowerCase()) h = (h * 31 + ch.codePointAt(0)) | 0;
	return `hsl(${Math.abs(h) % 360} 55% var(--nick-l))`;
}

// Background for letter avatars: the nick's hue, dark enough for white text
// on every theme.
export function avatarColour(nick) {
	let h = 0;
	for (const ch of (nick || "").toLowerCase()) h = (h * 31 + ch.codePointAt(0)) | 0;
	return `hsl(${Math.abs(h) % 360} 50% 40%)`;
}
