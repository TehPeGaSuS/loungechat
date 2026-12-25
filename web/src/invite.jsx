// /invite#token: the page behind an invite link, to create an account.
import { useEffect, useState } from "preact/hooks";
import { Logo, brand } from "./brand.jsx";
import { PasswordInput } from "./password.jsx";
import { ThemePicker } from "./theme.jsx";
import { setSetting } from "./settings.jsx";
import { t, fmtDateTime } from "./i18n.js";

export const invitePage = location.pathname === "/invite";
if (invitePage) addEventListener("hashchange", () => location.reload()); // another link in the same tab
export const inviteLink = (token) => `${location.origin}/invite#${token}`;

async function call(body) {
	const r = await fetch("/api/invite", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ token: location.hash.slice(1), ...body }) });
	const d = await r.json().catch(() => ({}));
	if (!r.ok) throw new Error(d.error ? t(d.error) : `HTTP ${r.status}`);
	return d;
}

export function InvitePage({ loggedIn }) {
	const [invite, setInvite] = useState(null); // {expiresAt}, once checked
	const [err, setErr] = useState("");
	const [busy, setBusy] = useState(false);
	useEffect(() => { if (!loggedIn) call({}).then(setInvite, (x) => setErr(x.message)); }, []);
	const submit = async (e) => {
		e.preventDefault();
		const f = new FormData(e.target);
		setBusy(true);
		setErr("");
		try {
			await call({ username: f.get("username"), password: f.get("password") });
			location.replace("/private");
		} catch (x) { setErr(x.message); setBusy(false); }
	};
	return (
		<div class="login-page"><form class="login" onSubmit={submit}>
			<Logo tag="h1" class="login-logo" />
			{loggedIn && <p class="login-text">{t("You already have an account here, and you're logged in.")}</p>}
			{invite && <>
				<p class="login-text">{t("You're invited to {name}. Choose your username and password.", { name: brand().name })}</p>
				<input class="input" name="username" placeholder={t("Username")} autocomplete="username" autocapitalize="none" spellcheck={false}
					maxLength={32} pattern="\s*[A-Za-z0-9][A-Za-z0-9._\-]*\s*" title={t("usernames are 1-32 letters, digits, '.', '_' or '-'")} required autofocus />
				<PasswordInput name="password" placeholder={t("Password (min. 8)")} minLength={8} autocomplete="new-password" required />
			</>}
			{err && <p class="err">{err}</p>}
			{invite && <button class="btn" disabled={busy}>{t("Create account")}</button>}
			{invite && <p class="login-text">{t("This link works once, until {date}.", { date: fmtDateTime(invite.expiresAt) })}</p>}
			{!invite && (loggedIn || err) && <p class="login-text"><a href="/private">{loggedIn ? t("Open {name}", { name: brand().name }) : t("Log in")}</a></p>}
			<ThemePicker label onPick={(v) => setSetting("theme", v)} />
		</form></div>
	);
}
