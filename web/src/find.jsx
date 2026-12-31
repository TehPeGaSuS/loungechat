// Search and the highlights window (like WeeChat's highmon / TheLounge's
// mentions): results across networks, click one to jump to it in context.
import { useEffect, useRef, useState } from "preact/hooks";
import { state, find, findResult, jumpTo, findBuffer, guestMode } from "./state.js";
import { stripIRC, nickColour } from "./format.jsx";
import { settings, formatTime } from "./settings.jsx";
import { Icon } from "./icons.jsx";
import { t, tx, getLanguage, fmtDate } from "./i18n.js";

function where(hit) {
	const { net, buf } = findBuffer(hit.bufferId);
	if (!buf) return null;
	const name = buf.kind === "server" ? net.name : buf.name;
	return state.networks.length > 1 && buf.kind !== "server" ? `${name} · ${net.name}` : name;
}

function mark(text, q) {
	const plain = stripIRC(text || "");
	const words = (q || "").split(/\s+/).filter((w) => w && !/^from:/i.test(w)).join(" ");
	if (!words) return plain;
	const i = plain.toLowerCase().indexOf(words.toLowerCase());
	if (i < 0) return plain;
	return <>{plain.slice(0, i)}<mark>{plain.slice(i, i + words.length)}</mark>{plain.slice(i + words.length)}</>;
}

function Hits({ res, query, onPick, empty }) {
	if (!res || res.loading) return <p class="find-note">{t("Searching…")}</p>;
	if (res.error && !res.hits.length) return <p class="find-note err">{res.error}</p>;
	if (!res.hits.length) return <p class="find-note">{empty}</p>;
	let lastDay = "";
	return (
		<ul class="find-hits">
			{res.hits.map((h) => {
				const w = where(h);
				const d = fmtDate(h.time);
				const showDay = d !== lastDay;
				lastDay = d;
				return (
					<>
						{showDay && <li class="find-day" key={"d" + h.id}>{d}</li>}
						<li key={h.id}>
							<button class="find-hit" disabled={!w} onClick={() => onPick(h)} title={w ? t("Show in context") : t("This conversation was closed")}>
								<span class="find-meta"><span class="find-where">{w || t("(closed)")}</span><time>{formatTime(h.time)}</time></span>
								<span class="find-text">
									{h.type === "action" ? "* " : ""}<b style={settings.value.coloredNicks ? { color: nickColour(h.nick) } : undefined}>{h.nick}</b>{" "}{mark(h.text, query)}
								</span>
							</button>
						</li>
					</>
				);
			})}
			{res.more && <li><button class="btn btn-small btn-plain find-more" disabled={res.loadingMore} onClick={() => onPick(null)}>{res.loadingMore ? t("Loading…") : t("Load more")}</button></li>}
		</ul>
	);
}

// FindPanel: mode "search" or "highlights". scope for search: "buffer" | "network" | "all".
export function FindPanel({ mode, buf, net, initialScope, onClose }) {
	const [q, setQ] = useState("");
	const [scope, setScope] = useState(initialScope || "buffer");
	const input = useRef();
	const res = findResult.value?.type === mode ? findResult.value : null;
	const req = (before = 0) => mode === "highlights"
		? { type: "highlights", before }
		: { type: "search", text: q.trim(), before, bufferId: scope === "buffer" ? buf?.id || 0 : 0, networkId: scope === "network" ? net?.id || 0 : 0 };
	useEffect(() => {
		if (mode === "highlights") find(req());
		else { findResult.value = null; input.current?.focus(); }
	}, [mode]);
	useEffect(() => { if (initialScope) setScope(initialScope); }, [initialScope]);
	useEffect(() => {
		const esc = (e) => { if (e.key === "Escape") onClose(); };
		document.addEventListener("keydown", esc);
		return () => document.removeEventListener("keydown", esc);
	}, []);
	const run = (e) => { e?.preventDefault(); if (q.trim()) find(req()); };
	const pick = (h) => {
		if (!h) { // next page of what is shown, not of what the form says now
			const before = res.hits[res.hits.length - 1].id;
			find(mode === "highlights" ? { type: "highlights", before }
				: { type: "search", text: res.query, bufferId: res.bufferId || 0, networkId: res.networkId || 0, before }, true);
			return;
		}
		jumpTo(h.bufferId, h.id);
		if (window.innerWidth <= 768) onClose();
	};
	const here = buf ? (buf.kind === "server" ? net.name : buf.name) : "";
	return (
		<aside class="find-panel" aria-label={mode === "search" ? t("Search") : t("Highlights")}>
			<div class="find-head">
				<strong>{mode === "search" ? t("Search") : t("Highlights")}</strong>
				<button class="hdr-btn" title={t("Close (Esc)")} onClick={onClose}><Icon name="close" size={16} /></button>
			</div>
			{mode === "search" && (
				<form class="find-form" onSubmit={run}>
					<input ref={input} class="input" type="search" value={q} onInput={(e) => setQ(e.target.value)} placeholder={t("Search messages… (from:nick)")} />
					<select class="input" value={scope} onChange={(e) => { setScope(e.target.value); }}>
						{buf && <option value="buffer">{t("In {name}", { name: here })}</option>}
						{net && (!guestMode || state.networks.length > 1) && <option value="network">{t("In {name}", { name: net.name })}</option>}
						<option value="all">{t("Everywhere")}</option>
					</select>
				</form>
			)}
			{mode === "search" && !res
				? <p class="find-note">{tx("Words to find, and/or {from}. Enter to search.", { from: <code>from:nick</code> })}</p>
				: <Hits res={res} query={mode === "search" ? res?.query : ""} onPick={pick}
					empty={mode === "search" ? t("Nothing found.") : t("No highlights yet. Mentions of your nick and your highlight words show up here.")} />}
		</aside>
	);
}
