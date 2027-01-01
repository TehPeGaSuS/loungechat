// Colour/format picker for the input (mIRC codes). "Keep for next messages"
// makes the style stick to everything you send until you reset it.
import { Icon } from "./icons.jsx";
import { useEffect, useRef, useState } from "preact/hooks";
import { settings, setSetting } from "./settings.jsx";
import { colour, formatIRC, stripIRC } from "./format.jsx";
import { insertAtCursor } from "./upload.jsx";
import { t } from "./i18n.js";

const N_ = (s) => s; // marks catalog keys

// the first 16 have names; 16 to 98 don't
const NAMES = [N_("white"), N_("black"), N_("blue"), N_("green"), N_("red"), N_("brown"), N_("purple"), N_("orange"),
	N_("yellow"), N_("light green"), N_("cyan"), N_("light cyan"), N_("light blue"), N_("pink"), N_("grey"), N_("light grey")];
const colourName = (n) => (NAMES[n] ? `${n} (${t(NAMES[n])})` : n);

const pad = (n) => String(n).padStart(2, "0");

// codes turns a style into the mIRC control codes that start it.
export function codes(st) {
	if (!st) return "";
	let s = (st.b ? "\x02" : "") + (st.i ? "\x1d" : "") + (st.u ? "\x1f" : "") + (st.s ? "\x1e" : "") + (st.m ? "\x11" : "") + (st.r ? "\x16" : "");
	if (st.fg != null || st.bg != null) s += "\x03" + pad(st.fg ?? 99) + (st.bg != null ? "," + pad(st.bg) : "");
	return s;
}

// The codes right before the cursor, or around the selection once a style was
// picked for it: { st, a, b, end } with the style they make, where they start,
// where the text starts, and where the closing reset ends (selection only).
const RUN = /(?:[\x02\x1d\x1f\x1e\x11\x16]|\x03\d{1,2}(?:,\d{1,2})?)+$/;
const KEYS = { "\x02": "b", "\x1d": "i", "\x1f": "u", "\x1e": "s", "\x11": "m", "\x16": "r" };
function styleAt(el) {
	const { selectionStart: a, selectionEnd: b, value } = el;
	const sel = a !== b, ours = !sel || value[b] === "\x0f";
	const run = ours ? RUN.exec(value.slice(0, a))?.[0] || "" : "";
	const st = {};
	for (const [c, fg, bg] of run.matchAll(/\x03(\d{1,2})(?:,(\d{1,2}))?|[^\x03]/g)) {
		if (KEYS[c]) st[KEYS[c]] = !st[KEYS[c]];
		else {
			st.fg = +fg; // 99: back to no colour
			if (bg !== undefined) st.bg = +bg;
		}
	}
	return { st, sel, a: a - run.length, b: a, end: sel && run ? b + 1 : b, text: value.slice(a, b) };
}

// inEffect: the style at position `at`, from all the codes before it on its line.
function inEffect(text, at) {
	let st = {};
	const line = text.slice(text.lastIndexOf("\n", at - 1) + 1, at);
	for (const [c, fg, bg] of line.matchAll(/\x03(?:(\d{1,2})(?:,(\d{1,2}))?)?|[\x02\x0f\x1d\x1f\x1e\x11\x16]/g)) {
		if (KEYS[c]) st[KEYS[c]] = !st[KEYS[c]];
		else if (c === "\x0f") st = {};
		else if (fg === undefined) st.fg = st.bg = null;
		else {
			st.fg = +fg === 99 ? null : +fg;
			if (bg !== undefined) st.bg = +bg === 99 ? null : +bg;
		}
	}
	return st;
}

// withoutKept takes out of a message what the kept style now puts in front of
// each line: bold twice would turn it off. After a reset (\x0f) the line's own
// codes are needed.
function withoutKept(text, st) {
	const twice = Object.keys(KEYS).filter((c) => st[KEYS[c]]), col = codes({ fg: st.fg, bg: st.bg });
	return text.split("\n").map((line) => {
		const end = (line + "\x0f").indexOf("\x0f");
		let head = [...line.slice(0, end)].filter((c) => !twice.includes(c)).join("");
		const me = /^\/me /i.test(head) ? 4 : 0;
		if (col && head.startsWith(col, me)) head = head.slice(0, me) + head.slice(me + col.length);
		return head + line.slice(end);
	}).join("\n");
}

// setStyle puts the codes of st there instead. A selection stays selected, so
// more can be picked for it.
function setStyle(el, at, st) {
	const pre = codes(st), v = el.value;
	el.value = v.slice(0, at.a) + pre + at.text + (at.sel && pre ? "\x0f" : "") + v.slice(at.end);
	const from = at.a + pre.length;
	el.setSelectionRange(from, from + at.text.length);
	el.dispatchEvent(new Event("input"));
	el.focus();
}

// resetOnce: a selection loses its formatting; codes just typed with no text
// after them are taken back; a style that's in effect gets a \x0f; nothing to
// reset does nothing (a lone \x0f only shows up as ␏).
function resetOnce(el) {
	const at = styleAt(el);
	if (at.sel) return setStyle(el, { ...at, text: stripIRC(at.text) }, {});
	if (at.a !== at.b) return setStyle(el, at, {});
	const before = el.value.slice(0, at.b);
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

// inputStyle previews the kept style in the message box: attributes for the
// textarea (style.css; not while it's empty). A background only goes behind
// the text, which a textarea can't do: NickOverlay draws it, see inputBack.
export function inputStyle() {
	const st = settings.value.stickyFormat;
	if (empty(st)) return {};
	const fg = !inputBack() && st.fg != null && colour(st.fg);
	return { "data-sty": ["b", "i", "u", "s", "m"].filter((k) => st[k]).join(" ") + (fg ? " c" : ""), style: fg ? { "--sty-fg": fg } : undefined };
}

// inputBack: the kept text colour and background, if there's a background.
export function inputBack() {
	const st = settings.value.stickyFormat;
	if (empty(st)) return null;
	const fg = st.fg != null && colour(st.fg), bg = st.bg != null && colour(st.bg);
	if (st.r) return { fg: bg || "var(--bg)", bg: fg || "var(--fg)" };
	return bg ? { fg: fg || "var(--fg)", bg } : null;
}

export const stickyActive = () => !empty(settings.value.stickyFormat);

export function ColorPopup({ textarea, onClose }) {
	const box = useRef();
	const keep = !!settings.value.keepFormat;
	const [target, setTarget] = useState("fg");
	const [more, setMore] = useState(null); // null: open if a colour from there is in use
	const [, redraw] = useState(0);
	const [draft, setDraft] = useState(() => (keep && settings.value.stickyFormat) || {});
	useEffect(() => {
		// typing or clicking in the message box keeps it open
		const onDoc = (e) => { if (box.current && !box.current.contains(e.target) && e.target !== textarea && !e.target.closest?.(".color-btn")) onClose(); };
		const onEsc = (e) => { if (e.key === "Escape") { e.preventDefault(); onClose(); textarea?.focus(); } };
		document.addEventListener("mousedown", onDoc);
		document.addEventListener("keydown", onEsc);
		const moved = () => redraw((n) => n + 1); // the buttons show the style at the cursor
		document.addEventListener("selectionchange", moved);
		textarea?.addEventListener("input", moved);
		return () => {
			document.removeEventListener("mousedown", onDoc);
			document.removeEventListener("keydown", onEsc);
			document.removeEventListener("selectionchange", moved);
			textarea?.removeEventListener("input", moved);
		};
	}, []);

	const change = (patch) => {
		const at = !keep && styleAt(textarea);
		const next = { ...(keep ? draft : at.st), ...patch };
		// a background can't be sent without a text colour: the one in effect
		if (!keep && next.bg != null && next.fg == null) next.fg = inEffect(textarea.value, at.a).fg;
		if (keep) { setDraft(next); setSetting("stickyFormat", empty(next) ? null : next); }
		else setStyle(textarea, at, next);
	};
	// noColour: also in the middle of a coloured text
	const noColour = () => change({ [target]: !keep && inEffect(textarea.value, styleAt(textarea).a)[target] != null ? 99 : null });
	const toggleKeep = (on) => {
		setSetting("keepFormat", on);
		if (on && textarea) { // what was already picked is what's kept
			const at = styleAt(textarea), v = textarea.value;
			const st = inEffect(v, at.b);
			if (!empty(st)) {
				setDraft(st);
				setSetting("stickyFormat", st);
				const before = withoutKept(v.slice(0, at.b), st).length, all = withoutKept(v, st);
				textarea.value = all;
				textarea.setSelectionRange(before, before + at.text.length);
				textarea.dispatchEvent(new Event("input"));
			}
			textarea.focus();
		}
		if (!on) { setSetting("stickyFormat", null); setDraft({}); }
	};
	const reset = () => {
		if (keep && !empty(draft)) { setDraft({}); setSetting("stickyFormat", null); }
		else resetOnce(textarea);
	};
	const cur = keep ? draft : textarea ? styleAt(textarea).st : {};
	const chosen = target === "fg" ? cur.fg : cur.bg, open = more ?? (chosen >= 16 && chosen < 99);
	const none = target === "fg" ? t("No text colour") : t("No background");
	const swatch = (n) => {
		const label = target === "fg" ? t("Text colour {n}", { n: colourName(n) }) : t("Background colour {n}", { n: colourName(n) });
		return <button type="button" key={n} class={`swatch ${chosen === n ? "on" : ""}`} style={{ background: colour(n) }} title={label} aria-label={label} aria-pressed={chosen === n}
			onClick={() => change({ [target]: chosen === n ? null : n })} />;
	};
	return (
		<div class="color-popup" ref={box} role="dialog" aria-label={t("Colours and formatting")} onMouseDown={(e) => e.target.tagName !== "INPUT" && e.preventDefault()}>
			<button type="button" class="color-close" title={t("Close (Esc)")} aria-label={t("Close")} onClick={onClose}><Icon name="close" size={14} /></button>
			<div class="color-head">
				<div class="segmented small">
					<button type="button" class={target === "fg" ? "selected" : ""} onClick={() => setTarget("fg")}>{t("Text")}{colour(cur.fg ?? 99) && <span class="tab-dot" style={{ background: colour(cur.fg) }} />}</button>
					<button type="button" class={target === "bg" ? "selected" : ""} onClick={() => setTarget("bg")}>{t("Background")}{colour(cur.bg ?? 99) && <span class="tab-dot" style={{ background: colour(cur.bg) }} />}</button>
				</div>
				<div class="fmt-btns">
					<button type="button" class={cur.b ? "on" : ""} aria-pressed={!!cur.b} title={t("Bold (Ctrl+B)")} onClick={() => change({ b: !cur.b })}><b>B</b></button>
					<button type="button" class={cur.i ? "on" : ""} aria-pressed={!!cur.i} title={t("Italic (Ctrl+I)")} onClick={() => change({ i: !cur.i })}><i>I</i></button>
					<button type="button" class={cur.u ? "on" : ""} aria-pressed={!!cur.u} title={t("Underline (Ctrl+U)")} onClick={() => change({ u: !cur.u })}><u>U</u></button>
					<button type="button" class={cur.s ? "on" : ""} aria-pressed={!!cur.s} title={t("Strikethrough")} onClick={() => change({ s: !cur.s })}><s>S</s></button>
					<button type="button" class={cur.m ? "on" : ""} aria-pressed={!!cur.m} title={t("Monospace")} onClick={() => change({ m: !cur.m })}><span class="f-m">M</span></button>
					<button type="button" class={cur.r ? "on" : ""} aria-pressed={!!cur.r} title={t("Reverse colours")} onClick={() => change({ r: !cur.r })}><span class="fmt-rev">R</span></button>
				</div>
			</div>
			<div class="swatches">
				<button type="button" class={`swatch none ${chosen === 99 ? "on" : ""}`} title={none} aria-label={none} onClick={noColour} />
				{Array.from({ length: 16 }, (_, n) => swatch(n))}
			</div>
			{open && <div class="swatches more">{Array.from({ length: 83 }, (_, i) => swatch(i + 16))}</div>}
			<button type="button" class="color-more" aria-expanded={open} onClick={() => setMore(!open)}>{open ? t("Fewer colours") : t("More colours")}</button>
			<div class="color-foot">
				<label class="keep"><input type="checkbox" checked={keep} onChange={(e) => toggleKeep(e.target.checked)} /> {t("Keep for next messages")}</label>
				<button type="button" class="btn btn-small btn-plain" onClick={reset}>{t("Clear formatting")}</button>
			</div>
			{keep && !empty(cur) && <div class="color-sample">{formatIRC(codes(cur) + t("This is how your messages look"))}</div>}
		</div>
	);
}
