// LoungeChat service worker: app shell cache + Web Push notifications.
const CACHE = "lc-shell-v3";
const PREFS = "lc-prefs"; // written by pwa.jsx: /sound is "on" or "off"

self.addEventListener("install", (e) => {
	e.waitUntil(caches.open(CACHE).then((c) => c.addAll(["/", "/icon-192.png"])).then(() => self.skipWaiting()));
});

self.addEventListener("activate", (e) => {
	e.waitUntil(caches.keys().then((keys) => Promise.all(keys.filter((k) => k !== CACHE && k !== PREFS).map((k) => caches.delete(k)))).then(() => self.clients.claim()));
});

self.addEventListener("fetch", (e) => {
	const req = e.request;
	if (req.method !== "GET") return;
	const url = new URL(req.url);
	if (url.origin !== location.origin) return;
	// hashed build files never change: cache first
	if (url.pathname.startsWith("/assets/")) {
		e.respondWith(caches.match(req).then((hit) => hit || fetch(req).then((res) => {
			if (res.ok) { const copy = res.clone(); caches.open(CACHE).then((c) => c.put(req, copy)); }
			return res;
		})));
		return;
	}
	// the page itself: network first, cached copy when offline
	if (req.mode === "navigate") {
		e.respondWith(fetch(req).then((res) => {
			// only the app page itself becomes the offline copy, never an
			// upload, avatar or error page opened in a tab
			if (url.pathname === "/" && res.ok && (res.headers.get("content-type") || "").startsWith("text/html")) {
				const copy = res.clone(); caches.open(CACHE).then((c) => c.put("/", copy));
			}
			return res;
		}).catch(() => (url.pathname === "/" ? caches.match("/") : Response.error())));
	}
	// everything else (API, uploads, avatars, WebSocket) goes to the network
});

// pagePlaysSound asks our open windows whether they play LoungeChat's own
// sound. A frozen one (phone in the background) doesn't answer: then no.
async function pagePlaysSound() {
	const wins = await self.clients.matchAll({ type: "window" });
	const ask = (w) => new Promise((done) => {
		const ch = new MessageChannel();
		ch.port1.onmessage = (m) => done(m.data === true);
		setTimeout(() => done(false), 400);
		w.postMessage({ type: "plays-sound" }, [ch.port2]);
	});
	return (await Promise.all(wins.map(ask))).includes(true);
}

async function soundOff() {
	const r = await (await caches.open(PREFS)).match("/sound");
	return !!r && (await r.text()) === "off";
}

// the title of "your logs are ready" in the user's language, kept by pwa.jsx
async function logsTitle(d) {
	const r = d.logs && await (await caches.open(PREFS)).match(d.failed ? "/logs-failed" : "/logs-ready");
	return r ? r.text() : "";
}

// clearRead takes away the notifications of conversations read on another
// device since. After showing the new one: iOS ends push for apps that show
// nothing. Pushes can come late and out of order, so newer ones are left alone.
async function clearRead(d) {
	if (!Array.isArray(d.waiting) || !d.at) return;
	for (const n of await self.registration.getNotifications()) {
		const { bufferId, at } = n.data || {};
		if (bufferId && bufferId !== d.bufferId && (at || 0) < d.at && !d.waiting.includes(bufferId)) n.close();
	}
}

self.addEventListener("push", (e) => {
	let d = {};
	try { d = e.data ? e.data.json() : {}; } catch { d = { title: "LoungeChat", body: e.data?.text() || "" }; }
	const title = logsTitle(d).catch(() => "");
	// the number on the app's icon (iPhone, desktop), see appBadge in pwa.jsx
	if (d.unread > 0 && navigator.setAppBadge) e.waitUntil(navigator.setAppBadge(d.unread).catch(() => {})
		.then(() => self.clients.matchAll({ type: "window" })).then((wins) => wins.forEach((w) => w.postMessage({ type: "badge" })))); // an open one knows better
	e.waitUntil(soundOff().then((off) => off || pagePlaysSound()).catch(() => false).then(async (silent) => self.registration.showNotification(await title || d.title || "LoungeChat", {
		silent, // sound turned off, or an open window plays ours
		body: d.body || "",
		tag: d.tag,
		renotify: true,
		icon: "/icon-192.png",
		badge: "/badge-96.png", // white silhouette; Android masks it
		data: { bufferId: d.bufferId, logs: d.logs, failed: d.failed, at: d.at },
	})).then(() => clearRead(d)).catch(() => {}));
});

self.addEventListener("notificationclick", (e) => {
	e.notification.close();
	const id = e.notification.data?.bufferId, logs = e.notification.data?.logs;
	e.waitUntil((async () => {
		const wins = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
		const win = wins.find((w) => new URL(w.url).origin === location.origin);
		if (win) {
			await win.focus();
			if (logs) win.postMessage({ type: "open-logs", failed: !!e.notification.data.failed });
			else if (id) win.postMessage({ type: "open-buffer", bufferId: id });
			return;
		}
		await self.clients.openWindow(logs ? (e.notification.data.failed ? "/?logs=failed" : "/?logs") : id ? `/?buffer=${id}` : "/");
	})());
});
