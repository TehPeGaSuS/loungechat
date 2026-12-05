// Reply threads (IRCv3 +draft/reply), IRCCloud style: messages in a thread
// get a speech-bubble mark; clicking it opens the thread in a side panel
// with its own input. With "Collapse threads" on, replies leave the channel
// and the original shows "N replies: nicks" instead.
import { useEffect, useRef, useLayoutEffect } from "preact/hooks";
import { signal } from "@preact/signals";
import { send, findBuffer, getHistory, tick } from "./state.js";
import { settings, setSetting } from "./settings.jsx";
import { formatIRC, colour } from "./format.jsx";
import { Avatar } from "./avatars.jsx";
import { Icon } from "./icons.jsx";
import { ui } from "./contextmenu.jsx";

export const threadView = signal(null); // { bufferId, root, msgs }

export function openThread(bufferId, root) {
	if (!root) return;
	ui.value = { ...ui.value, panel: { mode: "thread", bufferId, root } };
}

// ThreadMark: the bubble in front of a message that is in a thread.
export function ThreadMark({ m, bufferId }) {
	const root = m.thread || (m.replies > 0 ? m.msgid : "");
	if (root) return <button type="button" class="thread-mark" title="Show the thread" onClick={(e) => { e.stopPropagation(); openThread(bufferId, root); }}><Icon name="chan" size={14} /></button>;
	if (!m.msgid || !["message", "action"].includes(m.type)) return null;
	return <button type="button" class="thread-mark reply-btn" title="Reply in a thread" onClick={(e) => { e.stopPropagation(); openThread(bufferId, m.msgid); }}><Icon name="chan" size={14} /></button>;
}

// repliers: who replied to a root, from the loaded lines.
export function repliers(msgs, root) {
	return [...new Set(msgs.filter((x) => x.thread === root).map((x) => x.nick))];
}

// ThreadSummary: "💬 2 replies: Fox, Teco" under a root (collapsed threads).
export function ThreadSummary({ m, bufferId, msgs }) {
	const who = repliers(msgs, m.msgid);
	const n = Math.max(m.replies || 0, who.length);
	return (
		<button type="button" class="thread-summary" onClick={(e) => { e.stopPropagation(); openThread(bufferId, m.msgid); }}>
			<Icon name="chan" size={13} /> {n} {n === 1 ? "reply" : "replies"}{who.length ? ": " + who.join(", ") : ""}
		</button>
	);
}

const hhmm = (t) => new Date(t).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });

export function ThreadPanel({ bufferId, root, net, onClose }) {
	tick.value;
	const { buf } = findBuffer(bufferId);
	const list = useRef();
	const input = useRef();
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
		send({ type: "input", bufferId, text, replyTo: root });
		input.current.value = "";
	};
	const collapsed = !!settings.value.collapseThreads;
	return (
		<aside class="find-panel thread-panel">
			<div class="find-head">
				<div class="thread-title"><strong>Thread from {buf?.name || "?"}</strong>{people.length > 0 && <small>{people.join(" and ").replace(/ and (?=.* and )/g, ", ")}</small>}</div>
				<button class="icon" title="Close" onClick={onClose}><Icon name="close" size={16} /></button>
			</div>
			<label class="thread-collapse"><input type="checkbox" checked={collapsed} onChange={() => setSetting("collapseThreads", !collapsed)} /> Collapse threads in the channel</label>
			<div class="thread-list" ref={list}>
				{msgs.length === 0 && <p class="find-note">No messages yet. Write the first reply below.</p>}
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
				<textarea ref={input} rows={1} placeholder="Reply in thread…" onKeyDown={(e) => { if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); sendReply(); } }} />
				<button type="submit" class="icon" title="Send"><Icon name="send" size={16} /></button>
			</form>
		</aside>
	);
}
