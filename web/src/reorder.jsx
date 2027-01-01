// Reorder networks: a window with the networks in order, each dragged by its
// handle (finger or mouse) or moved with the arrow keys. As in IRCCloud's apps,
// where a long-press on a network opens its menu and this is one of the items.
import { signal } from "@preact/signals";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { state, tick, moveNetwork } from "./state.js";
import { Icon } from "./icons.jsx";
import { t } from "./i18n.js";

export const reorderWindow = signal(false);

export function ReorderWindow() {
	tick.value;
	const list = useRef();
	const [drag, setDrag] = useState(null); // {id, from, to, dy, h}; the rows only move on screen until it's dropped
	const open = reorderWindow.value, nets = state.networks;
	useEffect(() => { if (!open) setDrag(null); }, [open]);
	const moved = useRef(0); // moved with the keys: moving its row in the page drops the focus
	useLayoutEffect(() => {
		if (!open) moved.current = 0;
		else if (moved.current && document.activeElement === document.body) list.current?.querySelector(`[data-net="${moved.current}"]`)?.focus();
	});
	if (!open) return null;
	const close = () => (reorderWindow.value = false);
	const move = (from, to) => { if (to !== from && nets[from] && nets[to]) moveNetwork(nets[from].id, nets[to].id, to > from); };
	const down = (e, i) => {
		if (e.button) return;
		e.preventDefault();
		const handle = e.currentTarget, ul = list.current, y0 = e.clientY, top0 = ul.scrollTop, id = nets[i].id;
		const h = handle.closest("li").offsetHeight;
		handle.focus();
		handle.setPointerCapture(e.pointerId);
		let d = { id, from: i, to: i, dy: 0, h };
		setDrag(d);
		const onMove = (ev) => {
			const box = ul.getBoundingClientRect(); // a long list scrolls near its edges
			if (ev.clientY < box.top + 24) ul.scrollTop -= 8;
			else if (ev.clientY > box.bottom - 24) ul.scrollTop += 8;
			const n = state.networks.length;
			const dy = Math.max(-i * h, Math.min((n - 1 - i) * h, ev.clientY - y0 + ul.scrollTop - top0));
			d = { ...d, dy, to: i + Math.round(dy / h) };
			setDrag(d);
		};
		const done = (ev) => {
			handle.removeEventListener("pointermove", onMove);
			handle.removeEventListener("pointerup", done);
			handle.removeEventListener("pointercancel", done);
			setDrag(null);
			const now = state.networks; // the list may have changed meanwhile
			if (ev.type === "pointerup" && d.to !== d.from && now[d.to]) moveNetwork(id, now[d.to].id, d.to > d.from);
		};
		handle.addEventListener("pointermove", onMove);
		handle.addEventListener("pointerup", done);
		handle.addEventListener("pointercancel", done);
	};
	const shift = (i) => {
		if (!drag) return 0;
		if (i === drag.from) return drag.dy;
		if (i > drag.from && i <= drag.to) return -drag.h;
		if (i < drag.from && i >= drag.to) return drag.h;
		return 0;
	};
	return (
		<div class="modal" onClick={(e) => e.target === e.currentTarget && close()} onKeyDown={(e) => e.key === "Escape" && close()}>
			<div class="pm-dialog" role="dialog" aria-label={t("Reorder networks")}>
				<div class="pm-head">
					<h2>{t("Reorder networks")}</h2>
					<button class="hdr-btn" onClick={close} aria-label={t("Close")} autofocus><Icon name="close" size={18} /></button>
				</div>
				<ul class="reorder-list" ref={list}>
					{nets.map((n, i) => (
						<li key={n.id} class={drag ? (i === drag.from ? "dragged" : "moving") : ""} style={{ transform: drag ? `translateY(${shift(i)}px)` : "" }}>
							<span class="name">{n.name}</span>
							<button type="button" class="reorder-handle" data-net={n.id} title={t("Drag to reorder networks")} aria-label={`${n.name}: ${t("Drag to reorder networks")}`}
								onPointerDown={(e) => down(e, i)}
								onTouchStart={(e) => e.preventDefault()} // not a scroll: Chrome would ignore the next tap after a quick drag
								onKeyDown={(e) => {
									const to = e.key === "ArrowUp" ? i - 1 : e.key === "ArrowDown" ? i + 1 : -1;
									if (!e.key.startsWith("Arrow")) return;
									e.preventDefault();
									if (!nets[to]) return;
									moved.current = n.id;
									move(i, to);
								}}><Icon name="grip" size={20} /></button>
						</li>
					))}
				</ul>
			</div>
		</div>
	);
}
