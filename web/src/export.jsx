// Settings → Account → Download my logs: ZIPs of the stored history, built
// on the server in the background (internal/core/export.go).
import { signal } from "@preact/signals";
import { useEffect, useState } from "preact/hooks";
import { send, state } from "./state.js";
import { size } from "./purge.jsx";
import { t, fmtDateTime } from "./i18n.js";

export const exportInfo = signal(null); // { files: [{ id, name, ready, size, expires }], failed }

// downloadLog saves one channel or query as a text file.
export function downloadLog(bufferId) {
	const a = document.createElement("a");
	a.href = "/api/logs/" + bufferId;
	a.download = "";
	document.body.append(a);
	a.click();
	a.remove();
}

export function ExportSettings() {
	const [net, setNet] = useState(0); // 0 = all
	const { files = [], failed } = exportInfo.value || {};
	const picked = state.networks.some((n) => n.id === net) ? net : 0;
	const next = Math.min(...files.filter((f) => f.ready).map((f) => f.expires));
	useEffect(() => { send({ type: "export_info" }); }, []);
	useEffect(() => { // gone by then: don't keep offering it
		if (!Number.isFinite(next)) return;
		const h = setTimeout(() => send({ type: "export_info" }), Math.max(0, next - Date.now()) + 1000);
		return () => clearTimeout(h);
	}, [next]);
	return (
		<div class="export-logs">
			<h2>{t("Download my logs")}</h2>
			<p class="hint">{t("A ZIP file with your stored history: one text file per channel and conversation.")}</p>
			<div class="purge-form">
				<label>{t("Network")} <select class="input" value={picked} onChange={(e) => setNet(Number(e.currentTarget.value))}>
					<option value={0}>{t("All")}</option>
					{state.networks.map((n) => <option key={n.id} value={n.id}>{n.name}</option>)}
				</select></label>
				<button class="btn btn-small btn-plain" onClick={() => send({ type: "export_start", networkId: picked })}>{t("Prepare my logs")}</button>
			</div>
			{failed && <p class="err">{t("Couldn't prepare your logs. Try again later.")}</p>}
			{files.length > 0 && <div class="export-files">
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
				<p class="hint">{t("Each file is deleted an hour after you download it.")}</p>
			</div>}
		</div>
	);
}
