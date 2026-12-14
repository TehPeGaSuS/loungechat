// Interface translations. Strings are written in English in the code and
// wrapped in t(); a catalog (src/i18n/<code>.json) maps that English text
// to the translation, and anything missing stays in English. Only
// LoungeChat's own interface is translated: what the IRC server sends
// (MOTD, numerics, notices, error texts) is always shown as sent.
//
//   t("Connect")                          → "Ligar"
//   t("Connected to {host}", { host })    → "Ligado a irc.example.org"
//   tn(n, "{n} user", "{n} users")        → "3 utilizadores"
//   tx("Use {cmd} to register", { cmd: <code>/NS REGISTER</code> })
//
// See docs/TRANSLATING.md. Adding a language: a catalog file in src/i18n/
// and an entry in LANGUAGES.

// label is the language's own name, so people can find theirs
export const LANGUAGES = [
	{ code: "en-US", label: "English (US)" },
	{ code: "pt-PT", label: "Português (Portugal)" },
];

const CATALOGS = import.meta.glob("./i18n/*.json", { import: "default" });
const STORE_KEY = "lc.language";

let current = "en-US";
let catalog = null;

function find(code) {
	if (typeof code !== "string" || !code) return null;
	code = code.toLowerCase();
	return LANGUAGES.find((l) => l.code.toLowerCase() === code)
		// "pt", "pt-BR"… get the closest one we have
		|| LANGUAGES.find((l) => l.code.toLowerCase().split("-")[0] === code.split("-")[0])
		|| null;
}

function stored() {
	try { return localStorage.getItem(STORE_KEY); } catch { return null; }
}

// Picks the language before the first render: the user's choice on this
// device, then the browser's languages, then English. English needs no
// catalog; any other is fetched only when it's the one in use.
export async function initLanguage() {
	const browser = navigator.languages?.length ? navigator.languages : [navigator.language];
	for (const c of [stored(), ...browser]) {
		const lang = find(c);
		if (lang) { current = lang.code; break; }
	}
	document.documentElement.lang = current;
	const load = CATALOGS[`./i18n/${current}.json`];
	if (current !== "en-US" && load) {
		try { catalog = await load(); } catch { catalog = null; }
	}
}

export function getLanguage() {
	return current;
}

// The user's choice for this device. Many strings never re-render (message
// lines), so the page reloads to apply it.
export function setLanguage(code) {
	const lang = find(code);
	if (!lang || lang.code === current) return;
	try { localStorage.setItem(STORE_KEY, lang.code); } catch { /* private mode */ }
	location.reload();
}

function fill(s, vars) {
	return vars ? s.replace(/\{(\w+)\}/g, (m, k) => (k in vars ? String(vars[k]) : m)) : s;
}

export function t(text, vars) {
	return fill((catalog && catalog[text]) || text, vars);
}

// "1 user" / "3 users": both English forms are catalog keys. {n} is filled in.
export function tn(n, one, other, vars) {
	return t(n === 1 ? one : other, { n, ...vars });
}

// t() for sentences with markup inside: {name} placeholders become the given
// elements, so the word order can change between languages.
export function tx(text, parts) {
	const out = [];
	const s = t(text);
	const re = /\{(\w+)\}/g;
	let last = 0, m;
	while ((m = re.exec(s))) {
		if (m.index > last) out.push(s.slice(last, m.index));
		out.push(m[1] in parts ? parts[m[1]] : m[0]);
		last = re.lastIndex;
	}
	if (last < s.length) out.push(s.slice(last));
	return out;
}

// A line LoungeChat itself wrote (status, errors): the server sends the key
// and values in m.i18n; older lines only have the English text.
export function lineText(m) {
	if (!m.i18n) return m.text;
	try {
		const [key, vars] = JSON.parse(m.i18n);
		return t(key, vars);
	} catch {
		return m.text;
	}
}

// Dates as ISO, whatever the language: %F (2026-12-14) and %F %T. Locale
// formats put the month first in English (12/14/2026), which confuses Europe.
const pad = (n) => String(n).padStart(2, "0");
export function fmtDate(ms) {
	const d = new Date(ms);
	return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}
export function fmtDateTime(ms) {
	const d = new Date(ms);
	return `${fmtDate(d)} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}
