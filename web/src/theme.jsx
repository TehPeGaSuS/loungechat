// Theme handling. "auto" follows the OS (Light / Dark); "cloud-x"
// is the Cloud layout with an IRCCloud palette, as in Cirrus.
import { signal } from "@preact/signals";
import { useEffect, useState } from "preact/hooks";
import { Icon } from "./icons.jsx";
import { t } from "./i18n.js";

export const THEMES = [
	["auto", "Auto"], ["lounge", "Lounge"], ["lounge-dark", "Lounge Dark"], ["light", "Light"], ["dark", "Dark"], ["teal", "Teal"],
	["cloud", "Cloud"], ["cloud-dawn", "Cloud Dawn"], ["cloud-ash", "Cloud Ash"], ["cloud-dusk", "Cloud Dusk"], ["cloud-emerald", "Cloud Emerald"],
	["cloud-orchid", "Cloud Orchid"], ["cloud-rust", "Cloud Rust"], ["cloud-sand", "Cloud Sand"], ["cloud-tropic", "Cloud Tropic"],
];

const mq = window.matchMedia("(prefers-color-scheme: dark)");

// The server's [branding] default_theme, for who hasn't picked one ("" in the
// settings). Remembered, so the next visit starts with it.
export const defaultTheme = signal(localStorage.getItem("lc.defaultTheme") || "auto");
export function setDefaultTheme(v) {
	defaultTheme.value = THEMES.some(([id]) => id === v) ? v : "auto";
	localStorage.setItem("lc.defaultTheme", defaultTheme.value);
	applyTheme();
}

// The same for [branding] default_layout.
export const defaultLayout = signal(localStorage.getItem("lc.defaultLayout") || "extended");
export function setDefaultLayout(v) {
	defaultLayout.value = v === "compact" ? v : "extended";
	localStorage.setItem("lc.defaultLayout", defaultLayout.value);
}

export function applyTheme(value = localStorage.getItem("lc.theme")) {
	value ||= defaultTheme.value;
	const root = document.documentElement;
	let theme = value;
	if (value === "auto") theme = mq.matches ? "dark" : "light";
	if (theme.startsWith("cloud-")) {
		root.dataset.theme = "cloud";
		root.dataset.palette = theme.slice(6);
	} else {
		root.dataset.theme = theme;
		delete root.dataset.palette;
	}
	// light or dark, for the few colours themes don't define (user list bands)
	root.dataset.scheme = getComputedStyle(root).colorScheme.includes("dark") ? "dark" : "light";
}
mq.addEventListener("change", () => applyTheme());

export function ThemePicker({ label, onPick }) {
	const [open, setOpen] = useState(false);
	const [cur, setCur] = useState(localStorage.getItem("lc.theme") || "");
	const shown = cur || defaultTheme.value;
	useEffect(() => {
		if (!open) return;
		const close = () => setOpen(false);
		setTimeout(() => document.addEventListener("click", close, { once: true }));
		return () => document.removeEventListener("click", close);
	}, [open]);
	const pick = (v) => { localStorage.setItem("lc.theme", v); setCur(v); applyTheme(v); setOpen(false); onPick?.(v); };
	return (
		<div class="theme-picker">
			<button type="button" class={open ? "active" : ""} title={t("Theme")} onClick={(e) => { e.stopPropagation(); setOpen(!open); }}>
				<Icon name="palette" size={18} />{label && THEMES.find((t) => t[0] === shown)?.[1]}
			</button>
			{open && (
				<ul onClick={(e) => e.stopPropagation()}>
					{THEMES.map(([v, l]) => <li key={v}><button type="button" class={v === shown ? "selected" : ""} onClick={() => pick(v)}>{l}</button></li>)}
				</ul>
			)}
		</div>
	);
}
