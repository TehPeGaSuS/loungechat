// SCRAM-SHA-256 login for guests, as internal/core/scram.go. Needs
// crypto.subtle, which browsers only have on HTTPS pages.
const enc = new TextEncoder();
const b64 = (b) => btoa(String.fromCharCode(...new Uint8Array(b)));
const unb64 = (s) => Uint8Array.from(atob(s), (c) => c.charCodeAt(0));

export const canScram = () => !!globalThis.crypto?.subtle;

export class Scram {
	constructor(user, pass, nonce = b64(crypto.getRandomValues(new Uint8Array(18)))) {
		this.pass = pass;
		this.nonce = nonce;
		this.first = `n=${user.replaceAll("=", "=3D").replaceAll(",", "=2C")},r=${nonce}`;
		this.step = 0;
	}
	// the answer to the server's message; throws when it isn't right
	async next(input) {
		const f = Object.fromEntries(input.split(",").map((x) => [x.split("=")[0], x.slice(x.indexOf("=") + 1)]));
		switch (++this.step) {
			case 1: return "n,," + this.first;
			case 2: {
				const iterations = Number(f.i);
				if (!f.s || !(iterations >= 1 && iterations <= 1e6) || !f.r?.startsWith(this.nonce) || f.r.length <= this.nonce.length || f.m) throw new Error("invalid SCRAM challenge");
				const s = crypto.subtle, hash = "SHA-256";
				const mac = async (key, msg) => s.sign("HMAC", await s.importKey("raw", key, { name: "HMAC", hash }, false, ["sign"]), enc.encode(msg));
				const salted = await s.deriveBits({ name: "PBKDF2", hash, salt: unb64(f.s), iterations }, await s.importKey("raw", enc.encode(this.pass), "PBKDF2", false, ["deriveBits"]), 256);
				const final = "c=biws,r=" + f.r, auth = `${this.first},${input},${final}`;
				const key = new Uint8Array(await mac(salted, "Client Key"));
				const sig = new Uint8Array(await mac(await s.digest(hash, key), auth));
				this.verify = b64(await mac(await mac(salted, "Server Key"), auth));
				return `${final},p=${b64(key.map((b, i) => b ^ sig[i]))}`;
			}
			case 3:
				if (!this.verify || f.v !== this.verify) throw Object.assign(new Error("wrong server signature"), { impostor: true });
				return "";
		}
		throw new Error("unexpected SCRAM message");
	}
}
