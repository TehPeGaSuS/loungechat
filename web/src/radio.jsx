// The radio player in the sidebar ([radio] in the config). The browser plays
// the stream itself; what's playing comes from the server (/api/radio).
import { useEffect, useRef, useState } from "preact/hooks";
import { serverCfg } from "./upload.jsx";
import { settings } from "./settings.jsx";
import { state, activeId, send } from "./state.js";
import { expectJoin } from "./contextmenu.jsx";
import { Icon } from "./icons.jsx";
import { t } from "./i18n.js";

const POLL = 15000;
const saved = (k) => { try { return localStorage.getItem(k); } catch { return null; } };
const save = (k, v) => { try { localStorage.setItem(k, v); } catch { /* private window */ } };

export const radioOn = () => !!serverCfg.value.radio && settings.value.radio !== false;

// iPhones and iPads ignore a page's volume: only their buttons change it
const canVolume = (() => { const a = new Audio(); a.volume = 0.3; return Math.abs(a.volume - 0.3) < 0.01; })();

// joinRadio opens a station's channel: on the network where it's open
// already, else on the one being looked at.
function joinRadio(chan) {
	const has = (n) => n.buffers.some((b) => b.kind === "channel" && b.name.toLowerCase() === chan.toLowerCase());
	const here = state.networks.find((n) => n.buffers.some((b) => b.id === activeId.value));
	const net = here && has(here) ? here : state.networks.find(has) || here || state.networks[0];
	if (!net) return;
	const buf = net.buffers.find((b) => b.kind === "channel" && b.name.toLowerCase() === chan.toLowerCase());
	expectJoin(net, chan);
	if (!buf || !(buf.in ?? buf.joined)) send({ type: "input", bufferId: net.buffers.find((b) => b.kind === "server").id, text: "/join " + chan });
	if (window.innerWidth <= 768) document.body.classList.remove("menu-open");
}

// Title: a long one scrolls back and forth, like in a car radio.
function Title({ text }) {
	const box = useRef(null);
	useEffect(() => {
		const el = box.current;
		const fit = () => {
			const over = el.firstChild.offsetWidth - el.clientWidth;
			el.classList.toggle("moving", over > 2);
			el.style.setProperty("--shift", -over + "px");
			el.style.setProperty("--time", Math.max(6, over / 14) + "s");
		};
		fit();
		const ro = new ResizeObserver(fit);
		ro.observe(el);
		return () => ro.disconnect();
	}, [text]);
	return <div class="radio-title" ref={box} title={text}><span>{text}</span></div>;
}

// Volume: − slider +, with the number above it while it's pointed at or
// changing. The buttons go to the next ten, and on while held down.
function Volume({ value, muted, onChange }) {
	const now = useRef(value), timer = useRef(0), hide = useRef(0);
	now.current = value;
	const [show, setShow] = useState(false);
	const set = (v) => {
		now.current = v;
		onChange(v);
		setShow(true);
		clearTimeout(hide.current);
		hide.current = setTimeout(() => setShow(false), 1200);
	};
	const step = (d) => {
		const tens = Math.round(now.current * 100) / 10;
		set(Math.min(10, Math.max(0, d > 0 ? Math.floor(tens) + 1 : Math.ceil(tens) - 1)) / 10);
	};
	const release = () => clearTimeout(timer.current);
	useEffect(() => () => { release(); clearTimeout(hide.current); }, []);
	const button = (d, icon, label) => <button title={label} aria-label={label} onContextMenu={(e) => { e.preventDefault(); e.stopPropagation(); }}
		onPointerDown={(e) => {
			if (e.button) return;
			step(d);
			const again = () => { step(d); timer.current = setTimeout(again, 150); };
			release();
			timer.current = setTimeout(again, 450);
		}} onPointerUp={release} onPointerLeave={release} onPointerCancel={release}
		onClick={(e) => { if (e.detail === 0) step(d); /* keyboard; a pointer was handled above */ }}><Icon name={icon} size={16} /></button>;
	const pct = Math.round((muted ? 0 : value) * 100) + "%";
	return (
		<div class={`radio-vol ${show ? "show" : ""}`}>
			{button(-1, "minus", t("Volume down"))}
			<span class="radio-slide" style={{ "--at": value }}>
				<input type="range" min="0" max="1" step="0.05" value={value} aria-label={t("Volume")} aria-valuetext={pct} onInput={(e) => set(Number(e.target.value))} />
				<output class="radio-pct" aria-hidden="true">{pct}</output>
			</span>
			{button(1, "plus", t("Volume up"))}
		</div>
	);
}

export function Radio() {
	const { stations, volume: first } = serverCfg.value.radio;
	const [at, setAt] = useState(() => Math.max(0, stations.findIndex((s) => s.name === saved("lc.radioStation"))));
	const [status, setStatus] = useState("off"); // off | wait | on | failed
	const [title, setTitle] = useState("");
	const [muted, setMuted] = useState(false);
	const [volume, setVolume] = useState(() => { const v = parseFloat(saved("lc.radioVolume")); return v >= 0 && v <= 1 ? v : first; });
	const audio = useRef(null);
	audio.current ??= new Audio();
	const i = Math.min(at, stations.length - 1), st = stations[i];

	const stop = (next = "off") => {
		const a = audio.current;
		a.pause();
		a.removeAttribute("src"); // or the browser goes on downloading
		a.load();
		setStatus(next);
	};
	const play = (s) => {
		const a = audio.current;
		a.src = s.stream;
		setStatus("wait");
		a.play().catch((e) => { if (e.name !== "AbortError") stop("failed"); }); // AbortError: stopped or changed meanwhile
	};
	useEffect(() => {
		const a = audio.current;
		const src = () => a.hasAttribute("src");
		const on = { playing: () => setStatus("on"), waiting: () => src() && setStatus("wait"),
			pause: () => src() && !a.ended && stop(), // the phone's own controls, a call, unplugged headphones
			ended: () => stop("failed"), error: () => src() && stop("failed") };
		for (const k in on) a.addEventListener(k, on[k]);
		return () => { for (const k in on) a.removeEventListener(k, on[k]); a.pause(); a.removeAttribute("src"); a.load(); };
	}, []);
	useEffect(() => { audio.current.volume = volume; audio.current.muted = muted; }, [volume, muted]);

	const busy = status === "on" || status === "wait";
	useEffect(() => {
		setTitle("");
		if (!st.titles) return;
		let gone = false;
		const ask = async () => {
			if (document.hidden && !busy) return;
			let now = "";
			try {
				const r = await fetch(`/api/radio?station=${i}&name=${encodeURIComponent(st.name)}`);
				if (r.ok) now = (await r.json()).title || "";
			} catch { /* offline */ }
			if (!gone) setTitle(now);
		};
		ask();
		const timer = setInterval(ask, POLL);
		const back = () => { if (!document.hidden) ask(); };
		document.addEventListener("visibilitychange", back);
		return () => { gone = true; clearInterval(timer); document.removeEventListener("visibilitychange", back); };
	}, [i, st.name, st.titles, busy]);

	useEffect(() => { // lock screen, headphones
		if (!("mediaSession" in navigator) || !window.MediaMetadata) return;
		navigator.mediaSession.metadata = busy ? new MediaMetadata({ title: title || st.name, artist: title ? st.name : "" }) : null;
	}, [busy, title, st.name]);

	const pick = (n) => {
		save("lc.radioStation", stations[n].name);
		setAt(n);
		if (busy) play(stations[n]); else setStatus("off");
	};
	const info = status === "failed" ? t("Playback failed") : title;
	return (
		<section class={`radio ${status}`} aria-label={t("Radio")}>
			<div class="radio-row">
				<button class="radio-play" title={busy ? t("Stop") : t("Play")} aria-label={busy ? t("Stop") : t("Play")} onClick={() => (busy ? stop() : play(st))}><Icon name={busy ? "stop" : "play"} size={18} /></button>
				<div class="radio-info">
					{stations.length > 1
						? <select class="radio-name" value={i} aria-label={t("Station")} onChange={(e) => pick(Number(e.target.value))}>{stations.map((s, n) => <option key={n} value={n}>{s.name}</option>)}</select>
						: <div class="radio-name">{st.name}</div>}
					{info && <Title text={info} />}
				</div>
			</div>
			<div class="radio-row">
				<button class="radio-mute" title={muted ? t("Unmute radio") : t("Mute radio")} aria-label={muted ? t("Unmute radio") : t("Mute radio")} onClick={() => setMuted(!muted)}><Icon name={muted ? "mute" : "volume"} size={18} /></button>
				{canVolume && <Volume value={volume} muted={muted} onChange={(v) => { setVolume(v); setMuted(false); save("lc.radioVolume", String(v)); }} />}
			</div>
			{st.channels?.length > 0 && <div class="radio-chans">{st.channels.map((c) => <button key={c} class="radio-chan" onClick={() => joinRadio(c)}>{c}</button>)}</div>}
		</section>
	);
}
