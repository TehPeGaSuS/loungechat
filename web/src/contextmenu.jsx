// TL-style context menus: an overlay + list positioned at the pointer,
// keyboard navigable (arrows/Home/End/Enter/Escape), closes on outside click.
import { regWindow } from "./register.jsx";
import { signal } from "@preact/signals";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { Icon } from "./icons.jsx";
import { chanModes, hasUnread, markAllRead, send, setActive, userInfo, state, guestMode, moveNetwork } from "./state.js";
import { noteWhois } from "./whois.jsx";
import { pmWindow, isAllowed } from "./pmblock.jsx";
import { ignoreWindow } from "./ignores.jsx";
import { openRaw } from "./rawlog.jsx";
import { avatarURL } from "./avatars.jsx";
import { exportWindow } from "./export.jsx";
import { formatHost, formatRealname } from "./format.jsx";
import { t, tx } from "./i18n.js";
import { settings, setSetting } from "./settings.jsx";
import { slapOn, trySlap } from "./slap.js";

export const menu = signal(null); // {x, y, items}

// UserCard: the top of a nick's menu, IRCCloud style: their picture (when
// they have one), nick, (user@host), real name and account.
// Oper: an IRC operator's badge (user list, nick card).
export function Oper({ nick, net }) {
	return net?.opers?.includes(nick?.toLowerCase()) ? <span class="oper-badge" title={t("IRC operator")}><Icon name="userShield" size={16} /></span> : null;
}

// whereNow: for a nick clicked in a channel, null while they're in it; else
// { now } if they changed nick and the new one is here, or { left: true }.
function whereNow(buf, nick) {
	if (buf?.kind !== "channel" || !(buf.in ?? buf.joined) || !buf.users?.length) return null;
	const here = (n) => buf.users.some((u) => u.nick.toLowerCase() === n.toLowerCase());
	if (here(nick)) return null;
	let cur = nick;
	for (const m of state.history.get(buf.id)?.msgs || []) {
		if (m.type === "nick" && m.text && (m.nick || "").toLowerCase() === cur.toLowerCase()) cur = m.text;
	}
	return cur !== nick && here(cur) ? { now: cur } : { left: true };
}

function UserCard({ net, nick, where, buf }) {
	useEffect(() => { send({ type: "user_info", networkId: net.id, username: nick }); }, [net.id, nick]);
	const i = userInfo.value?.networkId === net.id && userInfo.value?.nick === nick ? userInfo.value : null;
	const pic = avatarURL(net, nick);
	return (
		<li class="user-card" role="presentation">
			{pic && <img class="user-card-pic" src={pic} alt="" referrerpolicy="no-referrer" />}
			<div class="user-card-nick">{nick}<Oper nick={nick} net={net} />
				{where?.left && <span class="user-card-gone" title={t("Not in this channel")}> → {t("left")}</span>}
				{where?.now && <span class="user-card-gone"> → {tx("now {nick}", { nick: <a href="#" onClick={(e) => { e.preventDefault(); e.stopPropagation(); openMenu(e, userMenu(buf, net, where.now)); }}>{where.now}</a> })}</span>}
			</div>
			{i?.host && <div class="user-card-line mono">({formatHost(i.host)})</div>}
			{i?.realname && <div class="user-card-line">{formatRealname(i.realname)}</div>}
			{i?.account && <div class="user-card-line">{tx("Logged in as {account}", { account: <strong>{i.account}</strong> })}</div>}
		</li>
	);
}

// Compose: "Send a message" box at the bottom of a nick's menu.
function Compose({ it, close }) {
	return (
		<li class="user-compose" role="presentation">
			<label>{t("Send a message:")}
				<input type="text" class="input" onKeyDown={(e) => {
					e.stopPropagation();
					if (e.key === "Escape") close();
					if (e.key === "Enter" && e.currentTarget.value.trim()) {
						send({ type: "input", bufferId: it.bufferId, text: `/msg ${it.nick} ${e.currentTarget.value}` });
						close();
					}
				}} />
			</label>
		</li>
	);
}

// what a mode means, only for the letters that mean the same on every network
function modeNotes(modes) {
	const [letters, ...args] = modes.split(" ");
	const nums = args.filter((a) => /^\d+$/.test(a)); // +l's number (a key can be one too)
	const limit = letters.indexOf("k") > letters.indexOf("l") ? nums[0] : nums[nums.length - 1];
	const notes = {
		n: t("No messages from outside the channel"),
		t: t("Only ops can change the topic"),
		i: t("Invite only"),
		m: t("Moderated: only voiced users and ops can speak"),
		s: t("Secret: hidden from channel lists"),
		k: t("Needs a key to join"),
		l: limit && t("Limited to {n} users", { n: limit }),
	};
	return [...letters].filter((c) => notes[c]).map((c) => [c, notes[c]]);
}

// ChannelModes: at the bottom of a channel's menu (IRCCloud style).
function ChannelModes({ id }) {
	useEffect(() => { send({ type: "chan_modes", bufferId: id }); }, [id]);
	const modes = chanModes.value[id];
	return (
		<li class="chan-modes" role="presentation">
			{t("Modes: {modes}", { modes: modes || "…" })}
			{modes && <ul>{modeNotes(modes).map(([c, note]) => <li key={c}>{note} ({c})</li>)}</ul>}
		</li>
	);
}
export const dialog = signal(null); // {title, text, button, onOk}
export const ui = signal({}); // {editTopic: bufferId, joinFor: networkId, editNetwork: networkId}

export function openMenu(e, items) {
	e.preventDefault();
	e.stopPropagation();
	// Shift+right-click keeps the browser menu, as in the PTirc webchat
	if (e.shiftKey && e.type === "contextmenu") return;
	const pos = e.type === "contextmenu" || e.clientX ? { x: e.clientX, y: e.clientY } : (() => {
		const r = e.currentTarget.getBoundingClientRect();
		return { x: r.left, y: r.bottom };
	})();
	menu.value = { ...pos, items };
}

// opts: check = label of a checkbox, field = label of a text box; onOk gets
// { check, field } with what was chosen.
export function confirmDialog(title, text, button, onOk, opts = {}) {
	dialog.value = { title, text, button, onOk, ...opts };
}

export function ContextMenu() {
	const m = menu.value;
	const ref = useRef();
	const [pos, setPos] = useState(null);
	const [active, setActiveItem] = useState(-1);
	const close = () => { menu.value = null; setPos(null); setActiveItem(-1); };

	useLayoutEffect(() => {
		if (!m || !ref.current) return;
		const { offsetWidth: w, offsetHeight: h } = ref.current; // not getBoundingClientRect: the opening animation shrinks that
		const x = Math.min(m.x, window.innerWidth - w - 4);
		const y = m.y + h > window.innerHeight ? Math.max(4, m.y - h) : m.y;
		setPos({ x: Math.max(4, x), y });
	}, [m]);
	// only once it's visible: a hidden element can't take the focus
	useLayoutEffect(() => { if (pos) ref.current?.focus(); }, [pos]);
	useEffect(() => {
		if (!m) return;
		const onResize = () => close();
		window.addEventListener("resize", onResize);
		return () => window.removeEventListener("resize", onResize);
	}, [m]);
	// the channel's modes arrived and the menu grew: keep it on the screen
	const modesNow = chanModes.value;
	useLayoutEffect(() => {
		if (!m || !pos || !ref.current) return;
		const y = Math.max(4, Math.min(pos.y, window.innerHeight - ref.current.offsetHeight - 4));
		const x = Math.max(4, Math.min(pos.x, window.innerWidth - ref.current.offsetWidth - 4)); // a scrollbar makes it wider
		if (y < pos.y || x < pos.x) setPos({ x, y });
	}, [modesNow]);
	if (!m) return null;

	const actionable = m.items.map((it, i) => (it.type ? -1 : i)).filter((i) => i >= 0);
	const run = (it) => { close(); it.action?.(); };
	const onKey = (e) => {
		const at = actionable.indexOf(active);
		if (e.key === "Escape") close();
		else if (e.key === "ArrowDown") setActiveItem(actionable[(at + 1) % actionable.length]);
		else if (e.key === "ArrowUp") setActiveItem(actionable[(at - 1 + actionable.length) % actionable.length]);
		else if (e.key === "Home") setActiveItem(actionable[0]);
		else if (e.key === "End") setActiveItem(actionable[actionable.length - 1]);
		else if (e.key === "Enter" && active >= 0) run(m.items[active]);
		else return;
		e.preventDefault();
	};
	return (
		<div id="context-menu-container" onClick={close} onContextMenu={(e) => { e.preventDefault(); close(); }}>
			<ul id="context-menu" ref={ref} role="menu" tabIndex="-1" onKeyDown={onKey} onClick={(e) => e.stopPropagation()}
				onContextMenu={(e) => { // a link or selected text in the card: the browser's own menu, to copy it
					const sel = getSelection();
					if (e.target.closest("a[href^=http]") || (!sel.isCollapsed && e.currentTarget.contains(sel.anchorNode))) e.stopPropagation();
				}}
				style={{ left: (pos?.x ?? 0) + "px", top: (pos?.y ?? 0) + "px", /* measured at 0,0: at the right edge it would shrink */ visibility: pos ? "visible" : "hidden" }}>
				{m.items.map((it, i) => it.type === "divider"
					? <li key={i} class="context-menu-divider" />
					: it.type === "card" ? <UserCard key={i} net={it.net} nick={it.nick} where={it.where} buf={it.buf} />
					: it.type === "modes" ? <ChannelModes key={i} id={it.id} />
					: it.type === "compose" ? <Compose key={i} it={it} close={close} />
					: <li key={i} role="menuitem" class={`context-menu-item ${i === active ? "active" : ""} ${it.title ? "title" : ""}`}
						onMouseEnter={() => setActiveItem(i)} onClick={() => run(it)}>
						<Icon name={it.icon} />{it.label}
					</li>)}
			</ul>
		</div>
	);
}

const focusSoon = (el) => el && setTimeout(() => el.focus()); // stable, or every redraw takes the focus

export function ConfirmDialog() {
	const d = dialog.value;
	if (!d) return null;
	const close = () => (dialog.value = null);
	return (
		<div class="modal" onClick={(e) => e.target === e.currentTarget && close()} onKeyDown={(e) => e.key === "Escape" && close()}>
			<form class="confirm" onSubmit={(e) => {
				e.preventDefault();
				const f = new FormData(e.currentTarget);
				close();
				d.onOk({ check: f.get("check") === "on", field: (f.get("field") || "").trim() });
			}}>
				<h2>{d.title}</h2>
				<p>{d.text}</p>
				{d.field && <label class="confirm-field">{d.field}<input class="input" name="field" maxLength="300" autocomplete="off" ref={focusSoon} /></label>}
				{d.check && <label class="confirm-check"><input type="checkbox" name="check" /> {d.check}</label>}
				<div class="actions">
					<button type="button" onClick={close}>{t("Cancel")}</button>
					<button type="submit" class="primary danger" autofocus={!d.field}>{d.button}</button>
				</div>
			</form>
		</div>
	);
}

const input = (bufferId, text) => {
	noteWhois(state.networks.find((n) => n.buffers.some((b) => b.id === bufferId)), text);
	send({ type: "input", bufferId, text });
};

// ---- menus (labels and order follow TheLounge's contextMenu.ts) ----

export function channelMenu(buf, net) {
	const GUEST_HIDE = new Set([t("Edit this network…"), t("Move up"), t("Move down"), t("Raw buffer"), t("Download logs…"), t("Allow private messages"), t("Block private messages"), t("Blocked users…"), t("Ignored users…"), t("Pin to top"), t("Unpin")]);
	const typeIcon = { server: "network", channel: "chan", query: "query" }[buf.kind];
	const items = [
		{ label: buf.kind === "server" ? net.name : buf.name, icon: typeIcon, title: true, action: () => setActive(buf.id) },
		{ type: "divider" },
	];
	if (buf.kind === "server") {
		if (hasUnread(net)) items.push({ label: t("Mark network as read"), icon: "check", action: () => markAllRead(net) });
		if (state.networks.length > 1 && hasUnread()) items.push({ label: t("Mark all as read"), icon: "checkAll", action: () => markAllRead() });
		items.push(
			{ label: t("Edit this network…"), icon: "edit", action: () => (ui.value = { ...ui.value, editNetwork: net.id }) },
			{ label: t("Join a channel…"), icon: "plus", action: () => (ui.value = { ...ui.value, joinFor: net.id }) },
			{ label: t("List all channels"), icon: "list", action: () => input(buf.id, "/list") },
			...(net.connected && net.register ? [{ label: t("Register an account…"), icon: "userPlus", action: () => (regWindow.value = { net: net.id }) }] : []),
			net.pmBlock
				? { label: t("Allow private messages"), icon: "query", action: () => send({ type: "network_pmblock", networkId: net.id, muted: false }) }
				: { label: t("Block private messages"), icon: "ignore", action: () => send({ type: "network_pmblock", networkId: net.id, muted: true }) },
			{ label: t("Blocked users…"), icon: "list", action: () => (pmWindow.value = net.id) },
			{ label: t("Ignored users…"), icon: "ignore", action: () => (ignoreWindow.value = net.id) },
			{ label: t("Raw buffer"), icon: "terminal", action: () => openRaw(net.id) },
			{ label: t("Download logs…"), icon: "download", action: () => (exportWindow.value = { net: net.id }) },
			net.connected
				? { label: t("Disconnect"), icon: "disconnect", action: () => input(buf.id, "/disconnect") }
				: net.active
					? { label: t("Cancel connecting"), icon: "disconnect", action: () => input(buf.id, "/disconnect") }
					: { label: t("Connect"), icon: "connect", action: () => input(buf.id, "/connect") },
		);
	}
	// a channel we're not actually in (ban, failed join, kicked, parted):
	// offer to join it, like other clients, and drop what needs being in it
	const out = buf.kind === "channel" && net.connected && !(buf.in ?? buf.joined);
	if (out) items.splice(2, 0, { label: t("Join channel"), icon: "plus", action: () => { setActive(buf.id); input(buf.id, "/join " + buf.name); } });
	if (buf.kind === "channel" && !out) {
		items.push(
			{ label: t("Edit topic"), icon: "edit", action: () => { setActive(buf.id); ui.value = { ...ui.value, editTopic: buf.id }; } },
			{ label: t("List banned users"), icon: "list", action: () => input(buf.id, "/banlist") },
		);
	}
	if (buf.kind === "query") {
		items.push({ label: t("User information"), icon: "info", action: () => { setActive(buf.id); input(buf.id, "/wii " + buf.name); } });
	}
	if (buf.kind !== "server") {
		items.push({ label: t("Clear history"), icon: "trash", action: () => confirmDialog(t("Clear history"),
			t("Are you sure you want to clear history for {name}? This cannot be undone.", { name: buf.name }), t("Clear history"),
			() => send({ type: "history_clear", bufferId: buf.id })) });
	}
	if (buf.kind !== "server") {
		items.push({ label: buf.pinned ? t("Unpin") : t("Pin to top"), icon: "pin", action: () => send({ type: "pin", bufferId: buf.id, muted: !buf.pinned }) });
	}
	items.push({ label: { server: buf.muted ? t("Unmute network") : t("Mute network"), channel: buf.muted ? t("Unmute channel") : t("Mute channel"), query: buf.muted ? t("Unmute conversation") : t("Mute conversation") }[buf.kind], icon: "mute", action: () => send({ type: "mute", bufferId: buf.id, muted: !buf.muted }) });
	if (buf.kind === "server") {
		const i = state.networks.findIndex((n) => n.id === net.id);
		if (i > 0) items.push({ label: t("Move up"), icon: "up", action: () => moveNetwork(net.id, state.networks[i - 1].id, false) });
		if (i >= 0 && i < state.networks.length - 1) items.push({ label: t("Move down"), icon: "down", action: () => moveNetwork(net.id, state.networks[i + 1].id, true) });
		items.push({ label: t("Remove"), icon: "close", action: () => confirmDialog(t("Remove network"),
			t("Are you sure you want to quit and remove {name}? This cannot be undone.", { name: net.name }), t("Remove network"),
			() => send({ type: "network_remove", networkId: net.id })) });
	} else {
		items.push({ label: buf.kind === "channel" && !out ? t("Leave") : t("Close"), icon: "close", action: () => closeBuffer(buf) });
	}
	if (buf.kind === "channel" && !out && net.connected) items.push({ type: "divider" }, { type: "modes", id: buf.id });
	// guests: no bouncer behind them, so nothing that needs one
	return guestMode ? items.filter((i) => !GUEST_HIDE.has(i.label)) : items;
}

// closing also deletes the buffer's history (guests have none stored)
export function closeBuffer(buf) {
	const name = buf.name, close = () => send({ type: "close", bufferId: buf.id });
	if (buf.kind === "query") {
		confirmDialog(t("Close conversation"), guestMode ? t("Close the conversation with {name}?", { name })
			: t("Close the conversation with {name}? Its history is deleted too.", { name }), t("Close"), close);
	} else if (buf.in ?? buf.joined) {
		confirmDialog(t("Leave channel"), guestMode ? t("Are you sure you want to leave {name}?", { name })
			: t("Leave {name}? Its history is deleted too.", { name }), t("Leave"), close);
	} else if (!guestMode) {
		confirmDialog(t("Close channel"), t("Close {name}? Its history is deleted too.", { name }), t("Close"), close);
	} else close();
}

// whole labels per prefix, so translators get full phrases; {mode} is the mode letter
const MODE_LABELS = () => ({
	"~": [t("Give owner (+{mode})"), t("Revoke owner (-{mode})")],
	"&": [t("Give admin (+{mode})"), t("Revoke admin (-{mode})")],
	"@": [t("Give operator (+{mode})"), t("Revoke operator (-{mode})")],
	"%": [t("Give half-op (+{mode})"), t("Revoke half-op (-{mode})")],
	"+": [t("Give voice (+{mode})"), t("Revoke voice (-{mode})")],
});

// userMenu: `buf` is the buffer the menu was opened from (channel or query).
export function userMenu(buf, net, nick) {
	const withCompose = (items) => nick.toLowerCase() === (net.currentNick || "").toLowerCase() ? items
		: [...items, { type: "divider" }, { type: "compose", nick, bufferId: buf.id }];
	const whois = () => {
		const q = net.buffers.find((b) => b.kind === "query" && b.name.toLowerCase() === nick.toLowerCase());
		if (q) setActive(q.id);
		input(buf.id, "/wii " + nick);
	};
	const items = [
		{ type: "card", net, nick, buf, where: whereNow(buf, nick) },
		{ type: "divider" },
		{ label: t("User information"), icon: "info", action: whois },
		{ label: t("Direct messages"), icon: "query", action: () => {
			const q = net.buffers.find((b) => b.kind === "query" && b.name.toLowerCase() === nick.toLowerCase());
			if (q) setActive(q.id);
			else { pendingQuery = nick.toLowerCase(); input(buf.id, "/query " + nick); }
		} },
	];
	if (nick.toLowerCase() !== (net.currentNick || "").toLowerCase()) {
		if (slapOn() && buf.kind !== "server") items.push({ label: t("Slap"), icon: "slap", action: () => trySlap(buf.id, "/slap " + nick) });
		const quiet = (settings.value.highlightIgnoreNicks || "").split(/[\s,]+/).filter(Boolean);
		const others = quiet.filter((x) => x.toLowerCase() !== nick.toLowerCase());
		items.push(others.length < quiet.length
			? { label: t("Let them highlight me"), icon: "at", action: () => setSetting("highlightIgnoreNicks", others.join(", ")) }
			: { label: t("Never highlight from them"), icon: "mute", action: () => setSetting("highlightIgnoreNicks", [...quiet, nick].join(", ")) });
		if (!guestMode) items.push({ label: t("Ignore user"), icon: "ignore", action: () => send({ type: "ignore_add", networkId: net.id, mask: nick }) });
	}
	if (net.pmBlock) {
		items.push(isAllowed(net, nick)
			? { label: t("Revoke private messages"), icon: "ignore", action: () => send({ type: "pm_revoke", networkId: net.id, username: nick }) }
			: { label: t("Allow private messages"), icon: "query", action: () => send({ type: "pm_allow", networkId: net.id, username: nick }) });
	}
	if (buf.kind !== "channel") return withCompose(items);

	const syms = net.prefixSyms || "@+";
	const modes = net.prefixModes || "ov";
	const me = (buf.users || []).find((u) => u.nick.toLowerCase() === (net.currentNick || "").toLowerCase());
	const target = (buf.users || []).find((u) => u.nick.toLowerCase() === nick.toLowerCase());
	const mine = me?.prefix?.[0];
	if (!mine) return withCompose(items);
	// ~ and @ may act on their own level, the others only below (TL's compare())
	const can = (p1, p2) => ("~@".includes(p1) ? syms.indexOf(p1) <= syms.indexOf(p2) : syms.indexOf(p1) < syms.indexOf(p2));
	const labels = MODE_LABELS();
	for (let i = 0; i < syms.length; i++) {
		const sym = syms[i], mode = modes[i], name = labels[sym];
		if (!name || !can(mine, sym)) continue;
		const has = target?.prefix?.includes(sym);
		items.push(has
			? { label: name[1].replace("{mode}", mode), icon: "minus", action: () => input(buf.id, `/mode -${mode} ${nick}`) }
			: { label: name[0].replace("{mode}", mode), icon: "plus", action: () => input(buf.id, `/mode +${mode} ${nick}`) });
	}
	const kickLevel = syms.includes("%") ? "%" : "@";
	if (syms.indexOf(mine) <= syms.indexOf(kickLevel)) {
		if (!target?.prefix || can(mine, target.prefix[0])) {
			items.push({ label: t("Kick"), icon: "kick", action: () => input(buf.id, "/kick " + nick) });
		}
	}
	return withCompose(items);
}

// After "Direct messages" or /join creates a buffer, switch to it once it appears.
export let pendingQuery = "";
const pendingJoin = new Set(); // "netId name" lowercased
export function expectJoin(net, names) {
	for (let c of names.split(",")) {
		c = c.trim();
		if (!c) continue;
		if (!/^[#&!+]/.test(c)) c = "#" + c;
		const existing = net.buffers.find((b) => b.kind === "channel" && b.name.toLowerCase() === c.toLowerCase());
		if (existing) setActive(existing.id);
		else pendingJoin.add(net.id + " " + c.toLowerCase());
	}
}
export function expectQuery(net, nick) {
	const q = net.buffers.find((b) => b.kind === "query" && b.name.toLowerCase() === nick.toLowerCase());
	if (q) setActive(q.id);
	else pendingQuery = nick.toLowerCase();
}
export function consumePendingQuery(buffer, netId) {
	if (pendingQuery && buffer.kind === "query" && buffer.name.toLowerCase() === pendingQuery) {
		pendingQuery = "";
		setActive(buffer.id);
	}
	const key = netId + " " + buffer.name.toLowerCase();
	if (buffer.kind === "channel" && pendingJoin.delete(key)) setActive(buffer.id);
}

export function inlineChannelMenu(net, fromBuf, chan) {
	const existing = net.buffers.find((b) => b.kind === "channel" && b.name.toLowerCase() === chan.toLowerCase());
	if (existing && (existing.in ?? existing.joined)) {
		return [{ label: t("Go to channel"), icon: "chan", action: () => setActive(existing.id) }];
	}
	return [{ label: t("Join channel"), icon: "plus", action: () => { if (existing) setActive(existing.id); input(fromBuf.id, "/join " + chan); } }];
}

