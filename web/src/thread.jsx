// Reply threads (IRCv3 +draft/reply), IRCCloud style: messages in a thread
// get a speech-bubble mark; clicking it opens the thread in a side panel
// with its own input. With "Collapse threads" on, replies leave the channel
// and the original shows "N replies: nicks" instead.
import { trySlap } from "./slap.js";
import { useEffect, useRef, useLayoutEffect } from "preact/hooks";
import { signal } from "@preact/signals";
import { send, findBuffer, getHistory, tick } from "./state.js";
import { settings, setSetting } from "./settings.jsx";
import { formatIRC, colour } from "./format.jsx";
import { Avatar } from "./avatars.jsx";
import { Icon } from "./icons.jsx";
import { openDraft } from "./inputhist.js";
import { t, tn, getLanguage } from "./i18n.js";
import { ui } from "./contextmenu.jsx";

export const threadView = signal(null); // { bufferId, root, msgs }

export function openThread(bufferId, root) {
	if (!root) return;
	ui.value = { ...ui.value, panel: { mode: "thread", bufferId, root } };
}

// ThreadMark: the bubble in front of a message that is in a thread.
export function ThreadMark({ m, bufferId }) {
	tick.value;
	const root = m.thread || (m.replies > 0 ? m.msgid : "");
	if (root) return <button type="button" class="thread-mark" title={t("Show the thread")} onClick={(e) => { e.stopPropagation(); openThread(bufferId, root); }}><Icon name="chan" size={14} /></button>;
	if (!m.msgid || !["message", "action"].includes(m.type) || findBuffer(bufferId).net?.noReply) return null;
	// IRCCloud: a reply arrow on the right, next to the time, on hover
	return <button type="button" class="react-btn reply-hover" title={t("Reply in a thread")} onClick={(e) => { e.stopPropagation(); openThread(bufferId, m.msgid); }}><Icon name="reply" size={15} /></button>;
}

// repliers: who replied to a root, from the loaded lines.
export function repliers(msgs, root) {
	return [...new Set(msgs.filter((x) => x.thread === root).map((x) => x.nick))];
}

// ThreadSummary: "💬 2 replies: Fox, Teco" under a root (collapsed threads).
export function ThreadSummary({ m, bufferId, msgs }) {
	tick.value;
	const who = repliers(msgs, m.msgid);
	const n = Math.max(m.replies || 0, who.length);
	return (
		<button type="button" class="thread-summary" onClick={(e) => { e.stopPropagation(); openThread(bufferId, m.msgid); }}>
			<Icon name="chan" size={13} /> {tn(n, "{n} reply", "{n} replies")}{who.length ? ": " + who.join(", ") : ""}
		</button>
	);
}

const hhmm = (ts) => new Date(ts).toLocaleTimeString(getLanguage(), { hour: "2-digit", minute: "2-digit", second: "2-digit" });

export function ThreadPanel({ bufferId, root, net, onClose }) {
	tick.value;
	const { buf } = findBuffer(bufferId);
	const list = useRef();
	const input = useRef();
	useLayoutEffect(() => openDraft(bufferId + "/" + root, input.current, false), [bufferId, root]);
	useEffect(() => {
		threadView.value = { bufferId, root, msgs: null };
		send({ type: "thread", bufferId, text: root });
		input.current?.focus();
	}, [bufferId, root]);
	useEffect(() => {
		const esc = (e) => { if (e.key === "Escape") onClose(); };
		document.addEventListener("keydown", esc);
		return () => document.removeEventListener("keydown", esc);
	}, []);
	const tv = threadView.value;
	let msgs = tv && tv.bufferId === bufferId && tv.root === root && tv.msgs;
	if (!msgs) { // until the server answers: what's loaded here
		msgs = getHistory(bufferId).msgs.filter((x) => x.msgid === root || x.thread === root);
	}
	useLayoutEffect(() => { const el = list.current; if (el) el.scrollTop = el.scrollHeight; });
	const people = [...new Set(msgs.map((x) => x.nick).filter(Boolean))];
	const sendReply = () => {
		const text = input.current.value.trim();
		if (!text) return;
		if (!trySlap(bufferId, text, root)) send({ type: "input", bufferId, text, replyTo: root });
		input.current.value = "";
	};
	const collapsed = !!settings.value.collapseThreads;
	return (
		<aside class="find-panel thread-panel">
			<div class="find-head">
				<div class="thread-title"><strong>{t("Thread from {name}", { name: buf?.name || "?" })}</strong>{people.length > 0 && <small>{people.join(" and ").replace(/ and (?=.* and )/g, ", ")}</small>}</div>
				<button class="icon" title={t("Close")} onClick={onClose}><Icon name="close" size={16} /></button>
			</div>
			<label class="thread-collapse"><input type="checkbox" checked={collapsed} onChange={() => setSetting("collapseThreads", !collapsed)} /> {t("Collapse threads in the channel")}</label>
			<div class="thread-list" ref={list}>
				{msgs.length === 0 && <p class="find-note">{t("No messages yet. Write the first reply below.")}</p>}
				{msgs.map((x) => (
					<div class="thread-line" key={x.id}>
						<Avatar net={net} nick={x.nick} size={28} />
						<div class="thread-body">
							<div class="thread-meta"><span class="nick" data-nick={x.nick} style={colour(x.nick)}>{x.nick}</span><time>{hhmm(x.time)}</time></div>
							<div class="thread-text">{x.type === "action" ? <>* {x.nick} </> : null}{formatIRC(x.text)}</div>
						</div>
					</div>
				))}
			</div>
			<form class="thread-input" onSubmit={(e) => { e.preventDefault(); sendReply(); }}>
				<textarea ref={input} rows={1} placeholder={t("Reply in thread…")} onKeyDown={(e) => { if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); sendReply(); } }} />
				<button type="submit" class="icon" title={t("Send")}><Icon name="send" size={16} /></button>
			</form>
		</aside>
	);
}

// ---- reactions (IRCv3 +draft/react) ----
const QUICK = ["👍", "❤️", "😂", "😮", "😢", "🎉", "👀", "🙏"];
export const reactPicker = signal(null); // { bufferId, msgid, x, y }

function myNick(bufferId) {
	return (findBuffer(bufferId).net?.currentNick || "").toLowerCase();
}
export function toggleReaction(bufferId, msgid, emoji, mine) {
	send({ type: "react", bufferId, replyTo: msgid, text: emoji, remove: !!mine });
}

// Reactions: the chips under a message ("👍 3"); click toggles yours.
export function Reactions({ m, bufferId }) {
	tick.value; // reactions change m in place
	if (!m.reactions?.length || !m.msgid) return null;
	const me = myNick(bufferId);
	const off = findBuffer(bufferId).net?.noReact;
	return (
		<div class="reactions">
			{m.reactions.map((r) => {
				const mine = r.nicks.some((n) => n.toLowerCase() === me);
				return <button type="button" key={r.emoji} class={"reaction" + (mine ? " mine" : "")} title={r.nicks.join(", ")} disabled={off}
					onClick={(e) => { e.stopPropagation(); toggleReaction(bufferId, m.msgid, r.emoji, mine); }}>
					<span class="emoji">{r.emoji}</span> {r.nicks.length}
				</button>;
			})}
		</div>
	);
}

// ReactButton: shown on hover; opens the quick picker.
export function ReactButton({ m, bufferId }) {
	if (!m.msgid || !["message", "action", "notice"].includes(m.type) || findBuffer(bufferId).net?.noReact) return null;
	return <button type="button" class="react-btn" title={t("Add a reaction")} onClick={(e) => {
		e.stopPropagation();
		const r = e.currentTarget.getBoundingClientRect();
		reactPicker.value = { bufferId, msgid: m.msgid, x: r.left, y: r.top };
	}}><Icon name="smile" size={15} /></button>;
}

export function ReactPicker() {
	const p = reactPicker.value;
	if (!p) return null;
	const close = () => (reactPicker.value = null);
	const h = getHistory(p.bufferId).msgs.find((x) => x.msgid === p.msgid);
	const me = myNick(p.bufferId);
	const pick = (emoji) => {
		const mine = h?.reactions?.some((r) => r.emoji === emoji && r.nicks.some((n) => n.toLowerCase() === me));
		toggleReaction(p.bufferId, p.msgid, emoji, mine);
		close();
	};
	const left = Math.max(8, Math.min(p.x - 150, innerWidth - 320));
	const top = p.y > 70 ? p.y - 52 : p.y + 28;
	return (
		<div class="react-picker-backdrop" onClick={close} onKeyDown={(e) => e.key === "Escape" && close()}>
			<div class="react-picker" style={{ left, top }} onClick={(e) => e.stopPropagation()}>
				{QUICK.map((e) => <button type="button" key={e} onClick={() => pick(e)}>{e}</button>)}
			</div>
		</div>
	);
}
