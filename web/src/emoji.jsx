// Emoji picker (emoji-picker-element, Apache-2.0) with an Emoticons tab,
// ported from the PTirc webchat. The picker code and its emoji data are
// served by LoungeChat itself (no CDN) and only fetched the first time the
// picker opens; the data is then cached in IndexedDB.
import { useEffect, useRef, useState } from "preact/hooks";
import dataUrl from "emoji-picker-element-data/en/emojibase/data.json?url";
import { t } from "./i18n.js";

export const emojiDataUrl = new URL(dataUrl, location.href).href;

// Plain-text emoticons, like GBoard's ":-)" key: everyone on IRC sees the same thing.
// N_("…") marks a key for scripts/i18n.mjs without translating it at load time; t() translates at display.
const N_ = (s) => s;
const EMOTICONS = [
	[N_("Happy"), ["(◕‿◕)", "(´▽`)", "ヽ(•‿•)ノ", "(＾▽＾)", "(ﾉ◕ヮ◕)ﾉ*:･ﾟ✧", "٩(◕‿◕)۶", "(￣▽￣)", "(≧◡≦)", "(^_^)", "(*^‿^*)", "\\(^o^)/", "(o^▽^o)", "(•̀ᴗ•́)و"]],
	[N_("Love"), ["(♥ω♥)", "(´∀`)♡", "(｡♥‿♥｡)", "♡(˘▽˘>ԅ( ˘⌣˘)", "(づ｡◕‿‿◕｡)づ", "(っ˘з(˘⌣˘ )", "(*˘︶˘*).｡.:*♡", "<3"]],
	[N_("Sad"), ["(╥﹏╥)", "(ಥ﹏ಥ)", "(._.)", "(T_T)", "(｡•́︿•̀｡)", "( ˘︹˘ )", "(;_;)", "(っ˘̩╭╮˘̩)っ"]],
	[N_("Angry"), ["(╬ Ò﹏Ó)", "(ಠ益ಠ)", "(ノಠ益ಠ)ノ", "ಠ_ಠ", "(¬_¬)", "(눈_눈)", ">:("]],
	[N_("Tables"), ["(╯°□°)╯︵ ┻━┻", "┬─┬ノ( º _ ºノ)", "┻━┻ ︵ヽ(`Д´)ﾉ︵ ┻━┻", "(ノ°Д°）ノ︵ ┻━┻", "┬─┬ ¯\\_(ツ)"]],
	[N_("Shrug & more"), ["¯\\_(ツ)_/¯", "( ͡° ͜ʖ ͡°)", "(•_•) ( •_•)>⌐■-■ (⌐■_■)", "(☞ﾟヮﾟ)☞", "☜(ﾟヮﾟ☜)", "(ง'̀-'́)ง", "(⊙_⊙)", "(°ロ°)", "¯\\(°_o)/¯", "( ˘ω˘ )zzZ"]],
	[N_("Animals"), ["ʕ•ᴥ•ʔ", "(=^･ω･^=)", "(=①ω①=)", "U・ᴥ・U", "(・⊝・)", "<コ:彡", "><(((('>", "🐟<"]],
	[N_("Classic"), [":)", ":D", ";)", ":P", ":(", ":'(", ":O", "XD", "^_^", "-_-", "o/", "\\o/", ":3", "</3"]],
];

const load = (k, d) => { try { return JSON.parse(localStorage.getItem(k)) ?? d; } catch { return d; } };
const keep = (e) => e.preventDefault(); // don't steal focus from the message box

function Emoticons({ onPick }) {
	const [recent, setRecent] = useState(() => load("lc.recentEmoticons", []).filter((x) => typeof x === "string"));
	const listRef = useRef();
	const groups = recent.length ? [[N_("Recent"), recent], ...EMOTICONS] : EMOTICONS;
	const pick = (text) => {
		const next = [text, ...recent.filter((x) => x !== text)].slice(0, 12);
		setRecent(next);
		localStorage.setItem("lc.recentEmoticons", JSON.stringify(next));
		onPick(text, true);
	};
	return (
		<div class="emoticons">
			<div class="emoticon-groups">
				{groups.map(([name]) => (
					<button key={name} type="button" onMouseDown={keep}
						onClick={() => listRef.current.querySelector(`[data-group="${name}"]`)?.scrollIntoView({ block: "start" })}>{t(name)}</button>
				))}
			</div>
			<div class="emoticon-list" ref={listRef}>
				{groups.map(([name, items]) => (
					<section key={name} data-group={name}>
						<h4>{t(name)}</h4>
						<div class="emoticon-grid">
							{items.map((text) => <button key={text} type="button" title={text} onMouseDown={keep} onClick={() => pick(text)}><span>{text}</span></button>)}
						</div>
					</section>
				))}
			</div>
		</div>
	);
}

export function EmojiPopup({ onPick, onClose, onFocusInput }) {
	const pane = useRef();
	const picker = useRef();
	const [tab, setTab] = useState(() => (localStorage.getItem("lc.emojiTab") === "emoticons" ? "emoticons" : "emoji"));
	const focusSearch = () => requestAnimationFrame(() => picker.current?.shadowRoot?.querySelector("input")?.focus());

	useEffect(() => {
		let alive = true;
		import("emoji-picker-element").then(() => {
			if (!alive || !pane.current) return;
			const el = document.createElement("emoji-picker");
			el.dataSource = emojiDataUrl;
			el.addEventListener("emoji-click", (e) => e.detail.unicode && onPick(e.detail.unicode));
			pane.current.appendChild(el);
			picker.current = el;
			if (tab === "emoji") focusSearch();
		});
		const onDoc = (e) => { if (!e.target.closest?.(".emoji-popup, .emoji-btn")) onClose(); };
		document.addEventListener("mousedown", onDoc);
		return () => { alive = false; picker.current?.remove(); document.removeEventListener("mousedown", onDoc); };
	}, []);

	const switchTab = (t) => {
		setTab(t);
		localStorage.setItem("lc.emojiTab", t);
		if (t === "emoji") focusSearch(); else onFocusInput?.();
	};
	return (
		<div class="emoji-popup" onKeyDown={(e) => { if (e.key === "Escape") { e.preventDefault(); onClose(); } }}>
			<div class="emoji-pane" ref={pane} hidden={tab !== "emoji"} />
			{tab === "emoticons" && <Emoticons onPick={onPick} />}
			<div class="emoji-tabs" role="tablist">
				<button type="button" role="tab" aria-selected={tab === "emoji"} class={tab === "emoji" ? "active" : ""} onMouseDown={keep} onClick={() => switchTab("emoji")} title={t("Emoji")}>😀</button>
				<button type="button" role="tab" aria-selected={tab === "emoticons"} class={tab === "emoticons" ? "active" : ""} onMouseDown={keep} onClick={() => switchTab("emoticons")} title={t("Emoticons")}>:-)</button>
			</div>
		</div>
	);
}
