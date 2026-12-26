// /format: Markdown-style markup turned into IRC formatting codes.
//   __bold__ or **bold**, _italic_, ~~strikethrough~~, `monospace`, ||spoiler||
// A backslash before a marker keeps it as typed. Markers inside a word
// (snake_case), links and `monospace` text are left alone.

// a marker opens before a non-space and not after a letter or digit, and
// closes the other way round
const pair = (m) => new RegExp(`(?<![\\p{L}\\p{N}_])${m}(?=\\S)([^\\n]+?)(?<=\\S)${m}(?![\\p{L}\\p{N}_])`, "gu");
const BOLD = pair("__"), STARS = pair("\\*\\*"), ITALIC = pair("(?<!_)_(?!_)"), STRIKE = pair("~~"), SPOILER = pair("\\|\\|");
// taken out first, so nothing in them is formatted: escapes, code, links
const KEEP = /\\([\\`*_~|])|`([^`\n]+)`|(?:(?:https?|ftp):\/\/|www\.)[^\s<>"]+?(?=[*_~|]*(?:[\s<>"]|$))/gi;

// closeFormat ends each line that still has a background or reverse on with a
// reset: HexChat and others paint the rest of the line in it otherwise. A
// colour code without numbers at the very end isn't enough for them.
export function closeFormat(text) {
	if (/^\/(?!\/|(?:me|msg|notice|topic) )/i.test(text)) return text; // other commands
	return text.split("\n").map((line) => {
		let bg = false, rev = false, last = "";
		for (const [c] of line.matchAll(/\x03(?:\d{1,2}(?:,\d{1,2})?)?|\x04(?:[0-9a-f]{6}(?:,[0-9a-f]{6})?)?|[\x0f\x16]/gi)) {
			last = c;
			if (c === "\x0f") bg = rev = false;
			else if (c === "\x16") rev = !rev;
			else if (c.length === 1) bg = false;
			else if (c.includes(",")) bg = !c.endsWith(",99");
		}
		if (bg || rev) return line + "\x0f";
		return line.length > 1 && line.endsWith("\x03") && last === "\x03" ? line.slice(0, -1) + "\x0f" : line;
	}).join("\n");
}

// colour: the code of the colour in use, to go back to after a spoiler.
export function markup(text, colour = "") {
	const kept = [];
	const keep = (s) => "\x00" + String.fromCharCode(0xe000 + kept.push(s) - 1) + "\x00";
	return text.replace(/\x00/g, "")
		.replace(KEEP, (m, esc, code) => (kept.length >= 6000 ? m : keep(esc ?? (code !== undefined ? `\x11${code}\x11` : m))))
		.replace(BOLD, "\x02$1\x02")
		.replace(STARS, "\x02$1\x02")
		.replace(ITALIC, "\x1d$1\x1d")
		.replace(STRIKE, "\x1e$1\x1e")
		// black on black; the \x02\x02 keeps a digit after it from being read as a colour
		.replace(SPOILER, (m, s, at, all) => `\x0301,01${s}` + (colour || "\x03" + (/\d/.test(all[at + m.length] || "") ? "\x02\x02" : "")))
		.replace(/\x00([\ue000-\uf8ff])\x00/g, (_, c) => kept[c.charCodeAt(0) - 0xe000]);
}
