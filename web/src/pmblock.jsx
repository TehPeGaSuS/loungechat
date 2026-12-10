// PM blocker window: held-back senders (accept / allow / dismiss) and the
// allow list (revoke / add). Opened from the network's right-click menu.
import { signal } from "@preact/signals";
import { useEffect, useState } from "preact/hooks";
import { send, state, tick } from "./state.js";
import { formatIRC } from "./format.jsx";
import { Icon } from "./icons.jsx";
import { t, getLanguage } from "./i18n.js";

export const pmWindow = signal(null); // network id
export const pmList = signal({}); // networkId -> [{nick, count, last, lastTime}]

const ago = (ts) => {
	const s = Math.round((Date.now() - ts) / 1000);
	if (s < 60) return t("just now");
	if (s < 3600) return t("{n} min ago", { n: Math.round(s / 60) });
	if (s < 86400) return t("{n} h ago", { n: Math.round(s / 3600) });
	return new Date(ts).toLocaleDateString(getLanguage());
};

export function PMWindow() {
	tick.value;
	const id = pmWindow.value;
	const [add, setAdd] = useState("");
	useEffect(() => { if (id) send({ type: "pm_list", networkId: id }); }, [id]);
	if (!id) return null;
	const net = state.networks.find((n) => n.id === id);
	if (!net) return null;
	const close = () => (pmWindow.value = null);
	const held = pmList.value[id] || [];
	const allowed = (net.pmAllow || "").split("\n").filter(Boolean);
	const op = (type, nick) => send({ type, networkId: id, username: nick });
	return (
		<div class="modal" onClick={(e) => e.target === e.currentTarget && close()} onKeyDown={(e) => e.key === "Escape" && close()}>
			<div class="paste-dialog pm-dialog" role="dialog" aria-label={t("Blocked users")}>
				<div class="pm-head">
					<h2>{t("Blocked users on {network}", { network: net.name })}</h2>
					<button class="hdr-btn" onClick={close} aria-label={t("Close")}><Icon name="close" size={18} /></button>
				</div>
				<label class="tls">
					<input type="checkbox" checked={!!net.pmBlock} onChange={(e) => send({ type: "network_pmblock", networkId: id, muted: e.currentTarget.checked })} />
					{t("Block private messages from nicks without an open conversation")}
				</label>

				<h3>{t("Held back")} {held.length > 0 && <span class="pill">{held.length}</span>}
					{held.length > 1 && <button class="btn btn-small btn-plain danger right" onClick={() => op("pm_dismiss", "")}>{t("Dismiss all")}</button>}</h3>
				{held.length === 0 ? <p class="hint">{t("Nothing held back. Only the first message of each sender is kept; Accept allows them and opens it as a conversation.")}</p> : (
					<ul class="pm-list">
						{held.map((h) => (
							<li key={h.nick}>
								<div class="pm-who"><strong>{h.nick}</strong><small>{ago(h.lastTime)}</small>
									<span class="pm-last">{formatIRC(h.last)}</span></div>
								<div class="pm-actions">
									<button class="btn btn-small" title={t("Allow them and show the message in a conversation")} onClick={() => op("pm_accept", h.nick)}>{t("Accept")}</button>
									<button class="btn btn-small btn-plain danger" onClick={() => op("pm_dismiss", h.nick)}>{t("Dismiss")}</button>
								</div>
							</li>
						))}
					</ul>
				)}

				<h3>{t("Allowed")}</h3>
				<p class="hint">{t("Open conversations are always allowed. These nicks get through even without one.")}</p>
				{allowed.length > 0 && (
					<ul class="pm-list">
						{allowed.map((a) => (
							<li key={a}><div class="pm-who"><strong>{a}</strong></div>
								<div class="pm-actions"><button class="btn btn-small btn-plain danger" onClick={() => op("pm_revoke", a)}>{t("Revoke")}</button></div></li>
						))}
					</ul>
				)}
				<form class="addr-field" onSubmit={(e) => { e.preventDefault(); if (add.trim()) { op("pm_allow", add.trim()); setAdd(""); } }}>
					<input class="input" placeholder={t("Allow a nick")} value={add} onInput={(e) => setAdd(e.currentTarget.value)} />
					<button class="btn btn-small" disabled={!add.trim()}>{t("Allow")}</button>
				</form>
			</div>
		</div>
	);
}

export function isAllowed(net, nick) {
	return (net.pmAllow || "").split("\n").some((a) => a.toLowerCase() === nick.toLowerCase());
}
