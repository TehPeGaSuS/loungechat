// PM blocker window: held-back senders (accept / allow / dismiss) and the
// allow list (revoke / add). Opened from the network's right-click menu.
import { signal } from "@preact/signals";
import { useEffect, useState } from "preact/hooks";
import { send, state, tick } from "./state.js";
import { formatIRC } from "./format.jsx";
import { Icon } from "./icons.jsx";

export const pmWindow = signal(null); // network id
export const pmList = signal({}); // networkId -> [{nick, count, last, lastTime}]

const ago = (t) => {
	const s = Math.round((Date.now() - t) / 1000);
	if (s < 60) return "just now";
	if (s < 3600) return `${Math.round(s / 60)} min ago`;
	if (s < 86400) return `${Math.round(s / 3600)} h ago`;
	return new Date(t).toLocaleDateString();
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
			<div class="paste-dialog pm-dialog" role="dialog" aria-label="Private messages">
				<div class="pm-head">
					<h2>Private messages on {net.name}</h2>
					<button class="hdr-btn" onClick={close} aria-label="Close"><Icon name="close" size={18} /></button>
				</div>
				<label class="tls">
					<input type="checkbox" checked={!!net.pmBlock} onChange={(e) => send({ type: "network_pmblock", networkId: id, muted: e.currentTarget.checked })} />
					Block private messages from nicks without an open conversation
				</label>

				<h3>Held back {held.length > 0 && <span class="pill">{held.reduce((a, b) => a + b.count, 0)}</span>}
					{held.length > 1 && <button class="btn btn-small btn-plain danger right" onClick={() => op("pm_dismiss", "")}>Dismiss all</button>}</h3>
				{held.length === 0 ? <p class="hint">Nothing held back.</p> : (
					<ul class="pm-list">
						{held.map((h) => (
							<li key={h.nick}>
								<div class="pm-who"><strong>{h.nick}</strong><small>{h.count} message{h.count > 1 ? "s" : ""} · {ago(h.lastTime)}</small>
									<span class="pm-last">{formatIRC(h.last)}</span></div>
								<div class="pm-actions">
									<button class="btn btn-small" title="Allow and move the messages into a conversation" onClick={() => op("pm_accept", h.nick)}>Accept</button>
									<button class="btn btn-small btn-plain" title="Let future messages through; keep these here" onClick={() => op("pm_allow", h.nick)}>Allow only</button>
									<button class="btn btn-small btn-plain danger" onClick={() => op("pm_dismiss", h.nick)}>Dismiss</button>
								</div>
							</li>
						))}
					</ul>
				)}

				<h3>Allowed</h3>
				<p class="hint">Open conversations are always allowed. These nicks get through even without one.</p>
				{allowed.length > 0 && (
					<ul class="pm-list">
						{allowed.map((a) => (
							<li key={a}><div class="pm-who"><strong>{a}</strong></div>
								<div class="pm-actions"><button class="btn btn-small btn-plain danger" onClick={() => op("pm_revoke", a)}>Revoke</button></div></li>
						))}
					</ul>
				)}
				<form class="addr-field" onSubmit={(e) => { e.preventDefault(); if (add.trim()) { op("pm_allow", add.trim()); setAdd(""); } }}>
					<input class="input" placeholder="Allow a nick" value={add} onInput={(e) => setAdd(e.currentTarget.value)} />
					<button class="btn btn-small" disabled={!add.trim()}>Allow</button>
				</form>
			</div>
		</div>
	);
}

export function isAllowed(net, nick) {
	return (net.pmAllow || "").split("\n").some((a) => a.toLowerCase() === nick.toLowerCase());
}
