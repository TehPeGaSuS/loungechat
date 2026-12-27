// Link previews (fetched by the server). When the matching setting is off,
// only a small toggle is shown after the message, like TheLounge.
import { useContext, useEffect, useRef, useState } from "preact/hooks";
import { signal } from "@preact/signals";
import { settings } from "./settings.jsx";
import { SpoilerShown } from "./format.jsx";
import { serverCfg } from "./upload.jsx";
import { Icon } from "./icons.jsx";
import { t, tn } from "./i18n.js";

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
		if (out.length === 10) break;
	}
	return out;
}

// Full-size viewer for image and video previews (click the picture; Esc,
// a click outside, ✕ or a swipe down closes it).
const viewer = signal(null); // { type: image | video | page, media, url, title }
export function Viewer() {
	const v = viewer.value;
	useEffect(() => {
		if (!v) return;
		const key = (e) => e.key === "Escape" && (viewer.value = null);
		window.addEventListener("keydown", key);
		return () => window.removeEventListener("keydown", key);
	}, [v]);
	if (!v) return null;
	const close = () => (viewer.value = null);
	let y0 = null;
	return (
		<div class="viewer" role="dialog" aria-label={t("Preview")} onClick={(e) => e.target === e.currentTarget && close()}
			onTouchStart={(e) => (y0 = e.touches[0].clientY)}
			onTouchEnd={(e) => { if (y0 != null && e.changedTouches[0].clientY - y0 > 90) close(); y0 = null; }}>
			<div class="viewer-bar">
				{!trapped(v.url) && <a href={v.url} target="_blank" rel="noopener noreferrer">{t("Open in new tab")}</a>}
				<span class="viewer-title">{v.title}</span>
				<button onClick={close} aria-label={t("Close")} title={t("Close (Esc)")}><Icon name="close" size={18} /></button>
			</div>
			{v.type === "video"
				? <video src={v.media} controls autoplay class="viewer-media" />
				: v.type === "page" ? <iframe src={v.media} title={v.title} class="viewer-page" />
				: <img src={v.media} alt={v.title || ""} class="viewer-media" onClick={close} />}
		</div>
	);
}

// The app installed on an iPhone or iPad has no back button and no tabs: a
// link to this server (an uploaded photo, a plugin's page) would take the
// whole window, with no way back. There they open in the viewer. Links to
// other sites are fine, iOS shows those in a sheet with "Done".
// (navigator.standalone only exists on iOS and in Safari.)
const trapped = (url) => navigator.standalone === true && new URL(url, location.href).origin === location.origin;

export function initAppLinks() {
	window.addEventListener("click", (e) => {
		const a = e.target.closest?.("a[target=_blank]");
		if (!a || e.defaultPrevented || !trapped(a.href)) return; // prevented: a hidden spoiler, or it opened the viewer itself
		e.preventDefault();
		const url = a.href;
		let title = new URL(url).pathname.split("/").pop();
		try { title = decodeURIComponent(title); } catch { /* as it is */ }
		fetch(url, { method: "HEAD" }).then((r) => (r.ok && r.headers.get("content-type")) || "").catch(() => "").then((ct) => {
			viewer.value = { type: ct.startsWith("image/") ? "image" : /^(video|audio)\//.test(ct) ? "video" : "page", media: url, url, title };
		});
	});
}

const fmtSize = (n) => (n > 1048576 ? (n / 1048576).toFixed(1) + " MB" : n > 1024 ? Math.round(n / 1024) + " KB" : n > 0 ? n + " B" : "");

function CardBody({ p }) {
	switch (p.type) {
		case "image":
			return <a href={p.url} target="_blank" rel="noopener noreferrer" class="preview-media" title={t("Click to enlarge")}
				onClick={(e) => { if (e.ctrlKey || e.metaKey || e.shiftKey || e.button) return; e.preventDefault(); viewer.value = { type: "image", media: p.media, url: p.url, title: p.title }; }}>
				<img src={p.media} alt={p.title || ""} loading="lazy" /></a>;
		case "video":
			return (
				<div class="preview-media">
					<video src={p.media} controls preload="metadata" />
					<button class="preview-expand" title={t("Enlarge")} aria-label={t("Enlarge")} onClick={(e) => { e.currentTarget.previousSibling.pause(); viewer.value = { type: "video", media: p.media, url: p.url, title: p.title }; }}><Icon name="expand" size={16} /></button>
				</div>
			);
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
const spoiled = new Set(); // `${msgId} ${url}` of links in a spoiler that's hidden

// Auto-expand opens at most the first 3 links of a message; the others
// open with their caret.
function isOpen(msgId, url, p, text) {
	const key = msgId + " " + url;
	if (spoiled.has(key)) return false;
	if (opened.has(key)) return opened.get(key);
	if (!extractUrls(text).slice(0, 3).includes(url)) return false;
	return ["image", "video", "audio"].includes(p.type) ? settings.value.media : settings.value.links;
}

function usePreview(url, onLoad, wanted) {
	const [p, setP] = useState(null);
	useEffect(() => {
		if (!wanted || resolved.has(url)) return;
		let alive = true;
		getPreview(url).then((r) => { const had = resolved.has(url); resolved.set(url, r); if (!had) openTick.value++; if (alive) { setP(r); onLoad?.(); } });
		return () => (alive = false);
	}, [url, wanted]);
	return resolved.has(url) ? resolved.get(url) : p;
}

// PreviewToggle is the small caret placed right after a link.
export function PreviewToggle({ msgId, text, url, onLoad }) {
	openTick.value; // subscribe
	const shown = useContext(SpoilerShown), key = msgId + " " + url;
	// while rendering, before the cards below the message (Previews)
	if (shown) spoiled.delete(key);
	else spoiled.add(key);
	const was = useRef(shown);
	useEffect(() => {
		if (was.current === shown) return;
		was.current = shown;
		openTick.value++;
		onLoad?.();
	}, [shown]);
	const p = usePreview(url, onLoad, shown); // not even fetched while hidden
	if (!serverCfg.value.previews || !p || !shown) return null;
	const open = isOpen(msgId, url, p, text);
	return (
		<button class={`preview-toggle ${open ? "opened" : ""}`} aria-expanded={open}
			aria-label={open ? t("Hide preview") : t("Show preview")} title={open ? t("Hide preview") : t("Show preview")}
			onClick={(e) => { e.stopPropagation(); opened.set(msgId + " " + url, !open); openTick.value++; onLoad?.(); }}>
			<Icon name="caret" size={12} />
		</button>
	);
}

function Card({ msgId, text, url }) {
	openTick.value; // subscribe
	const p = resolved.get(url);
	if (!p || !isOpen(msgId, url, p, text)) return null;
	const close = () => { opened.set(msgId + " " + url, false); openTick.value++; };
	const label = p.type === "link" ? p.site : p.title || p.site;
	const meta = [p.type === "text" && p.lines ? tn(p.lines, "{n} line", "{n} lines") : "", p.size > 0 ? fmtSize(p.size) : ""].filter(Boolean).join(" · ");
	return (
		<div class={`preview preview-${p.type}`}>
			<div class="preview-bar" onClick={(e) => e.target === e.currentTarget && close()} title={t("Click to collapse")}>
				<a class="preview-open" href={p.url} target="_blank" rel="noopener noreferrer">{t("Open")}</a>
				<span class="preview-label" title={meta ? `${label} · ${meta}` : label} onClick={close}>{label}{meta && <small>{meta}</small>}</span>
				<button class="preview-close" onClick={close} aria-label={t("Close preview")} title={t("Close preview")}><Icon name="close" size={14} /></button>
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
	return <div class="previews">{urls.map((u) => <Card key={u} msgId={msg.id} text={msg.text} url={u} />)}</div>;
}
