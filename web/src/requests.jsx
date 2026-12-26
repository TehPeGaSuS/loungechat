// Settings → Requests: accounts people asked for on IRC with !request.
import { signal } from "@preact/signals";
import { useEffect } from "preact/hooks";
import { send } from "./state.js";
import { confirmDialog } from "./contextmenu.jsx";
import { t, tn, fmtDateTime } from "./i18n.js";
import { formatHost } from "./format.jsx";

export const requests = signal({ on: false, open: 0, news: 0 }); // items: only after asking for them

export function noteRequests(r) {
	if (!r) return;
	const old = requests.value;
	// without items: something changed, e.g. someone got their answer
	requests.value = { ...old, ...r, items: r.items || old.items, news: old.news + (r.items ? 0 : 1) };
}

const same = (a, b) => (a.networkId === b.networkId || a.network.toLowerCase() === b.network.toLowerCase()) && a.account.toLowerCase() === b.account.toLowerCase();

function Card({ r, all }) {
	const open = r.status === "open";
	const days = Math.max(0, Math.floor((Date.now() - r.registered) / 864e5));
	const y = Math.floor(days / 365), d = days % 365; // like NickServ: 10 years, 296 days
	const age = [y > 0 && tn(y, "{n} year", "{n} years"), (d > 0 || !y) && tn(d, "{n} day", "{n} days")].filter(Boolean).join(", ");
	const before = open ? all.filter((o) => o.id !== r.id && o.status !== "open" && same(o, r)) : [];
	const decide = (enabled, note, remove) => send({ type: "request_decide", requestId: r.id, enabled, note, remove });
	const outcome = (o) => o.status === "approved" ? t("Approved by {admin} at {date}", { admin: o.decidedBy, date: fmtDateTime(o.decidedAt) })
		: t("Denied by {admin} at {date}", { admin: o.decidedBy, date: fmtDateTime(o.decidedAt) }) + (o.reason ? ". " + t("Reason: {reason}", { reason: o.reason }) : "");
	return (
		<div class={`admin-user request ${open ? "" : "done"}`}>
			<p>{t("Requested on {network} by {nick} at {date}", { network: r.network, nick: r.nick, date: fmtDateTime(r.createdAt) })} <small class="muted">{formatHost(r.userhost)}</small></p>
			<p>{t("Services account: {account}", { account: r.account })} · {r.registered ? t("registered {age} ago", { age }) : t("registration date unknown")}</p>
			{r.message && <blockquote>{r.message}</blockquote>}
			{before.map((o) => <p key={o.id} class="shared-warn">{t("Asked before")}: {outcome(o)}</p>)}
			{r.info && <details><summary>{t("What NickServ says")}</summary><pre>{r.info}</pre></details>}
			{open ? <div class="request-actions">
				<button class="btn btn-small" onClick={() => decide(true)}>{t("Approve")}</button>
				<button class="btn btn-small btn-plain danger" onClick={() => confirmDialog(t("Deny request"), t("{nick} gets the answer on {network}, and can ask again later.", { nick: r.nick, network: r.network }), t("Deny"),
					({ field, check }) => decide(false, field, check), { field: t("Reason (optional, they see it)"), check: t("Don't let them ask again") })}>{t("Deny…")}</button>
			</div> : <div class="request-actions"><span>{outcome(r)}</span>
				{r.status === "approved" && <small class="muted">{r.username ? t("account: {user}", { user: r.username }) : r.toldAt ? t("invite link sent, no account yet") : ""}</small>}
				{!r.toldAt && <small class="muted">{t("they get the answer when they type !check")}</small>}
				{!r.toldAt && r.memo && <small class={r.memo === "sent" ? "muted" : "shared-warn"}>{r.memo === "sent" ? t("memo sent") : t("MemoServ: {text}", { text: t(r.memo) })}</small>}
				{r.block && <small class="muted">{t("can't ask again")}</small>}
				{r.status === "denied" && <button class="btn btn-small btn-plain" onClick={() => send({ type: "request_allow", requestId: r.id })}>{t("Let them ask again now")}</button>}
			</div>}
		</div>
	);
}

export function Requests() {
	const { news, items, bot } = requests.value;
	useEffect(() => { send({ type: "requests" }); }, [news]); // again when something changed
	if (!items) return <p class="muted">{t("Loading…")}</p>;
	const waiting = items.filter((r) => r.status === "open"), done = items.filter((r) => r.status !== "open");
	return (
		<>
			<h2>{t("Requests")}</h2>
			<p class="muted small">{t("People who typed !request on IRC. Approving sends them an invite link.")}</p>
			{bot && (!bot.exists ? <p class="shared-warn">{t("The account {user} doesn't exist yet, so nobody answers !request.", { user: bot.name })}</p>
				: !bot.networks.length ? <p class="shared-warn">{bot.channels ? t("{user} isn't in any of the channels for requests, so nobody answers !request.", { user: bot.name }) : t("{user} isn't connected to any network, so nobody answers !request.", { user: bot.name })}</p>
				: <p class="muted small">{t("{user} answers on: {networks}", { user: bot.name, networks: bot.networks.join(", ") })}</p>)}
			{waiting.length === 0 && <p class="muted">{t("No requests waiting.")}</p>}
			{waiting.map((r) => <Card key={r.id} r={r} all={items} />)}
			{done.length > 0 && <><h2>{t("Answered")}</h2>{done.map((r) => <Card key={r.id} r={r} all={items} />)}</>}
		</>
	);
}
