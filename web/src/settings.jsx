// User settings: TheLounge's set, stored locally and (with sync) on the server.
import { signal } from "@preact/signals";
import { useEffect, useState } from "preact/hooks";
import { PurgeSettings } from "./purge.jsx";
import { ExportSettings } from "./export.jsx";
import { send, state, guestMode, deleteAccount } from "./state.js";
import { confirmDialog, ui } from "./contextmenu.jsx";
import { Users } from "./admin.jsx";
import { Plugins } from "./plugins.jsx";
import { MenuButton } from "./menubutton.jsx";
import { Icon } from "./icons.jsx";
import { PasswordInput } from "./password.jsx";
import { THEMES, applyTheme, defaultTheme, defaultLayout } from "./theme.jsx";
import { UploadSettings } from "./uploadhosts.jsx";
import { serverCfg } from "./upload.jsx";
import { AvatarSettings } from "./avatars.jsx";
import { PushSettings } from "./pwa.jsx";
import { LANGUAGES, getLanguage, setLanguage, t, tn, tx, fmtDate } from "./i18n.js";
import { ago } from "./ago.js";
import { Requests, requests } from "./requests.jsx";

export const DEFAULTS = {
	syncSettings: true,
	// appearance
	theme: "", // "" = the server's default
	motd: true,
	showSeconds: false,
	timeSide: "left", // Compact layout: "left" | "right"; Extended is always right (IRCCloud)
	use12hClock: false,
	statusMessages: "condensed", // shown | condensed | hidden
	unreadCounts: "all", // all | unmuted | dots | none: unread numbers in the sidebar (highlights always count)
	showIgnored: false, // show ignored users' lines (greyed) instead of a "N ignored messages" marker
	media: true, // auto-expand image/video/audio previews
	links: true, // auto-expand page and text-file previews
	coloredNicks: true,
	radio: true, // the player, when the server has one
	avatars: true,
	layout: "", // "compact" | "extended" message layout; "" = the server's default
	nickPosition: "column", // Compact layout: "column" | "inline" (IRCCloud style: text follows the nick)
	nickWidth: 16, // Compact layout: nick column, in characters
	lineSpacing: "normal", // Compact layout: "normal" | "relaxed"
	realnames: true, // Extended layout: real name beside the nick, IRCCloud style
	funText: true, // "comic sans" in Comic Sans
	chatFont: "default", // "default" | "mono": messages, user list and input
	fontSize: 14, // px of a message (--fs); --fk scales all other text with it
	avatarShape: "round", // "round" | "square"
	groupUsers: true, // user list grouped by rank, IRCCloud style
	markdownCode: true, // `inline` and ```blocks``` shown as code, IRCCloud style
	cloudAvatars: true, // IRCCloud users' pictures, from their uid/sid ident (irccloudAvatars, off by default, is stored from before 0.2.5)
	keepFormat: false, // colour picker: keep the style for next messages
	stickyFormat: null, // {fg, bg, b, i, u, s, m, r} while keepFormat is on
	autocomplete: true,
	suggestNicks: matchMedia("(hover: none) and (pointer: coarse)").matches, // nicks as you type, without @: phones and tablets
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
	highlightIgnoreNicks: "", // nicks or masks that never highlight in channels
	// general
	autoAway: false,
	collapseThreads: false,
	whoisOutput: "popup",
	awayMessage: "",
	partMessage: "",
	quitMessage: "",
	uploadProvider: "", // "" = built-in
	uploadExpiry: "",
	uploadOptions: {},
};
// keys the server acts on; always sent even when sync is off
const SERVER_KEYS = ["highlights", "highlightExceptions", "highlightIgnoreNicks", "autoAway", "awayMessage", "partMessage", "quitMessage", "uploadProvider", "uploadExpiry", "uploadOptions"];
// keys each device has for itself, even when sync is on
const DEVICE_KEYS = ["desktopNotifications", "notificationTimeout", "notification", "soundVolume", "suggestNicks"];

const load = () => {
	try { return { ...DEFAULTS, ...JSON.parse(localStorage.getItem("lc.settings") || "{}") }; } catch { return { ...DEFAULTS }; }
};
export const settings = signal(load());
let serverBlob = {};

// messageLayout: the picked one, or the server's default.
export const messageLayout = (s = settings.value) => s.layout || defaultLayout.value;

function applyLayout(s) {
	const layout = messageLayout(s) === "extended" ? "extended" : "compact", root = document.documentElement;
	root.dataset.layout = layout;
	root.dataset.timeSide = layout === "extended" || s.timeSide === "right" ? "right" : "left";
}
defaultLayout.subscribe(() => applyLayout(settings.value));

function applyLocal(s) {
	localStorage.setItem("lc.settings", JSON.stringify(s));
	localStorage.setItem("lc.theme", s.theme);
	applyTheme(s.theme);
	document.documentElement.dataset.font = s.chatFont === "mono" ? "mono" : "default";
	document.documentElement.style.setProperty("--fs", (Number(s.fontSize) || 14) + "px");
	document.documentElement.style.setProperty("--fk", String((Number(s.fontSize) || 14) / 14)); // style.css: calc(13px * var(--fk, 1))
	document.documentElement.dataset.avatars = s.avatars === false ? "off" : "on";
	document.documentElement.dataset.avatarShape = s.avatarShape === "square" ? "square" : "round";
	applyLayout(s);
	document.documentElement.style.setProperty("--nick-ch", String(Number(s.nickWidth) || 16));
	document.documentElement.dataset.nicks = s.nickPosition === "inline" ? "inline" : "column";
	document.documentElement.dataset.spacing = s.lineSpacing === "relaxed" ? "relaxed" : "normal";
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
	for (const k of DEVICE_KEYS) next[k] = cur[k];
	settings.value = next;
	applyLocal(next);
}

function pushSettings(s) {
	let blob;
	if (s.syncSettings) {
		blob = { ...s };
		delete blob.syncSettings;
		// what's stored from before stays: a page still open on an older
		// version takes these from the server, and would lose them
		for (const k of DEVICE_KEYS) if (k in serverBlob) blob[k] = serverBlob[k]; else delete blob[k];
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
	if (DEVICE_KEYS.includes(key)) return;
	clearTimeout(pushTimer);
	pushTimer = setTimeout(() => pushSettings(settings.value), key === "userStyles" || key.startsWith("highlight") || key === "awayMessage" || key === "partMessage" || key === "quitMessage" || key === "uploadOptions" ? 600 : 0);
}

// ---- helpers used by the message view ----
export function formatTime(ms) {
	const s = settings.value;
	return new Date(ms).toLocaleTimeString(getLanguage(), {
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
			<h2>{t("Theme")}</h2>
			<div class="theme-grid">
				{THEMES.map(([v, l]) => (
					<button key={v} class={`theme-swatch ${(s.theme || defaultTheme.value) === v ? "selected" : ""}`} data-preview={v} onClick={() => setSetting("theme", v)}>
						<span class="sw" data-swatch={v} />{l}
					</button>
				))}
			</div>
			<h2>{t("Message layout")}</h2>
			<div class="segmented">
				{[["compact", t("Compact")], ["extended", t("Extended")]].map(([v, l]) => (
					<button key={v} class={messageLayout(s) === v ? "selected" : ""} onClick={() => setSetting("layout", v)}>{l}</button>
				))}
			</div>
			<p class="setting-desc">{t("Compact: time, nick and message on one line. Extended: avatar and name, then that person's messages underneath.")}</p>
			{messageLayout(s) === "extended" && <Toggle k="realnames" label={t("Show real names")} desc={t("Beside the nick, when the network has told LoungeChat that person's real name.")} />}
			{messageLayout(s) !== "extended" && <>
				<h2>{t("Nick position")}</h2>
				<div class="segmented" data-setting="nickPosition">
					{[["column", t("Column")], ["inline", t("Inline")]].map(([v, l]) => (
						<button key={v} class={(s.nickPosition || "column") === v ? "selected" : ""} onClick={() => setSetting("nickPosition", v)}>{l}</button>
					))}
				</div>
				{s.nickPosition !== "inline" && <>
				<h2>{t("Nick width")}</h2>
				<div class="segmented" data-setting="nickWidth">
					{[10, 16, 20, 30].map((v) => (
						<button key={v} title={t("{n} characters", { n: v })} class={(Number(s.nickWidth) || 16) === v ? "selected" : ""} onClick={() => setSetting("nickWidth", v)}>{v}</button>
					))}
				</div>
				<p class="setting-desc">{t("Longer nicks are cut off with \"…\".")}</p>
				</>}
				<h2>{t("Line spacing")}</h2>
				<div class="segmented" data-setting="lineSpacing">
					{[["normal", t("Normal")], ["relaxed", t("Relaxed")]].map(([v, l]) => (
						<button key={v} class={(s.lineSpacing || "normal") === v ? "selected" : ""} onClick={() => setSetting("lineSpacing", v)}>{l}</button>
					))}
				</div>
				<h2>{t("Timestamps")}</h2>
				<div class="segmented" data-setting="timeSide">
					{[["left", t("Left")], ["right", t("Right")]].map(([v, l]) => (
						<button key={v} class={(s.timeSide || "left") === v ? "selected" : ""} onClick={() => setSetting("timeSide", v)}>{l}</button>
					))}
				</div>
			</>}
			<h2>{t("Font")}</h2>
			<div class="segmented">
				{[["default", t("Default")], ["mono", t("Monospace")]].map(([v, l]) => (
					<button key={v} class={(s.chatFont || "default") === v ? "selected" : ""} onClick={() => setSetting("chatFont", v)}>{l}</button>
				))}
			</div>
			<h2>{t("Font size")}</h2>
			<div class="segmented">
				{[12, 13, 14, 15, 16, 18, 20].map((v) => (
					<button key={v} class={(Number(s.fontSize) || 14) === v ? "selected" : ""} onClick={() => setSetting("fontSize", v)}>{v}</button>
				))}
			</div>
			<p class="setting-desc">{t("Changes all text: messages have this size in pixels, everything else in proportion (14 is the default).")}</p>
			<h2>{t("User list")}</h2>
			<Toggle k="collapseThreads" label={t("Collapse threads")} desc={t("Replies are shown only in their thread; the original message shows how many replies it has and who wrote them.")} />
			<Toggle k="funText" label={t("Fun text effects")} desc={t("Small jokes, like “comic sans” shown in Comic Sans.")} />
			<Toggle k="markdownCode" label={t("Show code formatting")} desc={t("Text between `backticks` and ```triple backticks``` is shown as code, like IRCCloud. Only the display changes: the message is sent as typed.")} />
			<Toggle k="groupUsers" label={t("Group users by rank")} desc={t("Owners, admins, ops, halfops, voiced and others under coloured headers, IRCCloud style")} />
			{serverCfg.value.radio && <Toggle k="radio" label={t("Show the radio player")} desc={t("At the top of the channel list. Turning it off stops the music.")} />}
			<h2>{t("Messages")}</h2>
			<Toggle k="motd" label={t("Show MOTD")} desc={t("Display the server's Message of the Day when connecting")} />
			<Toggle k="showSeconds" label={t("Show seconds in timestamp")} desc={t("Show seconds alongside hours and minutes in message timestamps")} />
			<Toggle k="avatars" label={t("Show avatars")} desc={t("Pictures people set on networks that support them, in messages and the user list")} />
			{s.avatars !== false && <Toggle k="cloudAvatars" label={t("Show IRCCloud avatars")} desc={t("IRCCloud users' own pictures, found from their uid/sid ident. Anyone can fake such an ident, so a picture may not be the person's on networks that don't kill fake IRCCloud idents")} />}
			{s.avatars !== false && (
				<div class="setting-row">
					<span><strong>{t("Avatar shape")}</strong></span>
					<div class="segmented">
						{[["round", t("Round")], ["square", t("Square")]].map(([v, l]) => (
							<button key={v} class={(s.avatarShape || "round") === v ? "selected" : ""} onClick={() => setSetting("avatarShape", v)}>{l}</button>
						))}
					</div>
				</div>
			)}
			<Toggle k="use12hClock" label={t("Use 12-hour timestamps")} desc={t("Display timestamps in 12-hour format instead of 24-hour")} />
			<h2>{t("Link previews")}</h2>
			<Toggle k="media" label={t("Auto-expand media")} desc={t("Automatically show inline previews for images, videos and audio")} />
			<Toggle k="links" label={t("Auto-expand websites")} desc={t("Automatically show previews for web pages and text files; otherwise a toggle is shown")} />
			<h2>{t("Status messages")}</h2>
			<p class="setting-desc">{t("Joins, parts, quits, kicks, nick changes, ops and voices. Other mode changes are always shown.")}</p>
			<div class="segmented">
				{[["shown", t("Show all")], ["condensed", t("Condense")], ["hidden", t("Hide")]].map(([v, l]) => (
					<button key={v} class={s.statusMessages === v ? "selected" : ""} onClick={() => setSetting("statusMessages", v)}>{l}</button>
				))}
			</div>
			<Toggle k="showIgnored" label={t("Show ignored messages")} desc={t("Show lines from ignored users greyed out instead of hiding them behind a marker (handy for channel operators)")} />
			<h2>{t("Unread counts")}</h2>
			<p class="setting-desc">{t("Numbers beside channels in the sidebar. Mentions are always counted; without a number, unread channels are still shown in bold.")}</p>
			<div class="segmented">
				{[["all", t("Show all")], ["unmuted", t("Not for muted")], ["dots", t("Dots")], ["none", t("Hide")]].map(([v, l]) => (
					<button key={v} class={(s.unreadCounts || "all") === v ? "selected" : ""} onClick={() => setSetting("unreadCounts", v)}>{l}</button>
				))}
			</div>
			<h2>{t("Visual aids")}</h2>
			<Toggle k="coloredNicks" label={t("Enable colored nicknames")} desc={t("Assign a unique color to each nickname in chat")} />
			<Toggle k="autocomplete" label={t("Enable autocomplete")} desc={t("Complete nicknames with Tab")} />
			{s.autocomplete && <Toggle k="suggestNicks" label={t("Suggest nicknames as you type")} desc={t("Show matching nicknames from the second letter of a word, without typing @ (only on this device)")} />}
			<Text k="nickPostfix" label={t("Nick autocomplete postfix")} desc={t("Added after a nickname completed at the start of a line (a space follows)")} placeholder=":" />
			<h2>{t("Custom stylesheet")}</h2>
			<Text k="userStyles" label={t("CSS")} desc={t("Override any style with your own CSS")} multiline placeholder={"/* e.g. */\n.line .text { font-size: 15px; }"} />
		</>
	);
}

function Notifications() {
	const [perm, setPerm] = useState(!window.isSecureContext ? "insecure" : "Notification" in window ? Notification.permission : "unsupported");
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
			<p class="setting-desc">{t("Browser notifications, push, and the sound's switch and volume are set separately on each device.")}</p>
			<h2>{t("Browser notifications")}</h2>
			<label class="setting-toggle">
				<input type="checkbox" checked={settings.value.desktopNotifications && perm === "granted"} disabled={perm === "unsupported" || perm === "denied" || perm === "insecure"}
					onChange={(e) => enable(e.target.checked)} />
				<span><strong>{t("Enable browser notifications")}</strong>
					<small>{perm === "insecure" ? t("Notifications, push and installing as an app need HTTPS. This page is served over plain HTTP.") : perm === "denied" ? t("Notifications are blocked in this browser's site settings.") : perm === "unsupported" ? t("This browser does not support notifications.") : t("Shown while LoungeChat is open, for highlights and private messages in conversations you're not looking at.")}</small></span>
			</label>
			<h2>{t("Close notifications after")}</h2>
			<div class="segmented">
				{[[5, t("{n} s", { n: 5 })], [10, t("{n} s", { n: 10 })], [30, t("{n} s", { n: 30 })], [60, t("{n} min", { n: 1 })], [0, t("Never")]].map(([v, l]) => (
					<button key={v} class={Number(settings.value.notificationTimeout ?? 10) === v ? "selected" : ""} onClick={() => setSetting("notificationTimeout", v)}>{l}</button>
				))}
			</div>
			<p class="setting-desc">{t("Browser notifications disappear on their own after this time. Never: they stay until you dismiss them.")}</p>
			{!guestMode && <><h2>{t("Push notifications")}</h2><PushSettings /></>}
			<h2>{t("Sound")}</h2>
			<Toggle k="notification" label={t("Enable notification sound")} />
			<div class="setting-row segmented">
				{[["beep", "LoungeChat"], ["irccloud", "IRCCloud"]].map(([v, l]) => (
					<button key={v} class={(settings.value.sound || "beep") === v ? "selected" : ""} onClick={() => setSetting("sound", v)}>{l}</button>
				))}
			</div>
			<div class="setting-row segmented">
				{[[0.15, t("Quiet")], [0.5, t("Normal")], [0.9, t("Loud")]].map(([v, l]) => (
					<button key={v} class={Number(settings.value.soundVolume ?? 0.5) === v ? "selected" : ""} onClick={() => setSetting("soundVolume", v)}>{l}</button>
				))}
			</div>
			<div class="setting-row"><button class="btn btn-small btn-plain" onClick={() => { const o = settings.value.notification; settings.value = { ...settings.value, notification: true }; playSound(); settings.value = { ...settings.value, notification: o }; }}>{t("Play sound")}</button></div>
			<Toggle k="notifyAllMessages" label={t("Enable notification for all messages")} desc={t("Not only highlights and private messages")} />
			<h2>{t("Highlights")}</h2>
			<Text k="highlights" label={t("Custom highlights")} desc={t("Comma-separated words that highlight you, in addition to your nick")} placeholder={t("word, another phrase")} />
			<Text k="highlightExceptions" label={t("Highlight exceptions")} desc={t("Comma-separated words that prevent a message from highlighting you")} placeholder={t("word, another phrase")} />
			<Text k="highlightIgnoreNicks" label={t("Never highlight from")} desc={t("Nicks or masks whose channel messages never highlight you, such as bots. * matches anything. Private messages still notify. You can also add someone from their nick menu.")} placeholder="Duckie, *bot, *!*@bots.example.org" />
		</>
	);
}

function General() {
	if (guestMode) return (
		<>
			<h2>{t("Language")}</h2>
			<select class="input" value={getLanguage()} onChange={(e) => setLanguage(e.target.value)}>
				{LANGUAGES.map((l) => <option key={l.code} value={l.code}>{l.label}</option>)}
			</select>
			<p class="hint">{t("For this device. The page reloads to apply it. Messages from IRC servers are never translated.")}</p>
			<h2>{t("Typing")}</h2>
			<Toggle k="shareTyping" label={t("Share typing status")} desc={t("Let others see when you're typing, and see when they are. Off: nothing is sent or shown.")} />
		</>
	);
	return (
		<>
			<h2>{t("Language")}</h2>
			<select class="input" value={getLanguage()} onChange={(e) => setLanguage(e.target.value)}>
				{LANGUAGES.map((l) => <option key={l.code} value={l.code}>{l.label}</option>)}
			</select>
			<p class="hint">{t("For this device. The page reloads to apply it. Messages from IRC servers are never translated.")}</p>
			<h2>{t("Settings sync")}</h2>
			<label class="setting-toggle">
				<input type="checkbox" checked={settings.value.syncSettings} onChange={(e) => {
					const on = e.target.checked;
					const next = { ...settings.value, syncSettings: on };
					settings.value = next;
					applyLocal(next);
					if (on) pushSettings(next);
				}} />
				<span><strong>{t("Synchronize settings with other clients")}</strong><small>{t("Keep your preferences in sync with other browsers and devices. Highlight words and auto-away always apply on the server.")}</small></span>
			</label>
			<h2>{t("WHOIS replies")}</h2>
			<div class="segmented">
				{[["popup", t("Popup")], ["query", t("Query")], ["server", t("Popup + server buffer")]].map(([v, l]) => (
					<button key={v} class={(settings.value.whoisOutput || "popup") === v ? "selected" : ""} onClick={() => setSetting("whoisOutput", v)}>{l}</button>
				))}
			</div>
			<p class="setting-desc">{t("Popup: a window with the details (the lines also go to the server buffer). Query: the lines go to a query with that person. Server buffer: lines only, like WeeChat.")}</p>
			<h2>{t("Typing")}</h2>
			<Toggle k="shareTyping" label={t("Share typing status")} desc={t("Let others see when you're typing, and see when they are. Off: nothing is sent or shown.")} />
			<h2>{t("Away")}</h2>
			<Toggle k="autoAway" label={t("Set me away when I'm not connected")} desc={t("Marks you away on every network while no browser or IRC client is attached, and back when one connects.")} />
			<Text k="awayMessage" label={t("Away message")} desc={t("Used while you're away (empty = “Away”)")} placeholder={t("Away")} disabled={!settings.value.autoAway} />
			<h2>{t("Leaving")}</h2>
			<Text k="partMessage" label={t("Part message")} desc={t("Reason shown when you leave a channel without giving one (empty = the server's default)")} placeholder={serverCfg.value.brand?.part || t("No reason")} />
			<Text k="quitMessage" label={t("Quit message")} desc={t("Reason shown when you quit a network: /quit, /disconnect, removing it, or this server restarting (empty = the server's default)")} placeholder={serverCfg.value.brand?.quit || serverCfg.value.brand?.name || "LoungeChat"} />
		</>
	);
}

const browser = (ua) => {
	const b = /Firefox\/[\d]+|Edg\/[\d]+|OPR\/[\d]+|Chrome\/[\d]+|Version\/[\d]+.*Safari|node/i.exec(ua)?.[0]?.replace(/\/.*Safari/, " Safari") || t("Unknown browser");
	const os = /Windows|Android|iPhone|iPad|Mac OS X|Linux|CrOS/.exec(ua)?.[0]?.replace("Mac OS X", "macOS") || "";
	return os ? t("{browser} on {os}", { browser: b, os }) : b;
};

export const sessions = signal(null);
export const accountMsg = signal(null); // {ok|error: text}

function Account() {
	useEffect(() => { send({ type: "sessions" }); }, []);
	const submit = (e) => {
		e.preventDefault();
		const f = new FormData(e.target);
		if (f.get("new") !== f.get("verify")) { accountMsg.value = { error: t("The new passwords do not match.") }; return; }
		accountMsg.value = null;
		send({ type: "password", old: f.get("old"), new: f.get("new") });
		e.target.reset();
	};
	const list = sessions.value || [];
	return (
		<>
			<AvatarSettings />
			<h2>{t("Change password")}</h2>
			<form class="password-form" onSubmit={submit}>
				<PasswordInput name="old" placeholder={t("Enter current password")} autocomplete="current-password" required />
				<PasswordInput name="new" placeholder={t("Enter desired new password")} autocomplete="new-password" minLength="8" required />
				<PasswordInput name="verify" placeholder={t("Repeat new password")} autocomplete="new-password" minLength="8" required />
				{accountMsg.value && <p class={accountMsg.value.error ? "err" : "ok"}>{accountMsg.value.error || accountMsg.value.ok}</p>}
				<div><button class="btn">{t("Change password")}</button></div>
			</form>
			<h2>{t("Sessions")}</h2>
			{list.map((x) => (
				<div key={x.id} class="session">
					<div><strong>{browser(x.userAgent)}</strong>{x.current && <span class="pill">{t("This session")}</span>}
						<small>{x.ip || t("unknown IP")} · {t("last active {when}", { when: ago(x.lastSeen) })} · {t("signed in {date}", { date: fmtDate(x.createdAt) })}</small></div>
					{!x.current && <button class="btn btn-small btn-plain" onClick={() => send({ type: "session_revoke", session: x.id })}>{t("Sign out")}</button>}
				</div>
			))}
			{list.filter((x) => !x.current).length > 1 && (
				<button class="btn btn-small btn-plain" onClick={() => send({ type: "session_revoke", session: "others" })}>{t("Sign out all other sessions")}</button>
			)}
			<ExportSettings />
			<PurgeSettings />
			{serverCfg.value.deleteAccount && <DeleteAccount />}
		</>
	);
}

function DeleteAccount() {
	const [err, setErr] = useState("");
	const [busy, setBusy] = useState(false);
	const submit = (e) => {
		e.preventDefault();
		const form = e.currentTarget, password = new FormData(form).get("password");
		setErr("");
		confirmDialog(t("Delete my account"), t("Delete your account {user} with all its networks and history? This cannot be undone.", { user: state.username }), t("Delete my account"), async () => {
			setBusy(true);
			try { await deleteAccount(password); ui.value = { ...ui.value, settings: false }; } catch (x) { setErr(x.message); form.reset(); }
			setBusy(false);
		});
	};
	return (
		<>
			<h2>{t("Delete my account")}</h2>
			<p class="hint">{t("Deletes your account, networks, history and files on this server for good. Download your logs first if you want to keep them.")}</p>
			<form class="password-form" onSubmit={submit}>
				<PasswordInput name="password" placeholder={t("Enter current password")} autocomplete="current-password" required />
				{err && <p class="err">{err}</p>}
				<div><button class="btn btn-small btn-plain danger" disabled={busy}>{busy ? t("Deleting…") : t("Delete my account")}</button></div>
			</form>
		</>
	);
}

// a function: t() needs the catalog, which loads after the modules
const TABS = () => [["appearance", t("Appearance"), Appearance], ["general", t("General"), General], ["notifications", t("Notifications"), Notifications], ["account", t("Account"), Account], ["plugins", t("Plugins"), Plugins]];

export function SettingsWindow({ onClose }) {
	const [tab, setTab] = useState(localStorage.getItem("lc.settingsTab") || "appearance");
	const all = TABS();
	const acct = serverCfg.value.uploads ? [...all.slice(0, 2), ["files", t("Files"), UploadSettings], ...all.slice(2)] : all;
	const tabs = guestMode ? all.slice(0, 3) : state.admin ? [...acct, ["users", t("Users"), Users], ...(requests.value.on ? [["requests", t("Requests"), Requests]] : [])] : acct;
	const Cur = (tabs.find((x) => x[0] === tab) || tabs[0])[2];
	return (
		<div class="window settings-window">
			<div class="header">
				<MenuButton />
				<span class="title">{t("Settings")}</span>
				<span class="topic" />
				<button class="hdr-btn" title={t("Close settings")} onClick={onClose}><Icon name="close" size={18} /></button>
			</div>
			<div class="settings-body">
				<nav class="settings-tabs">
					{tabs.map(([id, label]) => (
						<button key={id} class={tab === id ? "active" : ""} onClick={() => { setTab(id); localStorage.setItem("lc.settingsTab", id); }}>{label}{id === "requests" && requests.value.open > 0 && <span class="count">{requests.value.open}</span>}</button>
					))}
				</nav>
				<div class="settings-content"><Cur /></div>
			</div>
		</div>
	);
}
