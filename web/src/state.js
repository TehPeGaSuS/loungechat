import { forgetInputs } from "./inputhist.js";
import { stripIRC } from "./format.jsx";
import { signal } from "@preact/signals";
import { threadView } from "./thread.jsx";
import { fromServer, settings, playSound, sessions, accountMsg } from "./settings.jsx";
import { adminInfo } from "./admin.jsx";
import { noteRequests } from "./requests.jsx";
import { pmList } from "./pmblock.jsx";
import { ignoreList } from "./ignores.jsx";
import { addRaw, isRawId } from "./rawlog.jsx";
import { serverCfg } from "./upload.jsx";
import { pluginList } from "./plugins.jsx";
// used only inside handlers, so the import cycle with these modules is harmless
import { myAvatar, avatarLocked, applyAvatarEvent } from "./avatars.jsx";
import { remoteUploads, myUploads, allUploads } from "./uploadhosts.jsx";
import { onPurge, purging, purgeMsg } from "./purge.jsx";
import { onExport } from "./export.jsx";
import { regReply } from "./register.jsx";
import { t } from "./i18n.js";

// All mutable client state lives in plain objects; `tick` is bumped after
// each change so components re-render. Simple and fast enough for chat.
export const chanModes = signal({}); // bufferId -> "+nt …", asked for when the channel menu opens
export const userInfo = signal(null); // last "user_info" reply, for the nick card
export const banPopup = signal(null); // { bufferId, bans: [{mask, by, at}], error } for the ban list dialog
let banReload;
let banAsked = null; // buffer whose ban list this tab asked for; other tabs get the reply too
export const whoisPopup = signal(null); // { netId, ...WhoisInfo } for the WHOIS dialog
export const tick = signal(0);
export const auth = signal("unknown"); // unknown | loggedOut | loggedIn
export const connState = signal("connecting"); // connecting | open | closed
export const activeId = signal(Number(localStorage.getItem("lc.active")) || 0);
export const lastError = signal("");
export const netSecrets = signal({}); // networkId → saved passwords, fetched by the eye button

// hook for components that react to new buffers (e.g. switch to a new query)
let onBufferNew = null;
export const setOnBufferNew = (fn) => (onBufferNew = fn);

export const collapsed = new Set(JSON.parse(localStorage.getItem("lc.collapsed") || "[]"));
export function toggleCollapsed(netId) {
	collapsed.has(netId) ? collapsed.delete(netId) : collapsed.add(netId);
	localStorage.setItem("lc.collapsed", JSON.stringify([...collapsed]));
	bump();
}

export const state = {
	username: "",
	networks: [], // [{id, name, connected, currentNick, buffers: [...]}]
	history: new Map(), // bufferId -> {msgs: [], more: bool, loaded: bool, loading: bool}
};

const bump = () => (tick.value = tick.value + 1);

// IRCv3 typing (+typing TAGMSG): bufferId -> Map(nick -> expiry ms).
// "active" lasts 6 s unless refreshed; "paused"/"done" or a message clears it.
const typingBy = new Map();
export function typingIn(bufferId) {
	if (settings.value.shareTyping === false) return [];
	const m = typingBy.get(bufferId);
	if (!m) return [];
	const now = Date.now();
	for (const [nick, until] of m) if (until <= now) m.delete(nick);
	return [...m.keys()];
}
function setTyping(bufferId, nick, on) {
	let m = typingBy.get(bufferId);
	if (!m) typingBy.set(bufferId, (m = new Map()));
	if (on) {
		m.set(nick, Date.now() + 6000);
		setTimeout(bump, 6100);
	} else if (!m.delete(nick)) return;
	bump();
}

export function findBuffer(id) {
	for (const net of state.networks) {
		const buf = net.buffers.find((b) => b.id === id);
		if (buf) return { net, buf };
	}
	return {};
}

// PM blocker: when each nick's attempt was last copied into the active buffer
const blockedShown = new Map();

function hist(id) {
	let h = state.history.get(id);
	if (!h) {
		h = { msgs: [], more: true, loaded: false, loading: false };
		state.history.set(id, h);
	}
	return h;
}
export const getHistory = hist;

// inFront: the user is looking at this window. On a computer it can be visible
// next to the one being used, so it must have the focus. On a phone or tablet,
// on screen is enough: iPhones can say there's no focus with the app open.
const touchOnly = matchMedia("(hover: none) and (pointer: coarse)");
export const inFront = () => document.visibilityState === "visible" && (touchOnly.matches || document.hasFocus());

let ws;
export const wsOpen = () => ws?.readyState === WebSocket.OPEN;
let retry = 1000;

let onOpenHook = null;
export const setOnOpen = (f) => { onOpenHook = f; };
let onInitHook = null, onLogoutHook = null, onCountsHook = null;
export const setOnInit = (f) => { onInitHook = f; };
export const setOnLogout = (f) => { onLogoutHook = f; };
export const setOnCounts = (f) => { onCountsHook = f; }; // the server sent unread counts

export function connect() {
	const proto = location.protocol === "https:" ? "wss:" : "ws:";
	ws = new WebSocket(`${proto}//${location.host}/ws`);
	connState.value = "connecting";
	ws.onopen = () => {
		retry = 1000;
		connState.value = "open";
		onOpenHook?.();
	};
	ws.onmessage = (e) => handle(JSON.parse(e.data));
	ws.onclose = (e) => {
		connState.value = "closed";
		if (auth.value !== "loggedIn") return;
		setTimeout(async () => {
			// a 401 on the upgrade shows up as a plain close: check the session
			const r = await fetch("/api/me").catch(() => null);
			if (r && r.status === 401) auth.value = "loggedOut";
			else connect();
		}, retry);
		retry = Math.min(retry * 2, 30000);
	};
}

// /public guests have no bouncer: guest.js speaks IRC itself and plugs in
// here, taking what the UI sends and handing back the same events.
let transport = null;
export const guestMode = location.pathname.startsWith("/public");
export function setTransport(t) { transport = t; }
export const deliver = (ev) => handle(ev);

// moveNetwork puts network id before (or with after, behind) target id and
// saves the order for the account.
export function moveNetwork(id, target, after) {
	if (id === target) return;
	const ids = state.networks.map((n) => n.id).filter((x) => x !== id);
	const i = ids.indexOf(target);
	if (i < 0) return;
	ids.splice(after ? i + 1 : i, 0, id);
	send({ type: "network_order", networks: ids });
	if (!transport && ws?.readyState !== WebSocket.OPEN) return; // not sent
	state.networks = ids.map((x) => state.networks.find((n) => n.id === x)); // at once, not when the server answers
	bump();
}

export function send(obj) {
	if (obj.type === "input" && /^\/banlist\b/i.test(obj.text || "")) banAsked = obj.bufferId;
	if (transport) { transport.send(obj); return; }
	if (ws && ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify(obj));
}

function upsertBuffer(netId, info) {
	const net = state.networks.find((n) => n.id === netId);
	if (!net) return;
	const i = net.buffers.findIndex((b) => b.id === info.id);
	if (i >= 0) net.buffers[i] = { ...net.buffers[i], ...info, users: info.users ?? net.buffers[i].users, ...(info.kind === "query" ? { ignored: info.ignored || "" } : {}) };
	else net.buffers.push(info);
	sortBuffers(net);
}

function sortBuffers(net) {
	const rank = { server: 0, channel: 1, query: 2 };
	// server first, then pinned (in pin order), then channels, then queries
	const key = (b) => (b.kind === "server" ? 0 : b.pinned ? 1 : 1 + rank[b.kind]);
	// like IRCCloud: channels you're in first, then by name without the
	// channel-type prefix (#, &, + …: the network's CHANTYPES)
	const types = net.chanTypes || "#&";
	const bare = (b) => (b.kind === "channel" ? b.name.replace(new RegExp("^[" + types.replace(/[\\\]^-]/g, "\\$&") + "]+"), "") : b.name);
	// same name on several channel types (+x, &x, #x): + then & then the rest, like IRCCloud
	const pfx = (b) => { const i = "+&".indexOf(b.name[0]); return i < 0 ? 2 : i; };
	const out = (b) => (b.kind === "channel" && !b.pinned && !(net.connected && (b.in ?? b.joined)) ? 1 : 0);
	net.buffers.sort((a, b) => key(a) - key(b) || (a.pinned && b.pinned ? a.pinned - b.pinned : 0) ||
		out(a) - out(b) || bare(a).localeCompare(bare(b), undefined, { sensitivity: "base" }) ||
		pfx(a) - pfx(b) || a.name.localeCompare(b.name, undefined, { sensitivity: "base" }));
}

function handle(ev) {
	switch (ev.type) {
		case "init": {
			myAvatar.value = ev.avatar || "";
			avatarLocked.value = !!ev.avatarLocked;
			state.username = ev.username;
			state.admin = !!ev.isAdmin;
			noteRequests(ev.requests);
			state.maxNetworks = ev.maxNetworks || 0;
			fromServer(ev.settings);
			state.networks = ev.networks || [];
			state.networks.forEach(sortBuffers);
			// init carries the newest lines of every buffer; older ones are
			// paged in from the server's database on scroll
			state.history.clear();
			for (const net of state.networks) {
				for (const b of net.buffers) {
					if (b.messages === undefined && !b.more) continue; // server sent no preload (initial_lines = 0)
					state.history.set(b.id, { msgs: b.messages || [], more: !!b.more, loaded: true, loading: false });
					delete b.messages;
					delete b.more;
				}
			}
			if (!findBuffer(activeId.value).buf && !isRawId(activeId.value)) {
				activeId.value = state.networks[0]?.buffers[0]?.id || 0;
			}
			if (activeId.value) queueMicrotask(() => setActive(activeId.value));
			refind();
			onInitHook?.();
			break;
		}
		case "msg": {
			const h = hist(ev.bufferId);
			if (ev.msg.nick) setTyping(ev.bufferId, ev.msg.nick, false);
			const lastId = h.msgs[h.msgs.length - 1]?.id || 0;
			if (ev.msg.id && ev.msg.id <= lastId) break; // already in the init snapshot
			if (h.loaded && !h.detached) {
				// guests: history playback comes after the JOIN line, with older times
				let i = h.msgs.length;
				if (guestMode) while (i > 0 && h.msgs[i - 1].time > ev.msg.time) i--;
				h.msgs.splice(i, 0, ev.msg);
			} else if (h.loading && !h.loaded && !h.detached) (h.live ||= []).push(ev.msg); // may be missing from the history that's on its way
			if (ev.msg.thread) { // a reply: count it on its root, and show it in an open thread
				const root = h.msgs.find((x) => x.msgid === ev.msg.thread);
				if (root) root.replies = (root.replies || 0) + 1;
				const tv = threadView.value;
				if (tv && tv.bufferId === ev.bufferId && tv.root === ev.msg.thread && tv.msgs) threadView.value = { ...tv, msgs: [...tv.msgs, ev.msg] };
			}
			const { buf } = findBuffer(ev.bufferId);
			// a ban was set or removed while its channel's list is open
			if (ev.msg.type === "mode" && banPopup.value?.bufferId === ev.bufferId && /^\S*b/.test(ev.msg.text)) {
				clearTimeout(banReload);
				banReload = setTimeout(() => banPopup.value?.bufferId === ev.bufferId && send({ type: "input", bufferId: ev.bufferId, text: "/banlist" }), 300);
			}
			// PM blocker (like query_blocker.pl): also show the attempt in the
			// buffer this tab is looking at. Display-only, never stored.
			const blkKey = ev.networkId + " " + (ev.msg.nick || "").toLowerCase();
			if (ev.msg.type === "blocked" && buf && activeId.value !== ev.bufferId && Date.now() - (blockedShown.get(blkKey) || 0) > 60000) {
				blockedShown.set(blkKey, Date.now());
				const a = hist(activeId.value);
				if (a.loaded && findBuffer(activeId.value).buf) {
					const last = a.msgs[a.msgs.length - 1]?.id || 0;
					a.msgs.push({ ...ev.msg, id: last + 0.001, local: true });
				}
			}
			if (buf) {
				const chat = ["message", "action", "notice"].includes(ev.msg.type) && !ev.msg.self && !ev.msg.ignored;
				if (ev.bufferId === activeId.value && inFront() && !h.detached) {
					markRead(ev.bufferId, ev.msg.id);
				} else if (chat) {
					buf.unread++;
					if (ev.msg.highlight && !buf.muted) buf.highlights++;
				}
				const watching = ev.bufferId === activeId.value && inFront() && !h.detached;
				if (chat && !buf.muted && (ev.msg.highlight || settings.value.notifyAllMessages) && !watching) {
					notify(buf, ev.msg);
				}
			}
			break;
		}
		case "search": case "highlights": {
			if (findPending > 0) findPending--;
			if (findPending > 0 || ev.type !== findResult.value?.type) break; // a newer request is on its way
			const append = findResult.value?.loadingMore;
			findResult.value = { ...ev, hits: append ? [...(findResult.value?.hits || []), ...(ev.hits || [])] : ev.hits || [] };
			break;
		}
		case "around": { // jump to a search result / highlight
			const h = hist(ev.bufferId);
			if (h.loading) h.stale = (h.stale || 0) + 1; // its reply belongs to the old window
			h.msgs = ev.messages || [];
			h.more = !!ev.more;
			h.detached = !!ev.newer; // newer lines exist but aren't loaded
			h.loaded = true;
			h.loading = false;
			jumpTarget.value = { bufferId: ev.bufferId, msgId: ev.msgId };
			setActive(ev.bufferId);
			break;
		}
		case "history": {
			const h = hist(ev.bufferId);
			if (h.stale) { h.stale--; break; }
			const have = new Set(h.msgs.map((m) => m.id));
			h.msgs = [...(ev.messages || []).filter((m) => !have.has(m.id)), ...h.msgs];
			const newest = h.msgs.at(-1)?.id || 0;
			if (h.live) h.msgs.push(...h.live.filter((m) => m.id > newest));
			h.live = null;
			h.more = !!ev.more || !!ev.pending;
			h.waiting = !!ev.pending; // server is fetching older lines via CHATHISTORY
			h.loaded = true;
			h.loading = false;
			// Opened before its history arrived: mark it read now.
			if (ev.bufferId === activeId.value && inFront() && !h.detached && h.msgs.length) markRead(ev.bufferId, newestId(h));
			break;
		}
		case "history_more": { // CHATHISTORY BEFORE finished
			upsertBuffer(ev.networkId, ev.buffer);
			const h = hist(ev.bufferId);
			h.waiting = false;
			h.more = !!ev.more;
			if (ev.more && h.loaded) loadHistory(ev.bufferId);
			break;
		}
		case "buffer_reload": { // missed lines arrived via CHATHISTORY
			upsertBuffer(ev.networkId, ev.buffer);
			state.history.set(ev.bufferId, { msgs: [], more: true, loaded: false, loading: false });
			if (ev.bufferId === activeId.value) loadHistory(ev.bufferId);
			break;
		}
		case "buffer_new":
			upsertBuffer(ev.networkId, ev.buffer);
			onBufferNew?.(ev.buffer, ev.networkId);
			break;
		case "history_cleared": {
			const h = hist(ev.bufferId);
			h.msgs = [];
			h.more = false;
			h.loaded = true;
			upsertBuffer(ev.networkId, ev.buffer);
			break;
		}
		case "network_update": {
			const net = state.networks.find((n) => n.id === ev.network.id);
			if (net) Object.assign(net, { ...ev.network, buffers: net.buffers });
			break;
		}
		case "network_secret":
			netSecrets.value = { ...netSecrets.value, [ev.networkId]: ev.secrets || {} };
			break;
		case "network_prefix": {
			const net = state.networks.find((n) => n.id === ev.networkId);
			if (net) { [net.prefixModes, net.prefixSyms, net.chanTypes] = ev.topic.split(" "); sortBuffers(net); net.noReply = !!ev.noReply; net.noReact = !!ev.noReact; }
			break;
		}
		case "buffer_remove": {
			const net = state.networks.find((n) => n.id === ev.networkId);
			if (net) net.buffers = net.buffers.filter((b) => b.id !== ev.bufferId);
			state.history.delete(ev.bufferId);
			if (activeId.value === ev.bufferId) setActive(net?.buffers[0]?.id || 0);
			break;
		}
		case "users": {
			const { buf } = findBuffer(ev.bufferId);
			if (buf) buf.users = ev.users || [];
			break;
		}
		case "typing":
			setTyping(ev.bufferId, ev.nick, ev.topic === "active");
			break;
		case "topic": {
			const { buf } = findBuffer(ev.bufferId);
			if (buf) buf.topic = ev.topic;
			break;
		}
		case "react": {
			const apply = (list) => {
				const m = list?.find((x) => x.msgid === ev.ref);
				if (!m) return;
				const rs = (m.reactions || []).map((r) => ({ ...r, nicks: [...r.nicks] }));
				let r = rs.find((x) => x.emoji === ev.emoji);
				if (ev.remove) { if (r) r.nicks = r.nicks.filter((n) => n.toLowerCase() !== ev.nick.toLowerCase()); }
				else if (!r) rs.push({ emoji: ev.emoji, nicks: [ev.nick] });
				else if (!r.nicks.some((n) => n.toLowerCase() === ev.nick.toLowerCase())) r.nicks.push(ev.nick);
				m.reactions = rs.filter((x) => x.nicks.length);
			};
			apply(hist(ev.bufferId).msgs);
			const tv = threadView.value;
			if (tv && tv.bufferId === ev.bufferId && tv.msgs) { apply(tv.msgs); threadView.value = { ...tv }; }
			break;
		}
		case "thread": {
			const tv = threadView.value;
			if (tv && tv.bufferId === ev.bufferId && tv.root === ev.query) threadView.value = { ...tv, msgs: ev.messages || [] };
			break;
		}
		case "read_all": // one network's buffers marked as read
			for (const [id, last] of Object.entries(ev.reads || {})) {
				const { buf } = findBuffer(Number(id));
				if (buf) { buf.unread = 0; buf.highlights = 0; buf.lastRead = last; }
			}
			break;
		case "chan_modes":
			chanModes.value = { ...chanModes.value, [ev.bufferId]: ev.modes || "+" };
			break;
		case "bans":
			if (banAsked !== ev.bufferId) break;
			banAsked = null;
			banPopup.value = { bufferId: ev.bufferId, ...ev.bans };
			break;
		case "register":
			regReply.value = { networkId: ev.networkId, ...ev.register };
			break;
		case "whois":
			if ((settings.value?.whoisOutput || "popup") !== "query") whoisPopup.value = { netId: ev.networkId, ...ev.whois };
			break;
		case "user_info":
			userInfo.value = ev;
			break;
		case "bot": {
			const net = state.networks.find((n) => n.id === ev.networkId);
			if (net && ev.connected === false) net.bots = (net.bots || []).filter((b) => b !== ev.nick.toLowerCase());
			else if (net) net.bots = [...new Set([...(net.bots || []), ev.nick.toLowerCase()])];
			break;
		}
		case "oper": { // connected = whether the nick is an IRC operator now
			const net = state.networks.find((n) => n.id === ev.networkId);
			if (!net) break;
			const k = ev.nick.toLowerCase(), rest = (net.opers || []).filter((x) => x !== k);
			net.opers = ev.connected ? [...rest, k] : rest;
			break;
		}
		case "realname": { // "" = that nick is gone (quit or renamed)
			const net = state.networks.find((n) => n.id === ev.networkId);
			if (!net) break;
			// replaced, not mutated: lines redraw when it changes (main.jsx peopleKey)
			const r = { ...net.realnames };
			if (ev.realname) r[ev.nick.toLowerCase()] = ev.realname;
			else delete r[ev.nick.toLowerCase()];
			net.realnames = r;
			break;
		}
		case "network_icon": { // ISUPPORT draft/ICON
			const net = state.networks.find((n) => n.id === ev.networkId);
			if (net) net.icon = ev.avatar || "";
			break;
		}
		case "realnames": { // a whole channel's, at the end of a WHO
			const net = state.networks.find((n) => n.id === ev.networkId);
			if (net) net.realnames = { ...net.realnames, ...ev.realnames };
			break;
		}
		case "avatar":
		case "my_avatar":
			applyAvatarEvent(ev);
			break;
		case "presence": { // a private conversation: online, away, offline ("" = unknown)
			const { buf } = findBuffer(ev.bufferId);
			if (buf) buf.presence = ev.topic || "";
			break;
		}
		case "network_status": {
			const net = state.networks.find((n) => n.id === ev.networkId);
			if (net) {
				net.connected = !!ev.connected;
				if (ev.active !== undefined) net.active = ev.active;
				net.currentNick = ev.nick;
				if (!net.connected) net.buffers.forEach((b) => b.kind === "channel" ? (b.users = [], b.in = false) : (b.presence = ""));
				if (ev.failed !== undefined) net.failed = ev.failed;
				sortBuffers(net);
			}
			break;
		}
		case "network_new":
			ev.network.buffers ??= [];
			state.networks.push(ev.network);
			setActive(ev.network.buffers[0]?.id || activeId.value);
			break;
		case "network_remove":
			state.networks = state.networks.filter((n) => n.id !== ev.networkId);
			if (!findBuffer(activeId.value).buf) setActive(state.networks[0]?.buffers[0]?.id || 0);
			break;
		case "settings":
			fromServer(ev.settings);
			break;
		case "admin":
			adminInfo.value = ev.admin;
			break;
		case "requests":
		case "requests_open":
			noteRequests(ev.requests);
			break;
		case "remote_uploads":
			remoteUploads.value = ev.remoteUploads || [];
			break;
		case "admin_uploads":
			allUploads.value = ev.adminUploads || [];
			break;
		case "export":
			onExport(ev.export);
			break;
		case "purge":
			onPurge(ev.purge);
			break;
		case "uploads":
			myUploads.value = { list: ev.uploads || [], used: ev.uploadUsed || 0, quota: ev.uploadQuota || 0 };
			break;
		case "plugin_list":
			pluginList.value = ev.plugins || [];
			break;
		case "raw":
			addRaw(ev);
			return; // no re-render of everything per line
		case "network_order": {
			const pos = new Map((ev.order || []).map((id, i) => [id, i]));
			state.networks = [...state.networks].sort((a, b) => (pos.get(a.id) ?? 1e9) - (pos.get(b.id) ?? 1e9));
			break;
		}
		case "ignore_list":
			ignoreList.value = { ...ignoreList.value, [ev.networkId]: ev.ignores || [] };
			break;
		case "pm_list":
			pmList.value = { ...pmList.value, [ev.networkId]: ev.pmBlocked || [] };
			break;
		case "admin_flag":
			state.admin = !!ev.isAdmin;
			break;
		case "network_limit":
			state.maxNetworks = ev.maxNetworks || 0;
			break;
		case "sessions":
			sessions.value = ev.sessions || [];
			break;
		case "password_changed":
			accountMsg.value = { ok: t("Password changed.") };
			break;
		case "error": {
			const text = t(ev.error);
			if ((ev.re === "search" || ev.re === "highlights") && findPending > 0) {
				findPending--;
				if (!findPending) findResult.value = { type: ev.re, hits: findResult.value?.hits || [], error: text };
				break;
			}
			if (ev.re === "around") jumpTarget.value = null;
			if (ev.re === "purge" || ev.re === "purge_preview") { purging.value = false; purgeMsg.value = { error: text }; break; }
			if (/password/i.test(ev.error) && !ev.bufferId) { accountMsg.value = { error: text }; break; }
			lastError.value = text;
			setTimeout(() => lastError.value === text && (lastError.value = ""), 6000);
			break;
		}
	}
	if (["init", "buffer_new", "buffer_remove", "read_all"].includes(ev.type)) onCountsHook?.();
	bump();
}

// Search / highlights results and jumping to a message.
export const findResult = signal(null); // last "search"/"highlights" event
export const jumpTarget = signal(null); // {bufferId, msgId} to scroll to
let findPending = 0; // replies still expected; only the last one is shown
let lastFind = null;

// Connected again: replies to what was asked before won't come, so ask again.
function refind() {
	if (!findPending) return;
	findPending = 0;
	if (!findResult.value) return;
	if (findResult.value.loadingMore) findResult.value = { ...findResult.value, loadingMore: false };
	find(...lastFind);
}
// find sends a search or highlights request; more = next page (appends).
export function find(req, more = false) {
	if (more && (findPending || findResult.value?.loadingMore)) return; // one page at a time
	findPending++;
	lastFind = [req, more];
	findResult.value = more ? { ...findResult.value, loadingMore: true } : { type: req.type, loading: true, hits: [] };
	send(req);
}

export function jumpTo(bufferId, msgId) {
	send({ type: "around", bufferId, msgId });
}

// jumpLatest leaves a jumped-to spot and reloads the newest lines.
export function jumpLatest(id) {
	const h = hist(id);
	if (h.loading) h.stale = (h.stale || 0) + 1;
	h.msgs = [];
	h.loaded = false;
	h.more = true;
	h.detached = false;
	h.loading = false;
	h.waiting = false;
	bump();
	loadHistory(id);
}

export function loadHistory(id) {
	const h = hist(id);
	if (h.loading || h.waiting || (h.loaded && !h.more)) return;
	h.loading = true;
	send({ type: "history", bufferId: id, before: h.msgs[0]?.id || 0, limit: 200 });
}

export function markRead(id, msgId) {
	msgId = Math.floor(msgId); // display-only lines have fractional ids
	const { buf } = findBuffer(id);
	if (!buf) return;
	const had = buf.unread || buf.highlights;
	buf.unread = 0;
	buf.highlights = 0;
	// Display-only lines (fractional ids) floor to the line already read:
	// still clear the counters, just skip telling the server again.
	if (msgId && msgId === buf.lastRead) {
		if (had) bump();
		return;
	}
	if (msgId) buf.lastRead = msgId;
	send({ type: "read", bufferId: id, msgId: msgId || 0 });
	bump();
}

const unreadIn = (net) => net.buffers.some((b) => b.unread > 0 || b.highlights > 0);
export const hasUnread = (net) => (net ? unreadIn(net) : state.networks.some(unreadIn));

// markAllRead: one network, or all of them
export function markAllRead(net) {
	if (guestMode) (net ? [net] : state.networks).forEach((n) => n.buffers.forEach((b) => markRead(b.id, newestId(hist(b.id)))));
	else send({ type: "read_all", networkId: net?.id || 0 });
}

// noteMarker remembers where the "New messages" line goes: after the last
// line read, when there's something unread. keep=false clears an old one.
export function noteMarker(id, keep) {
	const { buf } = findBuffer(id);
	const h = hist(id);
	if (buf?.unread > 0) h.marker = buf.lastRead || 0;
	// the server buffer counts no unread (notices, WHOIS, command replies are
	// status lines), but a marker after what was last seen still helps there;
	// it only shows if something newer follows
	else if (buf?.kind === "server" && buf.lastRead) h.marker = buf.lastRead;
	else if (!keep) h.marker = null;
}

export function setActive(id) {
	activeId.value = id;
	if (id < 0) { bump(); return; } // a raw buffer (rawlog.jsx): nothing stored, not remembered
	localStorage.setItem("lc.active", String(id));
	noteMarker(id, false);
	const h = hist(id);
	if (!h.loaded) loadHistory(id);
	// not in a window nobody is looking at, e.g. one that reconnects: that
	// would clear the counts and notifications on every device
	if (h.msgs.length && !h.detached && (guestMode || inFront())) markRead(id, newestId(h));
	bump();
}

// newestId is the highest stored id shown in a buffer. The last array entry
// can be a display-only line with an older (fractional) id.
export function newestId(h) {
	// Newest by (time, id), the order the server counts unread lines in:
	// services' server-time can be a few ms behind the ircd's own lines.
	let best = null;
	for (const m of h.msgs) {
		if (m.local || !m.id) continue;
		if (!best || m.time > best.time || (m.time === best.time && m.id > best.id)) best = m;
	}
	return best ? best.id : 0;
}

function notify(buf, msg) {
	playSound();
	if (!popupsOn()) return;
	let title = buf.kind === "query" ? msg.nick : `${msg.nick} in ${buf.name}`;
	// Same title as push (maybePush): the browser adds the site's own domain
	// below, which reads like a network name.
	const { net } = findBuffer(buf.id);
	if (net) title += ` (${net.name})`;
	popup(title, stripIRC(msg.text).replace(/[\x00-\x09\x0b-\x1f]/g, ""), `lc-${buf.id}`, () => setActive(buf.id), buf.id);
}

// popup shows a browser notification, if they're on.
export const popupsOn = () => !!settings.value.desktopNotifications && "Notification" in window && Notification.permission === "granted";
export function popup(title, body, tag, onClick, bufferId) {
	if (!popupsOn()) return;
	const secs = Number(settings.value.notificationTimeout ?? 10);
	let n;
	try {
		n = new Notification(title, { body, tag, silent: true }); // only our own sound, if it's on
	} catch { // Android: only the service worker may show one
		navigator.serviceWorker?.getRegistration().then(async (reg) => {
			const at = Date.now();
			const { brand } = serverCfg.value;
			await reg?.showNotification(title, { body, tag, silent: true, icon: brand?.notifyIcon || "/icon-192.png", badge: brand?.statusIcon || "/badge-96.png", data: { bufferId, logs: !bufferId, at } });
			if (secs > 0) setTimeout(async () => { for (const x of await reg.getNotifications({ tag })) if (x.data?.at === at) x.close(); }, secs * 1000);
		}).catch(() => {});
		return;
	}
	n.onclick = () => { window.focus(); onClick(); n.close(); };
	if (secs > 0) setTimeout(() => n.close(), secs * 1000);
}

export async function login(username, password) {
	const r = await fetch("/api/login", {
		method: "POST",
		headers: { "Content-Type": "application/json" },
		body: JSON.stringify({ username, password }),
	});
	const data = await r.json();
	if (!r.ok) throw new Error((data.error ? t(data.error) : t("Login failed")) + (data.reason ? " " + t("Reason: {reason}", { reason: data.reason }) : ""));
	auth.value = "loggedIn";
	connect();
}

export async function deleteAccount(password) {
	const r = await fetch("/api/account/delete", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ password }) });
	const data = await r.json().catch(() => ({}));
	if (!r.ok) throw new Error(data.error ? t(data.error) : `HTTP ${r.status}`);
	await logout();
}

export async function logout() {
	auth.value = "loggedOut";
	forgetInputs(state.username);
	await fetch("/api/logout", { method: "POST" });
	onLogoutHook?.();
	ws?.close();
	state.networks = [];
	state.history.clear();
	bump();
}

export async function boot() {
	if (guestMode) { auth.value = "loggedOut"; return; } // the guest start page connects
	const r = await fetch("/api/me").catch(() => null);
	if (r && r.ok) {
		auth.value = "loggedIn";
		if (location.pathname !== "/invite") connect(); // that page only says so
	} else {
		auth.value = "loggedOut";
	}
}
