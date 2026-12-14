# Caddy

```caddy
chat.example.org {
    reverse_proxy 127.0.0.1:9000
}
```

Caddy gets the certificate, redirects HTTP to HTTPS, passes WebSockets and
sets `X-Forwarded-For`/`X-Forwarded-Proto` by itself. It has no upload size
limit by default.

Install it from your distribution or from <https://caddyserver.com/docs/install>,
put the lines above in `/etc/caddy/Caddyfile` (replace `chat.example.org`
with your name; DNS must point at the server and ports 80 and 443 must be
open), then:

```sh
systemctl reload caddy
```

Then set `secure_cookies = true` and `trust_proxy = true` in `config.toml`
(see [README.md](README.md)) and restart LoungeChat.

[← Web servers](README.md)
