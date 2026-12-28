// Sent lines per buffer (Up/Down in the message box). Accounts keep the last
// ones in this browser so they survive a reload; guests only in the open tab.
const KEY = "lc.inputs";
const KEEP = 20; // lines saved per buffer
const MAX_LINE = 2000, MAX_TOTAL = 300000; // characters; the buffers used longest ago go first
const mem = new Map();

// Lines that may hold a password or a channel key are never saved. Better one
// harmless line too many: it's still there until the page is closed.
const SECRET = /^(identify|id|pass|password|passwd|passphrase|setpass|resetpass|sasl|sasl_\w+|auth|authenticate|login|oper|register|ghost|recover|regain|release|group|confirm|drop)$/i;
export function mayHoldSecret(text) {
	const s = text.trim();
	const words = s.split(/[\s:]+/).map((w) => w.replace(/^[^\w]+/, ""));
	if (!s.startsWith("/")) return words.slice(0, 4).some((w) => SECRET.test(w)); // "identify x" to NickServ, "msg nickserv identify x"
	if (/^\/(j|join|quote\s+join|raw\s+join)\s+\S+\s+\S/i.test(s)) return true; // join with a key
	if (/\s\+\w*k\w*(\s|$)/.test(s)) return true; // mode +k
	return words.some((w) => SECRET.test(w));
}

// {user: {"network/buffer": [lines]}}, buffers in order of last use
function read() {
	try {
		const all = JSON.parse(localStorage.getItem(KEY));
		return all && typeof all === "object" ? all : {};
	} catch { return {}; }
}

// user is "" for guests (nothing is saved)
export function inputHistory(user, net, buf, id) {
	const k = user + "/" + id;
	if (!mem.has(k)) {
		const name = user && net && buf ? net.id + "/" + buf.name.toLowerCase() : "";
		const saved = name && read()[user]?.[name];
		mem.set(k, { id, user, name, list: Array.isArray(saved) ? [...saved] : [], pos: -1 });
	}
	const h = mem.get(k);
	h.pos = -1;
	return h;
}

export function addInput(h, text) {
	h.list.push(text);
	if (h.list.length > 100) h.list.shift();
	h.pos = -1;
	if (!h.name || text.length > MAX_LINE || mayHoldSecret(text)) return;
	const all = read(); // read again: another tab may have added lines
	const mine = (all[h.user] ??= {});
	const list = [...(mine[h.name] || []), text].slice(-KEEP);
	delete mine[h.name]; // to the end: used last
	mine[h.name] = list;
	let out = JSON.stringify(all);
	for (const k of Object.keys(mine)) {
		if (out.length <= MAX_TOTAL || k === h.name) break;
		delete mine[k];
		out = JSON.stringify(all);
	}
	try { localStorage.setItem(KEY, out); } catch { /* storage full or blocked: kept in the tab */ }
}

// What's written but not sent, per conversation (a buffer id, or a thread's
// key) while the page is open: the box goes away for Settings and is shared by
// all channels.
const drafts = new Map(); // key -> {text, start, end}
let box = null; // the message box on the screen: {key, el}

// openDraft: call when a box opens for a conversation; returns what to do
// when it closes or moves to another one.
export function openDraft(key, el, main = true) {
	const d = drafts.get(key);
	drafts.delete(key);
	el.value = d?.text || "";
	if (d) el.setSelectionRange(d.start, d.end);
	const mine = { key, el };
	if (main) box = mine;
	return () => {
		if (el.value.trim()) drafts.set(key, { text: el.value, start: el.selectionStart, end: el.selectionEnd });
		if (box === mine) box = null;
	};
}

// boxOf is the message box if it's showing this conversation.
export const boxOf = (key) => (box?.key === key ? box.el : null);

// addToDraft adds a word to a conversation that isn't on the screen.
export function addToDraft(key, text) {
	const old = drafts.get(key)?.text || "";
	const all = old + (old && !/\s$/.test(old) ? " " : "") + text;
	drafts.set(key, { text: all, start: all.length, end: all.length });
}

// signing out leaves nothing behind on a shared computer
export function forgetInputs(user) {
	mem.clear();
	drafts.clear();
	if (box) box.el.value = "";
	const all = read();
	delete all[user];
	try { Object.keys(all).length ? localStorage.setItem(KEY, JSON.stringify(all)) : localStorage.removeItem(KEY); } catch { /* blocked */ }
}
