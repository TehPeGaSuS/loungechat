// Link previews (fetched by the server). When the matching setting is off,
// only a small toggle is shown after the message, like TheLounge.
import { useEffect, useState } from "preact/hooks";
import { signal } from "@preact/signals";
import { settings } from "./settings.jsx";
import { serverCfg } from "./upload.jsx";
import { Icon } from "./icons.jsx";

const cache = new Map(); // url -> Promise<preview|null>
const opened = new Map(); // `${msgId} ${url}` -> bool (user toggled)

export function getPreview(url) {
	if (!cache.has(url)) {
		cache.set(url, fetch("/api/preview?url=" + encodeURIComponent(url))
			.then((r) => (r.status === 200 ? r.json() : null))
			.catch(() => null));
	}
	return cache.get(url);
}

const URL_RE = /\b(?:https?:\/\/|www\.)[^\s<>"\x00-\x1f]+/gi;
export function extractUrls(text) {
	const out = [];
	for (const m of (text || "").matchAll(URL_RE)) {
		let u = m[0].replace(/[.,;:!?'")\]]+$/, "");
		if (u.startsWith("www.")) u = "https://" + u;
		if (!out.includes(u)) out.push(u);
		if (out.length === 3) break;
	}
	return out;
}

const fmtSize = (n) => (n > 1048576 ? (n / 1048576).toFixed(1) + " MB" : n > 1024 ? Math.round(n / 1024) + " KB" : n > 0 ? n + " B" : "");

function CardBody({ p }) {
	switch (p.type) {
		case "image":
			return <a href={p.url} target="_blank" rel="noopener noreferrer" class="preview-media"><img src={p.media} alt={p.title || ""} loading="lazy" /></a>;
		case "video":
			return <div class="preview-media"><video src={p.media} controls preload="metadata" /></div>;
		case "audio":
			return <div class="preview-audio"><audio src={p.media} controls preload="metadata" /></div>;
		case "text":
			return (
				<div class="preview-text">
					<pre>{p.text}{p.lines > 40 ? "\n…" : ""}</pre>
				</div>
			);
		default:
			return (
				<a class="preview-link" href={p.url} target="_blank" rel="noopener noreferrer">
					{p.thumb && <img src={p.thumb} alt="" loading="lazy" onError={(e) => (e.currentTarget.style.display = "none")} />}
					<span class="preview-body">
						<small class="preview-site">{p.site}</small>
						<strong>{p.title}</strong>
						{p.description && <span class="preview-desc">{p.description}</span>}
					</span>
				</a>
			);
	}
}

// Toggle state is shared by the inline caret and the card list below.
const openTick = signal(0);
const resolved = new Map(); // url -> preview|null once loaded

function isOpen(msgId, url, p) {
	const key = msgId + " " + url;
	if (opened.has(key)) return opened.get(key);
	return ["image", "video", "audio"].includes(p.type) ? settings.value.media : settings.value.links;
}

function usePreview(url, onLoad) {
	const [p, setP] = useState(resolved.get(url));
	useEffect(() => {
		if (resolved.has(url)) return;
		let alive = true;
		getPreview(url).then((r) => { const had = resolved.has(url); resolved.set(url, r); if (!had) openTick.value++; if (alive) { setP(r); onLoad?.(); } });
		return () => (alive = false);
	}, [url]);
	return p;
}

// PreviewToggle is the small caret placed right after a link.
export function PreviewToggle({ msgId, url, onLoad }) {
	openTick.value; // subscribe
	const p = usePreview(url, onLoad);
	if (!serverCfg.value.previews || !p) return null;
	const open = isOpen(msgId, url, p);
	return (
		<button class={`preview-toggle ${open ? "opened" : ""}`} aria-expanded={open}
			aria-label={open ? "Hide preview" : "Show preview"} title={open ? "Hide preview" : "Show preview"}
			onClick={(e) => { e.stopPropagation(); opened.set(msgId + " " + url, !open); openTick.value++; onLoad?.(); }}>
			<Icon name="caret" size={12} />
		</button>
	);
}

function Card({ msgId, url }) {
	openTick.value; // subscribe
	const p = resolved.get(url);
	if (!p || !isOpen(msgId, url, p)) return null;
	const close = () => { opened.set(msgId + " " + url, false); openTick.value++; };
	const label = p.type === "link" ? p.site : p.title || p.site;
	const meta = [p.type === "text" && p.lines ? `${p.lines} line${p.lines === 1 ? "" : "s"}` : "", p.size > 0 ? fmtSize(p.size) : ""].filter(Boolean).join(" · ");
	return (
		<div class={`preview preview-${p.type}`}>
			<div class="preview-bar" onClick={(e) => e.target === e.currentTarget && close()} title="Click to collapse">
				<a class="preview-open" href={p.url} target="_blank" rel="noopener noreferrer">Open</a>
				<span class="preview-label" onClick={close}>{label}{meta && <small>{meta}</small>}</span>
				<button class="preview-close" onClick={close} aria-label="Close preview" title="Close preview"><Icon name="close" size={14} /></button>
			</div>
			<CardBody p={p} />
		</div>
	);
}

export function Previews({ msg, onLoad }) {
	openTick.value;
	if (!serverCfg.value.previews || !["message", "action", "notice"].includes(msg.type)) return null;
	const urls = extractUrls(msg.text).filter((u) => resolved.get(u));
	if (!urls.length) return null;
	return <div class="previews">{urls.map((u) => <Card key={u} msgId={msg.id} url={u} />)}</div>;
}
