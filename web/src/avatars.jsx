// Avatars: from IRCv3 metadata ("avatar" key) on networks that support it,
// plus your own (Settings → Account). Other people's pictures load through
// LoungeChat's image proxy, so their hosts never see who's looking.
import { signal } from "@preact/signals";
import { useState } from "preact/hooks";
import { state } from "./state.js";
import { settings } from "./settings.jsx";
import { avatarColour } from "./format.jsx";
import { t } from "./i18n.js";

export const myAvatar = signal("");
export const avatarLocked = signal(false); // an admin set it; no uploading or removing
const failed = new Set();
// counts changes to net.avatars and failed: those change in place, and an
// <Avatar> whose props stay the same only redraws for a signal it read
const avatarTick = signal(0);

// The picture to show: metadata (or our own), else the IRCCloud one; a
// picture that failed to load gives way to the IRCCloud one.
function rawAvatar(net, nick) {
	if (!net || !nick) return "";
	const k = nick.toLowerCase();
	const cloud = !settings.value.irccloudAvatars ? "" : net.cloudAvatars?.[k] || "";
	let url = net.avatars?.[k] || "";
	if (url && url === net.cloudAvatars?.[k]) url = cloud; // an IRCCloud picture: per the setting
	if (!url && myAvatar.value && net.currentNick && k === net.currentNick.toLowerCase()) url = myAvatar.value;
	if (url && !failed.has(url)) return url;
	return cloud && !failed.has(cloud) ? cloud : "";
}

export function avatarURL(net, nick) {
	return avatarSrc(rawAvatar(net, nick));
}

// avatarSrc turns an avatar URL into what the browser loads: this server's
// own avatars by path (whatever host or scheme they were saved under),
// others through the image proxy.
export function avatarSrc(url) {
	if (!url) return "";
	url = url.replaceAll("{size}", "128"); // IRCv3 metadata avatar size template (IRCCloud uses it)
	if (/^\/avatar(\/[\w-]+\.(?:jpg|png)|-redirect\/\d+(\?[\w=&%.~-]*)?)$/.test(url)) return url; // this server's own (lc<id> idents)
	try {
		const u = new URL(url);
		if (u.origin === location.origin || url === myAvatar.value) {
			if (/^\/avatar\/[\w-]+\.(?:jpg|png)$/.test(u.pathname)) return u.pathname;
		}
	} catch { return ""; }
	return "/api/avatar-img?url=" + encodeURIComponent(url);
}

export function Avatar({ net, nick, size = 20 }) {
	if (!settings.value.avatars) return null;
	nick ||= "?"; // lines without a sender
	avatarTick.value; // subscribe: re-render when a picture arrives, changes or fails
	const src = avatarURL(net, nick);
	const style = { width: size + "px", height: size + "px" };
	if (src) {
		const raw = rawAvatar(net, nick);
		// a broken picture falls back to the letter through a normal re-render
		// (never by editing the DOM behind Preact's back)
		return <img class="avatar" src={src} alt="" loading="lazy" style={style} referrerpolicy="no-referrer"
			onError={() => { // a hiccup (proxy timeout, host briefly down) isn't for ever: try again later
				if (failed.has(raw)) return;
				failed.add(raw); avatarTick.value++;
				setTimeout(() => { failed.delete(raw); avatarTick.value++; }, 60000);
			}} />;
	}
	return <span class="avatar initial" style={{ ...style, background: avatarColour(nick), fontSize: Math.round(size * 0.55) + "px" }}>{initial(nick)}</span>;
}

const initial = (nick) => (nick.replace(/^[^A-Za-z0-9]+/, "")[0] || nick[0] || "?").toUpperCase();

export function applyAvatarEvent(ev) {
	if (ev.type === "my_avatar") { myAvatar.value = ev.avatar || ""; avatarLocked.value = !!ev.avatarLocked; return; }
	const net = state.networks.find((n) => n.id === ev.networkId);
	if (!net) return;
	net.avatars ??= {};
	const k = ev.nick.toLowerCase();
	if (ev.avatar) net.avatars[k] = ev.avatar;
	else delete net.avatars[k];
	net.cloudAvatars ??= {};
	if (ev.fallback) net.cloudAvatars[k] = ev.fallback;
	else delete net.cloudAvatars[k];
	avatarTick.value++;
}

export function AvatarSettings() {
	const [msg, setMsg] = useState(null);
	const [busy, setBusy] = useState(false);
	const upload = async (file) => {
		if (!file) return;
		setBusy(true); setMsg(null);
		const fd = new FormData();
		fd.append("file", file);
		try {
			const r = await fetch("/api/avatar", { method: "POST", body: fd });
			const d = await r.json();
			if (!r.ok) throw new Error(d.error || t("Upload failed"));
			myAvatar.value = d.url;
			setMsg({ ok: t("Saved. It's shown on networks that support avatars.") });
		} catch (e) { setMsg({ error: e.message }); }
		setBusy(false);
	};
	const remove = async () => {
		await fetch("/api/avatar", { method: "DELETE" });
		myAvatar.value = "";
	};
	return (
		<>
			<h2>{t("Avatar")}</h2>
			<div class="avatar-settings">
				{myAvatar.value ? <img class="avatar big" src={avatarSrc(myAvatar.value)} alt={t("Your avatar")} /> : <span class="avatar big initial" style={{ background: avatarColour(state.username || "?") }}>{initial(state.username || "?")}</span>}
				{avatarLocked.value ? <div><small class="muted">{t("Your avatar was set by an admin and can't be changed.")}</small></div> : <div>
					<label class="btn btn-small">{busy ? t("Uploading…") : myAvatar.value ? t("Change…") : t("Upload…")}
						<input type="file" accept="image/png,image/jpeg,image/gif,image/webp" hidden disabled={busy} onChange={(e) => upload(e.target.files[0])} /></label>
					{myAvatar.value && <button class="btn btn-small btn-plain" onClick={remove}>{t("Remove")}</button>}
					<small class="muted">{t("Cut to a square and shrunk to 256 px. Shown to others on networks with IRCv3 metadata.")}</small>
					{msg && <p class={msg.error ? "err" : "ok"}>{msg.error || msg.ok}</p>}
				</div>}
			</div>
		</>
	);
}
