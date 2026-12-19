// Settings → Account → Delete old history: the web version of
// `loungechat purge`. Users delete their own; admins can pick every account.
import { signal } from "@preact/signals";
import { useEffect, useState } from "preact/hooks";
import { send, state } from "./state.js";
import { confirmDialog } from "./contextmenu.jsx";
import { t, tn } from "./i18n.js";

export const purgeInfo = signal(null); // last preview: PurgeInfo, see internal/core/purge.go
export const purgeMsg = signal(null); // { ok } or { error }
export const purging = signal(false);

export const size = (n) => (n >= 1048576 ? `${+(n / 1048576).toFixed(1)} MB` : `${n ? Math.max(1, Math.round(n / 1024)) : 0} KB`);
const messages = (n) => tn(n, "{n} message", "{n} messages");
const files = (n) => tn(n, "{n} file", "{n} files");

export function onPurge(p) {
	if (!p.done) { purgeInfo.value = p; return; }
	purging.value = false;
	purgeMsg.value = { ok: t("Deleted: {what}", { what: [(p.messages > 0 || !p.files) && messages(p.messages), p.files > 0 && files(p.files)].filter(Boolean).join(", ") }) };
	send({ type: "purge_preview", limit: p.days, admin: p.all });
}

export function PurgeSettings() {
	const [days, setDays] = useState("90");
	const [what, setWhat] = useState("db");
	const [all, setAll] = useState(false);
	const n = /^\d{1,5}$/.test(days.trim()) && Number(days) >= 1 && Number(days) <= 36500 ? Number(days) : 0;
	useEffect(() => { purgeMsg.value = null; purgeInfo.value = null; }, []);
	useEffect(() => {
		if (!n) return;
		const h = setTimeout(() => send({ type: "purge_preview", limit: n, admin: all }), 300);
		return () => clearTimeout(h);
	}, [n, all]);
	// an answer to an older choice isn't shown
	const p = purgeInfo.value?.days === n && purgeInfo.value?.all === all ? purgeInfo.value : null;
	const from = p && !p.textLogs ? "db" : what;
	const hits = p ? (from !== "text" ? p.messages : 0) + (from !== "db" ? p.files : 0) : 0;
	const del = () => {
		const parts = [from !== "text" && messages(p.messages), from !== "db" && files(p.files)].filter(Boolean).join(", ");
		const v = { days: tn(n, "{n} day", "{n} days"), what: parts };
		confirmDialog(t("Delete old history"),
			all ? t("Delete the history of EVERY account on this server older than {days} ({what})? This cannot be undone.", v)
				: t("Delete your history older than {days} ({what})? This cannot be undone.", v),
			t("Delete"), () => { purging.value = true; purgeMsg.value = null; send({ type: "purge", limit: n, text: from, admin: all }); });
	};
	return (
		<>
			<h2>{t("Delete old history")}</h2>
			<div class="purge-form">
				<label>{t("Older than (days)")} <input class="input" type="number" min="1" max="36500" value={days} onInput={(e) => setDays(e.currentTarget.value)} /></label>
				{state.admin && <label>{t("Whose")} <select class="input" value={all ? "all" : "me"} onChange={(e) => setAll(e.currentTarget.value === "all")}>
					<option value="me">{t("Only mine")}</option><option value="all">{t("Every account")}</option></select></label>}
				{p?.textLogs && <label>{t("Delete from")} <select class="input" value={what} onChange={(e) => setWhat(e.currentTarget.value)}>
					<option value="db">{t("Database")}</option><option value="text">{t("Text logs")}</option><option value="both">{t("Both")}</option></select></label>}
			</div>
			{p && <p class="hint">
				{from !== "text" && <>{t("Database: {n} of {total} messages, about {size} of text.", { n: p.messages, total: p.total, size: size(p.bytes) })}{p.keep > 0 && " " + t("The newest {n} lines of each channel and query are always kept.", { n: p.keep })}<br /></>}
				{from !== "db" && t("Text logs: {files}, {size}.", { files: files(p.files), size: size(p.fileBytes) })}
			</p>}
			{purgeMsg.value && <p class={purgeMsg.value.error ? "err" : "ok"}>{purgeMsg.value.error || purgeMsg.value.ok}</p>}
			<div><button class="btn btn-small btn-plain danger" disabled={!hits || purging.value} onClick={del}>{purging.value ? t("Deleting…") : t("Delete")}</button></div>
		</>
	);
}
