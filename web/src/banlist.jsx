// Ban list popup (IRCCloud style), for /banlist and "List banned users".
import { banPopup, findBuffer, send, tick } from "./state.js";
import { Icon } from "./icons.jsx";
import { formatIRC, formatHost } from "./format.jsx";
import { t, fmtDateTime } from "./i18n.js";

export function BanListDialog() {
	tick.value;
	const w = banPopup.value;
	if (!w) return null;
	const { net, buf } = findBuffer(w.bufferId);
	if (!buf) return null;
	const close = () => (banPopup.value = null);
	// half-ops and up can unban; the server has the last word
	const syms = net.prefixSyms || "~&@%+";
	const me = buf.users?.find((u) => u.nick.toLowerCase() === (net.currentNick || "").toLowerCase());
	const canUnban = [...(me?.prefix || "")].some((c) => c !== "+" && syms.includes(c));
	// the -b that comes back reloads the list (see state.js)
	const unban = (mask) => send({ type: "input", bufferId: buf.id, text: `/mode ${buf.name} -b ${mask}` });
	return (
		<div class="modal" onClick={(e) => e.target === e.currentTarget && close()} onKeyDown={(e) => e.key === "Escape" && close()}>
			<div class="pm-dialog ban-dialog" role="dialog" aria-label={t("Ban list for {channel}", { channel: buf.name })} tabIndex={-1} ref={(el) => el && !el.contains(document.activeElement) && el.focus()}>
				<div class="pm-head">
					<h2>{t("Ban list for {channel}", { channel: buf.name })}</h2>
					<button class="hdr-btn" onClick={close} aria-label={t("Close")}><Icon name="close" size={18} /></button>
				</div>
				{w.error ? <p class="hint">{formatIRC(w.error)}</p> : w.bans.length === 0 ? <p class="hint">{t("No bans in effect.")}</p> : (
					<ul class="pm-list">
						{w.bans.map((b) => (
							<li key={b.mask}>
								<div class="pm-who"><strong class="mono">{formatHost(b.mask)}</strong>
									{(b.by || b.at > 0) && <small title={b.by}>{[b.by && t("set by {nick}", { nick: b.by.split("!")[0] }), b.at > 0 && fmtDateTime(b.at * 1000)].filter(Boolean).join(" · ")}</small>}</div>
								{canUnban && <div class="pm-actions"><button class="btn btn-small btn-plain danger" onClick={() => unban(b.mask)}>{t("Unban")}</button></div>}
							</li>
						))}
					</ul>
				)}
			</div>
		</div>
	);
}
