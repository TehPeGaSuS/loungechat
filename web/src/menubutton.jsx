// The button in every header that opens and closes the channel list. A red
// dot on it while the list is closed: an unread mention or private message
// in another conversation (never from a muted one).
import { tick, state, activeId } from "./state.js";
import { Icon } from "./icons.jsx";
import { t } from "./i18n.js";

export function MenuButton() {
	tick.value; // drawn again when the counts change
	const waiting = state.networks.some((n) => n.buffers.some((b) => b.id !== activeId.value && !b.muted && b.highlights > 0));
	return (
		<button class="menu-btn" onClick={() => document.body.classList.toggle("menu-open")} aria-label={t("Toggle channel list")}>
			<Icon name="menu" size={18} />{waiting && <span class="menu-dot" />}
		</button>
	);
}
