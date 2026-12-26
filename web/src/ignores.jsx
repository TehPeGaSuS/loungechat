// Ignored users window (per network). Ignored lines are kept and hidden;
// see internal/core/ignore.go.
import { signal } from "@preact/signals";
import { useEffect, useState } from "preact/hooks";
import { send, state, tick } from "./state.js";
import { Icon } from "./icons.jsx";
import { t, tn, tx, getLanguage, fmtDateTime } from "./i18n.js";
import { formatHost } from "./format.jsx";

export const ignoreWindow = signal(null); // network id
export const ignoreList = signal({}); // networkId -> [{id, mask, channels, expires, note, created}]

const DURATIONS = () => [["", t("Forever")], ["30m", tn(30, "{n} minute", "{n} minutes")], ["1h", tn(1, "{n} hour", "{n} hours")], ["1d", tn(1, "{n} day", "{n} days")], ["1w", tn(1, "{n} week", "{n} weeks")]];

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
			<div class="pm-dialog" role="dialog" aria-label={t("Ignored users")}>
				<div class="pm-head">
					<h2>{t("Ignored users on {network}", { network: net.name })}</h2>
					<button class="hdr-btn" onClick={close} aria-label={t("Close")}><Icon name="close" size={18} /></button>
				</div>
				<p class="hint">{t("Their messages are still kept, just hidden (“N ignored messages · Show”), never counted as unread and never notify. Removing an ignore affects new messages only.")}</p>
				{list.length === 0 ? <p class="hint">{t("Nobody is ignored.")}</p> : (
					<ul class="pm-list">
						{list.map((ig) => (
							<li key={ig.id}>
								<div class="pm-who"><strong class="mono">{formatHost(ig.mask)}</strong>
									<small>{ig.channels ? t("in {channels}", { channels: ig.channels }) : t("everywhere")} · {ig.expires ? t("until {date}", { date: fmtDateTime(ig.expires) }) : t("no expiry")}{ig.note && ` · ${ig.note}`}</small></div>
								<div class="pm-actions"><button class="btn btn-small btn-plain danger" onClick={() => send({ type: "ignore_remove", networkId: id, userId: ig.id })}>{t("Remove")}</button></div>
							</li>
						))}
					</ul>
				)}
				<h3>{t("Add")}</h3>
				<form class="ignore-add" onSubmit={(e) => {
					e.preventDefault();
					if (!form.mask.trim()) return;
					send({ type: "ignore_add", networkId: id, ...form });
					setForm({ mask: "", duration: "", channels: "", note: "" });
				}}>
					<input class="input" placeholder={t("nick or nick!user@host (*, ? allowed)")} value={form.mask} onInput={set("mask")} spellcheck={false} />
					<select class="input" value={form.duration} onChange={set("duration")}>{DURATIONS().map(([v, l]) => <option key={v} value={v}>{l}</option>)}</select>
					<input class="input" placeholder={t("Only in #channels (optional)")} value={form.channels} onInput={set("channels")} spellcheck={false} />
					<input class="input" placeholder={t("Note (optional)")} value={form.note} onInput={set("note")} maxLength="200" />
					<button class="btn btn-small" disabled={!form.mask.trim()}>{t("Ignore")}</button>
				</form>
				<p class="hint">{tx("A plain nick is turned into {mask} when the host is known, so it still matches after a nick change.", { mask: <code>*!*@host</code> })} {tx("Also {ignore}, {unignore}, {list} to list.", { ignore: <code>/ignore nick [1d] [#chan]</code>, unignore: <code>/unignore nick|number</code>, list: <code>/ignore</code> })}</p>
			</div>
		</div>
	);
}
