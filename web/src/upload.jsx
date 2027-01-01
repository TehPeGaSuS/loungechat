// File uploads (button, drag & drop, clipboard) and the IRCCloud-style
// "send long paste as a text file" prompt.
import { boxOf, addToDraft } from "./inputhist.js";
import { signal } from "@preact/signals";
import { useState } from "preact/hooks";
import { send, guestMode } from "./state.js";
import { Icon } from "./icons.jsx";
import { t } from "./i18n.js";
import { setDefaultTheme, setDefaultLayout } from "./theme.jsx";

export const serverCfg = signal({ uploads: false, pastes: false, uploadMaxMB: 0, pasteLines: 3 });
export const uploads = signal([]); // [{id, name, progress, error}]
export const pastePrompt = signal(null); // {bufferId, text, plain, onDone}; plain: the text as typed, for the file (/format)

export async function loadServerConfig() {
	try {
		const c = await (await fetch("/api/config")).json();
		// /public guests: only the guest upload limits, no third-party hosts
		const p = guestMode && c.public;
		if (guestMode) Object.assign(c, { uploads: !!p?.uploads, pastes: !!p?.pastes, uploadMaxMB: (p?.uploads ? p.uploadMaxMB : p?.pasteMaxKB / 1024) || 0, uploadProviders: [] });
		else c.pastes = c.uploads;
		serverCfg.value = c;
		setDefaultTheme(c.brand?.theme);
		setDefaultLayout(c.brand?.layout);
	} catch { /* keep defaults */ }
}

let seq = 0;
const update = (id, patch) => (uploads.value = uploads.value.map((u) => (u.id === id ? { ...u, ...patch } : u)));
const drop = (id, ms = 0) => setTimeout(() => (uploads.value = uploads.value.filter((u) => u.id !== id)), ms);

// uploadFile resolves to the public URL, or rejects with a readable error.
export function uploadFile(file, name = file.name) {
	const id = ++seq;
	uploads.value = [...uploads.value, { id, name, progress: 0 }];
	return new Promise((resolve, reject) => {
		const pid = JSON.parse(localStorage.getItem("lc.settings") || "{}").uploadProvider;
		const prov = (serverCfg.value.uploadProviders || []).find((x) => x.id === pid);
		const max = prov?.maxSizeMB || serverCfg.value.uploadMaxMB;
		if (max && file.size > max * 1048576) {
			const err = `${name} is larger than ${max < 1 ? Math.round(max * 1024) + " KB" : max + " MB"}.`;
			update(id, { error: err });
			drop(id, 5000);
			return reject(new Error(err));
		}
		const fd = new FormData();
		fd.append("file", file, name);
		const xhr = new XMLHttpRequest();
		xhr.open("POST", guestMode ? "/api/public/upload" : "/api/upload");
		xhr.upload.onprogress = (e) => e.lengthComputable && update(id, { progress: e.loaded / e.total });
		xhr.onload = () => {
			let data = {};
			try { data = JSON.parse(xhr.responseText); } catch { /* not JSON */ }
			if (xhr.status === 200 && data.url) {
				if (data.note) { update(id, { error: data.note }); drop(id, 8000); } else drop(id);
				resolve(data.url);
			} else {
				const err = data.error || t("Upload failed ({status})", { status: xhr.status });
				update(id, { error: err });
				drop(id, 6000);
				reject(new Error(err));
			}
		};
		xhr.onerror = () => { update(id, { error: t("Network error") }); drop(id, 6000); reject(new Error(t("Network error"))); };
		xhr.send(fd);
	});
}

// insertAtCursor puts text into the chat textarea, space-separated (TL behaviour).
// tight=true inserts without padding spaces (emoji).
export function insertAtCursor(el, text, tight = false) {
	const { selectionStart: a, selectionEnd: b, value } = el;
	const before = value.slice(0, a), after = value.slice(b);
	const pre = !tight && before && !/\s$/.test(before) ? " " : "";
	const post = !tight && after && !/^\s/.test(after) ? " " : "";
	el.value = before + pre + text + post + after;
	const pos = (before + pre + text + post).length;
	el.setSelectionRange(pos, pos);
	el.dispatchEvent(new Event("input"));
	el.focus();
}

// addLink puts an upload's link in the conversation it was sent from, which
// may not be the one on the screen any more.
function addLink(bufferId, url) {
	const el = boxOf(bufferId);
	if (el) insertAtCursor(el, url); else addToDraft(bufferId, url);
}

export async function uploadFiles(files, bufferId) {
	for (const f of files) {
		try {
			const url = await uploadFile(f);
			addLink(bufferId, url);
		} catch { /* shown in the progress list */ }
	}
}

export function UploadProgress() {
	if (!uploads.value.length) return null;
	return (
		<div class="upload-progress">
			{uploads.value.map((u) => (
				<div key={u.id} class={`upload-item ${u.error ? "error" : ""}`}>
					<span class="upload-name">{u.error ? u.error : u.name}</span>
					{!u.error && <span class="upload-bar"><span style={{ width: `${Math.round(u.progress * 100)}%` }} /></span>}
				</div>
			))}
		</div>
	);
}

// a fresh name per paste, e.g. paste-k3x9q2.txt (several pastes don't all
// end up called paste.txt)
const pasteName = () => "paste-" + Math.random().toString(36).slice(2, 8) + ".txt";

export function PasteDialog() {
	const p = pastePrompt.value;
	const [name, setName] = useState(pasteName);
	const [busy, setBusy] = useState(false);
	if (!p) return null;
	const lines = p.text.split("\n"), plain = p.plain ?? p.text;
	const close = () => { pastePrompt.value = null; setBusy(false); setName(pasteName()); };
	const asFile = async () => {
		setBusy(true);
		let fname = name.trim() || pasteName();
		if (!/\.[a-z0-9]{1,8}$/i.test(fname)) fname += ".txt";
		try {
			const url = await uploadFile(new Blob([plain], { type: "text/plain" }), fname);
			p.onDone?.(); // clears the box; then the link goes in, to add text or a nick before sending
			addLink(p.bufferId, url);
			close();
		} catch {
			setBusy(false);
		}
	};
	const asLines = () => { send({ type: "input", bufferId: p.bufferId, text: p.text }); p.onLines?.(); p.onDone?.(); close(); };
	return (
		<div class="modal" onClick={(e) => e.target === e.currentTarget && close()} onKeyDown={(e) => e.key === "Escape" && close()}>
			<form class="paste-dialog" onSubmit={(e) => { e.preventDefault(); asFile(); }}>
				<h2>{t("Send {n} lines?", { n: lines.length })}</h2>
				<p>{t("Long pastes flood the channel and are slowed down by the server. Send it as a text file link instead?")}</p>
				<pre class="paste-preview">{plain.length > 4000 ? plain.slice(0, 4000) + "\n…" : plain}</pre>
				<label class="paste-name">{t("File name")} <input class="input" value={name} onInput={(e) => setName(e.target.value)} /></label>
				<div class="actions">
					<button type="button" onClick={close}>{t("Cancel")}</button>
					<button type="button" onClick={asLines}>{t("Send as {n} lines", { n: lines.length })}</button>
					<button type="submit" class="primary" disabled={busy} autofocus><Icon name="upload" /> {busy ? t("Uploading…") : t("Send as text file")}</button>
				</div>
			</form>
		</div>
	);
}
