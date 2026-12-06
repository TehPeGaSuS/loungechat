// Help window: commands, keyboard shortcuts, tips, version.

const REPO = "https://github.com/TehPeGaSuS/loungechat";
import { COMMANDS } from "./complete.jsx";
import { serverCfg } from "./upload.jsx";
import { brand } from "./brand.jsx";
import { Icon } from "./icons.jsx";

const mac = /Mac|iPhone|iPad/.test(navigator.platform);
const mod = mac ? "⌘" : "Ctrl";

const KEYS = [
	["Enter", "Send"],
	["Shift+Enter", "New line"],
	["Tab", "Complete a nick (or pick an autocomplete suggestion)"],
	["↑ / ↓", "Recall what you sent"],
	[`${mod}+K`, "Jump to a channel or query"],
	["Alt+↑ / ↓", "Previous / next channel or query in the list"],
	[`${mod}+F`, "Search this channel"],
	[`${mod}+Shift+F`, "Search everywhere"],
	[`${mod}+B / I / U`, "Bold / italic / underline"],
	["Esc", "Close a popup or panel"],
	["Shift+right-click", "The browser's own menu"],
];

const TIPS = [
	["/", "at the start of the input suggests commands; @ suggests nicks, # channels."],
	["Right-click", "a network, channel or nick for its menu (Pin to top, Mute, Ignore…)."],
	["@ button", "in the channel header: your highlights across all networks."],
	["Anything else", "starting with / goes to the server as is, so /ns, /cs and friends work."],
];

export function HelpWindow({ onClose }) {
	const v = serverCfg.value.version;
	return (
		<div class="window help-window">
			<div class="header">
				<button class="menu-btn" onClick={() => document.body.classList.toggle("menu-open")} aria-label="Toggle channel list"><Icon name="menu" size={18} /></button>
				<span class="title">Help</span>
				<button class="hdr-btn" title="Close" onClick={onClose}><Icon name="close" size={18} /></button>
			</div>
			<div class="container help">
				<p class="help-about">{brand().name === "LoungeChat"
					? <a href={REPO} target="_blank" rel="noopener"><strong>LoungeChat</strong></a>
					: <><strong>{brand().name}</strong>{" · "}<a href={REPO} target="_blank" rel="noopener">LoungeChat</a></>}
					{v && <> · <code>{v}</code></>}</p>
				<h2>Keyboard shortcuts</h2>
				<table class="help-table"><tbody>
					{KEYS.map(([k, d]) => <tr key={k}><td><kbd>{k}</kbd></td><td>{d}</td></tr>)}
				</tbody></table>
				<h2>Commands</h2>
				<table class="help-table"><tbody>
					{COMMANDS.map(([c, usage, d]) => <tr key={c}><td><code>/{c}{usage ? " " + usage : ""}</code></td><td>{d}</td></tr>)}
				</tbody></table>
				<h2>Tips</h2>
				<table class="help-table"><tbody>
					{TIPS.map(([k, d]) => <tr key={k}><td><b>{k}</b></td><td>{d}</td></tr>)}
				</tbody></table>
			</div>
		</div>
	);
}
