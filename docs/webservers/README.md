# Web servers (HTTPS)

LoungeChat itself speaks plain HTTP. To reach it over HTTPS, which browsers
require for notifications, push and installing as an app, put a web server
in front of it.

**Which one?** If the server has no web server yet, use **Caddy**: it gets
and renews the certificate by itself. If nginx or Apache already runs there
for other sites, use that one (only one program can have ports 80 and 443).

- [Caddy](caddy.md)
- [nginx](nginx.md)
- [Apache](apache.md)

## LoungeChat settings

Keep `listen = "127.0.0.1:9000"` and put a web server in front for TLS. Then
set in `config.toml`:

```toml
secure_cookies = true   # session cookie only over HTTPS
trust_proxy = true      # real client IPs (login throttling, WEBIRC, sessions list)
```

The proxy must pass WebSocket upgrades on `/ws` and allow large request
bodies on `/api/upload` and `/api/avatar` (at least `uploads.max_size_mb`).

## Links in uploads and avatars

Upload and avatar links are built from the request's host and scheme. If
they come out wrong (another host name, `http` behind a proxy that doesn't
send `X-Forwarded-Proto`), set `uploads.public_url = "https://chat.example.org"`.
