// "Register an account…" in a network's menu: IRCv3 account-registration
// (internal/core/register.go; guest.js for guests).
import { signal } from "@preact/signals";
import { useEffect, useRef, useState } from "preact/hooks";
import { send, state, tick, guestMode } from "./state.js";
import { Icon } from "./icons.jsx";
import { formatIRC } from "./format.jsx";
import { t } from "./i18n.js";

export const regWindow = signal(null); // { net: id }
export const regReply = signal(null); // { networkId, step: code | done | error, account, text }

export function RegisterDialog() {
	const w = regWindow.value;
	return w ? <Dialog key={w.net} netId={w.net} /> : null;
}

function Dialog({ netId }) {
	tick.value;
	const net = state.networks.find((n) => n.id === netId);
	const r = net?.register;
	const [busy, setBusy] = useState(false);
	const [error, setError] = useState("");
	const [done, setDone] = useState(null);
	const [hint, setHint] = useState(""); // the network's words on where the code went
	const [show, setShow] = useState(false);
	const asked = useRef(false);
	const reply = regReply.value;
	const close = () => (regWindow.value = null);
	useEffect(() => { regReply.value = null; }, []);
	// logged in or disconnected meanwhile; before the effect below, which
	// gets the answer in the same go
	const gone = !net || (!done && !(net.connected && r));
	useEffect(() => { if (gone && !asked.current) close(); }, [gone, busy]);
	useEffect(() => {
		if (!reply || reply.networkId !== netId || !asked.current) return; // another tab's
		asked.current = false;
		setBusy(false);
		setError(reply.step === "error" ? reply.text : "");
		if (reply.step === "code") setHint(reply.text);
		if (reply.step === "done") setDone(reply.account);
	}, [reply]);
	useEffect(() => {
		if (!busy) return;
		const h = setTimeout(() => { setBusy(false); setError(t("No answer from the network. Try again.")); }, 30000);
		return () => clearTimeout(h);
	}, [busy]);
	useEffect(() => {
		const esc = (e) => e.key === "Escape" && close();
		addEventListener("keydown", esc);
		return () => removeEventListener("keydown", esc);
	}, []);
	if (!net || (gone && !asked.current)) return null;
	const ask = (o) => { asked.current = true; setError(""); setBusy(true); send({ networkId: netId, ...o }); };
	const submit = (e) => {
		e.preventDefault();
		const f = Object.fromEntries(new FormData(e.target));
		if (r?.pending) ask({ type: "account_verify", text: f.code.trim() });
		else ask({ type: "account_register", username: (f.account || "").trim(), text: f.email.trim(), password: f.password });
	};
	const focus = (el) => el && !el.contains(document.activeElement) && (el.querySelector("input:not([disabled])") || el).focus();
	const title = t("Register an account on {network}", { network: net.name });
	return (
		<div class="modal" onClick={(e) => e.target === e.currentTarget && !busy && close()}>
			<form class="register-dialog" role="dialog" aria-label={title} tabIndex={-1} ref={focus} onSubmit={submit} key={done ? "done" : r?.pending ? "code" : "form"}>
				<h2>{title}</h2>
				{done ? <>
					<p>{t("The account {account} is registered, and you're logged in.", { account: done })}</p>
					<p class="hint">{guestMode ? t("Keep your password: you need it the next time you connect.") : t("It was saved in the network's settings, so you're logged in from now on.")}</p>
					<div class="actions"><button type="button" class="primary" onClick={close}>{t("Close")}</button></div>
				</> : <>
					{r?.pending ? <>
						<p>{hint ? formatIRC(hint) : t("The network sent a code to confirm the account {account}.", { account: r.pending })}</p>
						<label>{t("Code")}<input class="input" name="code" required autocomplete="one-time-code" spellcheck={false} /></label>
					</> : <>
						<label>{t("Account name")}<input class="input" name="account" defaultValue={net.currentNick} disabled={!r?.custom} required spellcheck={false} autocomplete="username" /></label>
						{!r?.custom && <p class="hint">{t("On this network it's your current nick. To use another, change your nick first.")}</p>}
						<label>{r?.email ? t("Email") : t("Email (optional)")}<input class="input" name="email" type="email" required={!!r?.email} autocomplete="email" /></label>
						<label>{t("Password")}<span class="pass-field"><input class="input" name="password" type={show ? "text" : "password"} required minLength={r?.min || undefined} maxLength={r?.max || 300} autocomplete="new-password" />
							<button type="button" class="btn-icon" title={show ? t("Hide password") : t("Show password")} aria-label={show ? t("Hide password") : t("Show password")} onClick={() => setShow(!show)}><Icon name={show ? "eyeOff" : "eye"} /></button></span></label>
					</>}
					{error && <p class="err" role="alert">{formatIRC(error)}</p>}
					<div class="actions">
						{r?.pending && <button type="button" onClick={() => { setError(""); setHint(""); send({ type: "account_cancel", networkId: netId }); }} disabled={busy}>{t("Start again")}</button>}
						<button type="button" onClick={close}>{t("Cancel")}</button>
						<button type="submit" class="primary" disabled={busy}>{r?.pending ? t("Confirm") : t("Register")}</button>
					</div>
				</>}
			</form>
		</div>
	);
}
