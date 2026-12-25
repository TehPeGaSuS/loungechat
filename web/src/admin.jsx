// Settings → Users: ZNC webadmin-style user management, admins only.
// Outgoing addresses are set here (or with `loungechat setip`); users never
// see or change them.
import { signal } from "@preact/signals";
import { useEffect, useState } from "preact/hooks";
import { send, state } from "./state.js";
import { confirmDialog } from "./contextmenu.jsx";
import { avatarSrc } from "./avatars.jsx";
import { t, tn, fmtDateTime } from "./i18n.js";
import { ago } from "./ago.js";
import { PasswordInput } from "./password.jsx";

export const adminInfo = signal(null);

function AddressField({ value, placeholder, onSave }) {
	const [v, setV] = useState(value || "");
	useEffect(() => setV(value || ""), [value]);
	const dirty = v.trim() !== (value || "");
	return (
		<form class="addr-field" onSubmit={(e) => { e.preventDefault(); onSave(v.trim()); }}>
			<input class="input" value={v} placeholder={placeholder} spellcheck={false} autocomplete="off"
				onInput={(e) => setV(e.currentTarget.value)} aria-label={t("Outgoing address")} />
			<button class="btn btn-small" disabled={!dirty}>{t("Save")}</button>
			{value && <button type="button" class="btn btn-small btn-plain" onClick={() => onSave("")} title={t("Clear the pin")}>{t("Clear")}</button>}
		</form>
	);
}

// MaxNetworksField: empty = the server's [networks] max_per_user (sent as -1),
// 0 = no limit.
function MaxNetworksField({ u, def }) {
	const cur = u.maxNetworks >= 0 ? String(u.maxNetworks) : "";
	const [v, setV] = useState(cur);
	useEffect(() => setV(cur), [cur]);
	const ok = v.trim() === "" || /^\d{1,4}$/.test(v.trim()) && Number(v) <= 1000;
	return (
		<form class="addr-field" onSubmit={(e) => { e.preventDefault(); send({ type: "admin_max_networks", userId: u.id, max: v.trim() === "" ? -1 : Number(v) }); }}>
			<input class="input max-nets" inputMode="numeric" value={v} spellcheck={false} autocomplete="off"
				placeholder={def ? t("server default ({n})", { n: def }) : t("server default (no limit)")}
				onInput={(e) => setV(e.currentTarget.value)} aria-label={t("Networks allowed")} />
			<button class="btn btn-small" disabled={!ok || v.trim() === cur}>{t("Save")}</button>
			<small class="muted">{t("{n} now", { n: u.networks.length })} · {t("0 = no limit; empty = server default")}</small>
		</form>
	);
}

function PasswordReset({ user, onDone }) {
	const [pw, setPw] = useState("");
	return (
		<form class="addr-field" onSubmit={(e) => { e.preventDefault(); send({ type: "admin_set_password", userId: user.id, password: pw }); onDone(); }}>
			<PasswordInput autocomplete="new-password" placeholder={t("New password for {user}", { user: user.username })} value={pw}
				onInput={(e) => setPw(e.currentTarget.value)} autofocus />
			<button class="btn btn-small" disabled={pw.length < 8}>{t("Set")}</button>
			<button type="button" class="btn btn-small btn-plain" onClick={onDone}>{t("Cancel")}</button>
		</form>
	);
}

// an admin sets someone's avatar (e.g. a safe one before locking it)
function AdminAvatarUpload({ u }) {
	const [busy, setBusy] = useState(false);
	const upload = async (file) => {
		if (!file) return;
		setBusy(true);
		const fd = new FormData();
		fd.append("file", file);
		try {
			const r = await fetch("/api/admin/avatar/" + u.id, { method: "POST", body: fd });
			const d = await r.json();
			if (!r.ok) throw new Error(d.error || t("Upload failed"));
			send({ type: "admin_info" }); // refresh the list
		} catch (e) { alert(e.message); }
		setBusy(false);
	};
	return <label class="btn btn-small btn-plain">{busy ? t("Uploading…") : u.avatar ? t("Change avatar…") : t("Set avatar…")}
		<input type="file" accept="image/png,image/jpeg,image/gif,image/webp" hidden disabled={busy} onChange={(e) => upload(e.target.files[0])} /></label>;
}

function UserCard({ u, me, def }) {
	const [pwOpen, setPwOpen] = useState(false);
	const userDefault = u.poolAddr ? t("pool: {addr}", { addr: u.poolAddr }) : t("system default");
	return (
		<div class="admin-user">
			<div class="admin-user-head">
				{u.avatar && <img class="admin-avatar" src={avatarSrc(u.avatar)} alt="" referrerpolicy="no-referrer" />}
				<strong>{u.username}</strong>
				{u.admin && <span class="pill">{t("Admin")}</span>}
				{u.username === me && <span class="pill pill-muted">{t("You")}</span>}
				{u.suspendedAt > 0 && <span class="pill warn">{t("Suspended")}</span>}
				<small>{u.online ? tn(u.online, "{n} browser tab open", "{n} browser tabs open") : t("not here now")}
					{!u.online && u.lastUsed >= 0 && " · " + (u.lastUsed ? t("last used {when}", { when: ago(u.lastUsed) }) : t("never logged in"))}</small>
				<span class="spacer" />
				{u.username !== me && <button class="btn btn-small btn-plain" onClick={() => send({ type: "admin_set_admin", userId: u.id, admin: !u.admin })}>{u.admin ? t("Revoke admin") : t("Make admin")}</button>}
				<AdminAvatarUpload u={u} />
				{u.avatar && <button class="btn btn-small btn-plain" onClick={() => confirmDialog(t("Remove avatar"),
					t("Remove {user}'s avatar? The picture is deleted and unset on every network. They can upload a new one.", { user: u.username }), t("Remove avatar"),
					() => send({ type: "admin_avatar_clear", userId: u.id }))}>{t("Remove avatar")}</button>}
				<button class="btn btn-small btn-plain" onClick={() => setPwOpen(!pwOpen)}>{t("Set password")}</button>
				{u.username !== me && (u.suspendedAt > 0
					? <button class="btn btn-small" onClick={() => send({ type: "admin_unsuspend", userId: u.id })}>{t("Unsuspend")}</button>
					: <button class="btn btn-small btn-plain danger" onClick={() => confirmDialog(t("Suspend user"),
						t("Suspend {user}? They're disconnected from every network and logged out, and can't log in until you unsuspend them. Nothing is deleted.", { user: u.username }), t("Suspend"),
						({ field }) => send({ type: "admin_suspend", userId: u.id, note: field }), { field: t("Reason (optional, they see it when they log in)") })}>{t("Suspend…")}</button>)}
				{u.username !== me && <button class="btn btn-small btn-plain danger" onClick={() => confirmDialog(t("Delete user"),
					t("Delete {user}? Their networks, history and uploads records are removed. This cannot be undone.", { user: u.username }), t("Delete user"),
					() => send({ type: "admin_user_delete", userId: u.id }))}>{t("Delete")}</button>}
			</div>
			{u.suspendedAt > 0 && <p class="admin-suspended">{t("Suspended since {date}.", { date: fmtDateTime(u.suspendedAt) })}{u.suspendReason && " " + t("Reason: {reason}", { reason: u.suspendReason })}</p>}
			{pwOpen && <PasswordReset user={u} onDone={() => setPwOpen(false)} />}
			<label class="admin-check"><input type="checkbox" checked={!!u.avatarLocked} onChange={(e) => send({ type: "admin_avatar_lock", userId: u.id, enabled: e.currentTarget.checked })} />
				{t("Lock avatar")} <small class="muted">{t("they can't upload or remove it; you still can")}</small></label>
			<label class="admin-label">{t("Networks allowed")}</label>
			<MaxNetworksField u={u} def={def} />
			<label class="admin-label">{t("Outgoing address")}</label>
			<AddressField value={u.bindIp} placeholder={userDefault} onSave={(ip) => send({ type: "admin_user_ip", userId: u.id, ip })} />
			{u.networks.length > 0 && (
				<table class="admin-nets">
					<thead><tr><th>{t("Network")}</th><th>{t("Address for this network only")}</th><th>{t("Connects from")}</th><th /></tr></thead>
					<tbody>
						{u.networks.map((n) => (
							<tr key={n.id}>
								<td><span class={`dot ${n.connected ? "on" : ""}`} />{n.name}<small>{n.host}</small></td>
								<td>{!u.suspendedAt && <AddressField value={n.bindIp} placeholder={t("same as user")} onSave={(ip) => send({ type: "admin_network_ip", networkId: n.id, ip })} />}</td>
								<td class="mono">{!u.suspendedAt && (n.effective || t("system default"))}</td>
								<td><button class="btn btn-small btn-plain danger" onClick={() => confirmDialog(t("Remove network"),
									t("Remove {network} from {user}? Its history is deleted too. This cannot be undone.", { network: n.name, user: u.username }), t("Remove network"),
									({ check }) => send({ type: "admin_network_remove", userId: u.id, networkId: n.id, enabled: check }), { check: t("Don't let them add it again") })}>{t("Remove")}</button></td>
							</tr>
						))}
					</tbody>
				</table>
			)}
			{u.blocked?.length > 0 && <>
				<label class="admin-label">{t("Networks they can't add")}</label>
				<ul class="admin-blocked">
					{u.blocked.map((b) => <li key={b.id}>{b.name} <small class="muted">{b.host}</small>
						<button class="btn btn-small btn-plain" onClick={() => send({ type: "admin_network_allow", userId: u.id, networkId: b.id })}>{t("Allow again")}</button></li>)}
				</ul>
			</>}
		</div>
	);
}

function AddUser() {
	const [open, setOpen] = useState(false);
	if (!open) return <button class="btn" onClick={() => setOpen(true)}>{t("Add user…")}</button>;
	return (
		<form class="admin-add" onSubmit={(e) => {
			e.preventDefault();
			const f = new FormData(e.currentTarget);
			send({ type: "admin_user_add", username: f.get("username"), password: f.get("password"), admin: f.get("admin") === "on" });
			setOpen(false);
		}}>
			<input class="input" name="username" placeholder={t("Username")} required pattern="[A-Za-z0-9][A-Za-z0-9._\-]{0,31}" autocomplete="off" autofocus />
			<PasswordInput name="password" placeholder={t("Password (min. 8)")} minLength={8} required autocomplete="new-password" />
			<label class="check"><input type="checkbox" name="admin" /> {t("Admin")}</label>
			<button class="btn">{t("Create")}</button>
			<button type="button" class="btn btn-plain" onClick={() => setOpen(false)}>{t("Cancel")}</button>
		</form>
	);
}

export function Users() {
	useEffect(() => send({ type: "admin_info" }), []);
	const info = adminInfo.value;
	if (!info) return <p class="muted">{t("Loading…")}</p>;
	return (
		<>
			<h2>{t("Users")}</h2>
			<p class="muted small">
				{t("Address pools: {pools} · identd: {identd}.", { pools: info.pools?.length ? info.pools.join(", ") : t("none"), identd: info.identd || t("off") })}
				{" "}{t("An empty field uses the pool slot (or the server's default); a network's own address wins over the user's.")}
				{" "}{t("Changes reconnect the affected networks.")}
			</p>
			<AddUser />
			{info.users.map((u) => <UserCard key={u.id} u={u} me={state.username} def={info.maxNetworks} />)}
		</>
	);
}
