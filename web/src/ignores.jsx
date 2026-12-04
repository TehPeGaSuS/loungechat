// Ignored users window (per network). Ignored lines are kept and hidden;
// see internal/core/ignore.go.
import { signal } from "@preact/signals";
import { useEffect, useState } from "preact/hooks";
import { send, state, tick } from "./state.js";
import { Icon } from "./icons.jsx";

export const ignoreWindow = signal(null); // network id
export const ignoreList = signal({}); // networkId -> [{id, mask, channels, expires, note, created}]

const DURATIONS = [["", "Forever"], ["30m", "30 minutes"], ["1h", "1 hour"], ["1d", "1 day"], ["1w", "1 week"]];

export function IgnoreWindow() {
	tick.value;
	const id = ignoreWindow.value;
	const [form, setForm] = useState({ mask: "", duration: "", channels: "", note: "" });
	useEffect(() => { if (id) send({ type: "ignore_list", networkId: id }); }, [id]);
	if (!id) return null;
	const net = state.networks.find((n) => n.id === id);
	if (!net) return null;
	const close = () => (ignoreWindow.value = null);
	const list = ignoreList.value[id] || [];
	const set = (k) => (e) => setForm({ ...form, [k]: e.currentTarget.value });
	return (
		<div class="modal" onClick={(e) => e.target === e.currentTarget && close()} onKeyDown={(e) => e.key === "Escape" && close()}>
			<div class="pm-dialog" role="dialog" aria-label="Ignored users">
				<div class="pm-head">
					<h2>Ignored users on {net.name}</h2>
					<button class="hdr-btn" onClick={close} aria-label="Close"><Icon name="close" size={18} /></button>
				</div>
				<p class="hint">Their messages are still kept, just hidden (“N ignored messages · Show”), never counted as unread and never notify. Removing an ignore affects new messages only.</p>
				{list.length === 0 ? <p class="hint">Nobody is ignored.</p> : (
					<ul class="pm-list">
						{list.map((ig) => (
							<li key={ig.id}>
								<div class="pm-who"><strong class="mono">{ig.mask}</strong>
									<small>{ig.channels ? `in ${ig.channels}` : "everywhere"} · {ig.expires ? `until ${new Date(ig.expires).toLocaleString()}` : "no expiry"}{ig.note && ` · ${ig.note}`}</small></div>
								<div class="pm-actions"><button class="btn btn-small btn-plain danger" onClick={() => send({ type: "ignore_remove", networkId: id, userId: ig.id })}>Remove</button></div>
							</li>
						))}
					</ul>
				)}
				<h3>Add</h3>
				<form class="ignore-add" onSubmit={(e) => {
					e.preventDefault();
					if (!form.mask.trim()) return;
					send({ type: "ignore_add", networkId: id, ...form });
					setForm({ mask: "", duration: "", channels: "", note: "" });
				}}>
					<input class="input" placeholder="nick or nick!user@host (*, ? allowed)" value={form.mask} onInput={set("mask")} spellcheck={false} />
					<select class="input" value={form.duration} onChange={set("duration")}>{DURATIONS.map(([v, l]) => <option key={v} value={v}>{l}</option>)}</select>
					<input class="input" placeholder="Only in #channels (optional)" value={form.channels} onInput={set("channels")} spellcheck={false} />
					<input class="input" placeholder="Note (optional)" value={form.note} onInput={set("note")} maxLength="200" />
					<button class="btn btn-small" disabled={!form.mask.trim()}>Ignore</button>
				</form>
				<p class="hint">A plain nick is turned into <code>*!*@host</code> when the host is known, so it still matches after a nick change. Also <code>/ignore nick [1d] [#chan]</code>, <code>/unignore nick|number</code>, <code>/ignore</code> to list.</p>
			</div>
		</div>
	);
}
