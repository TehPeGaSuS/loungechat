// /public start page: pick a nick (and network), optionally log in with
// SASL, then connect to the network (directly or through the server).
import { useState } from "preact/hooks";
import { Logo, brand } from "./brand.jsx";
import { serverCfg } from "./upload.jsx";
import { ThemePicker } from "./theme.jsx";
import { setSetting } from "./settings.jsx";
import { startGuest } from "./guest.js";
import { t, tn } from "./i18n.js";
import { PasswordInput } from "./password.jsx";

const randomNick = (pat, seed) => {
	let x = Math.floor(seed * 1e9);
	return (pat || "Guest?????").replace(/\?/g, () => String((x = (x * 1103515245 + 12345) % 2147483648) % 10));
};

export function GuestStart() {
	const pc = serverCfg.value.public;
	const q = new URLSearchParams(location.search);
	const [account, setAccount] = useState(false);
	const [netIdx, setNetIdx] = useState(0);
	const [typed, setNickNow] = useState(null);
	const [rnd] = useState(() => Math.random()); // keeps the random nick stable across renders
	if (!("public" in serverCfg.value)) return null; // config still loading
	if (!pc) return <div class="login-page"><p class="login">{t("Guest chat is disabled on this server.")}</p></div>;
	const nets = pc.networks || [];
	// the config is loaded by now, so the admin's [public] nick pattern is known
	const nickNow = typed ?? (q.get("nick") || localStorage.getItem("lc.guestNick") || randomNick(pc.nick, rnd));
	const net = nets[netIdx] || nets[0];
	const chans = q.get("channel") || q.get("channels") || (net?.channels || []).join(",");
	const submit = (e) => {
		e.preventDefault();
		const f = new FormData(e.target);
		const nick = String(f.get("nick")).trim().replace(/\s+/g, "");
		if (!nick) return;
		localStorage.setItem("lc.guestNick", nick);
		startGuest({
			network: { ...net, index: nets.indexOf(net) }, ident: pc.idents?.[net.name] || "guest", nick, realname: String(f.get("realname") || "").trim(),
			channels: String(f.get("channels") || "").split(/[\s,]+/).filter(Boolean).map((c) => /^[#&]/.test(c) ? c : "#" + c),
			sasl: account ? { user: String(f.get("saslUser") || "").trim() || nick, pass: String(f.get("saslPass")) } : null,
		});
	};
	return (
		<div class="login-page"><form class="login" onSubmit={submit}>
			<Logo tag="h1" class="login-logo" />
			{nets.length > 1 && (
				<select class="input" value={netIdx} onChange={(e) => setNetIdx(Number(e.target.value))} aria-label={t("Network")}>
					{nets.map((n, i) => <option key={n.name} value={i}>{n.name}</option>)}
				</select>
			)}
			<input class="input" name="nick" placeholder={t("Nick")} maxLength="30" required autofocus autocomplete="nickname"
				value={nickNow} onInput={(e) => setNickNow(e.target.value)} />
			<input class="input" name="channels" placeholder={t("Channels (comma separated)")} defaultValue={chans} key={netIdx} />
			<label class="check"><input type="checkbox" checked={account} onChange={(e) => { setAccount(e.target.checked); if (e.target.checked) setTimeout(() => document.querySelector('.login [name="saslPass"]')?.focus()); }} /> {t("I have an account")}</label>
			{account && <>
				<input class="input" name="saslUser" placeholder={t("Account ({nick})", { nick: nickNow.trim() || t("your nick") })} title={t("Leave empty to use your nick")} autocomplete="username" />
				<PasswordInput name="saslPass" placeholder={t("Password")} autocomplete="current-password" required />
			</>}
			<button class="btn">{net ? t("Connect to {network}", { network: net.name }) : t("Connect")}</button>
			<p class="login-text">{net?.relay ? t("You'll chat on {network} through this server.", { network: net.name }) : t("You'll chat on {network} directly from your browser.", { network: net?.name || t("the network") })} {pc.uploads ? tn(pc.uploadHours, "Nothing is saved on this server, and files you send are removed after {n} hour.", "Nothing is saved on this server, and files you send are removed after {n} hours.") : t("Nothing is saved on this server.")}</p>
			{brand().loginText && <p class="login-text">{brand().loginText}</p>}
			{serverCfg.value.private && <p class="login-text"><a href="/private">{t("Log in with a {name} account", { name: brand().name })}</a></p>}
			<ThemePicker label onPick={(v) => setSetting("theme", v)} />
		</form></div>
	);
}
