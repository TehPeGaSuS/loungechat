// Settings → Account → Download my logs: a ZIP of the stored history, built
// on the server in the background (internal/core/export.go).
import { signal } from "@preact/signals";
import { useEffect } from "preact/hooks";
import { send } from "./state.js";
import { size } from "./purge.jsx";
import { t, fmtDateTime } from "./i18n.js";

export const exportInfo = signal(null); // { state: "" | "building" | "ready" | "failed", size, expires }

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
	const x = exportInfo.value || {};
	useEffect(() => { send({ type: "export_info" }); }, []);
	useEffect(() => { // gone by then: don't keep offering it
		if (x.state !== "ready") return;
		const h = setTimeout(() => send({ type: "export_info" }), Math.max(0, x.expires - Date.now()) + 1000);
		return () => clearTimeout(h);
	}, [x.state, x.expires]);
	return (
		<div class="export-logs">
			<h2>{t("Download my logs")}</h2>
			<p class="hint">{t("A ZIP file with your stored history: one text file per channel and conversation.")}</p>
			{x.state === "building" && <p class="hint" role="status">{t("Preparing your logs… You can close this page.")}</p>}
			{x.state === "failed" && <p class="err">{t("Couldn't prepare your logs. Try again later.")}</p>}
			{x.state === "ready" && <p class="hint">{t("Available until {date}. Deleted an hour after you download it.", { date: fmtDateTime(x.expires) })}</p>}
			<div class="export-buttons">
				{x.state === "ready" && <a class="btn btn-small" href="/api/logs" download>{t("Download ({size})", { size: size(x.size) })}</a>}
				<button class="btn btn-small btn-plain" disabled={x.state === "building"} onClick={() => send({ type: "export_start" })}>{t("Prepare my logs")}</button>
			</div>
		</div>
	);
}
