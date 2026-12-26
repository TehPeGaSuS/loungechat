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
