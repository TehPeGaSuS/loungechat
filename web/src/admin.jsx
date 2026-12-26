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
import { inviteLink } from "./invite.jsx";
import { copyText } from "./format.jsx";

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
	const hint = def ? t("server default ({n})", { n: def }) : t("server default (no limit)");
	const ok = v.trim() === "" || /^\d{1,4}$/.test(v.trim()) && Number(v) <= 1000;
	return (
		<form class="addr-field nets-field" onSubmit={(e) => { e.preventDefault(); send({ type: "admin_max_networks", userId: u.id, max: v.trim() === "" ? -1 : Number(v) }); }}>
			<input class="input max-nets" inputMode="numeric" value={v} spellcheck={false} autocomplete="off"
				placeholder={hint} size={hint.length + 1}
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
			{u.shared?.length > 0 && <ul class="admin-blocked">
				{u.shared.map((s) => <li key={s.userId} class={s.ok ? "muted" : "shared-warn"}><span class="invite-who">{t("Same address as {user}: {addr}, {date}", { user: s.username, addr: s.addr, date: fmtDateTime(s.time) })}</span>
					<button class="btn btn-small btn-plain" onClick={() => send({ type: "admin_address_ok", userId: u.id, otherId: s.userId, enabled: !s.ok })}>{s.ok ? t("Warn again") : t("That's fine")}</button></li>)}
			</ul>}
			<label class="admin-label">{t("Note")}</label>
			<NoteField u={u} />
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

// Invites: links that let one person create their account. The link itself is
// only known right after creating it.
function Invites({ info }) {
	const [open, setOpen] = useState(false);
	const [copied, setCopied] = useState(false);
	const [link, setLink] = useState(""); // stays while other things on the page change
	useEffect(() => { if (info.newInvite) setLink(inviteLink(info.newInvite)); }, [info.newInvite]);
	return (
		<div class="admin-invites">
			{open ? <form class="admin-add" onSubmit={(e) => {
				e.preventDefault();
				const f = new FormData(e.currentTarget);
				setCopied(false);
				send({ type: "admin_invite_add", note: f.get("note"), max: Number(f.get("days")) });
				setOpen(false);
			}}>
				<input class="input invite-note" name="note" maxLength={300} placeholder={t("Who it's for (only admins see it)")} aria-label={t("Who it's for (only admins see it)")} autocomplete="off" autofocus />
				<label class="check">{t("Valid for")} <select class="input" name="days">{[1, 3, 7, 30].map((n) => <option value={n} selected={n === 7}>{tn(n, "{n} day", "{n} days")}</option>)}</select></label>
				<button class="btn">{t("Create link")}</button>
				<button type="button" class="btn btn-plain" onClick={() => setOpen(false)}>{t("Cancel")}</button>
			</form> : <button class="btn" onClick={() => setOpen(true)}>{t("Invite someone…")}</button>}
			{link && <div class="invite-new">
				<p>{t("Send this link to the person. It creates one account, and you can't see it again later.")}</p>
				<div class="addr-field"><input class="input" readOnly value={link} aria-label={t("Invite link")} onFocus={(e) => e.currentTarget.select()} />
					<button class="btn btn-small" onClick={() => { copyText(link); setCopied(true); }}>{copied ? t("Copied") : t("Copy")}</button></div>
			</div>}
			{info.invites?.length > 0 && <>
				<label class="admin-label">{t("Invite links not used yet")}</label>
				<ul class="admin-blocked">
					{info.invites.map((i) => <li key={i.id}><span class="invite-who">{i.note || t("no note")}</span> <small class="muted">{t("valid until {date}", { date: fmtDateTime(i.expiresAt) })}</small>
						<button class="btn btn-small btn-plain" onClick={() => send({ type: "admin_invite_revoke", inviteId: i.id })}>{t("Revoke")}</button></li>)}
				</ul>
			</>}
		</div>
	);
}

function NoteField({ u }) {
	const [v, setV] = useState(u.note);
	useEffect(() => setV(u.note), [u.note]);
	return (
		<form class="addr-field" onSubmit={(e) => { e.preventDefault(); send({ type: "admin_note", userId: u.id, note: v }); }}>
			<input class="input" value={v} maxLength={300} autocomplete="off" placeholder={t("only admins see it")} aria-label={t("Note")} onInput={(e) => setV(e.currentTarget.value)} />
			<button class="btn btn-small" disabled={v.trim() === u.note}>{t("Save")}</button>
		</form>
	);
}

export function Users() {
	useEffect(() => send({ type: "admin_info" }), []);
	const info = adminInfo.value;
	if (!info) return <p class="muted">{t("Loading…")}</p>;
	const sharing = info.users.filter((u) => u.shared?.some((s) => !s.ok));
	return (
		<>
			<h2>{t("Users")}</h2>
			<p class="muted small">
				{t("Address pools: {pools} · identd: {identd}.", { pools: info.pools?.length ? info.pools.join(", ") : t("none"), identd: info.identd || t("off") })}
				{" "}{t("An empty field uses the pool slot (or the server's default); a network's own address wins over the user's.")}
				{" "}{t("Changes reconnect the affected networks.")}
			</p>
			<AddUser />
			<Invites info={info} />
			{sharing.length > 0 && <p class="admin-suspended">{t("Accounts used from the same address as another one: {users}. It can be one person with several accounts, or a family, school or mobile network.", { users: sharing.map((u) => u.username).join(", ") })}</p>}
			{info.users.map((u) => <UserCard key={u.id} u={u} me={state.username} def={info.maxNetworks} />)}
		</>
	);
}
