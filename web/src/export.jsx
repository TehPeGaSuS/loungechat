// Download logs: ZIPs of the stored history, built on the server in the
// background (internal/core/export.go). In Settings → Account, and as a
// dialog from a network's menu.
import { signal } from "@preact/signals";
import { useEffect, useState } from "preact/hooks";
import { send, state, activeId, findBuffer, popup } from "./state.js";
import { Icon } from "./icons.jsx";
import { size } from "./purge.jsx";
import { t, fmtDateTime } from "./i18n.js";

export const exportInfo = signal(null); // { files: [{ id, name, ready, size, expires }], failed, done }

export const exportWindow = signal(null); // dialog: { net: id }, 0 = of the open channel; { ready: file id } = "your logs are ready"; failed: one just couldn't be made

const exportFailed = signal(false);
// from a push notification
export function openLogs(failed) {
	if (failed) exportFailed.value = true;
	exportWindow.value = { net: 0 };
}

export function onExport(x) {
	exportInfo.value = x;
	if (x.failed) exportFailed.value = true; // until the next try
	const f = x.done && x.files.find((y) => y.id === x.done);
	if (!f && !x.failed) return;
	// looking at the list already: the file just appeared there
	if (document.hasFocus() && document.querySelector(".export-files")) return;
	if (x.failed) exportWindow.value = { net: 0, ...exportWindow.value, ready: 0, failed: true };
	else if (!exportWindow.value) exportWindow.value = { ready: f.id };
	if (!document.hasFocus()) popup(f ? t("Your logs are ready to download") : t("Couldn't prepare your logs. Try again later."), f?.name || "", "lc-logs", () => {});
}

const prepare = (net) => {
	exportFailed.value = false;
	if (exportWindow.value?.failed) exportWindow.value = { ...exportWindow.value, failed: false };
	send({ type: "export_start", networkId: net, text: Intl.DateTimeFormat().resolvedOptions().timeZone || "" });
};

function ExportFiles({ only }) {
	const { files: all = [] } = exportInfo.value || {};
	const files = only ? all.filter((f) => f.id === only) : all;
	const next = Math.min(...files.filter((f) => f.ready).map((f) => f.expires));
	useEffect(() => { send({ type: "export_info" }); }, []);
	useEffect(() => { // gone by then: don't keep offering it
		if (!Number.isFinite(next)) return;
		const h = setTimeout(() => send({ type: "export_info" }), Math.max(0, next - Date.now()) + 1000);
		return () => clearTimeout(h);
	}, [next]);
	return (
		<div class="export-files">
			{!only && exportFailed.value && <p class="err">{t("Couldn't prepare your logs. Try again later.")}</p>}
			{files.map((f) => (
				<div key={f.id} class="session">
					<div><b>{f.name}</b>
						<small role="status">{f.ready ? t("Available until {date}", { date: fmtDateTime(f.expires) }) : t("Preparing… You can close this page.")}</small></div>
					{f.ready && <span class="export-buttons">
						<a class="btn btn-small" href={"/api/logs/zip/" + f.id} download>{t("Download ({size})", { size: size(f.size) })}</a>
						<button class="btn btn-small btn-plain danger" onClick={() => send({ type: "export_delete", text: f.id })}>{t("Delete")}</button>
					</span>}
				</div>
			))}
			{files.length > 0 && <p class="hint">{t("Each file is deleted an hour after you download it.")}</p>}
		</div>
	);
}

export function ExportSettings() {
	const [net, setNet] = useState(0); // 0 = all
	const picked = state.networks.some((n) => n.id === net) ? net : 0;
	return (
		<div class="export-logs">
			<h2>{t("Download my logs")}</h2>
			<p class="hint">{t("A ZIP file with your stored history: one text file per channel and conversation.")}</p>
			<div class="purge-form">
				<label>{t("Network")} <select class="input" value={picked} onChange={(e) => setNet(Number(e.currentTarget.value))}>
					<option value={0}>{t("All")}</option>
					{state.networks.map((n) => <option key={n.id} value={n.id}>{n.name}</option>)}
				</select></label>
				<button class="btn btn-small btn-plain" onClick={() => prepare(picked)}>{t("Prepare my logs")}</button>
			</div>
			<ExportFiles />
		</div>
	);
}

export function ExportDialog() {
	const w = exportWindow.value;
	const gone = w?.ready && !exportInfo.value?.files.some((f) => f.id === w.ready); // deleted, here or elsewhere
	useEffect(() => { if (gone) exportWindow.value = null; }, [gone]);
	useEffect(() => { // also while the message box has the focus
		if (!w) return;
		const esc = (e) => e.key === "Escape" && (exportWindow.value = null);
		addEventListener("keydown", esc);
		return () => removeEventListener("keydown", esc);
	}, [w]);
	if (!w || gone) return null;
	const title = w.ready ? t("Your logs are ready to download") : t("Download logs");
	// it opens by itself when they're ready: never take the focus from someone typing
	const focus = (el) => el && !el.contains(document.activeElement) && !((w.ready || w.failed) && /^(TEXTAREA|INPUT)$/.test(document.activeElement?.tagName)) && el.focus();
	const net = state.networks.find((n) => n.id === w.net) || findBuffer(activeId.value).net;
	const close = () => (exportWindow.value = null);
	return (
		<div class="modal" onClick={(e) => e.target === e.currentTarget && close()}>
			<div class="pm-dialog export-dialog" role="dialog" aria-label={title} tabIndex={-1} ref={focus}>
				<div class="pm-head">
					<h2>{title}</h2>
					<button class="hdr-btn" onClick={close} aria-label={t("Close")}><Icon name="close" size={18} /></button>
				</div>
				{!w.ready && <p>{t("Which logs do you want to download?")}</p>}
				{!w.ready && <div class="export-buttons">
					{net && <button class="btn btn-small" onClick={() => prepare(net.id)}>{t("This network ({name})", { name: net.name })}</button>}
					<button class="btn btn-small" onClick={() => prepare(0)}>{t("All networks")}</button>
				</div>}
				<ExportFiles only={w.ready} />
			</div>
		</div>
	);
}
