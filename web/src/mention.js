// Does a text mention the user? Same rules as isHighlight in
// internal/core/ircconn.go, without its list of nicks: that one is only for
// channels, and guest.js checks it there.
import { settings } from "./settings.jsx";
import { stripIRC } from "./format.jsx";

const made = new Map(); // word list -> RegExp, or null when empty
function wordsRe(list) {
	if (!made.has(list)) {
		if (made.size > 50) made.clear();
		const words = list.split(",").map((w) => w.trim()).filter(Boolean).map((w) => w.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"));
		made.set(list, words.length ? new RegExp(`(?:^|[^\\p{L}\\p{N}_])(?:${words.join("|")})(?:$|[^\\p{L}\\p{N}_])`, "iu") : null);
	}
	return made.get(list);
}

export function mentions(text, myNick) {
	const s = settings.value, plain = stripIRC(text);
	const has = (list) => !!wordsRe(list || "")?.test(plain);
	return (has(myNick) || has(s.highlights)) && !has(s.highlightExceptions);
}
