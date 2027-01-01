// The /public guest webchat: no account and no bouncer. The browser speaks
// IRC over WebSocket, straight to the network or through LoungeChat's relay
// (netCfg.relay: networks without WebSocket; the server adds WEBIRC), and turns it into the same events the bouncer sends, so the rest of
// the UI works unchanged. Nothing is kept once the tab closes.
import { MultiIn, joinLines, multiChunks, multiLimits, splitLine } from "./multiline.js";
import { Scram, canScram } from "./scram.js";
import { deliver, setTransport, auth, connState, activeId, setActive, getHistory } from "./state.js";
import { settings } from "./settings.jsx";
import { mentions } from "./mention.js";
import { stripIRC } from "./format.jsx";
import { brand } from "./brand.jsx";

const partMsg = () => settings.value.partMessage?.trim() || brand().part || "";
const quitMsg = () => settings.value.quitMessage?.trim() || brand().quit || "Leaving";
import { t, getLanguage, fmtDateTime } from "./i18n.js";

const WANTED = ["server-time", "message-tags", "echo-message", "multi-prefix", "away-notify", "account-notify", "extended-join",
	"chghost", "userhost-in-names", "batch", "invite-notify", "setname", "standard-replies", "sasl", "draft/oper-tag", "oper-tag", "draft/multiline", "labeled-response", "account-tag", "extended-monitor", "draft/extended-isupport", "draft/account-registration"];
// see internal/core/labels.go
const NO_LABEL = ["WHOIS", "WHOWAS", "LIST", "AWAY", "CAP", "AUTHENTICATE", "PING", "PONG", "QUIT", "BATCH", "TAGMSG"];
const ABOUT_SERVER = ["HELP", "HELPOP", "HELPSYS", "MOTD", "OPERMOTD", "BOTMOTD", "RULES", "INFO", "VERSION", "ADMIN", "LUSERS", "MAP", "LINKS", "TIME", "STATS", "TRACE", "MODULE", "MODULES", "MODLIST", "LICENSE", "CREDITS", "DALINFO", "STAFF", "IRCOPS", "OPER", "REHASH", "NETINFO", "DCCALLOW", "COMMANDS", "SERVLIST", "ISUPPORT", "USERS", "ETRACE", "PRIVS"];
const QUIET = {}; // label of a typing notification: errors aren't shown
const SERVER_TAB = ["001", "002", "003", "004", "005", "008", "221", "305", "306", "321", "322", "323"];
const fold = (s) => (s || "").toLowerCase();

// parse one IRC line (with IRCv3 tags)
export function parse(line) {
	const m = { tags: {}, prefix: null, command: "", params: [] };
	let i = 0;
	if (line[0] === "@") {
		const sp = line.indexOf(" ");
		for (const kv of line.slice(1, sp).split(";")) {
			const eq = kv.indexOf("=");
			const k = eq < 0 ? kv : kv.slice(0, eq);
			const v = eq < 0 ? "" : kv.slice(eq + 1).replace(/\\(.)/g, (_, c) => ({ ":": ";", s: " ", "\\": "\\", r: "\r", n: "\n" })[c] ?? c);
			m.tags[k] = v;
		}
		i = sp + 1;
		while (line[i] === " ") i++;
	}
	if (line[i] === ":") {
		const sp = line.indexOf(" ", i);
		const p = line.slice(i + 1, sp);
		const [nh, host] = p.split("@");
		const [name, user] = nh.split("!");
		m.prefix = { name, user: user || "", host: host || "" };
		i = sp + 1;
		while (line[i] === " ") i++;
	}
	const rest = line.slice(i);
	const ti = rest.indexOf(" :");
	const head = ti < 0 ? rest : rest.slice(0, ti);
	const parts = head.split(" ").filter(Boolean);
	m.command = (parts.shift() || "").toUpperCase();
	m.params = parts;
	if (ti >= 0) m.params.push(rest.slice(ti + 2));
	return m;
}
const tagVal = (v) => v.replace(/[\\; \r\n]/g, (c) => ({ "\\": "\\\\", ";": "\\:", " ": "\\s", "\r": "\\r", "\n": "\\n" })[c]);

class Offline extends Error {} // typed something that needs the network
const guests = new Map(); // network id -> Guest
let nextNet = 1, nextBuf = 1, nextMsg = 1; // ids, across networks

class Guest {
	constructor({ network, nick, realname, channels, sasl, ident }) {
		this.id = nextNet++;
		this.ident = ident || "guest";
		this.netCfg = network;
		this.wantNick = nick;
		this.nick = nick;
		this.realname = realname || "LoungeChat guest";
		this.autojoin = channels;
		this.waiting = new Set(channels.map(fold)); // those we haven't been in yet
		this.sasl = sasl; // {user, pass} or null
		this.reset();
		this.multiSeq = 0;
		this.labelSeq = 0;
		this.buffers = new Map(); // folded name -> buffer
		this.users = new Map(); // bufferId -> Map(folded nick -> {nick, prefix})
		this.pics = new Set(); // folded nicks with an avatar from their ident
		this.msgs = new Map(); // bufferId -> messages (for history/thread)
		this.hits = []; // highlights, oldest first: msgs only keeps each tab's last 2000 lines
		this.keys = new Map(); // folded channel -> its key, to join it again
		const srv = { id: nextBuf++, name: network.name, kind: "server", joined: false, unread: 0, highlights: 0, lastRead: 0, muted: false, pinned: 0 };
		this.buffers.set("*", srv);
		this.msgs.set(srv.id, []);
	}

	// reset forgets what belonged to one connection
	reset() {
		this.connected = false;
		this.loggedIn = false;
		this.nickTries = 0;
		this.reg = null;
		this.caps = new Set();
		this.multiIn = new MultiIn();
		this.multiMax = null; // { lines, bytes } the server takes in one message
		this.multiOut = []; // { target, lines } sent, not echoed yet
		this.labels = new Map(); // label -> the tab it was typed in
		this.labelBatch = new Map(); // batch reference -> the same
		this.monLimit = -1; // ISUPPORT MONITOR: -1 = not there, 0 = no limit
		this.monitoring = new Map(); // folded nick -> "on", "off" or "" (not said yet), see internal/core/monitor.go
		this.splits = new Map(); // netsplit/netjoin batches: reference -> servers, see internal/core/netsplit.go
		this.splitOut = new Map(); // "#channel nick" -> { servers, at }: who left in a netsplit
		this.ls = [];
		this.serverCaps = []; // what the server offers, with values
		this.prefixes = "ov";
		this.prefixSym = "@+";
		this.chanTypes = "#&";
		this.tagDeny = "";
		this.away = new Set();
		this.people = new Map(); // folded nick -> {realname, account}
		this.modeTo = new Map(); // folded channel -> { buf, at }: the tab /mode #chan was typed in
		this.modesTo = new Map(); // folded channel -> when the channel menu asked for its modes
		this.bansTo = null; // { key, buf, at, bans }: /banlist waiting for its replies
		this.whoisTo = null; // buffer that asked for the last /whois
		this.awayAsked = null;
		this.pendingSwitch = null;
		this.hosts = new Map();
		this.opers = new Set();
		this.bots = new Set();
		this.namesTo = new Map(); // folded channel -> { to: tab /names was typed in, list }
		this.topicTo = new Map(); // folded channel -> the tab /topic #chan was typed in
	}

	netInfo() {
		return { id: this.id, name: this.netCfg.name, host: this.netCfg.address, connected: this.connected, active: true, currentNick: this.nick,
			secure: this.netCfg.secure, prefixModes: this.prefixes, prefixSyms: this.prefixSym, nick: this.wantNick,
			buffers: [...this.buffers.values()].map((b) => ({ ...b, users: this.userList(b.id), messages: [], more: false })) };
	}

	// connect: /connect, after losing the connection. Goes back to the
	// channels we were in.
	connect() {
		this.again = !!this.ws && this.stopping; // /disconnect is still on its way: right after it
		if (this.ws) return;
		for (const type of ["oper", "bot"]) for (const k of this[type + "s"]) deliver({ type, networkId: this.id, nick: k, connected: false });
		this.reset();
		this.nick = this.wantNick;
		this.autojoin = [...this.autojoin.filter((c) => this.waiting.has(fold(c.split(" ")[0]))), ...[...this.buffers.values()].filter((b) => b.kind === "channel" && b.joined).map((b) => b.name + (this.keys.has(fold(b.name)) ? " " + this.keys.get(fold(b.name)) : ""))];
		deliver({ type: "network_status", networkId: this.id, connected: false, active: true, nick: this.nick });
		this.start();
	}

	// disconnect: also while it's still connecting
	disconnect(reason) {
		const ws = this.ws;
		this.again = false;
		if (!ws || this.stopping) return;
		this.stopping = true;
		this.raw("QUIT :" + reason);
		if (ws.readyState !== WebSocket.OPEN) ws.close();
		setTimeout(() => { ws.close(); ws.onclose({ code: 1000 }); }, 2000); // the server didn't; a dead link takes long to close
	}

	start() {
		this.stopping = false;
		this.status(t("Connecting to {url}…", { url: this.netCfg.address }));
		let ws;
		const url = this.netCfg.relay ? `${location.protocol === "https:" ? "wss:" : "ws:"}//${location.host}${this.netCfg.url}` : this.netCfg.url;
		try { ws = new WebSocket(url, ["text.ircv3.net"]); } catch (e) {
			this.status(t("Can't connect: {error}", { error: e.message }), "error");
			deliver({ type: "network_status", networkId: this.id, connected: false, active: false, nick: this.nick });
			return;
		}
		this.ws = ws;
		let opened = false;
		ws.onopen = () => {
			opened = true;
			if (!this.netCfg.relay) this.status(t("Connected to {url}", { url: this.netCfg.address }));
			this.raw("CAP LS 302");
			this.raw("NICK " + this.nick);
			this.raw(`USER ${this.ident} 0 * :${this.realname}`);
		};
		let heard = !this.netCfg.relay; // relayed: the network is only there once it says something
		ws.onmessage = async (e) => {
			if (this.removed || this.ws !== ws) return;
			if (!heard) { heard = true; this.status(t("Connected to {url}", { url: this.netCfg.address })); }
			const data = typeof e.data === "string" ? e.data : await e.data.text();
			for (const l of data.split(/\r?\n/)) if (l) this.handle(parse(l));
		};
		ws.onclose = (e) => {
			if (this.removed || this.ws !== ws) return;
			// codes from the relay (internal/core/guestrelay.go)
			const refused = e.code === 4001 || e.code === 4002;
			if (e.code === 4001) this.status(t("LoungeChat can't reach the network right now."), "error");
			if (e.code === 4002) this.status(t("Too many connections from your address. Close another guest chat and try again."), "error");
			this.ws = null;
			if (!opened && !this.stopping && !this.netCfg.relay) this.explain();
			else if (!refused) this.status(t("Disconnected from the network. Type /connect to connect again."), "error");
			this.connected = false;
			for (const b of this.buffers.values()) if (b.kind === "channel") { b.in = false; this.users.set(b.id, new Map()); this.sendUsers(b); }
			deliver({ type: "network_status", networkId: this.id, connected: false, active: false, nick: this.nick });
			if (this.again) this.connect();
		};
	}

	// The browser couldn't open the WebSocket and won't say why: ask the
	// server to look (see core.CheckGuestNetwork).
	async explain() {
		const url = this.netCfg.url;
		this.status(t("Your browser couldn't connect to {url}. Checking why…", { url }), "error");
		let r = "";
		try { r = (await (await fetch("/api/public/check/" + this.netCfg.index)).json()).result; } catch { /* below */ }
		const cert = {
			"cert-expired": t("The network's certificate has expired, so your browser refuses to connect."),
			"cert-name": t("The network's certificate is for another host name, so your browser refuses to connect."),
			"cert-untrusted": t("The network's certificate is self-signed or from an unknown issuer, so your browser refuses to connect."),
		}[r];
		if (cert) {
			this.status(cert, "error");
			this.status(t("The network's admin should install a valid certificate. If you trust this network anyway, open {link} in a new tab, accept the warning there (an error page afterwards is normal), then type /connect.", { link: url.replace(/^ws/, "http") }), "error");
		} else if (r === "origin") this.status(t("The network doesn't accept connections from this site ({site}). Its admin has to allow it.", { site: location.hostname }), "error");
		else if (r === "ok") this.status(t("The network answers this server, so something between you and the network is blocking the connection: a firewall, a browser extension or a ban. Type /connect to try again."), "error");
		else this.status(t("The network isn't answering. Type /connect to try again later."), "error");
	}

	raw(line) {
		if (this.ws?.readyState === WebSocket.OPEN) this.ws.send(line.replace(/[\r\n]/g, " "));
	}

	// personLine: a host or account change, in every channel shared with
	// nick and their query; our own with nowhere else to go, in the server buffer
	personLine(nick, msg) {
		let shown = false;
		for (const b of this.buffers.values()) {
			if (this.users.get(b.id)?.has(fold(nick)) || (b.kind === "query" && fold(b.name) === fold(nick))) {
				this.add(b, { ...msg });
				shown = true;
			}
		}
		if (!shown && fold(nick) === fold(this.nick)) {
			const srv = this.buffers.get("*");
			if (srv) this.add(srv, msg);
		}
	}

	// setHost remembers a nick's user@host and, like the bouncer
	// (internal/core/avatar.go), finds the avatar behind the ident: uid/sid<n>
	// is IRCCloud's, lc<n> a LoungeChat account's (the server checks that the
	// nick on this network really is that account, or answers 404).
	setHost(nick, uh) {
		const k = fold(nick);
		if (this.hosts.get(k) === uh) return;
		this.hosts.set(k, uh);
		const m = /^~?(uid|sid|lc)(\d+)@/.exec(uh);
		const url = !m ? "" : m[1] === "lc" ? `/avatar-redirect/${m[2]}?network=${encodeURIComponent(this.netCfg.name)}&nick=${encodeURIComponent(nick)}` : "https://static.irccloud-cdn.com/avatar-redirect/" + m[2];
		if (!url && !this.pics.has(k)) return;
		if (url) this.pics.add(k); else this.pics.delete(k); // someone else has the nick now
		deliver({ type: "avatar", networkId: this.id, nick, avatar: url, fallback: m && m[1] !== "lc" ? url : "" });
	}

	isChannel(name) { return !!name && this.chanTypes.includes(name[0]); }

	buffer(name, kind) {
		let b = this.buffers.get(fold(name));
		if (b) return b;
		b = { id: nextBuf++, name, kind, joined: false, topic: "", unread: 0, highlights: 0, lastRead: 0, muted: false, pinned: 0 };
		this.buffers.set(fold(name), b);
		this.msgs.set(b.id, []);
		if (kind === "channel") this.users.set(b.id, new Map());
		deliver({ type: "buffer_new", networkId: this.id, buffer: { ...b, users: [] } });
		if (kind === "query") this.syncMonitor();
		return b;
	}

	// sendTab: something about a tab changed. The page counts what's unread itself.
	sendTab(b) {
		const { unread, highlights, lastRead, ...rest } = b;
		deliver({ type: "buffer_new", networkId: this.id, buffer: rest });
	}

	syncMonitor() {
		if (!this.connected || this.monLimit < 0) return;
		const names = [...this.buffers.values()].filter((b) => b.kind === "query" && !/[ ,:!@*#&.]/.test(b.name)).map((b) => b.name).reverse().slice(0, this.monLimit || undefined);
		const want = new Set(names.map(fold)), gone = [...this.monitoring.keys()].filter((k) => !want.has(k)), fresh = names.filter((x) => !this.monitoring.has(fold(x)));
		gone.forEach((k) => this.monitoring.delete(k));
		fresh.forEach((x) => this.monitoring.set(fold(x), ""));
		for (let i = 0; i < gone.length; i += 10) this.raw("MONITOR - " + gone.slice(i, i + 10).join(","));
		for (let i = 0; i < fresh.length; i += 10) this.raw("MONITOR + " + fresh.slice(i, i + 10).join(","));
	}

	sendPresence(k) {
		const b = this.buffers.get(k), state = this.monitoring.get(k);
		if (b?.kind !== "query") return;
		b.presence = state === "off" ? "offline" : state === "on" ? (this.away.has(k) ? "away" : "online") : "";
		deliver({ type: "presence", networkId: this.id, bufferId: b.id, topic: b.presence });
	}

	// had: a line played back on joining that this tab already has, from
	// before we lost the connection or left
	had(b, m) {
		if (!["message", "action", "notice"].includes(m.type)) return false;
		return this.msgs.get(b.id).some((x) => (m.msgid && x.msgid ? x.msgid === m.msgid
			: x.id < b.since && x.type === m.type && x.text === m.text && fold(x.nick || "") === fold(m.nick || "")
				&& (x.time === m.time || (x.self && !x.msgid && m.time < b.joinedAt && Math.abs(x.time - m.time) < 60000)))); // our own, not echoed: this device's clock
	}

	add(b, m) {
		if (this.had(b, m)) return;
		m.id = nextMsg++;
		m.bufferId = b.id;
		m.time ||= Date.now();
		const list = this.msgs.get(b.id);
		if (m.replyTo) { // the thread's root: the parent's root, or the parent
			const parent = list.find((x) => x.msgid === m.replyTo);
			if (parent) m.thread = parent.thread || parent.msgid;
			delete m.replyTo;
		}
		// history playback (+H) arrives after our JOIN with older times: keep time order
		let i = list.length;
		while (i > 0 && list[i - 1].time > m.time) i--;
		list.splice(i, 0, m);
		if (list.length > 2000) list.splice(0, list.length - 2000);
		if (m.highlight) { this.hits.push({ ...m, networkId: this.id }); if (this.hits.length > 1000) this.hits.shift(); }
		deliver({ type: "msg", networkId: this.id, bufferId: b.id, msg: m });
	}

	status(text, type = "status") { this.add(this.buffers.get("*"), { type, text }); }

	userList(id) {
		const u = this.users.get(id);
		if (!u) return undefined;
		return [...u.entries()].map(([k, x]) => ({ nick: x.nick, prefix: x.prefix, host: this.hosts.get(k), away: this.away.has(k) || undefined }));
	}
	sendUsers(b) { deliver({ type: "users", networkId: this.id, bufferId: b.id, users: this.userList(b.id) || [] }); }

	// same rules as the bouncer (isHighlight in internal/core/ircconn.go)
	highlight(nick, text) {
		const s = settings.value;
		const esc = (w) => w.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
		const full = nick + "!" + (this.hosts.get(fold(nick)) || "*@*");
		for (let m of (s.highlightIgnoreNicks || "").split(/[\s,]+/).filter(Boolean)) {
			if (!m.includes("!")) m = m.includes("@") ? "*!" + m : m + "!*@*";
			else if (!m.includes("@")) m += "@*";
			if (new RegExp("^" + esc(m).replace(/\\\*/g, ".*").replace(/\\\?/g, ".") + "$", "i").test(full)) return false;
		}
		return mentions(text, this.nick);
	}

	// see contextChan in internal/core/ircconn.go
	contextChan(m, self) {
		const name = m.tags["+channel-context"] || m.tags["+draft/channel-context"];
		const b = name && this.isChannel(name) && this.buffers.get(fold(name));
		return b && b.joined && this.users.get(b.id)?.has(fold(self ? m.params[0] : m.prefix?.name || "")) ? b : undefined;
	}

	multiDone(is) { const i = this.multiOut.findIndex(is); if (i >= 0) this.multiOut.splice(i, 1); }

	handle(m) {
		const whole = this.multiIn.feed(m);
		if (whole === null) return; // the rest of a multiline message is still to come
		if (whole) m = whole;
		const from = m.prefix?.name || "";
		const self = fold(from) === fold(this.nick);
		if (whole && self) this.multiDone((x) => fold(x.target) === fold(m.params[0]));
		else if (/^4\d\d$/.test(m.command)) this.multiDone((x) => x.label ? x.label === m.tags.label : fold(x.target) === fold(m.params[1] || "")); // refused, with a reason
		const ts = m.tags.time ? Date.parse(m.tags.time) || Date.now() : Date.now();
		const tab = this.replyTab(m);
		if (tab === QUIET) return;
		const srv = tab || this.buffers.get("*");
		// played back: says nothing about who has that nick now
		const old = /^(PRIVMSG|NOTICE)$/.test(m.command) && m.tags.time && ts < this.buffers.get(fold(m.params[0] || ""))?.joinedAt;
		// IRCv3 oper-tag: messages from IRC operators carry draft/oper
		if (!old && from && ("draft/oper" in m.tags || "oper" in m.tags)) this.setOper(from, true);
		const p = (i) => m.params[i] ?? "";
		const last = m.params[m.params.length - 1] ?? "";
		if (m.prefix?.user && !old) this.setHost(from, m.prefix.user + "@" + m.prefix.host);
		const uh = m.prefix?.user && m.prefix.host ? m.prefix.user + "@" + m.prefix.host + "\x1f" : "";
		if (m.tags.account && m.prefix?.user && !m.tags.batch) this.person(from).account = m.tags.account; // account-tag; not from old lines
		switch (m.command) {
			case "PING": this.raw("PONG :" + last); return;
			case "CAP": return this.cap(m);
			case "PONG": {
				const i = this.multiOut.findIndex((x) => "lcml-" + x.ref === last);
				if (i < 0) return;
				const { target } = this.multiOut.splice(i, 1)[0];
				this.add(this.buffers.get(fold(target)) || srv, { type: "error", text: t("Your message to {target} wasn't delivered: the server refused it without giving a reason.", { target }) });
				return;
			}
			case "AUTHENTICATE":
				this.saslStep(p(0));
				return;
			case "901": this.loggedIn = false; this.regSync(); this.status(last); return;
			case "900": case "903": case "904": case "905": case "906": case "907":
				this.status(last, m.command === "904" || m.command === "905" ? "error" : "status");
				if (m.command === "900" || m.command === "903") { this.loggedIn = true; this.regSync(); }
				if ((m.command === "904" || m.command === "905" || (m.command === "906" && this.saslAbort)) && this.startSASL()) return; // no SCRAM for this account
				if (m.command !== "900" && !this.connected) this.raw("CAP END");
				return;
			case "001":
				this.nick = p(0);
				this.connected = true;
				this.regSync();
				this.status(last);
				deliver({ type: "network_status", networkId: this.id, connected: true, active: true, nick: this.nick });
				for (const c of this.autojoin) this.raw("JOIN " + c);
				return;
			case "005":
				for (const tok of m.params.slice(1, -1)) {
					const [k, v = ""] = tok.split("=");
					if (k === "PREFIX") { const r = /^\((\w+)\)(.+)$/.exec(v); if (r) [this.prefixes, this.prefixSym] = [r[1], r[2]]; }
					if (k === "CHANTYPES") this.chanTypes = v;
					if (k === "MONITOR") this.monLimit = Number(v) || 0;
					if (k === "-MONITOR") { this.monLimit = -1; this.monitoring.clear(); } // taken back
					if (k === "-CLIENTTAGDENY") this.tagDeny = "";
					if (k === "CLIENTTAGDENY") this.tagDeny = v;
					if (k === "draft/ICON" || k === "ICON") { // the network's icon; the value may hold "="
						const url = tok.slice(k.length + 1).replace(/\\x([0-9A-Fa-f]{2})/g, (_, h) => String.fromCharCode(parseInt(h, 16)));
						deliver({ type: "network_icon", networkId: this.id, avatar: /^https?:\/\//.test(url) && url.length <= 400 ? url : "" });
					}
				}
				this.syncMonitor();
				this.status(m.params.slice(1).join(" "));
				this.sendPrefix();
				return;
			case "432": case "433": case "437":
				// Before 001 there's no 005 NICKLEN yet, so don't just append "_" (a server
				// that truncates would hand back the same taken nick forever): keep it
				// within 9 characters, the RFC minimum, with random digits; give up after 5.
				if (!this.connected && (this.nickTries = (this.nickTries || 0) + 1) <= 5) {
					this.nick = (this.wantNick ??= this.nick).slice(0, 6) + String(Math.floor(Math.random() * 1000)).padStart(3, "0");
					this.raw("NICK " + this.nick);
				}
				this.add(srv, { type: "error", text: m.params.slice(1).join(" ") });
				return;
			case "730": case "731": {
				let ours = false;
				for (const who of last.split(",")) {
					const [nick, uh] = who.split("!"), k = fold(nick);
					if (!this.monitoring.has(k)) continue;
					ours = true;
					this.monitoring.set(k, m.command === "730" ? "on" : "off");
					if (m.command === "731") this.away.delete(k);
					else if (uh) this.setHost(nick, uh);
					this.sendPresence(k);
				}
				if (!ours) this.add(srv, { time: ts, type: "status", text: m.params.slice(1).join(" ") });
				return;
			}
			case "305": case "306": {
				const a = this.awayAsked, to = a && Date.now() - a.at < 30000 && this.buffers.get(fold(a.key));
				this.awayAsked = null;
				this.setAway(this.nick, m.command === "306");
				this.add(to || srv, { time: ts, type: to ? "status" : m.command === "306" ? "away" : "back", text: last });
				return;
			}
			case "AWAY": {
				this.setAway(from, !!p(0));
				return;
			}
			case "ACCOUNT": {
				const acct = p(0) === "*" || p(0) === "0" ? "" : p(0);
				this.person(from).account = acct;
				this.personLine(from, { time: ts, type: "account", nick: from, text: acct });
				return;
			}
			case "SETNAME": this.setRealname(from, p(0)); return;
			case "CHGHOST":
				if (m.prefix?.user && p(1)) this.personLine(from, { time: ts, type: "chghost", nick: from, text: m.prefix.user + "@" + m.prefix.host + " " + p(0) + "@" + p(1) });
				this.setHost(from, p(0) + "@" + p(1));
				return;
			case "INVITE":
				if (fold(p(0)) === fold(this.nick)) this.add(srv, { time: ts, type: "status", nick: from, text: t("{nick} invited you to {channel}", { nick: from, channel: p(1) }), i18n: JSON.stringify(["{nick} invited you to {channel}", { nick: from, channel: p(1) }]) });
				else { const b = this.buffers.get(fold(p(1))); if (b) this.add(b, { time: ts, type: "status", nick: from, text: t("{nick} invited {target} to {channel}", { nick: from, target: p(0), channel: p(1) }) }); }
				return;
			case "ACK": return; // labeled-response: done, nothing to say
			case "BATCH":
				if (p(0)[0] === "+" && (p(1) === "netsplit" || p(1) === "netjoin")) this.splits.set(p(0).slice(1), m.params.slice(2).join(" "));
				else if (p(0)[0] === "-") this.splits.delete(p(0).slice(1));
				return; // lines inside batches (history playback) are shown as they come, with their own time
			case "NICK": {
				const nn = p(0);
				if (self) {
					this.nick = nn;
					if (fold(nn) === this.nickAsked) this.wantNick = nn; // for the next /connect
					deliver({ type: "network_status", networkId: this.id, connected: true, active: true, nick: nn });
					if (from !== nn) this.add(srv, { time: ts, type: "nick", nick: from, text: nn, self }); // in the server buffer too
				}
				const ok = fold(from), nk = fold(nn);
				if (this.hosts.has(ok)) this.setHost(p(0), this.hosts.get(ok));
				if (this.away.delete(ok)) this.away.add(nk);
				if (ok !== nk && this.opers.has(ok)) { this.setOper(from, false); this.setOper(nn, true); }
				if (ok !== nk && this.people.has(ok)) {
					const pp = this.people.get(ok);
					this.people.delete(ok);
					this.people.set(nk, pp);
					if (pp.realname) { // the old nick is free for someone else now
						deliver({ type: "realname", networkId: this.id, nick: from, realname: "" });
						deliver({ type: "realname", networkId: this.id, nick: nn, realname: pp.realname });
					}
				}
				for (const b of this.buffers.values()) {
					const u = this.users.get(b.id);
					const cu = u?.get(ok);
					if (cu) { u.delete(ok); cu.nick = nn; u.set(nk, cu); this.add(b, { time: ts, type: "nick", nick: from, text: nn, self }); this.sendUsers(b); }
				}
				const q = this.buffers.get(ok);
				if (q?.kind === "query" && !this.buffers.has(nk)) {
					this.buffers.delete(ok); q.name = nn; this.buffers.set(nk, q);
					this.add(q, { time: ts, type: "nick", nick: from, text: nn });
					this.syncMonitor();
					this.sendTab(q);
				}
				return;
			}
			case "JOIN": {
				const b = this.buffer(p(0), "channel");
				if (m.params.length >= 3) { this.person(from).account = p(1) === "*" ? "" : p(1); this.setRealname(from, p(2)); }
				if (self) {
					this.users.set(b.id, new Map());
					b.joined = b.in = true;
					b.since = nextMsg;
					b.joinedAt = ts || Date.now();
					this.sendTab({ ...b, users: [] });
					const first = this.waiting.delete(fold(b.name)) && !this.switched;
					if (first) this.switched = true;
					// the first channel opens by itself, unless they've gone elsewhere meanwhile
					if (this.pendingSwitch === fold(b.name) || (first && activeId.value === srv.id)) {
						this.pendingSwitch = null;
						setActive(b.id);
					}
				}
				this.users.get(b.id).set(fold(from), { nick: from, prefix: "" });
				const gone = this.splitOut.get(fold(b.name) + " " + fold(from));
				this.splitOut.delete(fold(b.name) + " " + fold(from));
				const split = this.splits.get(m.tags.batch) || (gone && Date.now() - gone.at < 3600000 ? gone.servers : undefined);
				this.add(b, { time: ts, type: "join", target: split, nick: from, text: (m.prefix?.user ? m.prefix.user + "@" + m.prefix.host : "") + (m.params.length >= 3 ? "\x1f" + (p(1) === "*" || p(1) === "0" ? "" : p(1)) + "\x1f" + p(2) : ""), self });
				this.sendUsers(b);
				return;
			}
			case "PART": {
				const b = this.buffers.get(fold(p(0)));
				if (!b) return;
				this.users.get(b.id)?.delete(fold(from));
				this.add(b, { time: ts, type: "part", nick: from, text: uh + p(1), self });
				if (self) { b.joined = b.in = false; this.users.set(b.id, new Map()); this.sendTab(b); }
				this.sendUsers(b);
				return;
			}
			case "KICK": {
				const b = this.buffers.get(fold(p(0)));
				if (!b) return;
				const me = fold(p(1)) === fold(this.nick);
				this.users.get(b.id)?.delete(fold(p(1)));
				this.add(b, { time: ts, type: "kick", nick: from, text: p(1) + " " + p(2), highlight: me });
				if (me) { b.joined = b.in = false; this.users.set(b.id, new Map()); this.sendTab(b); }
				this.sendUsers(b);
				return;
			}
			case "QUIT":
				this.away.delete(fold(from));
				this.setOper(from, false);
				if (this.people.get(fold(from))?.realname) deliver({ type: "realname", networkId: this.id, nick: from, realname: "" });
				this.people.delete(fold(from));
				const split = this.splits.get(m.tags.batch) || (/^[\w*-]+(\.[\w*-]+)+ [\w*-]+(\.[\w*-]+)+$/.test(last) ? last : undefined);
				for (const b of this.buffers.values()) {
					const u = this.users.get(b.id);
					if (u?.delete(fold(from)) || (b.kind === "query" && fold(b.name) === fold(from))) {
						this.add(b, { time: ts, type: "quit", target: split, nick: from, text: uh + last });
						if (split && b.kind === "channel" && this.splitOut.size < 20000) this.splitOut.set(fold(b.name) + " " + fold(from), { servers: split, at: Date.now() });
						if (u) this.sendUsers(b);
					}
				}
				return;
			case "TAGMSG": {
				const target = this.isChannel(p(0).replace(new RegExp(`^[${this.prefixSym.replace(/[\]\\^-]/g, "\\$&")}]+`), "")) ? p(0) : from;
				const b = this.buffers.get(fold(self && !this.isChannel(p(0)) ? p(0) : target));
				if (!b) return;
				const react = m.tags["+draft/react"] || m.tags["+react"];
				const ref = m.tags["+draft/reply"] || m.tags["+reply"];
				if (react && ref) { this.react(b, ref, from, react, false); return; }
				const unreact = m.tags["+draft/unreact"] || m.tags["+unreact"];
				if (unreact && ref) { this.react(b, ref, from, unreact, true); return; }
				const st = m.tags["+typing"] || m.tags["+draft/typing"];
				if (st && !self) deliver({ type: "typing", networkId: this.id, bufferId: b.id, nick: from, topic: st });
				return;
			}
			case "PRIVMSG": case "NOTICE": {
				let target = p(0), text = last, type = m.command === "NOTICE" ? "notice" : "message";
				if (text.startsWith("\x01")) {
					const c = text.replace(/\x01/g, "");
					const [cmd, ...rest] = c.split(" ");
					if (cmd === "ACTION") { type = "action"; text = rest.join(" "); }
					else if (self && fold(target) !== fold(this.nick)) return; // the echo of our own request or answer
					else {
						if (m.command === "PRIVMSG" && !this.isChannel(target) && (cmd === "VERSION" || cmd === "PING") && Date.now() - (this.lastCTCP || 0) > 2000) {
							this.lastCTCP = Date.now();
							this.raw(`NOTICE ${from} :\x01${cmd === "VERSION" ? "VERSION LoungeChat (guest webchat)" : "PING " + rest.join(" ").slice(0, 64)}\x01`);
						}
						this.add(srv, { time: ts, type: "ctcp", nick: from, text: c });
						return;
					}
				}
				const chan = target.replace(new RegExp(`^[${this.prefixSym.replace(/[\]\\^-]/g, "\\$&")}]+`), "");
				let b;
				if (this.isChannel(chan)) b = this.buffer(chan, "channel");
				else if ((b = this.contextChan(m, self))) ;
				else if (!from || from.includes(".") || target === "*" || (type === "notice" && !this.buffers.has(fold(from)) && !self)) b = srv;
				else b = this.buffer(self ? target : from, "query");
				if (!self && !old && ("bot" in m.tags || "draft/bot" in m.tags)) this.bot(from);
				this.add(b, { time: ts, type, nick: from, text, self, msgid: m.tags.msgid, replyTo: m.tags["+draft/reply"] || m.tags["+reply"],
					target: b.kind === "channel" && fold(target) !== fold(b.name) ? target : undefined, // @#chan: STATUSMSG
					highlight: !self && !b.muted && (b.kind === "query" || (type !== "notice" && fold(target) === fold(this.nick)) || this.highlight(from, text)) });
				return;
			}
			case "TOPIC": {
				const b = this.buffers.get(fold(p(0)));
				if (!b) return;
				b.topic = last;
				this.add(b, { time: ts, type: "topic", nick: from, text: last });
				deliver({ type: "topic", networkId: this.id, bufferId: b.id, topic: last });
				return;
			}
			case "332": {
				const b = this.buffers.get(fold(p(1))), to = this.topicTo.get(fold(p(1)));
				if (to && to !== b) this.add(to, { time: ts, type: "status", text: t("Topic of {channel}: {topic}", { channel: p(1), topic: last }) });
				if (!b) return;
				b.topic = last;
				deliver({ type: "topic", networkId: this.id, bufferId: b.id, topic: last });
				if (!to || to === b) this.add(b, { time: ts, type: "status", text: t("Topic: {topic}", { topic: last }) });
				return;
			}
			case "333": {
				const to = this.topicTo.get(fold(p(1))), b = to || this.buffers.get(fold(p(1)));
				this.topicTo.delete(fold(p(1)));
				const sec = Number(p(3));
				if (b) this.add(b, { time: ts, type: "status", text: sec ? t("Topic set by {nick} on {date}", { nick: p(2).split("!")[0], date: fmtDateTime(sec * 1000) }) : t("Topic set by {nick}", { nick: p(2).split("!")[0] }) });
				return;
			}
			case "331": {
				const c = this.buffers.get(fold(p(1))), to = this.topicTo.get(fold(p(1)));
				this.topicTo.delete(fold(p(1)));
				if (to && to !== c) this.add(to, { time: ts, type: "status", text: t("{channel} has no topic", { channel: p(1) }) });
				else if (c) this.add(c, { time: ts, type: "status", text: t("No topic is set") });
				return;
			}
			case "328": { // RPL_CHANNEL_URL, on join
				const b = this.buffers.get(fold(p(1)));
				this.add(b || this.buffers.get("*"), { time: ts, type: "status", text: b ? t("Channel URL: {url}", { url: last }) : p(1) + " " + last });
				return;
			}
			case "008": this.add(srv, { time: ts, type: "status", text: t("Server notice mask: {mask}", { mask: p(1) }) }); return;
			case "221": this.add(srv, { time: ts, type: "status", text: t("Your user modes: {modes}", { modes: m.params.slice(1).join(" ") }) }); return;
			case "324": { // see internal/core/chanmodes.go
				const k = fold(p(1)), at = this.modesTo.get(k), b = this.buffers.get(k);
				this.modesTo.delete(k);
				if (!at || !b || Date.now() - at > 60000) {
					const req = this.modeTo.get(k);
					this.modeTo.delete(k);
					const to = req && Date.now() - req.at < 60000 && [...this.buffers.values()].includes(req.buf) ? req.buf : srv;
					this.add(to, { time: ts, type: "status", text: m.params.slice(1).join(" ").trim() });
					return;
				}
				deliver({ type: "chan_modes", networkId: this.id, bufferId: b.id, modes: m.params.slice(2).join(" ").trim() });
				return;
			}
			case "329": return;
			case "366": {
				const req = this.namesTo.get(fold(p(1)));
				if (!req) return;
				this.namesTo.delete(fold(p(1)));
				this.add(req.to, { time: ts, type: "status", text: req.list.length ? t("Users on {channel} ({count}): {nicks}", { channel: p(1), count: req.list.length, nicks: req.list.join(" ") }) : t("No visible users on {channel} (invisible users are only listed to people in the channel)", { channel: p(1) }) });
				this.add(req.to, { time: ts, type: "status", text: `${p(1)}: ${last}` }); // End of /NAMES list.
				return;
			}
			case "353": {
				const b = this.buffers.get(fold(p(2))), req = this.namesTo.get(fold(p(2)));
				if (req) {
					if (b?.joined && !req.list.length) this.users.set(b.id, new Map()); // /names: rebuild the list from scratch
					req.list.push(...last.split(" ").filter(Boolean).map((e) => e.split("!")[0]));
				}
				if (!b) return;
				const u = this.users.get(b.id);
				for (const e of last.split(" ").filter(Boolean)) {
					let i = 0;
					while (i < e.length && this.prefixSym.includes(e[i])) i++;
					const [nick, uh] = e.slice(i).split("!");
					if (uh) this.setHost(nick, uh);
					u.set(fold(nick), { nick, prefix: e.slice(0, i) });
				}
				this.sendUsers(b);
				return;
			}
			case "MODE": {
				const b = this.buffers.get(fold(p(0)));
				if (!b || !this.isChannel(p(0))) {
					if (fold(p(0)) === fold(this.nick) && /-[^+]*o/.test(p(1))) this.setOper(this.nick, false);
					this.add(srv, { time: ts, type: "mode", nick: from, text: m.params.join(" ") });
					return;
				}
				this.modes(b, m.params.slice(1));
				this.add(b, { time: ts, type: "mode", nick: from, text: m.params.slice(1).join(" ") });
				this.sendUsers(b);
				return;
			}
			case "367": case "368": case "403": case "442": case "482": { // replies to /banlist, see internal/core/banlist.go
				const req = this.bansTo;
				if (!req || req.key !== fold(p(1)) || Date.now() - req.at > 60000) break;
				if (m.command === "367") { req.bans.push({ mask: p(2), by: p(3), at: Number(p(4)) || 0 }); return; }
				this.bansTo = null;
				deliver({ type: "bans", networkId: this.id, bufferId: req.buf.id, bans: { bans: req.bans, error: m.command === "368" ? "" : last } });
				return;
			}
			case "375": case "372": case "376": this.add(srv, { time: ts, type: "motd", text: last }); return;
			case "381": this.setOper(this.nick, true); this.add(srv, { time: ts, type: "status", text: last }); return;
			case "ERROR": this.status(last, "error"); return;
			case "REGISTER": case "VERIFY":
				if (!this.regAnswer(m, last)) this.status(last);
				return;
			case "FAIL": case "WARN": case "NOTE":
				if (m.command === "FAIL" && this.regAnswer(m, last)) return;
				if (p(0) === "BATCH" && p(1).startsWith("MULTILINE_")) { // see multiFailed in internal/core/multiline.go
					const limit = p(1) === "MULTILINE_MAX_LINES" ? Number(p(2)) || 0 : 0;
					const i = this.multiOut.findIndex((x) => x.lines > limit);
					const b = i >= 0 && this.buffers.get(fold(this.multiOut.splice(i, 1)[0].target));
					if (b) { this.add(b, { time: ts, type: "error", text: m.params.join(" ") }); return; }
				}
				this.add(srv, { time: ts, type: m.command === "FAIL" ? "error" : "status", text: m.params.slice(2).join(" ") }); return;
			case "311": case "312": case "313": case "317": case "318": case "319": case "301": case "307": case "320": case "330":
			case "335": case "338": case "378": case "379": case "671": case "276": case "344": case "569": case "401": case "402":
			case "314": case "369": case "310": case "350": {
				const req = this.whoisTo && fold(this.whoisTo.nick) === fold(p(1)) ? this.whoisTo : null;
				if (m.command === "311") this.setRealname(p(1), last);
				if (m.command === "301" && this.caps.has("extended-monitor") && !this.away.has(fold(p(1)))) { this.away.add(fold(p(1))); this.sendPresence(fold(p(1))); }
				if (m.command === "313") this.setOper(p(1), true);
				if (m.command === "330") this.person(p(1)).account = p(2);
				if (m.command === "335") this.bot(p(1));
				if ((m.command === "401" || m.command === "402") && !req) { this.add(srv, { time: ts, type: "error", text: m.params.slice(1).join(" ") }); return; }
				if (m.command === "301" && !req) { // away reply to a message
					const q = this.buffers.get(fold(p(1)));
					this.add(q || srv, { time: ts, type: "status", text: m.params.length < 3 || !last || last === "*" ? t("{nick} is away", { nick: p(1) }) : t("{nick} is away: {message}", { nick: p(1), message: last }) });
					return;
				}
				let text = whoisText(m.command, m.params);
				if (m.command === "317") {
					const s = Number(p(2));
					const idle = [Math.floor(s / 3600), Math.floor(s / 60) % 60, s % 60].map((x) => String(x).padStart(2, "0"));
					text = Number(p(3)) ? t("idle: {h} hours {m} minutes {s} seconds, signon at: {date}", { h: idle[0], m: idle[1], s: idle[2], date: fmtDateTime(Number(p(3)) * 1000) }) : t("idle: {h} hours {m} minutes {s} seconds", { h: idle[0], m: idle[1], s: idle[2] });
				}
				if (req?.info) whoisAdd(req.info, m.command, m.params, text);
				if (!req?.only) this.add(req?.buf || srv, { time: ts, type: "whois", nick: p(1), text });
				if (req && ["318", "369", "402"].includes(m.command)) {
					this.whoisTo = null;
					if (req.info) deliver({ type: "whois", networkId: this.id, whois: req.info });
				}
				return;
			}
		}
		// other numerics: the server buffer
		let params = /^\d{3}$/.test(m.command) ? m.params.slice(1) : m.params;
		// "53 134 :Current local users 53, max 134" (265/266): keep the text
		if (params.length > 1) {
			const words = new Set(params[params.length - 1].match(/\d+/g) || []);
			if (params.slice(0, -1).every((x) => /^\d+$/.test(x) && words.has(x))) params = params.slice(-1);
		}
		this.add(srv, { time: ts, type: { 305: "back", 306: "away" }[m.command] || (/^[45]/.test(m.command) ? "error" : "status"), text: params.join(" ") });
	}

	// replies and reactions: hidden when the network can't carry them
	tagDenied(name) {
		let d = false;
		for (const t of (this.tagDeny || "").split(",")) { if (t === "*" || t === name) d = true; if (t === "-" + name) d = false; }
		return d;
	}
	sendPrefix() {
		const noTags = !this.caps.has("message-tags");
		const noReply = noTags || (this.tagDenied("reply") && this.tagDenied("draft/reply"));
		deliver({ type: "network_prefix", networkId: this.id, topic: this.prefixes + " " + this.prefixSym, noReply, noReact: noReply || this.tagDenied("draft/react") });
	}

	person(nick) {
		let x = this.people.get(fold(nick));
		if (!x) this.people.set(fold(nick), (x = { realname: "", account: "" }));
		return x;
	}
	// setRealname records a real name and tells the page (Extended layout)
	setRealname(nick, realname) {
		const x = this.person(nick);
		if (!realname || x.realname === realname) return;
		x.realname = realname;
		deliver({ type: "realname", networkId: this.id, nick, realname });
	}
	setOper(nick, on) {
		const k = fold(nick);
		if (this.opers.has(k) === on) return;
		on ? this.opers.add(k) : this.opers.delete(k);
		deliver({ type: "oper", networkId: this.id, nick, connected: on });
	}
	setAway(nick, on) {
		const k = fold(nick);
		if (this.away.has(k) === on) return;
		on ? this.away.add(k) : this.away.delete(k);
		this.sendPresence(k);
		for (const [id, u] of this.users) if (u.has(k)) this.sendUsers({ id });
	}
	bot(nick) {
		if (this.bots.has(fold(nick))) return;
		this.bots.add(fold(nick));
		deliver({ type: "bot", networkId: this.id, nick });
	}
	react(b, ref, nick, emoji, remove) {
		deliver({ type: "react", networkId: this.id, bufferId: b.id, ref, nick, emoji, remove });
	}

	modes(b, params) {
		if (!params.length) return;
		const args = params.slice(1);
		let add = true;
		const u = this.users.get(b.id);
		for (const c of params[0]) {
			if (c === "+") add = true;
			else if (c === "-") add = false;
			else if (this.prefixes.includes(c)) {
				const nick = args.shift();
				const cu = u?.get(fold(nick));
				if (!cu) continue;
				const sym = this.prefixSym[this.prefixes.indexOf(c)];
				let pfx = cu.prefix.replace(sym, "");
				if (add) pfx += sym;
				cu.prefix = [...this.prefixSym].filter((x) => pfx.includes(x)).join("");
			} else if ("beIkfljLqahyH".includes(c) && (add || c !== "l") && args.length) args.shift();
		}
	}

	cap(m) {
		const sub = m.params[1];
		const last = m.params[m.params.length - 1];
		const name = (c) => c.split("=")[0];
		// once connected they're news, or answers to the user's own /cap
		const show = (text) => { if (this.connected) this.status(`CAP ${sub}: ${text}`); };
		if (sub === "LS" || (sub === "LIST" && this.connected)) {
			if (m.params[2] === "*" && m.params.length > 3) { this.ls.push(...last.split(" ")); return; }
			const all = [...this.ls, ...last.split(" ")].filter(Boolean);
			this.ls = [];
			if (this.connected) return show(all.join(" "));
			this.serverCaps = all;
			this.noteMulti(all);
			this.noteReg(all);
			this.pickSASL(all.find((c) => /^sasl(=|$)/.test(c)));
			const req = all.map((c) => c.split("=")[0]).filter((c) => WANTED.includes(c) && (c !== "sasl" || this.sasl));
			req.length ? this.raw("CAP REQ :" + req.join(" ")) : this.raw("CAP END");
		} else if (sub === "ACK") {
			for (const c of last.split(" ").filter(Boolean)) c.startsWith("-") ? this.caps.delete(c.slice(1)) : this.caps.add(c);
			show(last);
			if (this.connected) {
				this.regSync();
				if (!this.loggedIn && last.split(" ").includes("sasl")) this.startSASL(); // services are back
				return;
			}
			if (!this.caps.has("sasl") || !this.startSASL()) this.raw("CAP END");
		} else if (sub === "NAK") this.connected ? show(last) : this.raw("CAP END");
		else if (sub === "NEW") {
			show(last);
			const caps = last.split(" ").filter(Boolean), sasl = caps.find((c) => /^sasl(=|$)/.test(c));
			this.serverCaps = [...this.serverCaps.filter((c) => !caps.some((x) => name(x) === name(c))), ...caps];
			this.noteMulti(caps); // other limits, once the server knows us longer
			if (caps.some((c) => name(c) === "draft/account-registration")) this.noteReg(caps);
			const req = caps.map(name).filter((c) => WANTED.includes(c) && (c !== "sasl" || (!this.loggedIn && this.pickSASL(sasl))));
			if (req.length) this.raw("CAP REQ :" + req.join(" "));
		}
		else if (sub === "DEL") {
			show(last);
			const gone = last.split(" ");
			for (const c of gone) this.caps.delete(c);
			this.serverCaps = this.serverCaps.filter((c) => !gone.includes(name(c)));
			this.regSync();
		}
	}

	// see internal/core/register.go
	noteReg(caps) {
		const v = (caps.find((c) => c.startsWith("draft/account-registration=")) || "").split("=").slice(1).join("=").split(",");
		const num = (k) => Number(v.find((x) => x.startsWith(k + "="))?.split("=")[1]) || 0;
		this.regWants = { custom: v.includes("custom-account-name"), email: v.includes("email-required"), min: num("min-password-length"), max: num("max-password-length") };
	}

	regInfo() {
		if (!this.connected || this.loggedIn || !this.caps.has("draft/account-registration")) return null;
		return { ...this.regWants, pending: this.reg?.code ? this.reg.account : "" };
	}

	regSync() {
		deliver({ type: "network_update", networkId: this.id, network: { id: this.id, register: this.regInfo() } });
	}

	regAnswer(m, text) {
		const r = this.reg, fail = m.command === "FAIL", p = m.params;
		if (!r || (fail && p[0] !== "REGISTER" && p[0] !== "VERIFY")) return false;
		let step = "error";
		if (fail) { if (p[0] === "REGISTER" && !r.code) this.reg = null; } else if (p[0] === "VERIFICATION_REQUIRED") { r.code = true; step = "code"; } else if (p[0] === "SUCCESS") {
			step = "done";
			this.reg = null;
			this.loggedIn = true;
			this.sasl = r.pass ? { user: p[1] || r.account, pass: r.pass } : this.sasl;
			this.status(text);
		} else return false;
		if (!fail && p[1] && p[1] !== "*") r.account = p[1];
		this.regSync();
		deliver({ type: "register", networkId: this.id, register: { step, account: r.account, text } });
		return true;
	}

	// see internal/core/scram.go
	pickSASL(cap) {
		const mechs = cap?.includes("=") ? cap.slice(5).split(",") : ["PLAIN"];
		this.saslNext = !cap || !this.sasl ? [] : ["SCRAM-SHA-256", "PLAIN"].filter((x) => mechs.includes(x) && (x === "PLAIN" || canScram()));
		return this.saslNext.length > 0;
	}

	startSASL() {
		const mech = this.saslNext?.shift();
		if (!mech) return false;
		this.saslIn = "";
		this.saslAbort = false;
		this.scram = mech === "PLAIN" ? null : new Scram(this.sasl.user, this.sasl.pass);
		this.raw("AUTHENTICATE " + mech);
		return true;
	}

	async saslStep(part) {
		const reply = (x) => { const s = btoa(unescape(encodeURIComponent(x))); for (let i = 0; i <= s.length; i += 400) this.raw("AUTHENTICATE " + (s.slice(i, i + 400) || "+")); };
		if (!this.scram) { if (part === "+" && this.sasl && !this.saslAbort) reply(`${this.sasl.user}\0${this.sasl.user}\0${this.sasl.pass}`); return; }
		if (part !== "+") this.saslIn += part;
		if (part.length === 400 && this.saslIn.length < 8000) return; // more to come
		const s = this.saslIn;
		this.saslIn = "";
		try { reply(await this.scram.next(atob(s))); } catch (e) {
			if (e.impostor) {
				this.saslNext = [];
				this.status(t("SASL: the server couldn't prove that it knows your password, so the login was stopped."), "error");
			}
			this.scram = null;
			this.saslAbort = true;
			this.raw("AUTHENTICATE *");
		}
	}

	noteMulti(caps) {
		const c = caps.find((x) => x.startsWith("draft/multiline="));
		if (c) this.multiMax = multiLimits(c.slice(16));
	}

	label(b, command) {
		if (!b || b.kind === "server" || NO_LABEL.includes(command.toUpperCase()) || !["labeled-response", "batch", "message-tags"].every((c) => this.caps.has(c))) return "";
		const l = "g" + ++this.labelSeq;
		this.labels.set(l, ABOUT_SERVER.includes(command.toUpperCase()) ? { tab: b, about: true } : { tab: b });
		if (this.labels.size > 200) this.labels.delete(this.labels.keys().next().value);
		return "label=" + l;
	}

	quietTag(b) {
		const l = this.label(b, "");
		if (l) this.labels.set(l.slice(6), QUIET);
		return l && ";" + l;
	}

	// ask sends a command typed in b
	ask(b, line) {
		// before the welcome only what helps to get in
		if (this.ws?.readyState !== WebSocket.OPEN || (!this.connected && !/^(NICK|CAP|PASS|AUTHENTICATE|PONG|QUIT)\b/i.test(line))) throw new Offline();
		const l = /^[@:]/.test(line) ? "" : this.label(b, line.split(" ")[0]);
		this.raw((l && "@" + l + " ") + line);
	}

	// replyTab is where to show a reply to something typed, undefined = the server tab
	replyTab(m) {
		const l = m.tags.label;
		if (l && this.labels.get(l) === QUIET) { this.labels.delete(l); return /^4|^FAIL$/.test(m.command) ? QUIET : undefined; }
		const r = l ? this.labels.get(l) : this.labelBatch.get(m.tags.batch), b = r?.tab;
		this.labels.delete(l);
		const ref = m.params[0] || "";
		if (m.command === "BATCH") { if (ref[0] === "+") { if (r) this.labelBatch.set(ref.slice(1), r); } else this.labelBatch.delete(ref.slice(1)); }
		if (!b || !this.buffers.has(fold(b.name)) || !/^(\d{3}|FAIL|WARN|NOTE)$/.test(m.command) || SERVER_TAB.includes(m.command)) return undefined;
		if (r.about && /^[^45F-W]/.test(m.command) && m.command !== "723") return undefined;
		if (/^[0-3]/.test(m.command) && this.isChannel(m.params[1] || "") && !this.buffers.get(fold(m.params[1]))?.joined) return undefined;
		return b;
	}

	// sendText says something of any length, typed in tab b; shown gets each message's text
	sendText(b, target, verb, text, replyTo, shown) {
		if (!this.connected) throw new Offline();
		const limit = Math.max(100, 512 - 2 - new TextEncoder().encode(target + this.nick).length - 10 - 76);
		const tab = this.buffers.get(fold(target)) || b; // errors are shown where it was meant to go
		const tags = () => {
			const l = [this.label(tab, verb), replyTo && this.caps.has("message-tags") ? `+draft/reply=${tagVal(replyTo)}` : ""].filter(Boolean).join(";");
			return l && "@" + l + " ";
		};
		const single = (line) => this.raw(`${tags()}${verb} ${target} :${line}`);
		if (!(this.multiMax && ["draft/multiline", "batch", "message-tags"].every((c) => this.caps.has(c)))) {
			for (const line of text.split("\n")) if (line) for (const part of splitLine(line, limit)) { single(part); shown(part); }
			return;
		}
		for (const chunk of multiChunks(text, limit, this.multiMax.lines, this.multiMax.bytes)) {
			if (chunk.length === 1) single(chunk[0].text);
			else {
				const ref = "g" + ++this.multiSeq;
				const head = tags(), label = head.match(/label=([^; ]+)/)?.[1];
				this.raw(`${head}BATCH +${ref} draft/multiline ${target}`);
				for (const l of chunk) this.raw(`@batch=${ref}${l.concat ? ";draft/multiline-concat" : ""} ${verb} ${target} :${l.text}`);
				this.raw("BATCH -" + ref);
				if (this.caps.has("echo-message")) this.raw("PING :lcml-" + ref); // see multiLost in internal/core/multiline.go
				if (this.caps.has("echo-message")) this.multiOut = [...this.multiOut.slice(-49), { target, lines: chunk.length, ref, label }];
			}
			shown(joinLines(chunk));
		}
	}

	byId(id) { return [...this.buffers.values()].find((x) => x.id === id); }

	// what the UI sends
	send(o) {
		const b = this.byId(o.bufferId);
		switch (o.type) {
			case "input":
				try { if (b) this.input(b, o.text, o.replyTo); } catch (e) {
					if (!(e instanceof Offline)) throw e;
					deliver({ type: "error", error: "not connected" });
				}
				break;
			case "history": { // everything kept in this tab (lines may arrive before the buffer is opened)
				const list = (b && this.msgs.get(b.id)) || [];
				deliver({ type: "history", bufferId: o.bufferId, messages: o.before ? list.filter((x) => x.id < o.before) : [...list], more: false });
				break;
			}
			case "around": { // everything in the tab; an older highlight than that comes with it
				const list = [...((b && this.msgs.get(b.id)) || [])], hit = this.hits.find((x) => x.id === o.msgId);
				if (b && hit && !list.some((x) => x.id === hit.id)) list.unshift(hit);
				if (b) deliver({ type: "around", bufferId: b.id, msgId: o.msgId, messages: list, more: false, newer: false });
				break;
			}
			case "read": if (b) b.lastRead = o.msgId; break;
			case "typing":
				if (b && b.kind !== "server" && this.caps.has("message-tags") && settings.value.shareTyping !== false) this.raw(`@+typing=${o.text}${this.quietTag(b)} TAGMSG ${b.name}`);
				break;
			case "account_register": {
				const w = (s) => s.replace(/[\s\0]/g, "").replace(/^:+/, "") || "*";
				this.reg = { account: w(o.username) === "*" ? this.nick : w(o.username), pass: o.password.replace(/[\r\n\0]/g, "") };
				this.raw(`REGISTER ${w(o.username)} ${w(o.text)} :${this.reg.pass}`);
				break;
			}
			case "account_verify": if (this.reg) this.raw(`VERIFY ${this.reg.account} :${o.text.replace(/[\r\n\0]/g, "")}`); break;
			case "account_cancel": this.reg = null; this.regSync(); break;
			case "react":
				if (b && this.connected && this.caps.has("message-tags")) {
					this.raw(`@+draft/${o.remove ? "unreact" : "react"}=${tagVal(o.text)};+draft/reply=${tagVal(o.replyTo)} TAGMSG ${b.name}`);
					if (!this.caps.has("echo-message")) this.react(b, o.replyTo, this.nick, o.text, !!o.remove);
				}
				break;
			case "thread": if (b) deliver({ type: "thread", bufferId: b.id, query: o.text, messages: this.msgs.get(b.id).filter((x) => x.msgid === o.text || x.thread === o.text) }); break;
			case "close": if (b) this.close(b); break;
			case "chan_modes":
				if (b?.kind === "channel" && b.joined && this.connected && !(Date.now() - this.modesTo.get(fold(b.name)) < 10000)) {
					this.modesTo.set(fold(b.name), Date.now());
					this.raw("MODE " + b.name);
				}
				break;
			case "mute": case "pin":
				if (b) { b[o.type === "mute" ? "muted" : "pinned"] = o.type === "mute" ? !!o.muted : o.muted ? Date.now() : 0; this.sendTab(b); }
				break;
			case "history_clear":
				if (b) { this.msgs.set(b.id, []); this.hits = this.hits.filter((x) => x.bufferId !== b.id); deliver({ type: "history_cleared", networkId: this.id, bufferId: b.id, buffer: { ...b } }); }
				break;
			case "user_info": {
				const k = fold(o.username);
				const pp = this.people.get(k) || {};
				deliver({ type: "user_info", networkId: this.id, nick: o.username, host: this.hosts.get(k), realname: pp.realname, account: pp.account });
				break;
			}
		}
	}

	// see modeAsk in internal/core/chanmodes.go
	modeAsk(args, b) {
		const f = args.trim().split(/\s+/), k = fold(f[0]);
		if (f.length !== 1 || !this.isChannel(f[0])) return;
		this.modeTo.delete(k);
		if (this.buffers.get(k)?.joined) this.modeTo.set(k, { buf: b, at: Date.now() });
	}

	close(b) {
		if (b.kind === "server") return;
		if (b.kind === "channel" && b.joined) this.raw("PART " + b.name + (partMsg() ? " :" + partMsg() : ""));
		this.buffers.delete(fold(b.name));
		this.msgs.delete(b.id);
		this.users.delete(b.id);
		this.syncMonitor();
		deliver({ type: "buffer_remove", networkId: this.id, bufferId: b.id });
	}

	say(b, text, replyTo) {
		this.sendText(b, b.name, "PRIVMSG", text, replyTo, (line) => {
			if (!this.caps.has("echo-message")) this.add(b, { type: "message", nick: this.nick, text: line, self: true, replyTo });
		});
	}

	input(b, text, replyTo) {
		if (!text.startsWith("/") || text.startsWith("//")) {
			if (b.kind === "server") { this.status(t("This is the server buffer: join a channel or /msg someone to talk."), "error"); return; }
			this.say(b, text.startsWith("//") ? text.slice(1) : text, replyTo);
			return;
		}
		const [cmd0, ...rest] = text.slice(1).split(" ");
		const cmd = cmd0.toLowerCase();
		const args = rest.join(" ").trim();
		const a = args.split(" ");
		const here = b.kind === "server" ? "" : b.name;
		// @#chan (STATUSMSG): its channel, marked
		const statusChan = (target) => { const c = target.replace(new RegExp(`^[${this.prefixSym.replace(/[\]\\^-]/g, "\\$&")}]+`), ""); return c !== target && this.isChannel(c) ? c : ""; };
		const echo = (target, type, line) => {
			if (this.caps.has("echo-message")) return;
			const sc = statusChan(target);
			if (sc) { this.add(this.buffer(sc, "channel"), { type, nick: this.nick, text: line, self: true, target }); return; }
			const tb = this.isChannel(target) || this.buffers.has(fold(target)) ? this.buffer(target, this.isChannel(target) ? "channel" : "query") : b;
			this.add(tb, { type, nick: this.nick, text: line, self: true });
		};
		// the same texts as accounts get (internal/core/input.go)
		const error = (text) => deliver({ type: "error", error: text });
		const usage = (how) => error(`usage: /${cmd} ${how}`);
		const inChan = b.kind === "channel";
		switch (cmd) {
			case "me":
				if (!here) return error("/me needs a channel or query");
				this.ask(b, `PRIVMSG ${here} :\x01ACTION ${args}\x01`);
				echo(here, "action", args);
				return;
			case "msg": case "query": case "q": {
				const target = a[0];
				if (!target) return usage("<nick|#channel> [message]");
				const msg = a.slice(1).join(" ");
				const qb = this.isChannel(target) || statusChan(target) ? null : this.buffer(target, "query");
				if (qb && cmd !== "msg") setActive(qb.id);
				if (msg) this.sendText(b, target, "PRIVMSG", msg, "", (line) => echo(target, "message", line));
				return;
			}
			case "notice":
				if (!a[0]) return usage("<target> <message>");
				this.sendText(b, a[0], "NOTICE", a.slice(1).join(" "), "", (line) => echo(a[0], "notice", line));
				return;
			case "join": case "j": {
				if (!a[0] && !inChan) return usage("<#channel> [key]");
				const [names, ...more] = args.replace(/,\s+/g, ",").split(" "); // "#a, #b" too
				const chans = (names || here).split(",").filter(Boolean).map((c) => (this.isChannel(c) ? c : "#" + c));
				if (!chans.length) return usage("<#channel> [key]");
				const keys = names ? more.join(" ").trim() : this.keys.get(fold(here)) || "";
				keys.split(",").forEach((k, i) => { if (k && chans[i]) this.keys.set(fold(chans[i]), k); });
				this.pendingSwitch = fold(chans[0]);
				this.ask(b, `JOIN ${chans.join(",")}${keys && " " + keys}`);
				return;
			}
			case "part": case "leave": {
				let ch = here, why = args;
				if (this.isChannel(a[0])) { ch = a[0]; why = a.slice(1).join(" "); }
				if (!this.isChannel(ch)) return error("not a channel");
				why ||= partMsg();
				this.ask(b, `PART ${ch}${why ? " :" + why : ""}`);
				return;
			}
			case "close": this.close(b); return;
			case "topic": {
				let ch = here, txt = args;
				if (a[0] && this.isChannel(a[0])) { ch = a[0]; txt = args.slice(a[0].length).trim(); } // /topic #chan [text]
				if (!this.isChannel(ch)) return error("/topic needs a channel");
				if (!txt) this.topicTo.set(fold(ch), this.buffers.get(fold(ch))?.joined ? b : this.buffers.get("*")); // not in it: the server tab
				this.ask(b, txt === "-clear" ? `TOPIC ${ch} :` : txt ? `TOPIC ${ch} :${txt}` : `TOPIC ${ch}`); // -clear: WeeChat's
				return;
			}
				return;
			case "op": case "deop": case "voice": case "devoice": {
				if (!args.trim()) return usage("<nick> [nick…]");
				if (!inChan) return error(`/${cmd} needs a channel`);
				const c = { op: "+o", deop: "-o", voice: "+v", devoice: "-v" }[cmd];
				this.ask(b, `MODE ${here} ${c[0]}${c[1].repeat(a.length)} ${a.join(" ")}`);
				return;
			}
			case "names": {
				const ch = a[0] && this.isChannel(a[0]) ? a[0] : inChan ? here : "";
				if (!ch) return error("usage: /names <#channel>");
				this.namesTo.set(fold(ch), { to: this.buffers.get(fold(ch))?.joined ? b : this.buffers.get("*"), list: [] });
				this.ask(b, "NAMES " + ch);
				return;
			}
			case "cycle": {
				let ch = here, why = args;
				if (a[0] && this.isChannel(a[0])) { ch = a[0]; why = a.slice(1).join(" "); } else if (!inChan) return error("/cycle needs a channel");
				why ||= partMsg();
				const key = this.keys.get(fold(ch));
				this.ask(b, `PART ${ch}${why ? " :" + why : ""}`);
				this.ask(b, `JOIN ${ch}${key ? " " + key : ""}`);
				return;
			}
			case "ban": case "unban": case "kickban": case "kb": {
				let ch = here, w = a;
				if (a[0] && this.isChannel(a[0])) { ch = a[0]; w = a.slice(1); } else if (!inChan) return error(`/${cmd} needs a channel`);
				if (!w[0]) { if (cmd !== "ban") usage("[#channel] <nick|mask>"); else { this.bansTo = { key: fold(ch), buf: b, at: Date.now(), bans: [] }; this.ask(b, `MODE ${ch} +b`); } return; } // the ban list window
				const uh = this.hosts.get(fold(w[0]));
				const mask = /[!@*?:~$]/.test(w[0]) ? w[0] : uh ? "*!*@" + uh.split("@")[1] : w[0] + "!*@*"; // a nick: *!*@host when known
				this.ask(b, `MODE ${ch} ${cmd === "unban" ? "-b" : "+b"} ${mask}`);
				if (cmd === "kickban" || cmd === "kb") this.ask(b, `KICK ${ch} ${w[0]} :${w.slice(1).join(" ")}`);
				return;
			}
			case "kick":
				if (!a[0]) return usage("<nick> [reason]");
				if (!inChan) return error("/kick needs a channel");
				this.ask(b, `KICK ${here} ${a[0]} :${a.slice(1).join(" ")}`);
				return;
			case "invite": {
				if (!a[0]) return usage("<nick> [#channel]");
				const ch = a.slice(1).join(" ").trim() || here;
				if (!this.isChannel(ch)) return error("/invite needs a channel");
				this.ask(b, `INVITE ${a[0]} ${ch}`);
				return;
			}
			case "mode": { // as on the server: the channel's name can be left out
				const line = !args || (b.kind === "channel" && !this.isChannel(a[0]) && a[0] !== this.nick) ? (b.name + " " + args).trim() : args;
				this.modeAsk(line, b);
				this.ask(b, "MODE " + line);
				return;
			}
			case "umode": this.ask(b, ("MODE " + this.nick + " " + args).trim()); return; // your own user modes
			case "whois": case "wi": case "wii": {
				const nick = a[0] || (b.kind === "query" ? b.name : "");
				if (!nick) return usage("<nick>");
				if (nick.includes(",")) { this.ask(b, "WHOIS " + nick); return; } // several: their lines go to the server tab
				// where the lines go: the WHOIS display setting, as with accounts
				const mode = settings.value.whoisOutput || "popup";
				this.whoisTo = mode === "query" ? { buf: this.buffer(nick, "query") }
					: mode === "server" ? { buf: this.buffers.get("*"), info: { nick } }
					: { info: { nick }, only: true };
				this.whoisTo.nick = nick;
				this.ask(b, cmd === "wii" ? `WHOIS ${nick} ${nick}` : `WHOIS ${nick}`);
				return;
			}
			case "nick": if (!a[0]) return usage("<newnick>"); this.nickAsked = fold(a[0]); if (!this.connected) this.wantNick = a[0]; this.ask(b, "NICK " + a[0]); return;
			case "away": case "back":
				this.awayAsked = { key: b.kind === "server" ? "*" : b.name, at: Date.now() };
				this.ask(b, args && cmd === "away" ? "AWAY :" + args : "AWAY"); return; // HexChat's
			case "ctcp": if (!a[1]) return usage("<nick> <command> [args]"); this.ask(b, `PRIVMSG ${a[0]} :\x01${a.slice(1).join(" ").toUpperCase()}\x01`); return;
			case "quote": case "raw": if (!args.trim()) return usage("<raw IRC line>"); if (a.length === 2 && a[0].toUpperCase() === "MODE") this.modeAsk(a[1], b); this.ask(b, args); return;
			case "banlist":
				if (!inChan) return error("/banlist needs a channel");
				this.bansTo = { key: fold(here), buf: b, at: Date.now(), bans: [] };
				this.ask(b, `MODE ${here} +b`);
				return;
			case "cap": { // as on the server: alone = what we know, without asking
				if (!a.length || !a[0]) {
					this.status(t("Client capabilities the server supports: {caps}", { caps: this.serverCaps.join(" ") }));
					this.status(t("Client capabilities currently enabled: {caps}", { caps: [...this.caps].sort().join(" ") }));
					return;
				}
				const sub = a[0].toUpperCase(), rest = a.slice(1).join(" ");
				if (!["LS", "LIST", "END", "REQ", "ACK"].includes(sub)) return usage("[ls|list|req <capability…>|end]");
				if (!rest && (sub === "REQ" || sub === "ACK")) return usage(sub.toLowerCase() + " <capability…>");
				this.ask(b, sub === "LS" ? "CAP LS 302" : `CAP ${sub}${rest ? " :" + rest : ""}`);
				return;
			}
			case "list": this.ask(b, ("LIST " + args).trim()); return;
			case "server": // the raw buffer is account-only; SERVER would go to the ircd
				this.add(b, { type: "error", text: t("/{cmd} isn't available in guest mode", { cmd }) }); return;
			case "connect": this.connect(); return;
			case "quit": case "disconnect": this.disconnect(args || quitMsg()); return;
			default:
				this.ask(b, cmd.toUpperCase() + (args ? " " + args : "")); // /ns, /cs, … go to the server as typed
		}
	}
}

// highlights of every network, newest first
function highlights(o) {
	const l = [...guests.values()].flatMap((g) => g.hits).filter((x) => !o.before || x.id < o.before).sort((x, y) => y.id - x.id);
	deliver({ type: "highlights", hits: l.slice(0, 50), more: l.length > 50 });
}

// search looks through the lines this page still has, like internal/core/search.go
function search(o) {
	let from = "";
	const words = o.text.split(/\s+/).filter((w) => { if (!/^from:./i.test(w)) return w; from = fold(w.slice(5)); return false; }).join(" ").toLowerCase();
	if (!words && !from) { deliver({ type: "error", re: "search", error: "type something to search for" }); return; }
	const l = [];
	for (const g of guests.values()) {
		if (o.networkId && g.id !== o.networkId) continue;
		for (const [id, msgs] of g.msgs) {
			if (o.bufferId && id !== o.bufferId) continue;
			for (const m of msgs) {
				if (["message", "action", "notice"].includes(m.type) && (!from || fold(m.nick) === from) && (!words || stripIRC(m.text || "").toLowerCase().includes(words))) l.push({ ...m, networkId: g.id });
			}
		}
	}
	l.sort((x, y) => y.time - x.time || y.id - x.id);
	const at = o.before ? l.findIndex((m) => m.id === o.before) + 1 : 0; // not there any more: neither is anything older
	const rest = o.before && !at ? [] : l.slice(at);
	deliver({ type: "search", query: o.text, bufferId: o.bufferId, networkId: o.networkId, hits: rest.slice(0, 50), more: rest.length > 50 });
}

// what the UI sends, to the network it's about
function send(o) {
	switch (o.type) {
		case "search": search(o); return;
		case "highlights": highlights(o); return;
		case "network_remove": {
			const g = guests.get(o.networkId);
			if (!g) return;
			guests.delete(g.id);
			g.disconnect(quitMsg());
			g.removed = true;
			deliver({ type: "network_remove", networkId: g.id });
			return;
		}
	}
	const g = o.bufferId ? [...guests.values()].find((x) => x.byId(o.bufferId)) : guests.get(o.networkId);
	g?.send(o);
}

const quitAll = () => { for (const g of guests.values()) g.raw("QUIT :" + quitMsg()); };

// startGuest connects a guest to a network, the first or one more; settings
// stay in this browser only.
export function startGuest(opts) {
	const first = auth.value !== "loggedIn";
	const g = new Guest(opts);
	guests.set(g.id, g);
	if (first) {
		settings.value = { ...settings.value, syncSettings: false };
		setTransport({ send });
		connState.value = "open"; // there's no bouncer to lose: each network's server tab says how it's doing
		auth.value = "loggedIn";
		// closing the page ends the chat: the browser asks first (not Safari on
		// iPhones). Saying no keeps the chat, so the QUIT waits for pagehide.
		window.addEventListener("beforeunload", (e) => {
			if (!leaving && [...guests.values()].some((g) => g.connected)) { e.preventDefault(); e.returnValue = "1"; }
		});
		window.addEventListener("pagehide", quitAll);
		deliver({ type: "init", username: g.nick, isAdmin: false, settings: undefined, networks: [g.netInfo()] });
	} else deliver({ type: "network_new", networkId: g.id, network: g.netInfo() });
	g.start();
	return g;
}
// guestNets: the numbers of the [[public.networks]] in the list
export const guestNets = () => [...guests.values()].map((g) => g.netCfg.index);
let leaving = false; // "Quit and leave": already decided
export function quitGuest() { leaving = true; quitAll(); setTimeout(() => location.reload(), 300); }
export { getHistory, activeId };

// whoisText is the text after "[nick] ", like whoisText in internal/core/whois.go
function whoisText(cmd, p) {
	const last = p[p.length - 1], arg = p[2] ?? "";
	switch (cmd) {
		case "311": case "314": return `${cmd === "314" ? "was " : ""}(${arg}@${p[3] ?? ""}): ${last}`;
		case "312": return `${arg} (${last})`;
		case "319": return last.trim();
		case "330": return `${last} ${arg}`;
		case "338": return p.length > 3 ? `${last} ${arg}` : last;
		case "344": case "569": return `${last} (${arg})`; // is connecting from AS24940 […]
		case "350": { const mid = p.slice(2, -1).join(" ").trim(); return mid ? `${last} (${mid})` : last; }
		case "301": return last && last !== "*" && p.length > 2 ? "is away: " + last : "is away";
		default: return last;
	}
}

// whoisAdd fills the popup's info like WhoisInfo.add in internal/core/whois.go.
function whoisAdd(w, cmd, p, text) {
	const last = p[p.length - 1];
	switch (cmd) {
		case "311": w.nick = p[1]; w.user = p[2]; w.host = p[3]; w.realname = last; break;
		case "312": w.server = p[2]; w.serverInfo = last; break;
		case "319": (w.channels ||= []).push(...last.trim().split(/\s+/).filter(Boolean)); break;
		case "330": w.account = p[2]; break;
		case "301": w.away = last; break;
		case "317": w.idle = Number(p[2]) || 0; if (p.length > 4) w.signon = Number(p[3]) || 0; break;
		case "335": w.bot = true; break;
		case "671": w.secure = true; break;
		case "313": w.oper = last; break;
		case "401": case "402": w.noSuch = true; break;
		case "318": break;
		default: (w.lines ||= []).push(text);
	}
}
