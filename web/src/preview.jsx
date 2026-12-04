// Link previews (fetched by the server). When the matching setting is off,
// only a small toggle is shown after the message, like TheLounge.
import { useEffect, useState } from "preact/hooks";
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

function Card({ p }) {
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
					<div class="preview-text-head">
						<Icon name="list" size={14} /><span>{p.title}</span>
						<small>{p.lines} line{p.lines === 1 ? "" : "s"}{p.size ? " · " + fmtSize(p.size) : ""}</small>
						<a href={p.url} target="_blank" rel="noopener noreferrer">Open</a>
					</div>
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

function One({ msgId, url, onLoad }) {
	const [p, setP] = useState(undefined);
	const key = msgId + " " + url;
	const [, force] = useState(0);
	useEffect(() => { let alive = true; getPreview(url).then((r) => { if (alive) { setP(r); onLoad?.(); } }); return () => (alive = false); }, [url]);
	if (!p) return null;
	const isMedia = ["image", "video", "audio"].includes(p.type);
	const auto = isMedia ? settings.value.media : settings.value.links;
	const open = opened.has(key) ? opened.get(key) : auto;
	const toggle = () => { opened.set(key, !open); force((x) => x + 1); onLoad?.(); };
	const label = { image: "image", video: "video", audio: "audio", text: "text file", link: "link" }[p.type];
	return (
		<div class={`preview ${open ? "open" : ""}`}>
			<button class="preview-toggle" onClick={toggle} title={open ? "Hide preview" : "Show preview"} aria-expanded={open}>
				<Icon name="caret" size={13} />{!open && <span>{label} preview{p.title && p.type !== "link" ? ": " + p.title : p.title ? ": " + p.title : ""}</span>}
			</button>
			{open && <Card p={p} />}
		</div>
	);
}

export function Previews({ msg, onLoad }) {
	if (!serverCfg.value.previews || !["message", "action", "notice"].includes(msg.type)) return null;
	const urls = extractUrls(msg.text);
	if (!urls.length) return null;
	return <div class="previews">{urls.map((u) => <One key={u} msgId={msg.id} url={u} onLoad={onLoad} />)}</div>;
}
