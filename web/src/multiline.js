// IRCv3 draft/multiline for guests, whose browser speaks IRC itself. The
// same rules as internal/core/multiline.go.
const enc = new TextEncoder();
const bytes = (s) => enc.encode(s).length;

// splitLine cuts a line into pieces of at most limit bytes, after a space
// when possible; the pieces put together are the same line again.
export function splitLine(text, limit) {
	const out = [];
	let cur = "", size = 0, space = 0; // space: just after cur's last one
	for (const c of text) { // by character: never inside one
		const n = bytes(c);
		if (cur && size + n > limit) {
			const cut = space > cur.length / 2 ? space : cur.length;
			out.push(cur.slice(0, cut));
			cur = cur.slice(cut);
			size = bytes(cur);
			space = 0;
		}
		cur += c;
		size += n;
		if (c === " ") space = cur.length;
	}
	out.push(cur);
	return out;
}

// multiChunks splits text into messages [{ text, concat }] within the
// server's limits, between lines when possible, without blank lines at their ends.
export function multiChunks(text, limit, maxLines, maxBytes) {
	const out = [];
	let cur = [], size = 0;
	const flush = () => {
		while (cur.length && !cur[0].text) cur.shift();
		while (cur.length && !cur.at(-1).text) cur.pop();
		if (cur.length) out.push(cur);
		cur = [];
		size = 0;
	};
	for (const line of text.split("\n")) {
		const parts = splitLine(line, Math.min(limit, maxBytes));
		if (cur.length + parts.length > maxLines || size + bytes(line) + 1 > maxBytes) flush();
		parts.forEach((p, i) => {
			const n = bytes(p) + 1;
			if (cur.length >= maxLines || size + n > maxBytes) flush();
			cur.push({ text: p, concat: i > 0 && cur.length > 0 });
			size += n;
		});
	}
	flush();
	return out;
}

export const joinLines = (lines) => lines.map((l, i) => (i && !l.concat ? "\n" : "") + l.text).join("");

// multiLimits reads "max-bytes=1500,max-lines=7"; null = not usable
export function multiLimits(value) {
	const v = Object.fromEntries((value || "").split(",").map((x) => x.split("=")));
	const lines = v["max-lines"] === undefined ? 100 : Number(v["max-lines"]), size = Number(v["max-bytes"]);
	return size > 0 && lines > 1 ? { lines: Math.min(lines, 500), bytes: Math.min(size, 40000) } : null;
}

// MultiIn puts incoming batches together.
export class MultiIn {
	open = new Map(); // reference -> { m: its BATCH line, lines, size }

	// feed returns undefined for a line that isn't part of one, null for one
	// that is, and the whole message (as one line of IRC) when it ended.
	feed(m) {
		if (m.command === "BATCH") {
			const ref = m.params[0] || "";
			if (ref[0] === "+") {
				if (m.params[1] !== "draft/multiline") return undefined;
				if (this.open.size < 64) this.open.set(ref.slice(1), { m, lines: [], size: 0 });
				return null;
			}
			const b = this.open.get(ref.slice(1));
			if (!b) return undefined;
			this.open.delete(ref.slice(1));
			const first = b.lines[0];
			const lines = b.lines.map((l) => ({ text: l.params.at(-1), concat: "draft/multiline-concat" in l.tags }));
			if (!lines.some((l) => l.text)) return null;
			const { batch, "draft/multiline-concat": _, ...tags } = { ...first.tags, ...b.m.tags };
			return { tags, prefix: first.prefix || b.m.prefix, command: first.command, params: [first.params[0], joinLines(lines)] };
		}
		const b = this.open.get(m.tags.batch);
		if (!b) return undefined;
		const n = bytes(m.params.at(-1) || "") + 1, first = b.lines[0];
		if ((m.command === "PRIVMSG" || m.command === "NOTICE") && m.params.length > 1 && b.lines.length < 1000 && b.size + n <= 131072
			&& (!first || (first.command === m.command && first.params[0].toLowerCase() === m.params[0].toLowerCase()))) {
			b.lines.push(m);
			b.size += n;
		}
		return null;
	}
}
