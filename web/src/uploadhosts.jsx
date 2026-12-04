// Settings → General → Uploads: pick a third-party host (defined by the
// admin) instead of LoungeChat's own storage, and see/delete what you sent.
import { signal } from "@preact/signals";
import { useEffect } from "preact/hooks";
import { send } from "./state.js";
import { settings, setSetting } from "./settings.jsx";
import { serverCfg } from "./upload.jsx";

export const remoteUploads = signal(null);

const EXPIRY_LABEL = {
	"1h": "1 hour", "12h": "12 hours", "24h": "1 day", "72h": "3 days",
	minute: "1 minute", hour: "1 hour", day: "1 day", week: "1 week", fortnight: "2 weeks",
	month: "1 month", quarter: "3 months", year: "1 year", none: "Never",
};
const expiryLabel = (p, v) => (p.type === "0x0" && /^\d+$/.test(v) ? `${v} hours` : EXPIRY_LABEL[v] || v);
const size = (n) => (n > 1048576 ? `${(n / 1048576).toFixed(1)} MB` : `${Math.max(1, Math.round(n / 1024))} KB`);

export function currentProvider() {
	const id = settings.value.uploadProvider;
	return (serverCfg.value.uploadProviders || []).find((p) => p.id === id) || null;
}

export function UploadSettings() {
	const provs = serverCfg.value.uploadProviders || [];
	useEffect(() => { if (serverCfg.value.uploads) send({ type: "remote_uploads" }); }, []);
	if (!serverCfg.value.uploads) return null;
	const p = currentProvider();
	const opts = settings.value.uploadOptions || {};
	const setOpt = (k, v) => setSetting("uploadOptions", { ...opts, [k]: v });
	const list = remoteUploads.value || [];
	return (
		<>
			<h2>Uploads</h2>
			<label class="setting-text">
				<strong>Upload files to</strong>
				<small>{provs.length ? "Files go to this server by default; your admin also allows these hosts." : "Files are stored on this LoungeChat server."}</small>
				<select class="input" value={p ? p.id : ""} disabled={!provs.length} onChange={(e) => { setSetting("uploadProvider", e.target.value); setSetting("uploadExpiry", ""); }}>
					<option value="">This server (built-in)</option>
					{provs.map((x) => <option key={x.id} value={x.id}>{x.label}{x.maxSizeMB ? ` — up to ${x.maxSizeMB} MB` : ""}</option>)}
				</select>
			</label>
			{p && p.expiry?.length > 0 && (
				<label class="setting-text">
					<strong>Delete files after</strong>
					<select class="input" value={settings.value.uploadExpiry || p.expiry[0]} onChange={(e) => setSetting("uploadExpiry", e.target.value)}>
						{p.expiry.map((v) => <option key={v} value={v}>{expiryLabel(p, v)}</option>)}
					</select>
				</label>
			)}
			{p?.fields.includes("password") && (
				<label class="setting-text">
					<strong>Download password</strong>
					<small>People need it to open your files (empty = none).</small>
					<input class="input" type="password" autocomplete="new-password" value={opts.password || ""} onInput={(e) => setOpt("password", e.target.value)} />
				</label>
			)}
			{p?.fields.includes("one_time") && (
				<label class="setting-toggle">
					<input type="checkbox" checked={opts.one_time === "true"} onChange={(e) => setOpt("one_time", e.target.checked ? "true" : "")} />
					<span><strong>One-time download</strong><small>Each file disappears after its first download.</small></span>
				</label>
			)}
			{p?.fields.includes("userhash") && (
				<label class="setting-text">
					<strong>Catbox userhash</strong>
					<small>Optional: files go to your Catbox account, and you can delete them from here.</small>
					<input class="input" value={opts.userhash || ""} onInput={(e) => setOpt("userhash", e.target.value)} />
				</label>
			)}
			{list.length > 0 && (
				<>
					<h3 class="uploads-title">Sent to other hosts</h3>
					<ul class="remote-uploads">
						{list.map((u) => (
							<li key={u.id}>
								<a href={u.url} target="_blank" rel="noopener noreferrer">{u.name}</a>
								<small>{u.provider} · {size(u.size)}{u.expires ? ` · until ${new Date(u.expires).toLocaleString()}` : ""}</small>
								<button class="btn btn-small btn-plain" title={u.canDelete ? "Delete from the host" : "This host doesn't allow deleting; remove from this list"}
									onClick={() => (!u.canDelete || confirm(`Delete ${u.name} from ${u.provider}?`)) && send({ type: "remote_upload_delete", uploadId: u.id })}>
									{u.canDelete ? "Delete" : "Forget"}
								</button>
							</li>
						))}
					</ul>
				</>
			)}
		</>
	);
}
