// /boast, like WeeChat's weestats.py: how much IRC there is in here, for the
// message box. Only counts, never names, and only what's true right now:
// connected networks and channels we're in.
import { state } from "./state.js";
import { brand } from "./brand.jsx";
import { tn } from "./i18n.js";

const same = (a, b) => (a || "").toLowerCase() === (b || "").toLowerCase();

// isOp: operator or higher (admin, owner…), by the network's own PREFIX
function isOp(net, buf) {
	const me = buf.users?.find((u) => same(u.nick, net.currentNick));
	const upTo = (net.prefixModes || "ov").indexOf("o");
	return [...(me?.prefix || "")].some((p) => { const i = (net.prefixSyms || "@+").indexOf(p); return i >= 0 && i <= upTo; });
}

export function boast() {
	const nets = state.networks.filter((n) => n.connected);
	const all = nets.flatMap((net) => net.buffers.map((buf) => ({ net, buf })));
	const chans = all.filter(({ buf }) => buf.kind === "channel" && (buf.in ?? buf.joined));
	const ops = chans.filter(({ net, buf }) => isOp(net, buf)).length;
	const pms = all.filter(({ buf }) => buf.kind === "query").length;
	const opers = nets.filter((n) => n.opers?.some((x) => same(x, n.currentNick))).length;
	return brand().name + ": " + [
		tn(nets.length, "{n} network", "{n} networks"),
		chans.length && (ops ? tn(chans.length, "{n} channel (op in {ops})", "{n} channels (op in {ops})", { ops }) : tn(chans.length, "{n} channel", "{n} channels")),
		pms && tn(pms, "{n} private conversation", "{n} private conversations"),
		opers && tn(opers, "IRC operator on {n} network", "IRC operator on {n} networks"),
	].filter(Boolean).join(", ");
}
