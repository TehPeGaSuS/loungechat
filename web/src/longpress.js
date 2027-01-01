// longPress: our own long-press for touch screens. iPhones never turn one into
// a contextmenu event, and Chrome's comes late (see the message list, main.jsx)
// or starts a drag. onPress(target, x, y) runs after 450 ms without moving; the
// browser's own menu and the click that would follow are swallowed. Menus
// opened with dispatchEvent (not isTrusted) pass. Returns a function that
// removes the listeners.
export function longPress(el, onPress) {
	let timer = 0, fired = 0, held = false, x0 = 0, y0 = 0;
	const cancel = () => { clearTimeout(timer); timer = 0; };
	const start = (e) => {
		cancel();
		held = false;
		if (e.touches.length !== 1) return;
		const t = e.touches[0], target = e.target;
		x0 = t.clientX; y0 = t.clientY;
		timer = setTimeout(() => {
			timer = 0;
			if (onPress(target, x0, y0) === false) return;
			fired = Date.now(); held = true;
			getSelection()?.removeAllRanges();
		}, 450);
	};
	const move = (e) => {
		const t = e.touches[0];
		if (timer && Math.hypot(t.clientX - x0, t.clientY - y0) > 10) cancel();
	};
	const end = (e) => {
		cancel();
		if (held) { held = false; e.preventDefault(); } // no click (link open) after our menu
	};
	const ctx = (e) => {
		if (e.isTrusted && (held || Date.now() - fired < 1000)) { e.preventDefault(); e.stopImmediatePropagation(); getSelection()?.removeAllRanges(); }
	};
	el.addEventListener("touchstart", start, { passive: true });
	el.addEventListener("touchmove", move, { passive: true });
	el.addEventListener("touchend", end);
	el.addEventListener("touchcancel", cancel);
	el.addEventListener("contextmenu", ctx, true);
	return () => {
		cancel();
		el.removeEventListener("touchstart", start); el.removeEventListener("touchmove", move);
		el.removeEventListener("touchend", end); el.removeEventListener("touchcancel", cancel);
		el.removeEventListener("contextmenu", ctx, true);
	};
}
