import { render } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { tick, auth, connState, activeId, lastError, state, findBuffer, getHistory, loadHistory,
	setActive, send, login, logout, boot, markRead } from "./state.js";
import { formatIRC, nickColour } from "./format.jsx";
import "./style.css";

function Login() {
	const [err, setErr] = useState("");
	const [busy, setBusy] = useState(false);
	const submit = async (e) => {
		e.preventDefault();
		const f = new FormData(e.target);
		setBusy(true);
		setErr("");
		try { await login(f.get("username"), f.get("password")); } catch (x) { setErr(x.message); }
		setBusy(false);
	};
	return (
		<form class="login" onSubmit={submit}>
			<h1>LoungeChat</h1>
			<input name="username" placeholder="Username" autocomplete="username" required autofocus />
			<input name="password" type="password" placeholder="Password" autocomplete="current-password" required />
			{err && <p class="err">{err}</p>}
			<button disabled={busy}>Log in</button>
		</form>
	);
}

function Sidebar({ onPick, onAddNetwork }) {
	return (
		<nav class="sidebar">
			<div class="networks">
				{state.networks.map((net) => (
					<section key={net.id} class={net.connected ? "" : "offline"}>
						{net.buffers.map((b) => (
							<button key={b.id}
								class={`buf ${b.kind} ${b.id === activeId.value ? "active" : ""} ${b.kind === "channel" && !b.joined ? "parted" : ""}`}
								onClick={() => onPick(b.id)}>
								<span class="name">{b.kind === "server" ? net.name : b.name}</span>
								{b.highlights > 0 ? <span class="badge hl">{b.highlights}</span>
									: b.unread > 0 && <span class="badge">{b.unread}</span>}
							</button>
						))}
					</section>
				))}
			</div>
			<footer>
				<button onClick={onAddNetwork} title="Add network">＋ Network</button>
				<button onClick={logout} title={`Log out ${state.username}`}>Log out</button>
			</footer>
		</nav>
	);
}

const time = (ms) => new Date(ms).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
const day = (ms) => new Date(ms).toDateString();

function Line({ m }) {
	const nick = m.nick && <span class="nick" style={{ color: nickColour(m.nick) }}>{m.nick}</span>;
	let body;
	switch (m.type) {
		case "message": body = <><span class="from">{nick}</span><span class="text">{formatIRC(m.text)}</span></>; break;
		case "notice": body = <><span class="from">-{nick}-</span><span class="text">{formatIRC(m.text)}</span></>; break;
		case "action": body = <><span class="from">*</span><span class="text">{nick} {formatIRC(m.text)}</span></>; break;
		case "join": body = <><span class="from">→</span><span class="text">{nick} <span class="host">({m.text})</span> joined</span></>; break;
		case "part": body = <><span class="from">←</span><span class="text">{nick} left{m.text && <> ({formatIRC(m.text)})</>}</span></>; break;
		case "quit": body = <><span class="from">←</span><span class="text">{nick} quit{m.text && <> ({formatIRC(m.text)})</>}</span></>; break;
		case "kick": {
			const [victim, ...reason] = m.text.split(" ");
			body = <><span class="from">←</span><span class="text">{nick} kicked {victim}{reason.length > 0 && <> ({formatIRC(reason.join(" "))})</>}</span></>;
			break;
		}
		case "nick": body = <><span class="from">•</span><span class="text">{nick} is now known as <span style={{ color: nickColour(m.text) }}>{m.text}</span></span></>; break;
		case "topic": body = <><span class="from">•</span><span class="text">{nick} changed the topic to: {formatIRC(m.text)}</span></>; break;
		case "mode": body = <><span class="from">•</span><span class="text">{nick} sets mode {m.text}</span></>; break;
		case "ctcp": body = <><span class="from">•</span><span class="text">CTCP from {nick}: {m.text}</span></>; break;
		default: body = <><span class="from">!</span><span class="text">{formatIRC(m.text)}</span></>;
	}
	return (
		<div class={`line t-${m.type} ${m.highlight ? "highlight" : ""} ${m.self ? "self" : ""}`}>
			<time title={new Date(m.time).toLocaleString()}>{time(m.time)}</time>
			{body}
		</div>
	);
}

function Messages({ bufferId }) {
	const ref = useRef();
	const stick = useRef(true);
	const prevHeight = useRef(0);
	const h = getHistory(bufferId);

	useLayoutEffect(() => { stick.current = true; }, [bufferId]);
	useLayoutEffect(() => {
		const el = ref.current;
		if (!el) return;
		if (stick.current) el.scrollTop = el.scrollHeight;
		else if (prevHeight.current && el.scrollHeight > prevHeight.current && el.scrollTop < 50) {
			el.scrollTop += el.scrollHeight - prevHeight.current; // keep position after loading older
		}
		prevHeight.current = el.scrollHeight;
	});
	const onScroll = () => {
		const el = ref.current;
		stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 30;
		if (el.scrollTop < 100 && h.more && h.loaded) loadHistory(bufferId);
		if (stick.current && h.msgs.length) markRead(bufferId, h.msgs[h.msgs.length - 1].id);
	};

	let lastDay = "";
	return (
		<div class="messages" ref={ref} onScroll={onScroll}>
			{h.loaded && h.more && <button class="more" onClick={() => loadHistory(bufferId)}>Load older messages</button>}
			{!h.loaded && <p class="loading">Loading…</p>}
			{h.msgs.map((m) => {
				const out = [];
				const d = day(m.time);
				if (d !== lastDay) {
					lastDay = d;
					out.push(<div class="day" key={"d" + m.id}><span>{d}</span></div>);
				}
				out.push(<Line key={m.id} m={m} />);
				return out;
			})}
		</div>
	);
}

function UserList({ buf, onQuery }) {
	const rank = (p) => (p ? "~&@%+".indexOf(p[0]) : 9);
	const users = [...(buf.users || [])].sort((a, b) => {
		const ra = rank(a.prefix) < 0 ? 8 : rank(a.prefix), rb = rank(b.prefix) < 0 ? 8 : rank(b.prefix);
		return ra - rb || a.nick.localeCompare(b.nick, undefined, { sensitivity: "base" });
	});
	return (
		<aside class="users">
			<header>{users.length} users</header>
			{users.map((u) => (
				<button key={u.nick} onDblClick={() => onQuery(u.nick)}>
					<span class="prefix">{u.prefix?.[0]}</span>
					<span style={{ color: nickColour(u.nick) }}>{u.nick}</span>
				</button>
			))}
		</aside>
	);
}

function Input({ bufferId, nicks }) {
	const ref = useRef();
	const histRef = useRef({ list: [], pos: -1 });
	const tabRef = useRef(null);
	useEffect(() => { ref.current?.focus(); }, [bufferId]);

	const submit = () => {
		const text = ref.current.value;
		if (!text.trim()) return;
		send({ type: "input", bufferId, text });
		const hh = histRef.current;
		hh.list.push(text);
		if (hh.list.length > 100) hh.list.shift();
		hh.pos = -1;
		ref.current.value = "";
		resize();
	};
	const resize = () => {
		const el = ref.current;
		el.style.height = "auto";
		el.style.height = Math.min(el.scrollHeight, 160) + "px";
	};
	const onKey = (e) => {
		const el = ref.current;
		if (e.key === "Enter" && !e.shiftKey) {
			e.preventDefault();
			submit();
			return;
		}
		if (e.key === "Tab") {
			e.preventDefault();
			// nick completion; repeated Tab cycles
			const t = tabRef.current;
			if (t && el.value === t.result) {
				t.i = (t.i + 1) % t.matches.length;
			} else {
				const before = el.value.slice(0, el.selectionStart);
				const word = before.split(/\s/).pop();
				if (!word) return;
				const matches = nicks.filter((n) => n.toLowerCase().startsWith(word.toLowerCase()));
				if (!matches.length) return;
				tabRef.current = { matches, i: 0, base: before.slice(0, before.length - word.length), after: el.value.slice(el.selectionStart) };
			}
			const tt = tabRef.current;
			const suffix = tt.base === "" ? ": " : " ";
			el.value = tt.base + tt.matches[tt.i] + suffix + tt.after.trimStart();
			tt.result = el.value;
			return;
		}
		const hh = histRef.current;
		if (e.key === "ArrowUp" && !el.value.slice(0, el.selectionStart).includes("\n") && hh.list.length) {
			e.preventDefault();
			hh.pos = hh.pos < 0 ? hh.list.length - 1 : Math.max(0, hh.pos - 1);
			el.value = hh.list[hh.pos];
		} else if (e.key === "ArrowDown" && hh.pos >= 0) {
			e.preventDefault();
			hh.pos++;
			el.value = hh.pos < hh.list.length ? hh.list[hh.pos] : "";
			if (hh.pos >= hh.list.length) hh.pos = -1;
		}
	};
	return (
		<form class="input" onSubmit={(e) => { e.preventDefault(); submit(); }}>
			<textarea ref={ref} rows="1" onKeyDown={onKey} onInput={resize} placeholder="Message… (/help for commands)" enterkeyhint="send" />
			<button type="submit" aria-label="Send">➤</button>
		</form>
	);
}

function AddNetwork({ onClose }) {
	const [defaults, setDefaults] = useState(null);
	useEffect(() => { fetch("/api/config").then((r) => r.json()).then((c) => setDefaults(c.defaultNetwork || {})); }, []);
	if (!defaults) return null;
	const submit = (e) => {
		e.preventDefault();
		const f = Object.fromEntries(new FormData(e.target));
		send({ type: "network_add", network: {
			name: f.name, host: f.host.trim(), port: Number(f.port) || 0, tls: f.tls === "on",
			nick: f.nick, username: f.username, realname: f.realname,
			serverPass: f.serverPass, saslUser: f.saslUser, saslPass: f.saslPass,
		} });
		onClose();
	};
	return (
		<div class="modal" onClick={(e) => e.target === e.currentTarget && onClose()}>
			<form onSubmit={submit}>
				<h2>Add network</h2>
				<label>Name <input name="name" defaultValue={defaults.name} /></label>
				<label>Server <input name="host" defaultValue={defaults.host} required placeholder="irc.example.org or wss://irc.example.org/" /></label>
				<div class="row">
					<label>Port <input name="port" type="number" defaultValue={defaults.port || 6697} /></label>
					<label class="check"><input name="tls" type="checkbox" defaultChecked={defaults.tls ?? true} /> TLS</label>
				</div>
				<p class="hint">A <code>ws://</code> or <code>wss://</code> URL connects over WebSocket; port and TLS are then taken from the URL.</p>
				<label>Nick <input name="nick" defaultValue={state.username} required /></label>
				<div class="row">
					<label>Username <input name="username" /></label>
					<label>Real name <input name="realname" /></label>
				</div>
				<label>Server password <input name="serverPass" type="password" autocomplete="off" /></label>
				<div class="row">
					<label>SASL account <input name="saslUser" autocomplete="off" /></label>
					<label>SASL password <input name="saslPass" type="password" autocomplete="off" /></label>
				</div>
				<div class="actions">
					<button type="button" onClick={onClose}>Cancel</button>
					<button type="submit" class="primary">Connect</button>
				</div>
			</form>
		</div>
	);
}

function App() {
	tick.value; // subscribe
	const [drawer, setDrawer] = useState(false);
	const [showUsers, setShowUsers] = useState(window.innerWidth > 900);
	const [adding, setAdding] = useState(false);

	useEffect(() => {
		const onFocus = () => {
			const h = getHistory(activeId.value);
			const last = h.msgs[h.msgs.length - 1];
			if (last) markRead(activeId.value, last.id);
		};
		window.addEventListener("focus", onFocus);
		return () => window.removeEventListener("focus", onFocus);
	}, []);

	if (auth.value === "unknown") return null;
	if (auth.value === "loggedOut") return <Login />;

	const { net, buf } = findBuffer(activeId.value);
	const total = state.networks.reduce((a, n) => a + n.buffers.reduce((x, b) => x + b.highlights, 0), 0);
	document.title = (total ? `(${total}) ` : "") + (buf ? `${buf.kind === "server" ? net.name : buf.name} — LoungeChat` : "LoungeChat");

	const pick = (id) => { setActive(id); setDrawer(false); };
	const query = (nick) => send({ type: "input", bufferId: buf.id, text: `/query ${nick}` });

	return (
		<div class={`app ${drawer ? "drawer" : ""}`}>
			<Sidebar onPick={pick} onAddNetwork={() => { setAdding(true); setDrawer(false); }} />
			<div class="scrim" onClick={() => setDrawer(false)} />
			<main>
				<header class="topbar">
					<button class="menu" onClick={() => setDrawer(!drawer)} aria-label="Menu">☰</button>
					{buf ? (
						<>
							<strong>{buf.kind === "server" ? net.name : buf.name}</strong>
							<span class="topic" title={buf.topic}>{buf.kind === "server" ? `${net.connected ? "connected as " + net.currentNick : "disconnected"}` : formatIRC(buf.topic)}</span>
							{buf.kind === "channel" && <button onClick={() => setShowUsers(!showUsers)} title="Toggle user list">👥</button>}
							{buf.kind === "server"
								? <button onClick={() => confirm(`Remove network ${net.name}?`) && send({ type: "network_remove", networkId: net.id })} title="Remove network">🗑</button>
								: <button onClick={() => send({ type: "close", bufferId: buf.id })} title="Close">✕</button>}
						</>
					) : <span class="topic">No networks yet — add one.</span>}
				</header>
				{connState.value !== "open" && <div class="banner">Reconnecting to LoungeChat…</div>}
				{lastError.value && <div class="banner err" onClick={() => (lastError.value = "")}>{lastError.value}</div>}
				{buf && (
					<div class="body">
						<div class="chat">
							<Messages bufferId={buf.id} />
							<Input bufferId={buf.id} nicks={(buf.users || []).map((u) => u.nick).concat(buf.kind === "query" ? [buf.name] : [])} />
						</div>
						{buf.kind === "channel" && showUsers && <UserList buf={buf} onQuery={query} />}
					</div>
				)}
			</main>
			{adding && <AddNetwork onClose={() => setAdding(false)} />}
		</div>
	);
}

if ("Notification" in window && Notification.permission === "default") {
	document.addEventListener("click", () => Notification.requestPermission(), { once: true });
}
boot();
render(<App />, document.getElementById("app"));
