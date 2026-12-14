import { copyText } from "./format.jsx";
// Settings → General → Uploads: pick a third-party host (defined by the
// admin) instead of LoungeChat's own storage, and see/delete what you sent.
import { signal } from "@preact/signals";
import { useEffect } from "preact/hooks";
import { send, state } from "./state.js";
import { settings, setSetting } from "./settings.jsx";
import { serverCfg } from "./upload.jsx";
import { confirmDialog } from "./contextmenu.jsx";
import { t, tn, getLanguage } from "./i18n.js";

export const remoteUploads = signal(null);
export const allUploads = signal(null); // admins: every file on this server
export const myUploads = signal(null); // {list, used, quota}: files on this server

const hours = (n) => tn(n, "{n} hour", "{n} hours"), days = (n) => tn(n, "{n} day", "{n} days");
const EXPIRY_LABEL = () => ({
	"1h": hours(1), "12h": hours(12), "24h": days(1), "72h": days(3),
	minute: tn(1, "{n} minute", "{n} minutes"), hour: hours(1), day: days(1), week: tn(1, "{n} week", "{n} weeks"), fortnight: tn(2, "{n} week", "{n} weeks"),
	month: tn(1, "{n} month", "{n} months"), quarter: tn(3, "{n} month", "{n} months"), year: tn(1, "{n} year", "{n} years"), none: t("Never"),
});
const expiryLabel = (p, v) => (p.type === "0x0" && /^\d+$/.test(v) ? hours(Number(v)) : EXPIRY_LABEL()[v] || v);
const size = (n) => (n >= 1048576 ? `${+(n / 1048576).toFixed(1)} MB` : `${n ? Math.max(1, Math.round(n / 1024)) : 0} KB`);

export function currentProvider() {
	const id = settings.value.uploadProvider;
	return (serverCfg.value.uploadProviders || []).find((p) => p.id === id) || null;
}

export function UploadSettings() {
	const provs = serverCfg.value.uploadProviders || [];
	useEffect(() => { if (serverCfg.value.uploads) { send({ type: "remote_uploads" }); send({ type: "uploads" }); } }, []);
	if (!serverCfg.value.uploads) return null;
	const p = currentProvider();
	const opts = settings.value.uploadOptions || {};
	const setOpt = (k, v) => setSetting("uploadOptions", { ...opts, [k]: v });
	const list = remoteUploads.value || [];
	const mine = myUploads.value;
	return (
		<>
			{state.admin && <AllUploads />}
			<h2>{t("Uploads")}</h2>
			<label class="setting-text">
				<strong>{t("Upload files to")}</strong>
				<small>{provs.length ? t("Files go to this server by default; your admin also allows these hosts.") : t("Files are stored on this LoungeChat server.")}</small>
				<select class="input" value={p ? p.id : ""} disabled={!provs.length} onChange={(e) => { setSetting("uploadProvider", e.target.value); setSetting("uploadExpiry", ""); }}>
					<option value="">{t("This server (built-in)")}</option>
					{provs.map((x) => <option key={x.id} value={x.id}>{x.label}{x.maxSizeMB ? " — " + t("up to {size} MB", { size: x.maxSizeMB }) : ""}</option>)}
				</select>
			</label>
			{p && p.expiry?.length > 0 && (
				<label class="setting-text">
					<strong>{t("Delete files after")}</strong>
					<select class="input" value={settings.value.uploadExpiry || p.expiry[0]} onChange={(e) => setSetting("uploadExpiry", e.target.value)}>
						{p.expiry.map((v) => <option key={v} value={v}>{expiryLabel(p, v)}</option>)}
					</select>
				</label>
			)}
			{p?.fields.includes("password") && (
				<label class="setting-text">
					<strong>{t("Download password")}</strong>
					<small>{t("People need it to open your files (empty = none).")}</small>
					<input class="input" type="password" autocomplete="new-password" value={opts.password || ""} onInput={(e) => setOpt("password", e.target.value)} />
				</label>
			)}
			{p?.fields.includes("one_time") && (
				<label class="setting-toggle">
					<input type="checkbox" checked={opts.one_time === "true"} onChange={(e) => setOpt("one_time", e.target.checked ? "true" : "")} />
					<span><strong>{t("One-time download")}</strong><small>{t("Each file disappears after its first download.")}</small></span>
				</label>
			)}
			{p?.fields.includes("userhash") && (
				<label class="setting-text">
					<strong>{t("Catbox userhash")}</strong>
					<small>{t("Optional: files go to your Catbox account, and you can delete them from here.")}</small>
					<input class="input" value={opts.userhash || ""} onInput={(e) => setOpt("userhash", e.target.value)} />
				</label>
			)}
			{mine && (
				<>
					<h3 class="uploads-title">{t("On this server")}</h3>
					<p class="hint">{mine.quota ? t("{used} of {quota} used", { used: size(mine.used), quota: size(mine.quota) }) : t("{used} used", { used: size(mine.used) })}</p>
					{mine.list.length === 0 ? <p class="hint">{t("No files.")}</p> : (
						<>
							<ul class="remote-uploads">
								{mine.list.map((u) => (
									<li key={u.token}>
										<a href={u.url} target="_blank" rel="noopener noreferrer">{u.name}</a>
										<small>{size(u.size)} · {new Date(u.created).toLocaleDateString(getLanguage())}{u.expires ? " · " + t("until {date}", { date: new Date(u.expires).toLocaleDateString(getLanguage()) }) : ""}</small>
										<button class="btn btn-small btn-plain" onClick={() => copyText(u.url)}>{t("Copy link")}</button>
										<button class="btn btn-small btn-plain danger" onClick={() => confirmDialog(t("Delete file"),
											t("Delete {file}? Links to it in chat stop working.", { file: u.name }), t("Delete"),
											() => send({ type: "upload_delete", text: u.token }))}>{t("Delete")}</button>
									</li>
								))}
							</ul>
							<button class="btn btn-small btn-plain danger" onClick={() => confirmDialog(t("Delete all files"),
								t("Delete all your files on this server ({count})? Links to them in chat stop working. This cannot be undone.", { count: mine.list.length }), t("Delete all"),
								() => send({ type: "upload_delete", text: "*" }))}>{t("Delete all")}</button>
						</>
					)}
				</>
			)}
			{list.length > 0 && (
				<>
					<h3 class="uploads-title">{t("Sent to other hosts")}</h3>
					<ul class="remote-uploads">
						{list.map((u) => (
							<li key={u.id}>
								<a href={u.url} target="_blank" rel="noopener noreferrer">{u.name}</a>
								<small>{u.provider} · {size(u.size)}{u.expires ? " · " + t("until {date}", { date: new Date(u.expires).toLocaleString(getLanguage()) }) : ""}</small>
								<button class="btn btn-small btn-plain" title={u.canDelete ? t("Delete from the host") : t("This host doesn't allow deleting; remove from this list")}
									onClick={() => (!u.canDelete || confirm(t("Delete {file} from {host}?", { file: u.name, host: u.provider }))) && send({ type: "remote_upload_delete", uploadId: u.id })}>
									{u.canDelete ? t("Delete") : t("Forget")}
								</button>
							</li>
						))}
					</ul>
				</>
			)}
		</>
	);
}

// AllUploads: admins see every file stored here, grouped by who sent it
// (account or guest IP), to remove abuse one file or one uploader at a time.
function AllUploads() {
	useEffect(() => send({ type: "admin_uploads" }), []);
	const list = allUploads.value;
	if (!list) return null;
	const groups = new Map();
	for (const u of list) {
		const key = u.owner ? "user:" + u.userId : "ip:" + u.ip;
		if (!groups.has(key)) groups.set(key, { key, label: u.owner || t("Guest {ip}", { ip: u.ip }), files: [] });
		groups.get(key).files.push(u);
	}
	const del = (what, title, text) => confirmDialog(title, text, t("Delete"), () => send({ type: "admin_upload_delete", text: what }));
	return (
		<>
			<h3 class="uploads-title">{t("All files on this server")}</h3>
			<p class="hint">{t("Admins only. Files sent to other hosts can't be deleted from here.")}</p>
			{list.length === 0 ? <p class="hint">{t("No files.")}</p> : [...groups.values()].map((g) => (
				<div key={g.key} class="admin-uploads">
					<h4>{g.label} <small>{tn(g.files.length, "{n} file", "{n} files")} · {size(g.files.reduce((a, u) => a + u.size, 0))}</small>
						{" "}<button class="btn btn-small btn-plain danger" onClick={() => del(g.key, t("Delete all files"),
							t("Delete every file from {who}? Links to them in chat stop working.", { who: g.label }))}>{t("Delete all")}</button></h4>
					<ul class="remote-uploads">
						{g.files.map((u) => (
							<li key={u.token}>
								<a href={u.url} target="_blank" rel="noopener noreferrer">{u.name}</a>
								<small>{size(u.size)} · {new Date(u.created).toLocaleString(getLanguage())}</small>
								<button class="btn btn-small btn-plain danger" onClick={() => del(u.token, t("Delete file"),
									t("Delete {file}? Links to it in chat stop working.", { file: u.name }))}>{t("Delete")}</button>
							</li>
						))}
					</ul>
				</div>
			))}
		</>
	);
}
