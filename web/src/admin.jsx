// Settings → Users: ZNC webadmin-style user management, admins only.
// Outgoing addresses are set here (or with `loungechat setip`); users never
// see or change them.
import { signal } from "@preact/signals";
import { useEffect, useState } from "preact/hooks";
import { send, state } from "./state.js";
import { confirmDialog } from "./contextmenu.jsx";
import { avatarSrc } from "./avatars.jsx";

export const adminInfo = signal(null);

function AddressField({ value, placeholder, onSave }) {
	const [v, setV] = useState(value || "");
	useEffect(() => setV(value || ""), [value]);
	const dirty = v.trim() !== (value || "");
	return (
		<form class="addr-field" onSubmit={(e) => { e.preventDefault(); onSave(v.trim()); }}>
			<input class="input" value={v} placeholder={placeholder} spellcheck={false} autocomplete="off"
				onInput={(e) => setV(e.currentTarget.value)} aria-label="Outgoing address" />
			<button class="btn btn-small" disabled={!dirty}>Save</button>
			{value && <button type="button" class="btn btn-small btn-plain" onClick={() => onSave("")} title="Clear the pin">Clear</button>}
		</form>
	);
}

function PasswordReset({ user, onDone }) {
	const [pw, setPw] = useState("");
	return (
		<form class="addr-field" onSubmit={(e) => { e.preventDefault(); send({ type: "admin_set_password", userId: user.id, password: pw }); onDone(); }}>
			<input class="input" type="password" autocomplete="new-password" placeholder={`New password for ${user.username}`} value={pw}
				onInput={(e) => setPw(e.currentTarget.value)} autofocus />
			<button class="btn btn-small" disabled={pw.length < 8}>Set</button>
			<button type="button" class="btn btn-small btn-plain" onClick={onDone}>Cancel</button>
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
			if (!r.ok) throw new Error(d.error || "Upload failed");
			send({ type: "admin_info" }); // refresh the list
		} catch (e) { alert(e.message); }
		setBusy(false);
	};
	return <label class="btn btn-small btn-plain">{busy ? "Uploading…" : u.avatar ? "Change avatar…" : "Set avatar…"}
		<input type="file" accept="image/png,image/jpeg,image/gif,image/webp" hidden disabled={busy} onChange={(e) => upload(e.target.files[0])} /></label>;
}

function UserCard({ u, me }) {
	const [pwOpen, setPwOpen] = useState(false);
	const userDefault = u.poolAddr ? `pool: ${u.poolAddr}` : "system default";
	return (
		<div class="admin-user">
			<div class="admin-user-head">
				{u.avatar && <img class="admin-avatar" src={avatarSrc(u.avatar)} alt="" referrerpolicy="no-referrer" />}
				<strong>{u.username}</strong>
				{u.admin && <span class="pill">Admin</span>}
				{u.username === me && <span class="pill pill-muted">You</span>}
				<small>{u.online ? `${u.online} browser tab${u.online > 1 ? "s" : ""} open` : "not signed in"}</small>
				<span class="spacer" />
				{u.username !== me && <button class="btn btn-small btn-plain" onClick={() => send({ type: "admin_set_admin", userId: u.id, admin: !u.admin })}>{u.admin ? "Revoke admin" : "Make admin"}</button>}
				<AdminAvatarUpload u={u} />
				{u.avatar && <button class="btn btn-small btn-plain" onClick={() => confirmDialog("Remove avatar",
					`Remove ${u.username}'s avatar? The picture is deleted and unset on every network. They can upload a new one.`, "Remove avatar",
					() => send({ type: "admin_avatar_clear", userId: u.id }))}>Remove avatar</button>}
				<button class="btn btn-small btn-plain" onClick={() => setPwOpen(!pwOpen)}>Set password</button>
				{u.username !== me && <button class="btn btn-small btn-plain danger" onClick={() => confirmDialog("Delete user",
					`Delete ${u.username}? Their networks, history and uploads records are removed. This cannot be undone.`, "Delete user",
					() => send({ type: "admin_user_delete", userId: u.id }))}>Delete</button>}
			</div>
			{pwOpen && <PasswordReset user={u} onDone={() => setPwOpen(false)} />}
			<label class="admin-check"><input type="checkbox" checked={!!u.avatarLocked} onChange={(e) => send({ type: "admin_avatar_lock", userId: u.id, enabled: e.currentTarget.checked })} />
				Lock avatar <small class="muted">they can't upload or remove it; you still can</small></label>
			<label class="admin-label">Outgoing address</label>
			<AddressField value={u.bindIp} placeholder={userDefault} onSave={(ip) => send({ type: "admin_user_ip", userId: u.id, ip })} />
			{u.networks.length > 0 && (
				<table class="admin-nets">
					<thead><tr><th>Network</th><th>Address for this network only</th><th>Connects from</th></tr></thead>
					<tbody>
						{u.networks.map((n) => (
							<tr key={n.id}>
								<td><span class={`dot ${n.connected ? "on" : ""}`} />{n.name}<small>{n.host}</small></td>
								<td><AddressField value={n.bindIp} placeholder="same as user" onSave={(ip) => send({ type: "admin_network_ip", networkId: n.id, ip })} /></td>
								<td class="mono">{n.effective || "system default"}</td>
							</tr>
						))}
					</tbody>
				</table>
			)}
		</div>
	);
}

function AddUser() {
	const [open, setOpen] = useState(false);
	if (!open) return <button class="btn" onClick={() => setOpen(true)}>Add user…</button>;
	return (
		<form class="admin-add" onSubmit={(e) => {
			e.preventDefault();
			const f = new FormData(e.currentTarget);
			send({ type: "admin_user_add", username: f.get("username"), password: f.get("password"), admin: f.get("admin") === "on" });
			setOpen(false);
		}}>
			<input class="input" name="username" placeholder="Username" required pattern="[A-Za-z0-9][A-Za-z0-9._\-]{0,31}" autocomplete="off" autofocus />
			<input class="input" name="password" type="password" placeholder="Password (min. 6)" minLength={6} required autocomplete="new-password" />
			<label class="check"><input type="checkbox" name="admin" /> Admin</label>
			<button class="btn">Create</button>
			<button type="button" class="btn btn-plain" onClick={() => setOpen(false)}>Cancel</button>
		</form>
	);
}

export function Users() {
	useEffect(() => send({ type: "admin_info" }), []);
	const info = adminInfo.value;
	if (!info) return <p class="muted">Loading…</p>;
	return (
		<>
			<h2>Users</h2>
			<p class="muted small">
				Address pools: {info.pools?.length ? info.pools.join(", ") : "none"} · identd: {info.identd || "off"}.
				An empty field uses the pool slot (or the server's default); a network's own address wins over the user's.
				Changes reconnect the affected networks.
			</p>
			<AddUser />
			{info.users.map((u) => <UserCard key={u.id} u={u} me={state.username} />)}
		</>
	);
}
