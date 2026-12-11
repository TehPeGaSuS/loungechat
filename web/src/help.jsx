// Help window: commands, keyboard shortcuts, tips, version.

const REPO = "https://github.com/TehPeGaSuS/loungechat";
import { COMMANDS } from "./complete.jsx";
import { slapOn } from "./slap.js";
import { serverCfg } from "./upload.jsx";
import { brand } from "./brand.jsx";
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

export function HelpWindow({ onClose }) {
	const v = serverCfg.value.version;
	return (
		<div class="window help-window">
			<div class="header">
				<button class="menu-btn" onClick={() => document.body.classList.toggle("menu-open")} aria-label={t("Toggle channel list")}><Icon name="menu" size={18} /></button>
				<span class="title">{t("Help")}</span>
				<button class="hdr-btn" title={t("Close")} onClick={onClose}><Icon name="close" size={18} /></button>
			</div>
			<div class="container help">
				<p class="help-about">{brand().name === "LoungeChat"
					? <a href={REPO} target="_blank" rel="noopener"><strong>LoungeChat</strong></a>
					: <><strong>{brand().name}</strong>{" · "}<a href={REPO} target="_blank" rel="noopener">LoungeChat</a></>}
					{v && <> · <code>{v}</code></>}</p>
				<h2>{t("Keyboard shortcuts")}</h2>
				<table class="help-table"><tbody>
					{KEYS().map(([k, d]) => <tr key={k}><td><kbd>{k}</kbd></td><td>{d}</td></tr>)}
				</tbody></table>
				<h2>{t("Commands")}</h2>
				<table class="help-table"><tbody>
					{COMMANDS.filter(([c]) => c !== "slap" || slapOn()).map(([c, usage, d]) => <tr key={c}><td><code>/{c}{usage ? " " + usage : ""}</code></td><td>{t(d)}</td></tr>)}
				</tbody></table>
				<h2>{t("Tips")}</h2>
				<table class="help-table"><tbody>
					{TIPS().map(([k, d]) => <tr key={k}><td><b>{k}</b></td><td>{d}</td></tr>)}
				</tbody></table>
			</div>
		</div>
	);
}
