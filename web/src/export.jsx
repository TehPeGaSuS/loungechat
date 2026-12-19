// Download logs: ZIPs of the stored history, built on the server in the
// background (internal/core/export.go). In Settings → Account, and as a
// dialog from a network's menu.
import { signal } from "@preact/signals";
import { useEffect, useState } from "preact/hooks";
import { send, state, activeId, findBuffer } from "./state.js";
import { Icon } from "./icons.jsx";
import { size } from "./purge.jsx";
import { t, fmtDateTime } from "./i18n.js";

export const exportInfo = signal(null); // { files: [{ id, name, ready, size, expires }], failed }

export const exportWindow = signal(null); // dialog: { net: id }, 0 = of the open channel

const prepare = (net) => send({ type: "export_start", networkId: net, text: Intl.DateTimeFormat().resolvedOptions().timeZone || "" });

function ExportFiles() {
	const { files = [], failed } = exportInfo.value || {};
	const next = Math.min(...files.filter((f) => f.ready).map((f) => f.expires));
	useEffect(() => { send({ type: "export_info" }); }, []);
	useEffect(() => { // gone by then: don't keep offering it
		if (!Number.isFinite(next)) return;
		const h = setTimeout(() => send({ type: "export_info" }), Math.max(0, next - Date.now()) + 1000);
		return () => clearTimeout(h);
	}, [next]);
	return (
		<div class="export-files">
			{failed && <p class="err">{t("Couldn't prepare your logs. Try again later.")}</p>}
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
	if (!w) return null;
	const net = state.networks.find((n) => n.id === w.net) || findBuffer(activeId.value).net;
	const close = () => (exportWindow.value = null);
	return (
		<div class="modal" onClick={(e) => e.target === e.currentTarget && close()} onKeyDown={(e) => e.key === "Escape" && close()}>
			<div class="pm-dialog export-dialog" role="dialog" aria-label={t("Download logs")} tabIndex={-1} ref={(el) => el && !el.contains(document.activeElement) && el.focus()}>
				<div class="pm-head">
					<h2>{t("Download logs")}</h2>
					<button class="hdr-btn" onClick={close} aria-label={t("Close")}><Icon name="close" size={18} /></button>
				</div>
				<p>{t("Which logs do you want to download?")}</p>
				<div class="export-buttons">
					{net && <button class="btn btn-small" onClick={() => prepare(net.id)}>{t("This network ({name})", { name: net.name })}</button>}
					<button class="btn btn-small" onClick={() => prepare(0)}>{t("All networks")}</button>
				</div>
				<ExportFiles />
			</div>
		</div>
	);
}
