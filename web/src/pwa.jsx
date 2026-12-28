// PWA: service worker, focus reporting (no push while a window has focus),
// Web Push subscription, and opening a buffer from a notification.
import { useEffect, useState } from "preact/hooks";
import { send, activeId, setActive, wsOpen, inFront, state, setOnInit, setOnLogout, setOnCounts, findBuffer, guestMode, getHistory, popupsOn, tick } from "./state.js";
import { settings } from "./settings.jsx";
import { serverCfg } from "./upload.jsx";
import { openLogs } from "./export.jsx";
import { t } from "./i18n.js";

const swOK = "serviceWorker" in navigator;
export const pushSupported = swOK && "PushManager" in window && window.isSecureContext;

// appBadge puts the number of unread mentions and private messages on the
// installed app's icon (0 removes it). Android has no such call: it shows
// its own dot while a notification waits. The service worker sets the number
// too (sw.js), so what we set last is forgotten when the app is hidden or
// comes back.
let badgeNow = -1, unread = -1;
export function appBadge(n) {
	unread = n;
	if (n === badgeNow || !navigator.setAppBadge) return;
	badgeNow = n;
	(n ? navigator.setAppBadge(n) : navigator.clearAppBadge()).catch(() => {});
}

// A push can come after its message was read here: put our own number back.
const fixBadge = () => { if (unread >= 0 && wsOpen() && document.visibilityState === "visible") { badgeNow = -1; appBadge(unread); } };

// Push goes with the login. At every start, tell the server which one this
// device has now. The account that turned it on is remembered: signed in again
// after its login was ended elsewhere, it goes on; for another account it's off.
const PUSH_USER = "lc.pushUser";
async function syncPush() {
	const sub = await (await navigator.serviceWorker.getRegistration())?.pushManager.getSubscription();
	if (!sub) return;
	const who = localStorage.getItem(PUSH_USER);
	if (who && who !== state.username) { await sub.unsubscribe(); localStorage.removeItem(PUSH_USER); } else if (who) subscribed(sub);
	else send({ type: "push_keep", endpoint: sub.endpoint }); // from before accounts were remembered
}

function subscribed(sub) {
	localStorage.setItem(PUSH_USER, state.username);
	send({ type: "push_subscribe", endpoint: sub.endpoint, p256dh: enc(sub.getKey("p256dh")), auth: enc(sub.getKey("auth")), label: device() });
}

// signed out: the server has dropped the subscription with the login
async function dropPush() {
	localStorage.removeItem(PUSH_USER);
	const reg = await navigator.serviceWorker.getRegistration();
	await (await reg?.pushManager.getSubscription())?.unsubscribe();
	for (const n of (await reg?.getNotifications?.()) || []) n.close();
}

// Take the push notifications of the conversation on screen off the device's
// list. Those of other conversations stay until they're opened, not just the
// app: until then nobody has read them, and the notification is the reminder.
// Opened on another device counts too, see clearReadElsewhere.
// "Your logs are ready" stays until it's tapped.
function clearNotifications() {
	if (!swOK || !inFront()) return;
	navigator.serviceWorker.getRegistration()
		.then((reg) => reg?.getNotifications?.())
		.then((list) => list?.forEach((n) => { if (n.data?.bufferId === activeId.value) n.close(); }))
		.catch(() => {});
}

// The server's counts say what was read on other devices: those notifications
// go too. A moment later, when the messages that came with the counts are in.
// If the device slept in between, the counts are old: wait again.
let readTimer = 0;
function clearReadElsewhere() {
	clearTimeout(readTimer);
	const from = Date.now();
	readTimer = setTimeout(async () => {
		if (Date.now() - from > 5000) return clearReadElsewhere();
		const list = await navigator.serviceWorker.getRegistration().then((reg) => reg?.getNotifications?.()).catch(() => null);
		if (!list || !wsOpen() || !state.username) return;
		for (const n of list) {
			if (!n.data?.bufferId) continue;
			const { buf } = findBuffer(n.data.bufferId);
			// muted: new highlights only count as unread here
			if (!buf || !(buf.highlights || (buf.muted && buf.unread))) n.close();
		}
	}, 1000);
}

export function initPWA() {
	document.addEventListener("visibilitychange", () => { badgeNow = -1; });
	if (swOK) navigator.serviceWorker.register("/sw.js").catch((e) => console.warn("service worker:", e));
	// a notification click asks an open window to switch buffer
	if (swOK) navigator.serviceWorker.addEventListener("message", (e) => {
		if (e.data?.type === "open-buffer") setActive(e.data.bufferId);
		if (e.data?.type === "open-logs") openLogs(e.data.failed);
		if (e.data?.type === "badge") fixBadge();
		if (e.data?.type === "plays-sound") e.ports[0]?.postMessage(!!settings.value.notification && wsOpen());
	});
	// "sound off" where the service worker can read it, for push with no window open
	if (swOK && window.caches) {
		let was;
		settings.subscribe((s) => {
			if (was === !!s.notification) return;
			was = !!s.notification;
			caches.open("lc-prefs").then((c) => c.put("/sound", new Response(was ? "on" : "off"))).catch(() => {});
		});
	}
	if (pushSupported && !guestMode) {
		setOnInit(() => syncPush().catch(() => {}));
		setOnLogout(() => dropPush().catch(() => {}));
		setOnCounts(clearReadElsewhere);
	}
	const logs = new URLSearchParams(location.search).get("logs");
	if (logs !== null) { openLogs(logs === "failed"); history.replaceState(null, "", "/"); }
	const q = new URLSearchParams(location.search).get("buffer");
	if (q) { activeId.value = Number(q); history.replaceState(null, "", "/"); }
	for (const ev of ["focus", "pageshow"]) window.addEventListener(ev, clearNotifications);
	document.addEventListener("visibilitychange", () => { clearNotifications(); setTimeout(clearNotifications, 1000); }); // iOS: the focus can come a moment later
	activeId.subscribe(clearNotifications); // another conversation opened; also runs now
	// what the server decides on whether, and where, to push (core/push.go).
	// In older messages (detached), new ones aren't on the screen.
	let told = "";
	const now = () => ({ type: "focus", focused: inFront(), bufferId: getHistory(activeId.value).detached ? 0 : activeId.value || 0, popups: popupsOn() });
	const report = () => { const f = now(); told = JSON.stringify(f); send(f); };
	const changed = () => { if (told && inFront() && JSON.stringify(now()) !== told) report(); };
	for (const s of [activeId, settings, tick]) s.subscribe(changed);
	for (const ev of ["focus", "blur", "visibilitychange"]) window.addEventListener(ev, report);
	// focus expires on the server unless refreshed (sleeping machines)
	setInterval(() => { if (inFront()) report(); }, 60000);
	document.addEventListener("visibilitychange", report);
	return () => { // call on (re)connect
		report();
		// this push's title comes from here, as the server doesn't know the language
		if (swOK && window.caches) caches.open("lc-prefs").then((c) => Promise.all([c.put("/logs-ready", new Response(t("Your logs are ready to download"))), c.put("/logs-failed", new Response(t("Couldn't prepare your logs. Try again later.")))])).catch(() => {});
	};
}

const b64url = (s) => Uint8Array.from(atob(s.replace(/-/g, "+").replace(/_/g, "/") + "===".slice((s.length + 3) % 4)), (c) => c.charCodeAt(0));
const enc = (buf) => btoa(String.fromCharCode(...new Uint8Array(buf))).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");

async function currentSub() {
	const reg = await navigator.serviceWorker.ready;
	return reg.pushManager.getSubscription();
}

function device() {
	const ua = navigator.userAgent;
	const os = /Android/.test(ua) ? "Android" : /iPhone|iPad/.test(ua) ? "iOS" : /Windows/.test(ua) ? "Windows" : /Mac/.test(ua) ? "macOS" : /Linux/.test(ua) ? "Linux" : "";
	const br = /Firefox\//.test(ua) ? "Firefox" : /Edg\//.test(ua) ? "Edge" : /Chrome\//.test(ua) ? "Chrome" : /Safari\//.test(ua) ? "Safari" : "Browser";
	return os ? `${br} on ${os}` : br;
}

export function PushSettings() {
	const [on, setOn] = useState(false);
	const [busy, setBusy] = useState(false);
	const [err, setErr] = useState("");
	useEffect(() => { if (pushSupported) currentSub().then((s) => setOn(!!s)).catch(() => {}); }, []);
	if (!pushSupported) {
		return <p class="hint">{window.isSecureContext ? t("This browser doesn't support push notifications.") : t("Push notifications need HTTPS.")}</p>;
	}
	const toggle = async (want) => {
		setBusy(true); setErr("");
		try {
			if (want) {
				if ((await Notification.requestPermission()) !== "granted") throw new Error(t("Notifications are blocked for this site."));
				const reg = await navigator.serviceWorker.ready;
				const sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: b64url(serverCfg.value.vapidPublicKey) });
				subscribed(sub);
				setOn(true);
			} else {
				const sub = await currentSub();
				if (sub) { send({ type: "push_unsubscribe", endpoint: sub.endpoint }); await sub.unsubscribe(); }
				localStorage.removeItem(PUSH_USER);
				setOn(false);
			}
		} catch (e) {
			let msg = e.message || String(e);
			if (/push service error/i.test(msg) && navigator.brave)
				msg = t("Brave has push turned off. Enable \"Use Google services for push messaging\" in brave://settings/privacy, restart Brave and try again.");
			setErr(msg);
		}
		setBusy(false);
	};
	return (
		<>
			<label class="setting-toggle">
				<input type="checkbox" checked={on} disabled={busy} onChange={(e) => toggle(e.target.checked)} />
				<span><strong>{t("Push notifications on this device")}</strong>
					<small>{t("Highlights and private messages, even when LoungeChat is closed. While you're using LoungeChat, only the device you're on gets them, for conversations you're not looking at.")}</small></span>
			</label>
			{err && <p class="hint error">{err}</p>}
		</>
	);
}
