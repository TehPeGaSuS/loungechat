// /public start page: pick a nick (and network), optionally log in with
// SASL, then connect to the network (directly or through the server).
import { useState } from "preact/hooks";
import { Logo, LoginText, brand } from "./brand.jsx";
import { serverCfg } from "./upload.jsx";
import { ThemePicker } from "./theme.jsx";
import { setSetting } from "./settings.jsx";
import { guestNets, startGuest } from "./guest.js";
import { Icon } from "./icons.jsx";
import { MenuButton } from "./menubutton.jsx";
import { t, tn } from "./i18n.js";
import { PasswordInput } from "./password.jsx";

const randomNick = (pat, seed) => {
	let x = Math.floor(seed * 1e9);
	return (pat || "Guest?????").replace(/\?/g, () => String((x = (x * 1103515245 + 12345) % 2147483648) % 10));
};

// the networks a guest isn't on yet
const freeNets = () => { const on = guestNets(); return (serverCfg.value.public?.networks || []).map((n, index) => ({ ...n, index })).filter((n) => !on.includes(n.index)); };
export const moreNets = () => freeNets().length > 0;

// GuestForm: network, nick, channels and account. q = the page's address,
// which can fill it in.
function GuestForm({ q, children, onDone }) {
	const pc = serverCfg.value.public;
	const nets = freeNets();
	const [account, setAccount] = useState(false);
	const [picked, setPicked] = useState(null);
	const [typed, setNickNow] = useState(null);
	const [rnd] = useState(() => Math.random()); // keeps the random nick stable across renders
	// the config is loaded by now, so the admin's [public] nick pattern is known
	const nickNow = typed ?? (q?.get("nick") || localStorage.getItem("lc.guestNick") || randomNick(pc.nick, rnd));
	const net = nets.find((n) => n.index === picked) || nets[0];
	const chans = q?.get("channel") || q?.get("channels") || (net?.channels || []).join(",");
	const submit = (e) => {
		e.preventDefault();
		const f = new FormData(e.target);
		const nick = String(f.get("nick")).trim().replace(/\s+/g, "");
		if (!nick || !net) return;
		localStorage.setItem("lc.guestNick", nick);
		onDone?.();
		startGuest({
			network: net, ident: pc.idents?.[net.name] || "guest", nick, realname: String(f.get("realname") || "").trim(),
			channels: String(f.get("channels") || "").split(/[\s,]+/).filter(Boolean).map((c) => /^[#&]/.test(c) ? c : "#" + c),
			sasl: account ? { user: String(f.get("saslUser") || "").trim() || nick, pass: String(f.get("saslPass")) } : null,
		});
	};
	return (
		<form class="login" onSubmit={submit}>
			{children?.[0]}
			{nets.length > 1 && (
				<select class="input" value={net.index} onChange={(e) => setPicked(Number(e.target.value))} aria-label={t("Network")}>
					{nets.map((n) => <option key={n.name} value={n.index}>{n.name}</option>)}
				</select>
			)}
			<input class="input" name="nick" placeholder={t("Nick")} maxLength="30" required autofocus autocomplete="nickname"
				value={nickNow} onInput={(e) => setNickNow(e.target.value)} />
			<input class="input" name="channels" placeholder={t("Channels (comma separated)")} defaultValue={chans} key={net?.index} />
			<label class="check"><input type="checkbox" checked={account} onChange={(e) => { setAccount(e.target.checked); if (e.target.checked) setTimeout(() => document.querySelector('.login [name="saslPass"]')?.focus()); }} /> {t("I have an account")}</label>
			{account && <>
				<input class="input" name="saslUser" placeholder={t("Account ({nick})", { nick: nickNow.trim() || t("your nick") })} title={t("Leave empty to use your nick")} autocomplete="username" />
				<PasswordInput name="saslPass" placeholder={t("Password")} autocomplete="current-password" required />
			</>}
			<button class="btn">{net ? t("Connect to {network}", { network: net.name }) : t("Connect")}</button>
			<p class="login-text">{net?.relay ? t("You'll chat on {network} through this server.", { network: net.name }) : t("You'll chat on {network} directly from your browser.", { network: net?.name || t("the network") })} {pc.uploads ? tn(pc.uploadHours, "Nothing is saved on this server, and files you send are removed after {n} hour.", "Nothing is saved on this server, and files you send are removed after {n} hours.") : t("Nothing is saved on this server.")}</p>
			{children?.[1]}
		</form>
	);
}

// GuestConnect: one more network, from inside the chat
export function GuestConnect({ onClose }) {
	return (
		<div class="window" role="tabpanel">
			<div class="header">
				<MenuButton />
				<span class="title">{t("Connect to network")}</span>
				<button class="hdr-btn guest-close" title={t("Close")} onClick={onClose}><Icon name="close" size={18} /></button>
			</div>
			<div class="login-page"><GuestForm onDone={onClose} /></div>
		</div>
	);
}

export function GuestStart() {
	if (!("public" in serverCfg.value)) return null; // config still loading
	if (!serverCfg.value.public) return <div class="login-page"><p class="login">{t("Guest chat is disabled on this server.")}</p></div>;
	return (
		<div class="login-page"><GuestForm q={new URLSearchParams(location.search)}>
			<Logo tag="h1" class="login-logo" />
			<>
				<LoginText />
				{serverCfg.value.private && <p class="login-text"><a href="/private">{t("Log in with a {name} account", { name: brand().name })}</a></p>}
				<ThemePicker label onPick={(v) => setSetting("theme", v)} />
			</>
		</GuestForm></div>
	);
}
