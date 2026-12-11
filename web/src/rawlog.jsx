// Raw log window: one network's IRC lines as they cross the wire, for
// debugging. Lines arrive only while the window is open and are never
// stored; the server hides passwords (internal/core/rawlog.go).
import { signal } from "@preact/signals";
import { useEffect, useRef, useState } from "preact/hooks";
import { send, state, tick, connState } from "./state.js";
import { Icon } from "./icons.jsx";
import { t } from "./i18n.js";

export const rawWindow = signal(null); // network id
const lines = signal([]); // [{out, line, time}]
const MAX = 1000;
let paused = false;

export function addRaw(ev) {
	if (paused || ev.networkId !== rawWindow.value) return;
	const next = lines.value.length >= MAX ? lines.value.slice(-(MAX - 1)) : lines.value.slice();
	next.push({ out: !!ev.out, line: ev.line, time: new Date() });
	lines.value = next;
}

const hhmmss = (d) => d.toTimeString().slice(0, 8);

export function RawWindow() {
	tick.value;
	const id = rawWindow.value;
	const [isPaused, setPaused] = useState(false);
	const [text, setText] = useState("");
	const list = useRef(null);
	const stick = useRef(true);
	const open = connState.value === "open";
	useEffect(() => {
		if (!id || !open) return;
		send({ type: "raw", networkId: id, muted: true });
		return () => send({ type: "raw", networkId: id, muted: false });
	}, [id, open]);
	useEffect(() => { lines.value = []; paused = false; setPaused(false); stick.current = true; }, [id]);
	useEffect(() => { const el = list.current; if (el && stick.current) el.scrollTop = el.scrollHeight; }, [lines.value]);
	if (!id) return null;
	const net = state.networks.find((n) => n.id === id);
	if (!net) return null;
	const close = () => (rawWindow.value = null);
	const lobby = net.buffers.find((b) => b.kind === "server");
	const copy = () => navigator.clipboard?.writeText(lines.value.map((l) => `${hhmmss(l.time)} ${l.out ? ">>" : "<<"} ${l.line}`).join("\n"));
	return (
		<div class="modal" onClick={(e) => e.target === e.currentTarget && close()} onKeyDown={(e) => e.key === "Escape" && close()}>
			<div class="pm-dialog raw-dialog" role="dialog" aria-label={t("Raw log")}>
				<div class="pm-head">
					<h2>{t("Raw log of {network}", { network: net.name })}</h2>
					<button class="hdr-btn" onClick={close} aria-label={t("Close")}><Icon name="close" size={18} /></button>
				</div>
				<p class="hint">{t("Lines sent (>>) and received (<<) while this window is open; nothing is saved. Passwords are hidden.")}</p>
				<div class="raw-lines mono" ref={list} onScroll={(e) => { const el = e.currentTarget; stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24; }}>
					{lines.value.length === 0
						? <p class="hint">{net.connected ? t("Waiting for traffic…") : t("Not connected.")}</p>
						: lines.value.map((l, i) => (
							<div key={i} class={l.out ? "raw-out" : "raw-in"}><span class="raw-time">{hhmmss(l.time)}</span> <span class="raw-dir">{l.out ? ">>" : "<<"}</span> {l.line}</div>
						))}
				</div>
				<form class="raw-send" onSubmit={(e) => {
					e.preventDefault();
					if (!text.trim() || !lobby) return;
					send({ type: "input", bufferId: lobby.id, text: "/quote " + text.trim() });
					setText("");
				}}>
					<input class="input mono" value={text} onInput={(e) => setText(e.currentTarget.value)} placeholder={t("Send a raw IRC line")} spellcheck={false} disabled={!net.connected} />
					<button class="btn btn-small" disabled={!text.trim() || !net.connected}>{t("Send")}</button>
					<button type="button" class="btn btn-small btn-plain" onClick={() => { paused = !paused; setPaused(paused); }}>{isPaused ? t("Resume") : t("Pause")}</button>
					<button type="button" class="btn btn-small btn-plain" onClick={copy}>{t("Copy")}</button>
					<button type="button" class="btn btn-small btn-plain" onClick={() => (lines.value = [])}>{t("Clear")}</button>
				</form>
			</div>
		</div>
	);
}
