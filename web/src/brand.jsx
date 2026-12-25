// Branding from the server config: name, logo, icon, login text.
import { serverCfg } from "./upload.jsx";

export const brand = () => serverCfg.value.brand || { name: "LoungeChat" };

// Name is the configured name, with [branding] name_accent in the theme's
// accent colour.
function Name() {
	const { name, accent } = brand();
	const at = accent ? name.indexOf(accent) : -1;
	if (at < 0) return name;
	return <>{name.slice(0, at)}<b>{accent}</b>{name.slice(at + accent.length)}</>;
}

// Logo shows the configured picture and name, or LoungeChat's own. A picture
// without a configured name stands alone (it may have the name in it).
export function Logo({ tag: Tag = "span", class: cls = "logo" }) {
	const b = brand();
	if (b.logo) return <Tag class={`${cls} brand-img`}><img src={b.logo} alt={b.custom ? "" : b.name} />{b.custom && <span><Name /></span>}</Tag>;
	// [icon] Name, as TheLounge does: the admin's icon, or LoungeChat's when none is set
	if (b.custom) return <Tag class={cls}><img class="logo-icon" src={b.icon || "/favicon.svg"} alt="" /><Name /></Tag>;
	return <Tag class={cls}><img class="logo-icon" src="/favicon.svg" alt="" />Lounge<b>Chat</b></Tag>;
}

// LoginText is [branding] login_text: plain text with line breaks, where
// [text](https://…) and bare http(s) addresses are links. No HTML.
export function LoginText() {
	const s = brand().loginText;
	if (!s) return null;
	const out = [];
	let at = 0;
	for (const m of s.matchAll(/\[([^\[\]\n]+)\]\((https?:\/\/[^\s)]+)\)|https?:\/\/[^\s<>()]*[^\s<>().,;:!?'"]/gi)) {
		out.push(s.slice(at, m.index), <a href={m[2] || m[0]} target="_blank" rel="noopener noreferrer">{m[1] || m[0]}</a>);
		at = m.index + m[0].length;
	}
	return <p class="login-text">{out}{s.slice(at)}</p>;
}

// applyBrand updates favicon, theme colour and the iOS app title.
export function applyBrand() {
	const b = brand();
	if (b.icon) {
		for (const l of document.querySelectorAll('link[rel~="icon"], link[rel="apple-touch-icon"]')) l.href = b.icon;
	}
	document.querySelector('meta[name="theme-color"]')?.setAttribute("content", b.themeColor || "#2b3a46");
	document.querySelector('meta[name="apple-mobile-web-app-title"]')?.setAttribute("content", b.name);
	if (!document.title.includes(b.name)) document.title = b.name;
}
