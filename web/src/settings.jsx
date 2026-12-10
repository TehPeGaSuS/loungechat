// User settings: TheLounge's set, stored locally and (with sync) on the server.
import { signal } from "@preact/signals";
import { useEffect, useState } from "preact/hooks";
import { send, state, guestMode } from "./state.js";
import { Users } from "./admin.jsx";
import { Plugins } from "./plugins.jsx";
import { Icon } from "./icons.jsx";
import { THEMES, applyTheme } from "./theme.jsx";
import { UploadSettings } from "./uploadhosts.jsx";
import { AvatarSettings } from "./avatars.jsx";
import { PushSettings } from "./pwa.jsx";
import { LANGUAGES, getLanguage, setLanguage, t, tn, tx } from "./i18n.js";

export const DEFAULTS = {
	syncSettings: true,
	// appearance
	theme: "auto",
	motd: true,
	showSeconds: false,
	timeSide: "left", // "left" | "right" (IRCCloud)
	use12hClock: false,
	statusMessages: "condensed", // shown | condensed | hidden
	showIgnored: false, // show ignored users' lines (greyed) instead of a "N ignored messages" marker
	media: true, // auto-expand image/video/audio previews
	links: true, // auto-expand page and text-file previews
	coloredNicks: true,
	avatars: true,
	layout: "compact", // "compact" | "extended" message layout
	chatFont: "default", // "default" | "mono": messages, user list and input
	fontSize: 14, // px: messages, user list and input
	avatarShape: "round", // "round" | "square"
	groupUsers: true, // user list grouped by rank, IRCCloud style
	markdownCode: true, // `inline` and ```blocks``` shown as code, IRCCloud style
	irccloudAvatars: false, // IRCCloud users' pictures, from their uid/sid ident
	keepFormat: false, // colour picker: keep the style for next messages
	stickyFormat: null, // {fg, bg, b, i, u, s} while keepFormat is on
	autocomplete: true,
	nickPostfix: ":",
	userStyles: "",
	// notifications
	desktopNotifications: false,
	notification: true, // sound
	soundVolume: 0.5, // 0.15 quiet, 0.5 normal, 0.9 loud
	sound: "beep", // beep | irccloud
	notifyAllMessages: false,
	shareTyping: true, // send and show IRCv3 typing status
	notificationTimeout: 10, // seconds; 0 = until dismissed
	highlights: "",
	highlightExceptions: "",
	// general
	autoAway: false,
	collapseThreads: false,
	whoisOutput: "popup",
	awayMessage: "",
	uploadProvider: "", // "" = built-in
	uploadExpiry: "",
	uploadOptions: {},
};
// keys the server acts on; always sent even when sync is off
const SERVER_KEYS = ["highlights", "highlightExceptions", "autoAway", "awayMessage", "uploadProvider", "uploadExpiry", "uploadOptions"];

const load = () => {
	try { return { ...DEFAULTS, ...JSON.parse(localStorage.getItem("lc.settings") || "{}") }; } catch { return { ...DEFAULTS }; }
};
export const settings = signal(load());
let serverBlob = {};

function applyLocal(s) {
	localStorage.setItem("lc.settings", JSON.stringify(s));
	localStorage.setItem("lc.theme", s.theme);
	applyTheme(s.theme);
	document.documentElement.dataset.font = s.chatFont === "mono" ? "mono" : "default";
	document.documentElement.style.setProperty("--fs", (Number(s.fontSize) || 14) + "px");
	document.documentElement.dataset.avatars = s.avatars === false ? "off" : "on";
	document.documentElement.dataset.avatarShape = s.avatarShape === "square" ? "square" : "round";
	document.documentElement.dataset.layout = s.layout === "extended" ? "extended" : "compact";
	document.documentElement.dataset.timeSide = s.timeSide === "right" ? "right" : "left";
	// time column fits the timestamp in the user's own font: "23:15", "23:15:42", "11:15:42 PM"
	document.documentElement.style.setProperty("--time-ch", String(5 + (s.showSeconds ? 3 : 0) + (s.use12hClock ? 3 : 0)));
	let el = document.getElementById("user-styles");
	if (!el) { el = document.createElement("style"); el.id = "user-styles"; document.head.appendChild(el); }
	el.textContent = s.userStyles || "";
}
applyLocal(settings.value);

// fromServer is called with the blob in init and on "settings" events.
export function fromServer(blob) {
	serverBlob = blob || {};
	const cur = settings.value;
	if (!cur.syncSettings) return;
	if (Object.keys(serverBlob).length === 0) { // first device: seed the server
		pushSettings(cur);
		return;
	}
	const next = { ...DEFAULTS, ...serverBlob, syncSettings: true };
	settings.value = next;
	applyLocal(next);
}

function pushSettings(s) {
	let blob;
	if (s.syncSettings) {
		blob = { ...s };
		delete blob.syncSettings;
	} else {
		blob = { ...serverBlob };
		for (const k of SERVER_KEYS) blob[k] = s[k];
	}
	serverBlob = blob;
	send({ type: "settings_set", settings: blob });
}

let pushTimer;
export function setSetting(key, value) {
	const next = { ...settings.value, [key]: value };
	settings.value = next;
	applyLocal(next);
	clearTimeout(pushTimer);
	pushTimer = setTimeout(() => pushSettings(settings.value), key === "userStyles" || key.startsWith("highlight") || key === "awayMessage" || key === "uploadOptions" ? 600 : 0);
}

// ---- helpers used by the message view ----
export function formatTime(ms) {
	const s = settings.value;
	return new Date(ms).toLocaleTimeString([], {
		hour: "2-digit", minute: "2-digit", second: s.showSeconds ? "2-digit" : undefined,
		hourCycle: s.use12hClock ? "h12" : "h23",
	});
}

let audioCtx;
export function playSound() {
	if (!settings.value.notification) return;
	const vol = Math.min(1, Math.max(0.05, Number(settings.value.soundVolume ?? 0.5)));
	if (settings.value.sound === "irccloud") {
		// IRCCloud's alert sound (irccloud-android res/raw/digit.mp3, Apache-2.0)
		const a = new Audio("/sounds/irccloud.mp3");
		a.volume = vol;
		a.play().catch(() => {});
		return;
	}
	try {
		audioCtx ??= new AudioContext();
		const o = audioCtx.createOscillator(), g = audioCtx.createGain();
		o.type = "sine";
		o.frequency.setValueAtTime(880, audioCtx.currentTime);
		o.frequency.setValueAtTime(1320, audioCtx.currentTime + 0.09);
		g.gain.setValueAtTime(0.0001, audioCtx.currentTime);
		g.gain.exponentialRampToValueAtTime(Math.min(1, Math.max(0.05, Number(settings.value.soundVolume ?? 0.5))), audioCtx.currentTime + 0.02);
		g.gain.exponentialRampToValueAtTime(0.0001, audioCtx.currentTime + 0.28);
		o.connect(g).connect(audioCtx.destination);
		o.start();
		o.stop(audioCtx.currentTime + 0.3);
	} catch { /* audio blocked */ }
}

// ---- Settings window ----
function Toggle({ k, label, desc }) {
	const v = settings.value[k];
	return (
		<label class="setting-toggle">
			<input type="checkbox" checked={v} onChange={(e) => setSetting(k, e.target.checked)} />
			<span><strong>{label}</strong>{desc && <small>{desc}</small>}</span>
		</label>
	);
}

function Text({ k, label, desc, placeholder, multiline, disabled }) {
	const v = settings.value[k];
	const props = { class: "input", value: v, placeholder, disabled, onInput: (e) => setSetting(k, e.target.value) };
	return (
		<label class={`setting-text ${disabled ? "disabled" : ""}`}>
			<strong>{label}</strong>
			{desc && <small>{desc}</small>}
			{multiline ? <textarea rows="6" spellcheck={false} {...props} /> : <input {...props} />}
		</label>
	);
}

function Appearance() {
	const s = settings.value;
	return (
		<>
			<h2>Theme</h2>
			<div class="theme-grid">
				{THEMES.map(([v, l]) => (
					<button key={v} class={`theme-swatch ${s.theme === v ? "selected" : ""}`} data-preview={v} onClick={() => setSetting("theme", v)}>
						<span class="sw" data-swatch={v} />{l}
					</button>
				))}
			</div>
			<h2>Message layout</h2>
			<div class="segmented">
				{[["compact", "Compact"], ["extended", "Extended"]].map(([v, l]) => (
					<button key={v} class={(s.layout || "compact") === v ? "selected" : ""} onClick={() => setSetting("layout", v)}>{l}</button>
				))}
			</div>
			<p class="setting-desc">Compact: time, nick and message on one line. Extended: avatar and name, then that person's messages underneath.</p>
			<h2>Timestamps</h2>
			<div class="segmented">
				{[["left", "Left"], ["right", "Right"]].map(([v, l]) => (
					<button key={v} class={(s.timeSide || "left") === v ? "selected" : ""} onClick={() => setSetting("timeSide", v)}>{l}</button>
				))}
			</div>
			<h2>Font</h2>
			<div class="segmented">
				{[["default", "Default"], ["mono", "Monospace"]].map(([v, l]) => (
					<button key={v} class={(s.chatFont || "default") === v ? "selected" : ""} onClick={() => setSetting("chatFont", v)}>{l}</button>
				))}
			</div>
			<h2>Font size</h2>
			<div class="segmented">
				{[12, 13, 14, 15, 16, 18, 20].map((v) => (
					<button key={v} class={(Number(s.fontSize) || 14) === v ? "selected" : ""} onClick={() => setSetting("fontSize", v)}>{v}</button>
				))}
			</div>
			<p class="setting-desc">Messages, user list and input, in pixels (14 is the default).</p>
			<h2>User list</h2>
			<Toggle k="collapseThreads" label="Collapse threads" desc="Replies are shown only in their thread; the original message shows how many replies it has and who wrote them." />
			<Toggle k="markdownCode" label="Show code formatting" desc="Text between `backticks` and ```triple backticks``` is shown as code, like IRCCloud. Only the display changes: the message is sent as typed." />
			<Toggle k="groupUsers" label="Group users by rank" desc="Owners, admins, ops, halfops, voiced and others under coloured headers, IRCCloud style" />
			<h2>Messages</h2>
			<Toggle k="motd" label="Show MOTD" desc="Display the server's Message of the Day when connecting" />
			<Toggle k="showSeconds" label="Show seconds in timestamp" desc="Show seconds alongside hours and minutes in message timestamps" />
			<Toggle k="avatars" label="Show avatars" desc="Pictures people set on networks that support them, in messages and the user list" />
			{s.avatars !== false && <Toggle k="irccloudAvatars" label="Show IRCCloud avatars" desc="IRCCloud users' own pictures, found from their uid/sid ident. Anyone can fake such an ident, so a picture may not be the person's on networks that don't kill fake IRCCloud idents" />}
			{s.avatars !== false && (
				<div class="setting-row">
					<span><strong>Avatar shape</strong></span>
					<div class="segmented">
						{[["round", "Round"], ["square", "Square"]].map(([v, l]) => (
							<button key={v} class={(s.avatarShape || "round") === v ? "selected" : ""} onClick={() => setSetting("avatarShape", v)}>{l}</button>
						))}
					</div>
				</div>
			)}
			<Toggle k="use12hClock" label="Use 12-hour timestamps" desc="Display timestamps in 12-hour format instead of 24-hour" />
			<h2>Link previews</h2>
			<Toggle k="media" label="Auto-expand media" desc="Automatically show inline previews for images, videos and audio" />
			<Toggle k="links" label="Auto-expand websites" desc="Automatically show previews for web pages and text files; otherwise a toggle is shown" />
			<h2>Status messages</h2>
			<p class="setting-desc">Joins, parts, quits, nick and mode changes, kicks.</p>
			<div class="segmented">
				{[["shown", "Show all"], ["condensed", "Condense"], ["hidden", "Hide"]].map(([v, l]) => (
					<button key={v} class={s.statusMessages === v ? "selected" : ""} onClick={() => setSetting("statusMessages", v)}>{l}</button>
				))}
			</div>
			<Toggle k="showIgnored" label="Show ignored messages" desc="Show lines from ignored users greyed out instead of hiding them behind a marker (handy for channel operators)" />
			<h2>Visual aids</h2>
			<Toggle k="coloredNicks" label="Enable colored nicknames" desc="Assign a unique color to each nickname in chat" />
			<Toggle k="autocomplete" label="Enable autocomplete" desc="Complete nicknames with Tab" />
			<Text k="nickPostfix" label="Nick autocomplete postfix" desc="Added after a nickname completed at the start of a line (a space follows)" placeholder=":" />
			<h2>Custom stylesheet</h2>
			<Text k="userStyles" label="CSS" desc="Override any style with your own CSS" multiline placeholder={"/* e.g. */\n.line .text { font-size: 15px; }"} />
		</>
	);
}

function Notifications() {
	const [perm, setPerm] = useState("Notification" in window ? Notification.permission : "unsupported");
	const enable = async (on) => {
		if (on && perm !== "granted" && "Notification" in window) {
			const p = await Notification.requestPermission();
			setPerm(p);
			if (p !== "granted") return;
		}
		setSetting("desktopNotifications", on);
	};
	return (
		<>
			<h2>Browser notifications</h2>
			<label class="setting-toggle">
				<input type="checkbox" checked={settings.value.desktopNotifications && perm === "granted"} disabled={perm === "unsupported" || perm === "denied"}
					onChange={(e) => enable(e.target.checked)} />
				<span><strong>Enable browser notifications</strong>
					<small>{perm === "denied" ? "Notifications are blocked in this browser's site settings." : perm === "unsupported" ? "This browser does not support notifications." : "Notify on highlights and private messages in channels and queries you are not looking at"}</small></span>
			</label>
			<h2>Close notifications after</h2>
			<div class="segmented">
				{[[5, "5 s"], [10, "10 s"], [30, "30 s"], [60, "1 min"], [0, "Never"]].map(([v, l]) => (
					<button key={v} class={Number(settings.value.notificationTimeout ?? 10) === v ? "selected" : ""} onClick={() => setSetting("notificationTimeout", v)}>{l}</button>
				))}
			</div>
			<p class="setting-desc">Browser notifications disappear on their own after this time. Never: they stay until you dismiss them.</p>
			{!guestMode && <PushSettings />}
			<Toggle k="notification" label="Enable notification sound" />
			<div class="setting-row segmented">
				{[["beep", "LoungeChat"], ["irccloud", "IRCCloud"]].map(([v, l]) => (
					<button key={v} class={(settings.value.sound || "beep") === v ? "selected" : ""} onClick={() => setSetting("sound", v)}>{l}</button>
				))}
			</div>
			<div class="setting-row segmented">
				{[[0.15, "Quiet"], [0.5, "Normal"], [0.9, "Loud"]].map(([v, l]) => (
					<button key={v} class={Number(settings.value.soundVolume ?? 0.5) === v ? "selected" : ""} onClick={() => setSetting("soundVolume", v)}>{l}</button>
				))}
			</div>
			<div class="setting-row"><button class="btn btn-small btn-plain" onClick={() => { const o = settings.value.notification; settings.value = { ...settings.value, notification: true }; playSound(); settings.value = { ...settings.value, notification: o }; }}>Play sound</button></div>
			<Toggle k="notifyAllMessages" label="Enable notification for all messages" desc="Not only highlights and private messages" />
			<h2>Highlights</h2>
			<Text k="highlights" label="Custom highlights" desc="Comma-separated words that highlight you, in addition to your nick" placeholder="word, another phrase" />
			<Text k="highlightExceptions" label="Highlight exceptions" desc="Comma-separated words that prevent a message from highlighting you" placeholder="word, another phrase" />
		</>
	);
}

function General() {
	if (guestMode) return (
		<>
			<h2>Language</h2>
			<select class="input" value={getLanguage()} onChange={(e) => setLanguage(e.target.value)}>
				{LANGUAGES.map((l) => <option key={l.code} value={l.code}>{l.label}</option>)}
			</select>
			<p class="hint">For this device. The page reloads to apply it. Messages from IRC servers are never translated.</p>
			<h2>Typing</h2>
			<Toggle k="shareTyping" label="Share typing status" desc="Let others see when you're typing, and see when they are. Off: nothing is sent or shown." />
		</>
	);
	return (
		<>
			<h2>Language</h2>
			<select class="input" value={getLanguage()} onChange={(e) => setLanguage(e.target.value)}>
				{LANGUAGES.map((l) => <option key={l.code} value={l.code}>{l.label}</option>)}
			</select>
			<p class="hint">For this device. The page reloads to apply it. Messages from IRC servers are never translated.</p>
			<h2>Settings sync</h2>
			<label class="setting-toggle">
				<input type="checkbox" checked={settings.value.syncSettings} onChange={(e) => {
					const on = e.target.checked;
					const next = { ...settings.value, syncSettings: on };
					settings.value = next;
					applyLocal(next);
					if (on) pushSettings(next);
				}} />
				<span><strong>Synchronize settings with other clients</strong><small>Keep your preferences in sync with other browsers and devices. Highlight words and auto-away always apply on the server.</small></span>
			</label>
			<h2>WHOIS replies</h2>
			<div class="segmented">
				{[["popup", "Popup"], ["query", "Query"], ["server", "Popup + server buffer"]].map(([v, l]) => (
					<button key={v} class={(settings.value.whoisOutput || "popup") === v ? "selected" : ""} onClick={() => setSetting("whoisOutput", v)}>{l}</button>
				))}
			</div>
			<p class="setting-desc">Popup: a window with the details (the lines also go to the server buffer). Query: the lines go to a query with that person. Server buffer: lines only, like WeeChat.</p>
			<h2>Typing</h2>
			<Toggle k="shareTyping" label="Share typing status" desc="Let others see when you're typing, and see when they are. Off: nothing is sent or shown." />
			<h2>Away</h2>
			<Toggle k="autoAway" label="Set me away when I'm not connected" desc="Marks you away on every network while no browser or IRC client is attached, and back when one connects." />
			<Text k="awayMessage" label="Away message" desc="Used while you're away (empty = “Away”)" placeholder="Away" disabled={!settings.value.autoAway} />
			<UploadSettings />
		</>
	);
}

const ago = (ms) => {
	const s = Math.round((Date.now() - ms) / 1000);
	if (s < 60) return "just now";
	if (s < 3600) return `${Math.round(s / 60)} min ago`;
	if (s < 86400) return `${Math.round(s / 3600)} h ago`;
	return new Date(ms).toLocaleDateString();
};
const browser = (ua) => {
	const b = /Firefox\/[\d]+|Edg\/[\d]+|OPR\/[\d]+|Chrome\/[\d]+|Version\/[\d]+.*Safari|node/i.exec(ua)?.[0]?.replace(/\/.*Safari/, " Safari") || "Unknown browser";
	const os = /Windows|Android|iPhone|iPad|Mac OS X|Linux|CrOS/.exec(ua)?.[0]?.replace("Mac OS X", "macOS") || "";
	return os ? `${b} on ${os}` : b;
};

export const sessions = signal(null);
export const accountMsg = signal(null); // {ok|error: text}

function Account() {
	useEffect(() => { send({ type: "sessions" }); }, []);
	const submit = (e) => {
		e.preventDefault();
		const f = new FormData(e.target);
		if (f.get("new") !== f.get("verify")) { accountMsg.value = { error: "The new passwords do not match." }; return; }
		accountMsg.value = null;
		send({ type: "password", old: f.get("old"), new: f.get("new") });
		e.target.reset();
	};
	const list = sessions.value || [];
	return (
		<>
			<AvatarSettings />
			<h2>Change password</h2>
			<form class="password-form" onSubmit={submit}>
				<input class="input" name="old" type="password" placeholder="Enter current password" autocomplete="current-password" required />
				<input class="input" name="new" type="password" placeholder="Enter desired new password" autocomplete="new-password" minLength="8" required />
				<input class="input" name="verify" type="password" placeholder="Repeat new password" autocomplete="new-password" minLength="8" required />
				{accountMsg.value && <p class={accountMsg.value.error ? "err" : "ok"}>{accountMsg.value.error || accountMsg.value.ok}</p>}
				<div><button class="btn">Change password</button></div>
			</form>
			<h2>Sessions</h2>
			{list.map((x) => (
				<div key={x.id} class="session">
					<div><strong>{browser(x.userAgent)}</strong>{x.current && <span class="pill">This session</span>}
						<small>{x.ip || "unknown IP"} · last active {ago(x.lastSeen)} · signed in {new Date(x.createdAt).toLocaleDateString()}</small></div>
					{!x.current && <button class="btn btn-small btn-plain" onClick={() => send({ type: "session_revoke", session: x.id })}>Sign out</button>}
				</div>
			))}
			{list.filter((x) => !x.current).length > 1 && (
				<button class="btn btn-small btn-plain" onClick={() => send({ type: "session_revoke", session: "others" })}>Sign out all other sessions</button>
			)}
		</>
	);
}

const TABS = [["appearance", "Appearance", Appearance], ["general", "General", General], ["notifications", "Notifications", Notifications], ["account", "Account", Account], ["plugins", "Plugins", Plugins]];

export function SettingsWindow({ onClose }) {
	const [tab, setTab] = useState(localStorage.getItem("lc.settingsTab") || "appearance");
	const tabs = guestMode ? TABS.slice(0, 3) : state.admin ? [...TABS, ["users", "Users", Users]] : TABS;
	const Cur = (tabs.find((t) => t[0] === tab) || tabs[0])[2];
	return (
		<div class="window settings-window">
			<div class="header">
				<button class="menu-btn" onClick={() => document.body.classList.toggle("menu-open")} aria-label="Toggle channel list"><Icon name="menu" size={18} /></button>
				<span class="title">Settings</span>
				<span class="topic" />
				<button class="hdr-btn" title="Close settings" onClick={onClose}><Icon name="close" size={18} /></button>
			</div>
			<div class="settings-body">
				<nav class="settings-tabs">
					{tabs.map(([id, label]) => (
						<button key={id} class={tab === id ? "active" : ""} onClick={() => { setTab(id); localStorage.setItem("lc.settingsTab", id); }}>{label}</button>
					))}
				</nav>
				<div class="settings-content"><Cur /></div>
			</div>
		</div>
	);
}
