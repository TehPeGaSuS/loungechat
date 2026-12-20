// Settings → Plugins: the plugins the admin installed; users opt in and
// fill in each plugin's own settings (declared by the plugin).
import { signal } from "@preact/signals";
import { useEffect, useState } from "preact/hooks";
import { send, state } from "./state.js";
import { t, tx } from "./i18n.js";
import { PasswordInput } from "./password.jsx";

export const pluginList = signal(null);

const SCOPE_LABELS = () => ({
	events: t("sees your messages"),
	raw: t("sees raw IRC lines"),
	commands: t("adds /commands"),
	send: t("can send as you"),
	print: t("can show lines in your buffers"),
	filter_in: t("can change or hide incoming messages"),
	filter_out: t("can change or block what you send"),
	storage: t("stores its own data"),
	http: t("has its own pages"),
});

// Which networks the plugin may act on. None picked = all (new ones too).
function NetworkPicker({ p }) {
	const picked = p.networks || [];
	const setNets = (networks) => send({ type: "plugin_set", plugin: p.name, enabled: p.enabled, settings: p.values || {}, networks });
	const toggle = (id) => setNets(picked.includes(id) ? picked.filter((x) => x !== id) : [...picked, id]);
	if (state.networks.length < 2 && !picked.length) return null;
	return (
		<div class="plugin-nets">
			<span class="muted">{t("Networks")}</span>
			<button class={`chip ${picked.length ? "" : "selected"}`} onClick={() => picked.length && setNets([])}
				title={t("Every network, including ones you add later")}>{t("All")}</button>
			{state.networks.map((n) => (
				<button key={n.id} class={`chip ${picked.includes(n.id) ? "selected" : ""}`} onClick={() => toggle(n.id)}
					title={picked.includes(n.id) ? t("Stop using {plugin} on {network}", { plugin: p.name, network: n.name }) : t("Use {plugin} only on the picked networks", { plugin: p.name })}>{n.name}</button>
			))}
		</div>
	);
}

function PluginCard({ p }) {
	const [vals, setVals] = useState(p.values || {});
	const [dirty, setDirty] = useState(false);
	useEffect(() => { setVals(p.values || {}); setDirty(false); }, [p]);
	const set = (k, v) => { setVals({ ...vals, [k]: v }); setDirty(true); };
	const save = (enabled = p.enabled) => send({ type: "plugin_set", plugin: p.name, enabled, settings: vals });
	return (
		<div class={`plugin-card ${p.enabled ? "on" : ""}`}>
			<div class="plugin-head">
				<div class="plugin-title">
					<strong>{p.name}</strong> {p.version && <small class="muted">{p.version}</small>}
					{!p.running && <span class="pill warn">{t("not running")}</span>}
				</div>
				<div class="segmented small" role="group" aria-label={t("Load {plugin}", { plugin: p.name })}>
					<button class={p.enabled ? "selected" : ""} onClick={() => !p.enabled && save(true)}>{t("Load")}</button>
					<button class={!p.enabled ? "selected" : ""} disabled={p.global} title={p.global ? t("Global plugins are loaded for everyone") : undefined}
						onClick={() => p.enabled && save(false)}>{t("Unload")}</button>
				</div>
				{state.admin ? (
					<div class="segmented small" role="group" aria-label={t("Scope of {plugin}", { plugin: p.name })} title={t("Global: loaded for every user, who can't unload it")}>
						<button class={p.global ? "selected" : ""} onClick={() => !p.global && send({ type: "plugin_global", plugin: p.name, enabled: true })}>{t("Global")}</button>
						<button class={!p.global ? "selected" : ""} onClick={() => p.global && send({ type: "plugin_global", plugin: p.name, enabled: false })}>{t("Per user")}</button>
					</div>
				) : <span class="pill">{p.global ? t("Global") : t("Per user")}</span>}
			</div>
			{p.description && <p class="setting-desc">{p.description}</p>}
			{p.scopes?.length > 0 && <p class="plugin-scopes">{p.scopes.map((s) => SCOPE_LABELS()[s] || s).join(" · ")}</p>}
			{p.enabled && <NetworkPicker p={p} />}
			{p.enabled && p.commands?.length > 0 && (
				<p class="plugin-cmds">{p.commands.map((c) => <code key={c.name} title={c.help}>/{c.name}{c.usage ? " " + c.usage : ""}</code>)}</p>
			)}
			{p.enabled && p.http && <p><a href={`/plugins/${p.name}/`} target="_blank" rel="noopener">{t("Open {plugin}'s page ↗", { plugin: p.name })}</a></p>}
			{p.enabled && p.settings?.length > 0 && (
				<form class="plugin-settings" onSubmit={(e) => { e.preventDefault(); save(); setDirty(false); }}>
					{p.settings.map((s) => {
						const v = vals[s.key];
						let input;
						switch (s.type) {
							case "bool":
								input = <input type="checkbox" checked={!!v} onChange={(e) => set(s.key, e.currentTarget.checked)} />;
								break;
							case "number":
								input = <input class="input" type="number" value={v ?? ""} onInput={(e) => set(s.key, Number(e.currentTarget.value))} />;
								break;
							case "select":
								input = <select class="input" value={v ?? ""} onChange={(e) => set(s.key, e.currentTarget.value)}>{(s.options || []).map((o) => <option key={o}>{o}</option>)}</select>;
								break;
							case "textarea":
								input = <textarea class="input" rows="3" value={v ?? ""} onInput={(e) => set(s.key, e.currentTarget.value)} />;
								break;
							case "password":
								input = <PasswordInput autocomplete="off" placeholder={v === "\u0000set" ? t("(saved; type to replace)") : ""} value={v === "\u0000set" ? "" : v ?? ""} onInput={(e) => set(s.key, e.currentTarget.value)} />;
								break;
							default:
								input = <input class="input" value={v ?? ""} onInput={(e) => set(s.key, e.currentTarget.value)} />;
						}
						return (
							<label class={`plugin-field ${s.type === "bool" ? "inline" : ""}`} key={s.key}>
								<span>{s.label || s.key}</span>
								{input}
								{s.help && <small class="setting-desc">{s.help}</small>}
							</label>
						);
					})}
					<button class="btn btn-small" disabled={!dirty}>{t("Save")}</button>
				</form>
			)}
		</div>
	);
}

export function Plugins() {
	useEffect(() => { send({ type: "plugin_list" }); }, []);
	const list = pluginList.value;
	if (!list) return <p class="loading">{t("Loading…")}</p>;
	return (
		<>
			<h2>{t("Plugins")}</h2>
			<p class="setting-desc">{t("Installed by the server admin. Each plugin runs as its own program and only sees what its permissions allow, and only for you once it's loaded.")} {tx("{global} plugins are loaded for everyone.", { global: <strong>{t("Global")}</strong> })}</p>
			{list.length === 0 ? <p class="hint">{t("No plugins are installed on this server.")}</p> : list.map((p) => <PluginCard key={p.name} p={p} />)}
		</>
	);
}
