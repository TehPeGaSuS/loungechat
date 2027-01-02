import { Logo } from "./brand.jsx";
import { useEffect, useRef, useState } from "preact/hooks";
import { state, activeId, setActive, send, collapsed, toggleCollapsed, logout, guestMode, moveNetwork } from "./state.js";
import { quitGuest } from "./guest.js";
import { moreNets } from "./guestpage.jsx";
import { Icon } from "./icons.jsx";
import { PasswordInput } from "./password.jsx";
import { t, tn } from "./i18n.js";
import { requests } from "./requests.jsx";
import { openMenu, channelMenu, closeBuffer, expectJoin, ui } from "./contextmenu.jsx";
import { rawOpen, RawItem } from "./rawlog.jsx";
import { settings } from "./settings.jsx";
import { avatarSrc } from "./avatars.jsx";
import { stripIRC } from "./format.jsx";
import { Radio, radioOn } from "./radio.jsx";
import { longPress } from "./longpress.js";

const badge = (n) => (n > 999 ? "999+" : n);

// showCount: the unread number per Settings → Unread counts; mentions always
// count (unless muted, where they never did).
function showCount(buf) {
	const m = settings.value.unreadCounts || "all";
	if (buf.highlights > 0 && !buf.muted) return true;
	return m === "all" || m === "dots" || (m === "unmuted" && !buf.muted);
}

// TLSState: the icon after a network's name, one colour each. Shields mean
// security only: TLS check (green), TLS with certificate checks skipped
// exclamation mark (yellow), plaintext x (red). Connecting or waiting to
// reconnect: spinning arrows (plain text colour; red after a failed
// connection, like IRCCloud); disconnected: unplugged (grey).
function TLSState({ net }) {
	const [icon, title] = !net.connected && net.active ? ["refresh", net.failed ? t("Connection failed, retrying…") : t("Connecting…")]
		: !net.connected ? ["unplug", t("Not connected")]
		: !net.secure ? ["shieldX", t("Unencrypted connection: others on the path can read it")]
		: net.tlsInsecure ? ["shieldAlert", t("Encrypted, but the server certificate isn't checked: an impostor could be in the middle")]
		: ["shieldCheck", t("Encrypted connection (TLS)")];
	return <span class={`tls-state ${icon === "refresh" ? "spin" : ""}`} title={title}><Icon name={icon} class="state" /></span>;
}

function Item({ net, buf, active, onPick, filtering }) {
	const lobby = buf.kind === "server";
	// not in the channel right now (left, kicked, banned, join failed) or network down: grey
	const out = buf.kind === "channel" && net.connected && !(buf.in ?? buf.joined);
	const cls = ["channel-list-item", active && "active", out && "parted-channel", (buf.presence === "away" || buf.presence === "offline") && `is-${buf.presence}`, !lobby && !net.connected && "net-down",
		// Hide counts: IRCCloud's activity bar on the left instead of a number
		buf.unread > 0 && !buf.muted && settings.value.unreadCounts === "none" && "activity-bar",
		buf.pinned && "is-pinned", buf.ignored && "is-ignored", buf.unread && "has-unread", buf.highlights && "has-highlight", buf.muted && "is-muted",
		lobby && !net.connected && (net.active ? (net.failed ? "connecting net-failed" : "connecting") : "not-connected"), lobby && net.connected && (!net.secure ? "not-secure" : net.tlsInsecure ? "tls-unverified" : "is-secure")].filter(Boolean).join(" ");
	const name = lobby ? net.name : buf.name;
	return (
		<div class={cls} data-type={buf.kind} role="tab" aria-selected={active} title={name}
			onClick={() => onPick(buf.id)} onContextMenu={(e) => openMenu(e, channelMenu(buf, net))}>
			{lobby && !filtering ? (
				net.buffers.length > 1
					? <button class="collapse-network" aria-expanded={!collapsed.has(net.id)} aria-label={t("Collapse")}
						onClick={(e) => { e.stopPropagation(); toggleCollapsed(net.id); }}><Icon name="caret" /></button>
					: <span class="collapse-network" />
			) : <Icon name={{ server: "network", channel: "chan", query: "query" }[buf.kind]} class="type" />}
			{lobby && net.icon && <img class="net-icon" src={avatarSrc(net.icon)} alt="" loading="lazy" onError={(e) => { e.currentTarget.hidden = true; }} />}
			<span class="name">{name}</span>
			{lobby && <TLSState net={net} />}
			{buf.pinned > 0 && !lobby && <span title={t("Pinned")}><Icon name="pin" class="state flag" /></span>}
			{buf.muted && <span title={t("Muted")}><Icon name="mute" class="state flag" /></span>}
			{buf.ignored && <span title={t("You are ignoring {mask}", { mask: stripIRC(buf.ignored) })}><Icon name="eyeOff" class="state flag" /></span>}
			{out && <span title={buf.joined ? t("Not in this channel") : t("Not currently joined")}><Icon name="disconnect" class="state" /></span>}
			{buf.unread > 0 && showCount(buf) && (settings.value.unreadCounts === "dots"
				// TheLounge's custom-CSS trick as a setting: a dot, coloured for mentions
				? <span class={`badge dot ${buf.highlights && !buf.muted ? "highlight" : ""}`} title={String(buf.highlights || buf.unread)} />
				: <span class={`badge ${buf.highlights && !buf.muted ? "highlight" : ""}`}>{badge(buf.highlights || buf.unread)}</span>)}
			{lobby && !filtering ? (
				<button class={`add-channel ${ui.value.joinFor === net.id ? "opened" : ""}`} title={t("Join a channel…")}
					onClick={(e) => { e.stopPropagation(); ui.value = { ...ui.value, joinFor: ui.value.joinFor === net.id ? null : net.id }; }}>
					<Icon name="plus" />
				</button>
			) : !lobby && !filtering && (
				<button class="close" title={buf.kind === "channel" ? t("Leave") : t("Close")} onClick={(e) => { e.stopPropagation(); closeBuffer(buf); }}>
					<Icon name="close" />
				</button>
			)}
		</div>
	);
}

// not an inline ref: that one runs again on every redraw and would steal the focus back
const focusSoon = (el) => el && setTimeout(() => el.focus());

function JoinChannel({ net }) {
	const close = () => (ui.value = { ...ui.value, joinFor: null });
	const serverBuf = net.buffers.find((b) => b.kind === "server");
	const submit = (e) => {
		e.preventDefault();
		const f = new FormData(e.target);
		let chan = f.get("channel").trim();
		if (!/^[#&!+]/.test(chan)) chan = "#" + chan;
		expectJoin(net, chan);
		send({ type: "input", bufferId: serverBuf.id, text: `/join ${chan} ${f.get("key")}`.trim() });
		close();
	};
	return (
		<form class="join-form" autocomplete="off" onSubmit={submit} onKeyDown={(e) => e.key === "Escape" && close()}>
			<input name="channel" placeholder={t("Channel")} pattern="[^\s]+" maxLength="200" required autofocus
				ref={focusSoon} title={t("The channel name may not contain spaces")} />
			<PasswordInput class="" name="key" placeholder={t("Password (optional)")} pattern="[^\s]+" maxLength="200" autocomplete="new-password" />
			<button class="btn btn-small">{t("Join")}</button>
		</form>
	);
}

function JumpTo({ onPick }) {
	const [q, setQ] = useState("");
	const [sel, setSel] = useState(0);
	const ref = useRef();
	useEffect(() => {
		const onKey = (e) => { // Ctrl+K / Cmd+K, as in TL
			if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") { e.preventDefault(); ref.current?.focus(); }
		};
		document.addEventListener("keydown", onKey);
		return () => document.removeEventListener("keydown", onKey);
	}, []);
	const results = [];
	if (q) {
		const needle = q.toLowerCase();
		for (const net of state.networks) for (const b of net.buffers) {
			const name = b.kind === "server" ? net.name : b.name;
			if (name.toLowerCase().includes(needle)) results.push({ net, b });
		}
	}
	const pick = (id) => { setQ(""); ref.current.blur(); onPick(id); };
	const onKey = (e) => {
		if (e.key === "ArrowDown") setSel(Math.min(sel + 1, results.length - 1));
		else if (e.key === "ArrowUp") setSel(Math.max(sel - 1, 0));
		else if (e.key === "Enter" && results[sel]) pick(results[sel].b.id);
		else if (e.key === "Escape") { setQ(""); ref.current.blur(); }
		else return;
		e.preventDefault();
	};
	return (
		<>
			<div class="jump-to-input">
				<Icon name="search" />
				<input ref={ref} type="search" value={q} placeholder={t("Jump to...")} aria-label={t("Search among the channel list")}
					onInput={(e) => { setQ(e.target.value); setSel(0); }} onKeyDown={onKey} />
			</div>
			{q && (
				<div class="jump-to-results">
					{results.length ? results.map(({ net, b }, i) => (
						<div key={b.id} onMouseEnter={() => setSel(i)}>
							<Item net={net} buf={b} active={i === sel} onPick={pick} filtering />
						</div>
					)) : <div class="no-results">{t("No results found.")}</div>}
				</div>
			)}
		</>
	);
}

// Networks are reordered by dragging their row (the network's name); the
// order is saved for the account. Only with a mouse: a long-press opens the
// menu, and "Reorder networks…" in it does the same (reorder.jsx).
let dragNet = null;
let touched = false; // the last press was a finger (a laptop can have both)
// dropAt finds where a dragged network would land for pointer height y:
// before the first network whose middle is below y, else after the last.
// The whole sidebar is the drop zone, so dropping in the empty space below
// the list puts it last.
function dropAt(y) {
	const els = [...document.querySelectorAll("#sidebar .networks > .network[data-net]")];
	for (const el of els) {
		const r = el.getBoundingClientRect();
		if (y < r.top + r.height / 2) return { id: Number(el.dataset.net), after: false };
	}
	return els.length ? { id: Number(els[els.length - 1].dataset.net), after: true } : null;
}

// topOf: where the list becomes visible, under the radio that stays on top.
const topOf = (sc) => Math.max(sc.getBoundingClientRect().top, sc.querySelector(".radio")?.getBoundingClientRect().bottom ?? 0);

export function Sidebar({ onPick, onConnect, onSettings }) {
	const waiting = state.admin && requests.value.on ? requests.value.open : 0;
	const [drop, setDrop] = useState(null); // {id, after}
	// IRCCloud-style: a red edge when a mention is scrolled out of view
	const scroller = useRef(null);
	const [hidden, setHidden] = useState({ up: false, down: false });
	const checkHidden = () => {
		const sc = scroller.current;
		if (!sc) return;
		const box = sc.getBoundingClientRect();
		const top = topOf(sc);
		let up = false, down = false;
		for (const el of sc.querySelectorAll(".has-highlight:not(.is-muted)")) {
			const r = el.getBoundingClientRect();
			const mid = (r.top + r.bottom) / 2; // more than half out of view counts as hidden
			if (mid < top) up = true;
			else if (mid > box.bottom) down = true;
		}
		if (up !== hidden.up || down !== hidden.down) setHidden({ up, down });
	};
	useEffect(checkHidden);
	useEffect(() => {
		const ro = new ResizeObserver(() => checkHidden());
		if (scroller.current) ro.observe(scroller.current);
		return () => ro.disconnect();
	}, []);
	const jumpHidden = (dir) => {
		const sc = scroller.current, box = sc.getBoundingClientRect();
		const els = [...sc.querySelectorAll(".has-highlight:not(.is-muted)")];
		const mid = (e) => { const r = e.getBoundingClientRect(); return (r.top + r.bottom) / 2; };
		const el = dir === "up" ? els.reverse().find((e) => mid(e) < topOf(sc)) : els.find((e) => mid(e) > box.bottom);
		el?.scrollIntoView({ block: "center", behavior: "smooth" });
	};
	const side = useRef(null);
	useEffect(() => longPress(side.current, (target, x, y) => {
		const row = target.closest(".channel-list-item");
		if (!row) return false;
		row.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: x, clientY: y }));
	}), []);
	const canDrag = !guestMode && state.networks.length > 1 && !matchMedia("(pointer: coarse)").matches;
	return (
		<aside id="sidebar" ref={side} onPointerDown={(e) => { touched = e.pointerType === "touch"; }}
			onDragOver={(e) => {
				if (dragNet == null) return;
				e.preventDefault();
				e.dataTransfer.dropEffect = "move";
				const d = dropAt(e.clientY);
				if (d?.id !== drop?.id || d?.after !== drop?.after) setDrop(d);
			}}
			onDragLeave={(e) => { if (!e.currentTarget.contains(e.relatedTarget)) setDrop(null); }}
			onDrop={(e) => {
				if (dragNet == null) return;
				e.preventDefault();
				const d = dropAt(e.clientY);
				if (d) moveNetwork(dragNet, d.id, d.after);
				dragNet = null;
				setDrop(null);
			}}>
			{hidden.up && <div class="hl-edge up" onClick={() => jumpHidden("up")} />}
			<div class="scrollable-area" ref={scroller} onScroll={checkHidden}>
				<div class="logo-container"><Logo /></div>
				{radioOn() && <Radio />}
				{state.networks.length === 0 ? (
					<div class="empty">{t("You are not connected to any networks yet.")}</div>
				) : (
					<div role="navigation" aria-label={t("Network and Channel list")}>
						<JumpTo onPick={onPick} />
						<div class="networks">
							{state.networks.map((net) => {
								const lobby = net.buffers.find((b) => b.kind === "server");
								const isCollapsed = collapsed.has(net.id);
								return (
									<div key={net.id} class={`network ${isCollapsed ? "collapsed" : ""} ${net.connected ? "" : "not-connected"} ${drop?.id === net.id ? (drop.after ? "drop-after" : "drop-before") : ""}`} data-net={net.id}>
										{lobby && <div draggable={canDrag} title={canDrag ? t("Drag to reorder networks") : undefined}
											onDragStart={(e) => { if (touched) { e.preventDefault(); return; } dragNet = net.id; e.dataTransfer.effectAllowed = "move"; e.dataTransfer.setData("text/plain", net.name); }}
											onDragEnd={() => { dragNet = null; setDrop(null); }}>
											<Item net={net} buf={lobby} active={lobby.id === activeId.value} onPick={onPick} />
										</div>}
										{rawOpen.value.includes(net.id) && <RawItem net={net} onPick={onPick} />}
										{ui.value.joinFor === net.id && <JoinChannel net={net} />}
										<div class="channels">
											{net.buffers.filter((b) => b.kind !== "server")
												.filter((b) => !isCollapsed || b.id === activeId.value || b.highlights > 0)
												.map((b) => <Item key={b.id} net={net} buf={b} active={b.id === activeId.value} onPick={onPick} />)}
										</div>
									</div>
								);
							})}
						</div>
					</div>
				)}
			</div>
			<div class="hl-edge-anchor">{hidden.down && <div class="hl-edge down" onClick={() => jumpHidden("down")} />}</div>
			<footer id="footer">
				{(!guestMode || moreNets()) && <button class={`icon ${ui.value.connect ? "active" : ""}`} title={t("Connect to network")} onClick={onConnect}><Icon name="plus" size={18} /></button>}
				<button class={`icon ${ui.value.settings ? "active" : ""}`} title={waiting ? tn(waiting, "Settings ({n} account request waiting)", "Settings ({n} account requests waiting)") : t("Settings")} onClick={onSettings}><Icon name="settings" size={18} />{waiting > 0 && <span class="count">{waiting}</span>}</button>
				<button class={`icon ${ui.value.help ? "active" : ""}`} title={t("Help")} onClick={() => { ui.value = { ...ui.value, help: !ui.value.help, settings: false, connect: false, editNetwork: null }; if (window.innerWidth <= 768) document.body.classList.remove("menu-open"); }}><Icon name="help" size={18} /></button>
				{guestMode
					? <button class="icon" title={t("Quit and leave")} onClick={quitGuest}><Icon name="logout" size={18} /></button>
					: <button class="icon" title={t("Sign out ({user})", { user: state.username })} onClick={logout}><Icon name="logout" size={18} /></button>}
			</footer>
		</aside>
	);
}
