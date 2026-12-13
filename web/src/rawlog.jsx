import { copyText } from "./format.jsx";
// Raw buffer, one per network, like WeeChat's /server raw: the IRC lines
// sent (>>) and received (<<) while it's open, for debugging. It lives only
// in this browser: never stored, and lines are collected only while it's
// open. The server hides passwords (internal/core/rawlog.go).
//
// It sits right below its network in the sidebar; its id is minus the
// network id, so it never clashes with a stored buffer.
import { signal } from "@preact/signals";
import { useEffect, useRef, useState } from "preact/hooks";
import { send, state, connState, setActive, activeId } from "./state.js";
import { Icon } from "./icons.jsx";
import { t } from "./i18n.js";
import { openMenu } from "./contextmenu.jsx";

export const rawOpen = signal([]); // network ids with a raw buffer
const lines = signal({}); // network id -> [{out, line, time}]
const paused = new Set();
const MAX = 2000;

export const rawId = (netId) => -netId;
export const isRawId = (id) => id < 0 && rawOpen.value.includes(-id);

export function openRaw(netId) {
	if (!rawOpen.value.includes(netId)) rawOpen.value = [...rawOpen.value, netId];
	setActive(rawId(netId));
}

export function closeRaw(netId) {
	rawOpen.value = rawOpen.value.filter((id) => id !== netId);
	const { [netId]: _, ...rest } = lines.value;
	lines.value = rest;
	paused.delete(netId);
	if (activeId.value === rawId(netId)) {
		const net = state.networks.find((n) => n.id === netId);
		setActive(net?.buffers.find((b) => b.kind === "server")?.id || state.networks[0]?.buffers[0]?.id || 0);
	}
}

export function addRaw(ev) {
	const id = ev.networkId;
	if (!rawOpen.value.includes(id) || paused.has(id)) return;
	const old = lines.value[id] || [];
	const next = old.length >= MAX ? old.slice(-(MAX - 1)) : old.slice();
	next.push({ out: !!ev.out, line: ev.line, time: new Date() });
	lines.value = { ...lines.value, [id]: next };
}

const hhmmss = (d) => d.toTimeString().slice(0, 8);

// RawSubs keeps the server sending lines for every open raw buffer, also
// after the page's connection to LoungeChat drops and comes back.
export function RawSubs() {
	const sent = useRef(new Set());
	const open = connState.value === "open";
	const want = rawOpen.value.filter((id) => state.networks.some((n) => n.id === id));
	useEffect(() => {
		if (!open) { sent.current.clear(); return; }
		for (const id of want) if (!sent.current.has(id)) { send({ type: "raw", networkId: id, muted: true }); sent.current.add(id); }
		for (const id of [...sent.current]) if (!want.includes(id)) { send({ type: "raw", networkId: id, muted: false }); sent.current.delete(id); }
	}, [open, want.join(",")]);
	return null;
}

export function rawMenu(net) {
	return [
		{ label: t("{network} raw", { network: net.name }), icon: "terminal", title: true, action: () => setActive(rawId(net.id)) },
		{ type: "divider" },
		{ label: t("Clear"), icon: "trash", action: () => (lines.value = { ...lines.value, [net.id]: [] }) },
		{ label: t("Close"), icon: "close", action: () => closeRaw(net.id) },
	];
}

export function RawItem({ net, onPick }) {
	const id = rawId(net.id);
	const active = activeId.value === id;
	return (
		<div class={`channel-list-item ${active ? "active" : ""}`} data-type="raw" role="tab" aria-selected={active} title={t("{network} raw", { network: net.name })}
			onClick={() => onPick(id)} onContextMenu={(e) => openMenu(e, rawMenu(net))}>
			<Icon name="terminal" class="type" />
			<span class="name">{t("raw")}</span>
			<button class="close" aria-label={t("Close")} title={t("Close")} onClick={(e) => { e.stopPropagation(); closeRaw(net.id); }}><Icon name="close" /></button>
		</div>
	);
}

export function RawView({ net }) {
	const [text, setText] = useState("");
	const [isPaused, setPaused] = useState(paused.has(net.id));
	const list = useRef(null);
	const stick = useRef(true);
	const mine = lines.value[net.id] || [];
	useEffect(() => { stick.current = true; setPaused(paused.has(net.id)); }, [net.id]);
	useEffect(() => { const el = list.current; if (el && stick.current) el.scrollTop = el.scrollHeight; }, [mine]);
	const lobby = net.buffers.find((b) => b.kind === "server");
	const copy = () => copyText(mine.map((l) => `${hhmmss(l.time)} ${l.out ? ">>" : "<<"} ${l.line}`).join("\n"));
	const togglePause = () => { paused.has(net.id) ? paused.delete(net.id) : paused.add(net.id); setPaused(paused.has(net.id)); };
	return (
		<div class="window chan-raw" role="tabpanel">
			<div class="header">
				<button class="menu-btn" onClick={() => document.body.classList.toggle("menu-open")} aria-label={t("Toggle channel list")}><Icon name="menu" size={18} /></button>
				<span class="title">{t("{network} raw", { network: net.name })}</span>
				<span class="topic">{t("Lines sent (>>) and received (<<) while this buffer is open; nothing is saved. Passwords are hidden.")}</span>
				<button class="btn btn-small btn-plain" onClick={togglePause}>{isPaused ? t("Resume") : t("Pause")}</button>
				<button class="btn btn-small btn-plain" onClick={copy}>{t("Copy")}</button>
				<button class="hdr-btn" title={t("Open the context menu")} onClick={(e) => openMenu(e, rawMenu(net))}><Icon name="more" size={18} /></button>
			</div>
			<div class="raw-lines mono" ref={list} onScroll={(e) => { const el = e.currentTarget; stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24; }}>
				{mine.length === 0
					? <p class="hint">{net.connected ? t("Waiting for traffic…") : t("Not connected.")}</p>
					: mine.map((l, i) => (
						<div key={i} class={l.out ? "raw-out" : "raw-in"}><span class="raw-time">{hhmmss(l.time)}</span> <span class="raw-dir">{l.out ? ">>" : "<<"}</span> {l.line}</div>
					))}
			</div>
			<form class="chat-input raw-send" onSubmit={(e) => {
				e.preventDefault();
				const v = text.trim();
				if (!v || !lobby) return;
				send({ type: "input", bufferId: lobby.id, text: "/quote " + v });
				setText("");
			}}>
				<input class="mono" value={text} onInput={(e) => setText(e.currentTarget.value)} placeholder={net.connected ? t("Send a raw IRC line") : t("Not connected.")} spellcheck={false} disabled={!net.connected} aria-label={t("Send a raw IRC line")} />
				<button type="submit" disabled={!text.trim() || !net.connected} aria-label={t("Send")}><Icon name="send" size={18} /></button>
			</form>
		</div>
	);
}
