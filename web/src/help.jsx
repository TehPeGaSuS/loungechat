// Help window: commands, keyboard shortcuts, tips, version, and a box to search them.
import { useEffect, useRef, useState } from "preact/hooks";

const REPO = "https://github.com/TehPeGaSuS/loungechat";
import { COMMANDS } from "./complete.jsx";
import { slapOn } from "./slap.js";
import { serverCfg } from "./upload.jsx";
import { brand } from "./brand.jsx";
import { MenuButton } from "./menubutton.jsx";
import { Icon } from "./icons.jsx";
import { t } from "./i18n.js";

const mac = /Mac|iPhone|iPad/.test(navigator.platform);
const mod = mac ? "⌘" : "Ctrl";

// functions: t() needs the catalog, which loads after the modules
const KEYS = () => [
	["Enter", t("Send")],
	["Shift+Enter", t("New line")],
	["Tab", t("Complete a nick (or pick an autocomplete suggestion)")],
	["↑ / ↓", t("Recall what you sent")],
	[`${mod}+K`, t("Jump to a channel or query")],
	["Alt+↑ / ↓", t("Previous / next channel or query in the list")],
	[`${mod}+F`, t("Search this channel")],
	[`${mod}+Shift+F`, t("Search everywhere")],
	[`${mod}+B / I / U`, t("Bold / italic / underline")],
	["Esc", t("Close a popup or panel")],
	[t("Shift+right-click"), t("The browser's own menu")],
];

const TIPS = () => [
	["/", t("at the start of the input suggests commands; @ suggests nicks, # channels.")],
	[t("Right-click"), t("a network, channel or nick for its menu (Pin to top, Mute, Ignore…).")],
	[t("@ button"), t("in the channel header: your highlights across all networks.")],
	[t("Anything else"), t("starting with / goes to the server as is, so /ns, /cs and friends work.")],
];

const GROUPS = () => [["messages", t("Messages")], ["channels", t("Channels")], ["moderation", t("Moderation")], ["people", t("People")], ["network", t("Network")], ["fun", t("Fun")]];

const plain = (s) => s.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase(); // "ligacao" finds "ligação"

// focusHelpSearch: Ctrl+F on this page. False when the box already has the
// focus: then the browser's own search opens.
export function focusHelpSearch() {
	const el = document.querySelector(".help-search input");
	if (!el || el === document.activeElement) return false;
	el.focus();
	el.select();
	return true;
}

export function HelpWindow({ onClose }) {
	const v = serverCfg.value.version;
	const [q, setQ] = useState("");
	const box = useRef(), page = useRef();
	// not on phones: the keyboard would cover half of the page
	useEffect(() => { if (!matchMedia("(pointer: coarse)").matches) box.current?.focus({ preventScroll: true }); }, []);
	const words = plain(q).split(/\s+/).filter(Boolean);
	const has = (...texts) => { const x = plain(texts.join(" ")); return words.every((w) => x.includes(w)); };
	const keys = KEYS().filter(([k, d]) => has(k, d)), tips = TIPS().filter(([k, d]) => has(k, d));
	const commands = COMMANDS.filter(([c]) => c !== "slap" || slapOn()).map(([c, usage, d, group]) => [c, usage, t(d), group]);
	const groups = GROUPS().map(([id, label]) => [label, commands.filter(([c, usage, d, g]) => g === id && has("/" + c, usage, d)).sort((a, b) => a[0].localeCompare(b[0]))]).filter(([, l]) => l.length);
	return (
		<div class="window help-window">
			<div class="header">
				<MenuButton />
				<span class="title">{t("Help")}</span>
				<button class="hdr-btn" title={t("Close")} onClick={onClose}><Icon name="close" size={18} /></button>
			</div>
			<div class="help-search">
				<Icon name="search" size={16} />
				<input ref={box} type="search" class="input" value={q} placeholder={t("Search commands and shortcuts…")} aria-label={t("Search commands and shortcuts…")} autocomplete="off" spellcheck={false}
					onInput={(e) => { setQ(e.currentTarget.value); page.current.scrollTop = 0; }} />
			</div>
			<div class="container help" ref={page}>
				{!words.length && <p class="help-about">{brand().name === "LoungeChat"
					? <a href={REPO} target="_blank" rel="noopener"><strong>LoungeChat</strong></a>
					: <><strong>{brand().name}</strong>{" · "}<a href={REPO} target="_blank" rel="noopener">LoungeChat</a></>}
					{v && <> · <code>{v}</code></>}</p>}
				{words.length > 0 && !keys.length && !tips.length && !groups.length && <p class="hint">{t("Nothing found.")}</p>}
				{keys.length > 0 && <><h2>{t("Keyboard shortcuts")}</h2>
				<table class="help-table"><tbody>
					{keys.map(([k, d]) => <tr key={k}><td><kbd>{k}</kbd></td><td>{d}</td></tr>)}
				</tbody></table></>}
				{groups.length > 0 && <h2>{t("Commands")}</h2>}
				{groups.map(([label, l]) => <div key={label}>
					<h3>{label}</h3>
					<table class="help-table"><tbody>
						{l.map(([c, usage, d]) => <tr key={c}><td><code>/{c}{usage ? " " + usage : ""}</code></td><td>{d}</td></tr>)}
					</tbody></table>
				</div>)}
				{tips.length > 0 && <><h2>{t("Tips")}</h2>
				<table class="help-table"><tbody>
					{tips.map(([k, d]) => <tr key={k}><td><b>{k}</b></td><td>{d}</td></tr>)}
				</tbody></table></>}
			</div>
		</div>
	);
}
