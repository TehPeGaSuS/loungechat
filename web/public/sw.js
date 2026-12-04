// LoungeChat service worker: app shell cache + Web Push notifications.
const CACHE = "lc-shell-v1";

self.addEventListener("install", (e) => {
	e.waitUntil(caches.open(CACHE).then((c) => c.addAll(["/", "/manifest.webmanifest", "/icon-192.png"])).then(() => self.skipWaiting()));
});

self.addEventListener("activate", (e) => {
	e.waitUntil(caches.keys().then((keys) => Promise.all(keys.filter((k) => k !== CACHE).map((k) => caches.delete(k)))).then(() => self.clients.claim()));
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
			if (res.ok) { const copy = res.clone(); caches.open(CACHE).then((c) => c.put("/", copy)); }
			return res;
		}).catch(() => caches.match("/")));
	}
	// everything else (API, uploads, avatars, WebSocket) goes to the network
});

self.addEventListener("push", (e) => {
	let d = {};
	try { d = e.data ? e.data.json() : {}; } catch { d = { title: "LoungeChat", body: e.data?.text() || "" }; }
	e.waitUntil(self.registration.showNotification(d.title || "LoungeChat", {
		body: d.body || "",
		tag: d.tag,
		renotify: true,
		icon: "/icon-192.png",
		badge: "/icon-192.png",
		data: { bufferId: d.bufferId },
	}));
});

self.addEventListener("notificationclick", (e) => {
	e.notification.close();
	const id = e.notification.data?.bufferId;
	e.waitUntil((async () => {
		const wins = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
		const win = wins.find((w) => new URL(w.url).origin === location.origin);
		if (win) {
			await win.focus();
			if (id) win.postMessage({ type: "open-buffer", bufferId: id });
			return;
		}
		await self.clients.openWindow(id ? `/?buffer=${id}` : "/");
	})());
});
