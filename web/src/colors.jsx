// Colour/format picker for the input (mIRC codes). "Keep for next messages"
// makes the style stick to everything you send until you reset it.
import { useEffect, useRef, useState } from "preact/hooks";
import { settings, setSetting } from "./settings.jsx";
import { colour, formatIRC } from "./format.jsx";
import { insertAtCursor } from "./upload.jsx";
import { t } from "./i18n.js";

const pad = (n) => String(n).padStart(2, "0");

// codes turns a style into the mIRC control codes that start it.
export function codes(st) {
	if (!st) return "";
	let s = (st.b ? "\x02" : "") + (st.i ? "\x1d" : "") + (st.u ? "\x1f" : "") + (st.s ? "\x1e" : "") + (st.m ? "\x11" : "") + (st.r ? "\x16" : "");
	if (st.fg != null || st.bg != null) s += "\x03" + pad(st.fg ?? 99) + (st.bg != null ? "," + pad(st.bg) : "");
	return s;
}

// resetOnce: codes just typed with no text after them are taken back; a
// style that's in effect gets a \x0f; nothing to reset does nothing
// (a lone \x0f only shows up as ␏).
const TRAIL = /(?:[\x02\x1d\x1f\x1e\x11\x16]|\x03\d{1,2}(?:,\d{1,2})?|\x04[0-9a-f]{6}(?:,[0-9a-f]{6})?)+$/i;
function resetOnce(el) {
	const { selectionStart: a, selectionEnd: b, value } = el;
	const before = value.slice(0, a);
	const t = !value.slice(a, b) && TRAIL.exec(before);
	if (t) {
		el.value = before.slice(0, t.index) + value.slice(b);
		el.setSelectionRange(t.index, t.index);
		el.dispatchEvent(new Event("input"));
		el.focus();
		return;
	}
	const line = before.slice(before.lastIndexOf("\n") + 1);
	if (/[\x02\x03\x04\x1d\x1f\x1e\x11\x16]/.test(line.slice(line.lastIndexOf("\x0f") + 1))) insertAtCursor(el, "\x0f", true);
	else el.focus();
}

const empty = (st) => !st || (!st.b && !st.i && !st.u && !st.s && !st.m && !st.r && st.fg == null && st.bg == null);

// applySticky adds the kept style to each line of a message (not to
// commands, except the text of /me).
export function applySticky(text) {
	const st = settings.value.stickyFormat;
	if (empty(st)) return text;
	const pre = codes(st);
	return text.split("\n").map((line) => {
		if (!line) return line;
		if (/^\/me /i.test(line)) return line.slice(0, 4) + pre + line.slice(4);
		if (line.startsWith("/") && !line.startsWith("//")) return line;
		return pre + line;
	}).join("\n");
}

// stickyColour: the code of the kept colour, to go back to after another one.
export const stickyColour = () => { const { fg, bg } = settings.value.stickyFormat || {}; return codes({ fg, bg }); };

// inputStyle previews the kept style in the textarea itself.
export function inputStyle() {
	const st = settings.value.stickyFormat;
	if (empty(st)) return undefined;
	let fg = st.fg != null && st.fg !== 99 ? colour(st.fg) : undefined, bg = st.bg != null && st.bg !== 99 ? colour(st.bg) : undefined;
	if (st.r) [fg, bg] = [bg || "var(--bg)", fg || "var(--fg)"];
	return {
		color: fg,
		background: bg,
		fontFamily: st.m ? "ui-monospace, monospace" : undefined,
		fontWeight: st.b ? 700 : undefined,
		fontStyle: st.i ? "italic" : undefined,
		textDecoration: [st.u && "underline", st.s && "line-through"].filter(Boolean).join(" ") || undefined,
	};
}

export const stickyActive = () => !empty(settings.value.stickyFormat);

export function ColorPopup({ textarea, onClose }) {
	const box = useRef();
	const keep = !!settings.value.keepFormat;
	const [target, setTarget] = useState("fg");
	const [draft, setDraft] = useState(() => (keep && settings.value.stickyFormat) || {});
	useEffect(() => {
		const onDoc = (e) => { if (box.current && !box.current.contains(e.target) && !e.target.closest?.(".color-btn")) onClose(); };
		const onEsc = (e) => { if (e.key === "Escape") { e.preventDefault(); onClose(); textarea?.focus(); } };
		document.addEventListener("mousedown", onDoc);
		document.addEventListener("keydown", onEsc);
		return () => { document.removeEventListener("mousedown", onDoc); document.removeEventListener("keydown", onEsc); };
	}, []);

	// one-off: insert at the cursor / wrap the selection, then close
	const insertOnce = (st) => {
		const el = textarea;
		let { selectionStart: a, selectionEnd: b, value } = el;
		const sel = value.slice(a, b);
		// a colour code right before the cursor (no selection): merge text and
		// background into it, so picking one then the other gives both
		const prev = !sel && (st.fg != null || st.bg != null) && /\x03(\d{1,2})(?:,(\d{1,2}))?$/.exec(value.slice(0, a));
		if (prev) {
			st = { ...st, fg: st.fg ?? +prev[1], bg: st.bg ?? (prev[2] !== undefined ? +prev[2] : undefined) };
			value = value.slice(0, a - prev[0].length) + value.slice(a);
			a = b = a - prev[0].length;
		}
		const start = codes(st);
		const text = sel ? start + sel + "\x0f" : start;
		el.value = value.slice(0, a) + text + value.slice(b);
		const pos = a + text.length;
		el.setSelectionRange(pos, pos);
		el.dispatchEvent(new Event("input"));
		el.focus();
		onClose();
	};
	const change = (patch) => {
		const next = { ...draft, ...patch };
		if (keep) { setDraft(next); setSetting("stickyFormat", empty(next) ? null : next); }
		else insertOnce(patch);
	};
	const toggleKeep = (on) => {
		setSetting("keepFormat", on);
		if (!on) { setSetting("stickyFormat", null); setDraft({}); }
	};
	const reset = () => {
		if (keep) { setDraft({}); setSetting("stickyFormat", null); }
		else resetOnce(textarea), onClose();
	};
	const cur = keep ? draft : {};
	return (
		<div class="color-popup" ref={box} role="dialog" aria-label={t("Colours and formatting")} onMouseDown={(e) => e.target.tagName !== "INPUT" && e.preventDefault()}>
			<div class="color-head">
				<div class="segmented small">
					<button type="button" class={target === "fg" ? "selected" : ""} onClick={() => setTarget("fg")}>{t("Text")}</button>
					<button type="button" class={target === "bg" ? "selected" : ""} onClick={() => setTarget("bg")}>{t("Background")}</button>
				</div>
				<div class="fmt-btns">
					<button type="button" class={cur.b ? "on" : ""} title={t("Bold (Ctrl+B)")} onClick={() => change({ b: !cur.b })}><b>B</b></button>
					<button type="button" class={cur.i ? "on" : ""} title={t("Italic (Ctrl+I)")} onClick={() => change({ i: !cur.i })}><i>I</i></button>
					<button type="button" class={cur.u ? "on" : ""} title={t("Underline (Ctrl+U)")} onClick={() => change({ u: !cur.u })}><u>U</u></button>
					<button type="button" class={cur.s ? "on" : ""} title={t("Strikethrough")} onClick={() => change({ s: !cur.s })}><s>S</s></button>
					<button type="button" class={cur.m ? "on" : ""} title={t("Monospace")} onClick={() => change({ m: !cur.m })}><span class="f-m">M</span></button>
					<button type="button" class={cur.r ? "on" : ""} title={t("Reverse colours")} onClick={() => change({ r: !cur.r })}><span class="fmt-rev">R</span></button>
				</div>
			</div>
			<div class="swatches">
				{Array.from({ length: 16 }, (_, n) => (
					<button type="button" key={n} class={`swatch ${(target === "fg" ? cur.fg : cur.bg) === n ? "on" : ""}`} style={{ background: colour(n) }}
						title={target === "fg" ? t("Text colour {n}", { n }) : t("Background colour {n}", { n })} onClick={() => change(target === "fg" ? { fg: cur.fg === n && keep ? null : n } : { bg: cur.bg === n && keep ? null : n })} />
				))}
			</div>
			<div class="color-foot">
				<label class="keep"><input type="checkbox" checked={keep} onChange={(e) => toggleKeep(e.target.checked)} /> {t("Keep for next messages")}</label>
				<button type="button" class="btn btn-small btn-plain" onClick={reset}>{t("Reset")}</button>
			</div>
			{keep && !empty(cur) && <div class="color-sample">{formatIRC(codes(cur) + t("This is how your messages look"))}</div>}
		</div>
	);
}
