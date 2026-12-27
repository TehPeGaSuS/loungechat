// iPhone and iPad: what their keyboard does to the page.
const iOS = /iPhone|iPad|iPod/.test(navigator.userAgent) || (/Mac/.test(navigator.platform) && navigator.maxTouchPoints > 1);

export function initIOS() {
	if (!iOS) return;
	// iOS zooms in on a text box with letters under 16px, and stays zoomed: the
	// right side of the page is cut off. This stops that; zooming with two
	// fingers still works there (not on Android, so only here).
	const meta = document.querySelector('meta[name="viewport"]');
	if (meta) meta.content += ", maximum-scale=1";
	// held sideways, it makes the letters of some lines bigger by itself: only
	// the font size setting decides
	document.documentElement.style.webkitTextSizeAdjust = "100%";
	// The keyboard covers the page instead of making it smaller, and iOS pushes
	// the page up to show the message box, header off the screen. Fit the page
	// above the keyboard instead. Other text boxes (dialogs, settings) keep
	// iOS's way, which brings them into view.
	const vv = window.visualViewport, root = document.documentElement;
	if (!vv) return;
	const fit = () => {
		const open = !!document.activeElement?.closest?.(".chat-input") && Math.abs(vv.scale - 1) < 0.01 && window.innerHeight - vv.height > 100;
		root.classList.toggle("keyboard", open);
		if (!open) return;
		root.style.setProperty("--above-keyboard", vv.height + "px");
		if (window.scrollY || vv.offsetTop) window.scrollTo(0, 0);
	};
	vv.addEventListener("resize", fit);
	vv.addEventListener("scroll", fit);
	document.addEventListener("focusin", fit);
	document.addEventListener("focusout", () => setTimeout(fit));
}
