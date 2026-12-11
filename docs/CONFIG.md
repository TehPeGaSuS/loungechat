# Configuration reference

LoungeChat reads one TOML file, `config.toml` in the working directory unless
`-config` says otherwise. A missing file means all defaults. Every option
below is optional; the default is shown in brackets.

`config.example.toml` has the same options with short comments.

> **TOML pitfall:** top-level keys (`listen`, `secure_cookies`,
> `trust_proxy`) must come **before** the first `[section]`. A key written
> after a section header belongs to that section and is ignored at the top.

Changes need a restart, except for what admins change in the web interface
(users, admin rights, outgoing addresses, Global plugins).

## Top level

| Key | Default | |
|---|---|---|
| `listen` | `"127.0.0.1:9000"` | Address of the web interface. |
| `secure_cookies` | `false` | Mark the session cookie `Secure`. It already is when the request came over HTTPS (direct TLS, or `X-Forwarded-Proto: https` with `trust_proxy`); set `true` to force it. |
| `trust_proxy` | `false` | Take the client IP from the last `X-Forwarded-For` hop and the scheme from `X-Forwarded-Proto`. Only behind a reverse proxy you control: otherwise clients can fake their IP. |

## `[database]`

| Key | Default | |
|---|---|---|
| `driver` | `"sqlite"` | `sqlite` or `postgres`. |
| `dsn` | `"loungechat.db"` | SQLite: a file path. PostgreSQL: a URL such as `postgres://lounge:secret@localhost/loungechat?sslmode=disable`. |

The schema is created and migrated automatically on start.

## Who connects to the IRC network

Two things are easy to mix up: the **mode** (accounts or guests) and the
**protocol** (normal IRC or WebSocket). Certificates, IP addresses and WEBIRC
depend on the mode, because it decides *who* opens the connection:

```
/private (accounts)   browser ──► LoungeChat server ──► IRC network
/public  (guests)     browser ────────────────────────► IRC network
```

| | `/private` (accounts) | `/public` (guests) |
|---|---|---|
| Who connects to the network | LoungeChat's server | the guest's browser |
| Network addresses | normal IRC (`irc.example.org`) **or** WebSocket (`wss://irc.example.org`) | WebSocket only (`wss://…`; `ws://…` only if the page itself isn't on HTTPS) |
| Where they're set | the network form, `[default_network]`, `[[networks.allowed]]` | `[[public.networks]]` |
| Self-signed certificate | possible, for normal IRC and `wss://`: the checkbox in the network form, or `tls_insecure = true` when networks are locked | **not possible**: browsers always check the certificate |
| IP the network sees | LoungeChat's, or the user's with [`[[webirc]]`](#webirc) | the guest's own |
| `[[webirc]]` | used, for normal IRC and WebSocket | not used, not needed |
| Allowed sites on the ircd (UnrealIRCd: `set::websocket::allowed-origins`) | doesn't matter | must include the host name in the guest's address bar, e.g. `chat.example.org` |

So a `wss://` address doesn't make a network "public": a `/private` network can
use one too, and LoungeChat's server still makes the connection.

If a guest only gets "Disconnected from the network", check the certificate and
the allowed sites first.

## `[default_network]`

Pre-fills the "Connect to a network" form.

| Key | Default |
|---|---|
| `name` | `"Libera.Chat"` |
| `host` | `"irc.libera.chat"` (a `ws://` or `wss://` URL means IRC over WebSocket) |
| `port` | `6697` |
| `tls` | `true` |

## `[networks]`

Locks users to a list of networks. Off by default: users connect anywhere.

```toml
[networks]
lock = true

[[networks.allowed]]
name = "PTirc"
host = "irc.ptirc.org"     # or a ws:// / wss:// URL
port = 6697                # default 6697 with TLS, 6667 without
tls = true
# tls_insecure = true      # accept a self-signed certificate (also for wss:// hosts)
```

With `lock` on, the network form offers these networks in a dropdown; the
server, port and TLS settings are always taken from here, whatever the
browser sends. Users still set their nick, username, real name, passwords,
SASL, client certificate and perform. A network already saved that isn't on
the list (matched by name) doesn't connect and says so in its server buffer;
one that is uses the server listed here, so moving a network to another
server only needs a config change and a restart. `[default_network]` is
ignored while locked.

## `[public]` and `[private]`

LoungeChat has two modes, each at its own address on the same host:

- **`/private`**: the bouncer. Accounts, history kept on the server, push
  notifications, attached IRC clients. On by default.
- **`/public`**: a guest webchat, like KiwiIRC. No account: the guest picks a
  nick (and optionally logs in to their services account with SASL) and the
  **browser connects straight to the network over WebSocket**, so the ircd
  sees the guest's own IP; no WEBIRC block is needed. Nothing is kept on the
  server, and the session ends when the tab closes. Off by default.

`/` goes to `/private`, or to `/public` when only that is on. With both on,
the login page links to the guest chat and the guest page links back.
Uploads (`/u/…`), previews and avatars live at the same addresses in both
modes.

```toml
[private]
enabled = true             # false: guest chat only, logins refused

[public]
enabled = true
nick = "Guest?????"        # suggested nick; each ? becomes a random digit
uploads = true             # guests may send files to this server
upload_ttl = "24h"         # guest files are deleted after this
upload_max_mb = 10         # largest guest file
upload_quota_mb = 50       # per IP per upload_ttl

[[public.networks]]        # one block per network; a dropdown when several
name = "UnrealIRCd"
host = "wss://irc.unrealircd.org"   # ws:// or wss:// only, without the port
port = 443
channels = ["#unreal-support"]      # pre-filled, the guest can change them
```

The network must:

- accept WebSocket connections (UnrealIRCd: a `listen` block with
  `websocket { type text; }`);
- with `wss://`, have a certificate that is valid for that host name (Let's
  Encrypt is fine). `tls_insecure` doesn't exist here;
- allow your site (UnrealIRCd: `set::websocket::allowed-origins`).

See [Who connects to the IRC network](#who-connects-to-the-irc-network) for
why. A link like `/public?channel=%23help&nick=Bob` pre-fills the form.

Guests get the same interface (themes, layouts, replies, reactions,
previews, colours), with settings kept in their browser only. Without a
bouncer they have no search, highlights list, push, PM blocker or ignore
list. Their previews, avatar pictures and uploads go through this server
with per-IP rate limits, so their IP isn't shown to the linked sites.

## `[history]`

| Key | Default | |
|---|---|---|
| `initial_lines` | `100` | Lines per buffer sent to the browser on login and reconnect. Older lines load from the database as you scroll up. `0` loads a buffer only when it's opened. |
| `page_lines` | `200` | Lines per "load older" request. |

How long history is kept is set in [`[retention]`](#retention).

## `[uploads]`

| Key | Default | |
|---|---|---|
| `enabled` | `true` | File uploads (button, drag and drop, paste, long-paste prompt). |
| `dir` | `"uploads"` | Where files go. Also holds `avatars/`. |
| `max_size_mb` | `25` | Largest single file stored on this server. |
| `quota_mb` | `500` | Total per user on this server. `0` = unlimited. |
| `ttl` | `"30d"` | Files are deleted this long after upload. `"0"` keeps them. Accepts Go durations plus `d`: `"12h"`, `"7d"`. |
| `public_url` | `""` | Base for upload and avatar links, e.g. `"https://chat.example.org"`. Empty = taken from the request. |
| `paste_lines` | `3` | Pastes with more lines offer "send as text file". |
| `fallback` | `true` | When a user's chosen third-party host fails, store the file here instead (within `max_size_mb` and `quota_mb`) and tell the user. |

### `[[uploads.provider]]`

Third-party hosts users may choose instead of this server (Settings →
General → Uploads). Files are sent by LoungeChat, so upload passwords and
custom headers never reach browsers, and the host sees the server's IP.
Users can always go back to "This server".

Common fields:

| Key | |
|---|---|
| `id` | Required. `a-z 0-9 _ -`, up to 32 characters. |
| `label` | Shown to users (default: the id). |
| `type` | `0x0`, `litterbox`, `catbox`, `jirafeau` or `custom`. |
| `url` | Upload endpoint. Optional for `litterbox` and `catbox`. For `jirafeau`, the instance's base URL. |
| `max_size_mb` | The host's limit (default: Litterbox 1000, Catbox 200, others unlimited here). |
| `expiry` | Expiry choices offered to users; the first is the default. |

Per type:

| Type | Covers | Expiry values | Extra fields |
|---|---|---|---|
| `0x0` | single_php_filehost (self-hosted) or any host with the same API | hours, e.g. `["24", "168"]` | `secret = true` asks for long, hard-to-guess names. Delete works with the `X-Token` the host returns. |
| `litterbox` | litterbox.catbox.moe | `1h`, `12h`, `24h`, `72h` (default all four) | — |
| `catbox` | catbox.moe (permanent) | — | `allow_userhash = true` lets users add their Catbox userhash; their files then go to their account and Delete works. |
| `jirafeau` | any Jirafeau instance | `minute`, `hour`, `day`, `week`, `fortnight`, `month`, `quarter`, `year`, `none` (default: week, minute, hour, day, month, quarter, year). `time` is always sent, so instances that require it work. | `upload_password`: the instance's upload password. `allow_password = true`: users may set a download password. `allow_one_time = true`: users may ask for one-time downloads. Delete uses Jirafeau's delete code. |
| `custom` | anything with a multipart upload API | — | `file_field` (default `file`), `fields` (extra form fields), `headers` (e.g. `Authorization`), `response`: how to find the link: `text` (first line, default), `json:path.to.url` (dots, numbers index arrays), or `regex:<pattern with one group>`. |

Timeouts: 10 s to connect, 30 s for the host to start answering after the
file is sent, 10 min overall.

## `[branding]`

| Key | Default | |
|---|---|---|
| `name` | `"LoungeChat"` | Page title, login page, sidebar, installed app name. |
| `logo` | `""` | Image file shown instead of the name on the login page and in the sidebar. PNG, JPEG, GIF, WebP or SVG, max 2 MB. |
| `icon` | `""` | Square image (512 px or more): favicon, app icon, notifications. |
| `login_text` | `""` | Short text under the login form (line breaks kept). |
| `theme_color` | `"#2b3a46"` | Browser and app bar colour. |

Files are read at start; restart after changing them. SVGs are served as
images only (no scripts).

## `[retention]`

An hourly job (and one at start) cleans up:

| Key | Default | |
|---|---|---|
| `messages` | `"0"` (keep forever) | Delete chat history older than this, e.g. `"180d"`. Ignored lines follow the same rule. |
| `keep_lines` | `200` | Always keep the newest lines of every buffer, whatever their age, so quiet channels don't end up empty. `0` = no exception. |

The same job forgets third-party uploads whose expiry has passed and removes
avatar files no user uses any more. Files uploaded to this server expire with
`uploads.ttl`. Deleting is done in small batches; SQLite doesn't shrink the
file by itself, so run `sqlite3 loungechat.db VACUUM` (with LoungeChat
stopped) after a big first cleanup if you want the space back.

## `[previews]`

| Key | Default | |
|---|---|---|
| `enabled` | `true` | Link previews and the media proxy. The server fetches pages and media, so browsers never contact linked sites. Only ports 80, 443, 8080 and 8443 on public addresses. |

Avatars use their own image-only proxy, independent of this setting.

## `[upstream]`

Outgoing connections to IRC servers.

| Key | Default | |
|---|---|---|
| `user_ip` | `[]` | Pools, at most one per address family, e.g. `["2001:db8:1::/64", "192.0.2.16/28"]`. Each user connects from base + user ID. See [ADMIN.md](ADMIN.md#outgoing-addresses). |
| `freebind` | `false` | Bind pool addresses that aren't configured locally (`IP_FREEBIND`). Not needed when the prefix is routed to `lo`. |
| `strict_pools` | `false` | With pools, refuse an address family the pools don't cover instead of using the server's own address. |
| `allow_private` | `false` | Let users connect to loopback, LAN, link-local and similar addresses. Off, so users can't make the server talk to internal services. Turn on for an ircd on the same host or LAN. |

Addresses pinned by an admin always win over pools, and never fall back to
the server's own address.

## `[identd]`

| Key | Default | |
|---|---|---|
| `enabled` | `false` | RFC 1413 ident: answers with the login name (10 characters at most). |
| `listen` | `"127.0.0.1:1133"` | Use `:113` to run standalone (needs `CAP_NET_BIND_SERVICE`), or keep the default behind oidentd. |
| `ident` | `"username"` | `"id"` connects every user as `lc<user id>` (e.g. `lc7`), in identd replies and the USER line, so it works without identd too. Like IRCCloud's `uid<n>`: anyone seeing the ident can show the user's avatar from `https://<this instance>/avatar-redirect/<id>`, which redirects to their profile picture (404 if none). With `"id"` the network's Username is not sent, so log in to a bouncer (ZNC, soju) with **SASL** (account `user/network` plus the password); ZNC needs its `saslplainauth` module, loaded by default. A server password (`user/network:password`) is untested with bouncers. |

## `[listener]`

Lets IRC clients attach to LoungeChat. See [IRC-CLIENTS.md](IRC-CLIENTS.md).

| Key | Default | |
|---|---|---|
| `listen` | `""` | Plain-text address, e.g. `"127.0.0.1:6667"`. Empty = off. |
| `listen_tls` | `""` | TLS address, e.g. `":6697"`. Needs both files below. |
| `tls_cert`, `tls_key` | `""` | PEM files. Re-read when they change, so certbot renewals need no restart. |

## `[[webirc]]`

One block per IRC server that trusts LoungeChat with WEBIRC, so the server
sees each browser user's IP and hostname instead of LoungeChat's.

| Key | |
|---|---|
| `host` | The network's host as entered in the network form, or the host of its `wss://` URL. |
| `password` | The WEBIRC password from the ircd's config. |
| `gateway` | Gateway name sent to the ircd (default `loungechat`). |

The ircd needs a matching block for LoungeChat's IP, e.g. UnrealIRCd's
`webirc { mask …; password …; }` or InspIRCd's `<cgihost type="webirc">`.

## `[[plugin]]`

Plugins installed by the admin. See [PLUGINS.md](PLUGINS.md).

| Key | Default | |
|---|---|---|
| `name` | | Required, unique. |
| `command` | | argv, e.g. `["python3", "/opt/loungechat/plugins/dice.py"]`. |
| `dir` | | Working directory. |
| `scopes` | `[]` | What the plugin may do. It gets the intersection of these and what it asks for: `events raw commands send print filter_in filter_out storage http`. |
| `default_on` | `false` | On for users who never touched it. |
| `global` | `false` | On for everyone; users can't unload it (they can still limit it to some networks). Admins can also switch this in Settings → Plugins, which overrides the file. |
| `config` | `{}` | Passed to the plugin as is (API keys…). |
| `env` | `{}` | Extra environment variables; plugins otherwise get a minimal environment. |
