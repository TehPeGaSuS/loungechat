# Configuration reference

LoungeChat reads one TOML file, `config.toml` in the working directory unless
`-config` says otherwise. A missing file means all defaults. Every option
below is optional; the default is shown in brackets.

`config.example.toml` has the same options with short comments.

Relative paths (`tls_cert`, `[database]`, `[uploads]`, `[logs]`…) start from
the folder LoungeChat is run in, not the one `config.toml` is in. Full paths
(`/etc/…`) work however it's started.

> **TOML pitfall:** top-level keys (`listen`, `secure_cookies`,
> `trust_proxy`) must come **before** the first `[section]`. A key written
> after a section header belongs to that section and is ignored at the top.

## Reload or restart?

Most changes only need a reload: `systemctl reload loungechat` (or
`kill -HUP <pid>`). It re-reads the file without dropping any IRC
connections. Then refresh pages that are already open.

| Setting | Takes effect with a |
|---|---|
| `listen`, `secure_cookies`, `trust_proxy` | **restart** |
| `[database]` | **restart** |
| `[identd]` | **restart** |
| `[uploads]` | reload; **restart** for `enabled` and `dir` |
| `[branding]` | reload; a changed logo or icon file is picked up by itself |
| `[public]`, `[private]`, `[requests]` | reload |
| `[default_network]`, `[networks]` | reload; a changed server is used the next time a network connects |
| `[upstream]`, `[[webirc]]` | reload, for networks that connect from then on |
| `[listener]` | reload; connected IRC apps stay connected |
| `[history]`, `[retention]`, `[logs]` | reload |
| `[previews]`, `[slap]`, `[radio]` | reload |
| `[[plugin]]` | reload; added plugins start, removed ones stop, changed ones restart, the others keep running |

The log says what happened: `reload: applied listener, public`, or
`reload: restart needed for listen`. A file with errors is refused and the
running config kept. An option in the wrong section or with a typo is
ignored, at a reload and at a restart: `unknown key "…" ignored`.

What admins change in the web interface (users, admin rights, outgoing
addresses, Global plugins) never needs either.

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

The database holds the users' messages and network passwords in readable form
(LoungeChat has to send the passwords to the networks). On Linux, macOS and BSD
the SQLite files are readable only by the user LoungeChat runs as; older files
are changed at the next start. Run other programs that read the file, like a
backup, as that user or as root.

## `[branding]`

| Key | Default | |
|---|---|---|
| `name` | `"LoungeChat"` | Page title, login page, sidebar, installed app name. |
| `name_accent` | `""` | Part of `name` to show in the theme's accent colour in the logo, like "Chat" in LoungeChat's. It must be in `name`, with the same capitals. |
| `logo` | `""` | Image file shown before `name` on the login page and in the sidebar. If the picture already has the name in it, leave `name` out. PNG, JPEG, GIF, WebP or SVG, max 2 MB. |
| `icon` | `""` | Square image (512 px or more): favicon, app icon, notifications, and the icon before `name` in the header (LoungeChat's when unset). Use a PNG: iPhones and notifications can't show an SVG and get LoungeChat's icon instead. On iPhones, an app that's already installed keeps its icon until it's removed and added again. |
| `status_icon` | `""` | Small symbol of notifications in Android's status bar (LoungeChat's when unset). A square PNG, 96 px, with a transparent background: Android uses only the shape and paints it in one colour. |
| `login_text` | `""` | Short text under the login form, up to 1000 bytes. Links: see below. |
| `theme_color` | `"#2b3a46"` | Browser and app bar colour. |
| `default_theme` | `"auto"` | Theme for people who haven't picked one: `auto` (light or dark, like their system), `lounge`, `lounge-dark`, `light`, `dark`, `teal`, `cloud`, or `cloud-` and `dawn`, `ash`, `dusk`, `emerald`, `orchid`, `rust`, `sand` or `tropic`. Browsers that used LoungeChat 0.2.3 or older keep the theme they had. |
| `default_layout` | `"extended"` | Message layout for people who haven't picked one: `extended` (avatar and nick above the messages) or `compact` (one line each). Everyone who used LoungeChat before 0.2.5 keeps the layout they had. |
| `quit_message` | `""` | What others on IRC see when a user leaves a network: `/quit`, removing it, or this server restarting. Empty = `name` (`name` and "shutting down" on a restart). Users can set their own in Settings → General. |
| `part_message` | `""` | The same for leaving a channel. Empty = no reason. |
| `welcome_message` | `""` | First line [IRC apps](IRC-CLIENTS.md) get when they connect, on one line of up to 300 bytes. `{name}`, `{network}` (empty before a network is chosen) and `{nick}` are filled in. Empty = `Welcome to {name} ({network}), {nick}`. |

`login_text` can have links, which open in a new tab: `[text](https://…)`, or
just the address. Only `http://` and `https://` work, and HTML is shown as
plain text. For several lines, use three quotes:

```toml
login_text = """
Ask an admin for an account.
Click [here](https://example.com) for more details.
"""
```

Changed files are picked up without a reload; browsers may show the old
image until the page is refreshed. SVGs are served as
images only (no scripts).

## Who connects to the IRC network

Two things are easy to mix up: the **mode** (accounts or guests) and the
**protocol** (normal IRC or WebSocket). What matters for certificates, IP
addresses and WEBIRC is *who* opens the connection to the network:

```
/private (accounts)            browser ──► LoungeChat ──► network
/public, host = "irc.…"        browser ──► LoungeChat ──► network   (relayed)
/public, host = "wss://irc.…"  browser ─────────────────► network   (direct)
```

| | `/private` | `/public`, relayed | `/public`, direct |
|---|---|---|---|
| Who connects to the network | LoungeChat | LoungeChat | the guest's browser |
| `host` | `irc.example.org` or `wss://irc.example.org` | `irc.example.org` | `wss://irc.example.org` (`ws://` only works if LoungeChat itself isn't on HTTPS) |
| Where it's set | the network form, `[default_network]`, `[[networks.allowed]]` | `[[public.networks]]` | `[[public.networks]]` |
| The network needs | nothing special | a WEBIRC block for LoungeChat's IP | a WebSocket port that allows your site |
| IP the network sees | LoungeChat's, or the user's with [`[[webirc]]`](#webirc) | the guest's, through [`[[webirc]]`](#webirc) (LoungeChat's with `shared_ip`) | the guest's |
| Self-signed certificate | the checkbox in the network form, or `tls_insecure = true` when networks are locked | `tls_insecure = true` | not possible: browsers always check the certificate |
| Allowed sites (UnrealIRCd: `set::websocket::allowed-origins`) | doesn't matter | doesn't matter | must include the host name in the guest's address bar, e.g. `chat.example.org` |

**Which one for `/public`?** Use the relay when the network gives you a WEBIRC
block; that works with any IRC network. Use a `wss://` host when the network
offers WebSocket and you'd rather not be in the middle.

When a direct connection fails, the guest's browser doesn't say why, so
LoungeChat checks the network itself and tells the guest: an invalid
certificate (with a link to accept it), a site that isn't allowed, or no
answer.

## `[public]` and `[private]`

LoungeChat has two modes, each at its own address on the same host:

- **`/private`**: the bouncer. Accounts, history kept on the server, push
  notifications, attached IRC clients. On by default.
- **`/public`**: a guest webchat, like KiwiIRC. No account: the guest picks a
  nick (and optionally logs in to their services account with SASL) and
  chats on one of the networks you list. Nothing is kept on the server, and
  the session ends when the tab closes. Off by default.

`/` goes to `/private`, or to `/public` when only that is on. With both on,
the login page links to the guest chat and the guest page links back.
Uploads (`/u/…`), previews and avatars live at the same addresses in both
modes.

```toml
[private]
enabled = true             # false: guest chat only: logins, sessions and the
                           # IRC listener refused, no account networks run
delete_account = true      # users can delete their own account, with their
                           # password; false: only admins can
remove_never_used = "7d"   # delete accounts that never logged in (default "0", off)
remove_inactive = "90d"    # delete accounts not used for this long (default "0", off)
address_history = "90d"    # remember the addresses accounts are used from this
                           # long, to warn admins about shared ones ("0" = off)

[public]
enabled = true
nick = "Guest?????"        # suggested nick; each ? becomes a random digit
uploads = false            # guests may send files to this server (see below)
pastes = true              # with uploads off: long pastes as a link, only text
paste_max_kb = 256         # largest paste: about 3,000 lines of 80 characters
upload_ttl = "24h"         # guest files and pastes are deleted after this
upload_max_mb = 10         # largest guest file
upload_quota_mb = 50       # per IP (IPv6: per /64) per upload_ttl
relay_max_per_ip = 3       # relayed connections one IP may have open
ident = "hash"             # a code made from each guest's IP, or a fixed word
                           # for all, e.g. "guest" (see Idents below)

# One block per network; a dropdown when there are several.

# Relayed: a plain host name. LoungeChat connects, over normal IRC.
[[public.networks]]
name = "Example"
host = "irc.example.org"            # without the port
port = 6697                         # default 6697 with TLS, 6667 without
tls = true                          # the default
# tls_insecure = true               # accept a self-signed certificate
channels = ["#help"]                # pre-filled, the guest can change them

[[webirc]]                          # so the network sees each guest's own IP
host = "irc.example.org"            # the same host
password = "secret"

# Direct: a ws:// or wss:// URL. The guest's browser connects.
[[public.networks]]
name = "UnrealIRCd"
host = "wss://irc.unrealircd.org"   # without the port
port = 443
channels = ["#unreal-support"]
```

**Guest files:** with `uploads = true`, anyone on the internet can put files on
your server, within the limits above, not only people in the chat: there's no
login, and guests often chat without this server knowing. With only `pastes`,
it takes nothing but text, stored and shown as a plain `.txt`. `[uploads]` has to
be on for both, and accounts aren't affected by these options.

**Relayed networks** need a `[[webirc]]` block with the same `host`, and the
matching block on the ircd (see [`[[webirc]]`](#webirc)). Without it LoungeChat
refuses to start, unless you set `shared_ip = true` on the network (see below).
Behind a reverse proxy, `trust_proxy = true` is required too, or LoungeChat
only knows the proxy's IP and refuses the guests. Guests can only reach the
networks you list, can't choose their ident, and the server may connect
to a private address you list here whatever `[upstream] allow_private` says.
`[upstream] user_ip` pools are per account and don't apply to guests.

**`shared_ip = true`** (default `false`) is for a network that won't give you a
WEBIRC block. It works, at a price: every guest has the server's IP, so

- a network-wide ban on that IP (G-line, Z-line, a blocklist) hits all guests;
- the network's limit of connections per IP counts them together, so its admin
  has to raise it for your server.

Ops can still ban one guest by ident, see below. A `[[webirc]]` block is always
better when you can get one.

If a relayed network with `tls = false` asks for TLS (IRCv3 STS), the log says so
once, with the port to use. Nothing is switched by itself.

**Unused accounts:** `remove_never_used` and `remove_inactive` delete an
account with its networks, history, uploads records and text logs, as Settings
→ Users → Delete does. There's no warning first, so tell your users. "Used"
means LoungeChat was open in a browser, or an IRC app was connected to it; that
LoungeChat stays connected to IRC for them doesn't count. Checked at start and
every hour, and each removal is in the server's log.

- Admins, suspended accounts and the account in `[requests]` are never removed.
- Accounts that existed before you updated to 0.2.4 start counting at the first
  start with it, and count as inactive, not as never logged in.
- Time when the server was off for more than a day doesn't count.
- Lifting a suspension, taking away admin or setting a new password starts the
  count again.

Settings → Users shows when each account was last used, also with both off.

**`[requests]`** lets people ask for an account on IRC with `!request` (and `!check` for the answer); how it
works is in [ADMIN.md](ADMIN.md#account-requests):

| Key | Default | |
|---|---|---|
| `account` | `""` | The LoungeChat account that answers on IRC. Empty = off. |
| `url` | | This server's address, e.g. `"https://chat.example.org"`. Required with `account`. |
| `staff_channel` | `""` | Optional: the network's name and a channel, e.g. `"Libera.Chat/#my-staff"`, where the bot announces requests and answers. The bot has to be in it. For several, a list like in `channels`; each gets every announcement. |
| `channels` | `[]` | The only channels where `!request` works, e.g. `["Libera.Chat/#chat", "PTirc/#chat"]`. Without it: every channel the bot is in, and private messages. `!check` works everywhere. |
| `memo` | `false` | Send a memo with MemoServ to people who aren't there when an admin answers. The bot's nick has to be registered. |
| `ask_again` | `"30d"` | How long after a denial someone can ask again; `"0"` = right away. The denial is deleted then. |

**Accounts with the same address:** [Settings → Users](ADMIN.md#accounts-with-the-same-address)
warns admins about them. `address_history` is how long an address counts after
it was last used. With `"0"` nothing is recorded, and what was recorded is
deleted within the hour. If you tell your users what you store, mention this.

**Direct networks** must accept WebSocket connections (UnrealIRCd: a `listen`
block with `websocket { type text; }`), allow your site
(`set::websocket::allowed-origins`) and, with `wss://`, have a certificate that
is valid for the host name (Let's Encrypt is fine). `tls`, `tls_insecure` and
`shared_ip` are ignored here.

**Idents:** by default (`ident = "hash"`) every guest's ident is `g` and 8 characters made from their IP, like
`g3k7x2ab9`, the same each time they connect, so ops can recognise or ban one
guest: `/mode #chan +b *!*g3k7x2ab9@*`. For IPv6 it covers their whole `/64`.
It doesn't reveal the IP (it's hashed with a secret kept in the database).
It differs per network (the network's host is hashed in too), so a guest can't
be followed from one network to another, where cloaks hide their host.
People behind one IPv4 address, like a school, share an ident. Relayed guests
can't change it. On direct networks the guest's browser sends it, so someone
determined could fake it: ban by host there.

To keep anything made from the IP out of the ident, set `ident` in `[public]`
to a word, e.g. `ident = "guest"` (up to 10 letters, digits, `-` and `_`; not
`lc7` or `uid7`, which look like a user's). Every guest then has that ident:

- ops can no longer tell guests apart by it, and banning it
  (`*!guest@*`) bans all guests, so they have to ban by host;
- the network still sees each guest's IP as before, through WEBIRC or because
  the browser connects directly. This setting only changes the ident;
- networks with `shared_ip = true` and no `[[webirc]]` block keep the code,
  and the log says so: all guests have the server's IP there, so it's the only
  way to ban just one;
- bans already set on a guest's code stop matching.

It's applied by a reload, to guests who connect from then on.

[Who connects to the IRC network](#who-connects-to-the-irc-network) compares
the two. A link like `/public?channel=%23help&nick=Bob` pre-fills the form.

Guests get the same interface (themes, layouts, replies, reactions,
previews, colours), with settings kept in their browser only. Without a
bouncer they have no push, PM blocker or ignore list, and their search and
highlights list only cover the time the page is open. They can be on several
of the `[[public.networks]]` at once; each one reached through this server
counts towards `relay_max_per_ip`. Their previews, avatar pictures and uploads go through this server
with per-IP rate limits, so their IP isn't shown to the linked sites.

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
server only needs a config change and a reload; users move the next time
they connect to it. `[default_network]` is
ignored while locked.

**How many networks** each user may have, like ZNC's `MaxNetworks`:

```toml
[networks]
max_per_user = 1   # default 0 = no limit
```

Admins can set another number per user in *Settings → Users* ("Networks
allowed"; empty = this default, `0` = no limit). At the limit, users can't
add networks but can delete one to add another. Lowering a limit never
removes networks a user already has. Works with or without `lock`, and a
reload applies it.

## `[upstream]`

Outgoing connections to IRC servers.

| Key | Default | |
|---|---|---|
| `user_ip` | `[]` | Pools, at most one per address family, e.g. `["2001:db8:1::/64", "192.0.2.16/28"]`. Each user connects from base + user ID. See [ADMIN.md](ADMIN.md#outgoing-addresses). |
| `freebind` | `false` | Bind pool addresses that aren't configured locally (`IP_FREEBIND`). Not needed when the prefix is routed to `lo`. |
| `strict_pools` | `true` | With pools, users only connect from their pool address: with just an IPv6 pool, never over IPv4. `false` uses the server's own address for a family the pools don't cover, e.g. for networks without IPv6. Servers on the same host (loopback) always work. |
| `ping_interval` | `"90s"` | After this long without a line from the server, LoungeChat sends `PING`; no reply within as long again means the connection is dead and it reconnects. Shorter finds dead links sooner; at least `15s`. Applies on reload. |
| `allow_private` | `false` | Let users connect to loopback, LAN, link-local and similar addresses. Off, so users can't make the server talk to internal services. Turn on for an ircd on the same host or LAN. |

Addresses pinned by an admin always win over pools, and never fall back to
the server's own address.

## `[identd]`

| Key | Default | |
|---|---|---|
| `enabled` | `false` | RFC 1413 ident: answers with the login name (10 characters at most). |
| `listen` | `"127.0.0.1:1133"` | Use `:113` to run standalone (needs `CAP_NET_BIND_SERVICE`), or keep the default behind oidentd. |
| `ident` | `"username"` | `"id"` connects every user as `lc<user id>` (e.g. `lc7`), in identd replies and the USER line, so it works without identd too. Like IRCCloud's `uid<n>`: anyone seeing the ident can show the user's avatar from `https://<this instance>/avatar-redirect/<id>`, which redirects to their profile picture (404 if none). LoungeChat itself shows it only when the nick on that server is that user of this instance right now, so someone else using the ident (or another instance's `lc1`) can't take a user's picture; `/avatar-redirect/<id>?network=<public network name>&nick=<nick>` does the same check for guests. With `"id"` the network's Username is not sent, so log in to a bouncer (ZNC, soju) with **SASL** (account `user/network` plus the password); ZNC needs its `saslplainauth` module, loaded by default. A server password (`user/network:password`) is untested with bouncers. |

## `[[webirc]]`

One block per IRC server that trusts LoungeChat with WEBIRC, so the server
sees each browser user's IP and hostname instead of LoungeChat's. Used for
accounts (`/private`) and for relayed guests (`/public`).

| Key | |
|---|---|
| `host` | The network's host, exactly as in the network form or `[[public.networks]]`; for a `wss://` address, only the host part. |
| `password` | The WEBIRC password from the ircd's config. |
| `gateway` | Gateway name sent to the ircd (default `loungechat`). |

The ircd needs a matching block for LoungeChat's IP, e.g. UnrealIRCd's
`webirc { mask …; password …; }` or InspIRCd's `<cgihost type="webirc">`.

## `[listener]`

Lets IRC clients attach to LoungeChat. See [IRC-CLIENTS.md](IRC-CLIENTS.md).

| Key | Default | |
|---|---|---|
| `listen` | `""` | Plain-text address, e.g. `"127.0.0.1:6667"`. Empty = off. |
| `listen_tls` | `""` | TLS address, e.g. `":6697"`. Needs both files below. |
| `tls_cert`, `tls_key` | `""` | PEM files. Re-read when they change, so certbot renewals need no restart. |
| `sts` | not set | Asks IRC clients to only use TLS (IRCv3 STS), for this long after each connection, e.g. `"30d"`. Needs `listen_tls` with a certificate clients accept: they then refuse to connect without it. To stop, set `"0s"` until everyone has connected once, then remove it. |
| `sts_port` | port of `listen_tls` | The TLS port clients reach, when it's forwarded from another one. |

## `[history]`

| Key | Default | |
|---|---|---|
| `initial_lines` | `100` | Lines per buffer sent to the browser on login and reconnect. Older lines load from the database as you scroll up. `0` loads a buffer only when it's opened. |
| `page_lines` | `200` | Lines per "load older" request. |

How long history is kept is set in [`[retention]`](#retention).

## `[retention]`

A job at start, and then every `interval`, deletes old messages:

| Key | Default | |
|---|---|---|
| `messages` | `"0"` (keep forever) | Delete chat history older than this, e.g. `"180d"`. Ignored lines follow the same rule. |
| `keep_lines` | `200` | Always keep the newest lines of every buffer, whatever their age, so quiet channels don't end up empty. `0` = no exception. |
| `interval` | `"12h"` | How often old messages are deleted, e.g. `"1h"`. Messages can stay up to this long past `messages`. Applied by a reload. |

Every hour, LoungeChat also forgets third-party uploads whose expiry has passed and removes
avatar files no user uses any more. Files uploaded to this server expire with
`uploads.ttl`. Deleting is done in small batches; SQLite doesn't shrink the
file by itself, so run `sqlite3 loungechat.db VACUUM` (with LoungeChat
stopped) after a big first cleanup if you want the space back. To clean up
once, or preview an age first, use [`loungechat purge`](ADMIN.md#deleting-old-history).

## `[logs]`

Plain-text copies of every account's chat on the server's disk, like
TheLounge's `text` message storage. Off by default.

| Key | Default | |
|---|---|---|
| `text` | `false` | Also write channels, queries and server buffers to text files. |
| `dir` | `"logs"` | Where (relative to LoungeChat's working directory). |

Files are `<dir>/<account>/<network>/<channel or nick>/YYYY-MM-DD.log`, one
per day in the server's time zone; names are lower case, and server buffers
go in `-server`. Lines look like `22:57:25 <@nick> text` (the date is the
file's name; `@`, `+`… is the nick's channel prefix, as IRCCloud copies lines),
`* nick action`, `-nick- notice` and `*** nick [account] (real name) (user@host) joined`, with
IRC formatting removed. What ignored people say is written like the rest
(their private messages under their nick). Guests (`/public`) are never
logged. Lines fetched later through `CHATHISTORY` (missed while
disconnected) go into the file of their own day, after what's already there.

The logs are write-only: scrollback and search still come from the database,
and `[retention]` doesn't touch them. They're readable only by LoungeChat's
OS user (`0700` directories, `0600` files). To delete old ones, use
[`loungechat purge`](ADMIN.md#deleting-old-history).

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
Files). Files are sent by LoungeChat, so upload passwords and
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

## `[previews]`

| Key | Default | |
|---|---|---|
| `enabled` | `true` | Link previews and the media proxy. The server fetches pages and media, so browsers never contact linked sites. Only ports 80, 443, 8080 and 8443 on public addresses. |

Avatars use their own image-only proxy, independent of this setting.

## `[slap]`

| Key | Default | |
|---|---|---|
| `enabled` | `true` | The `/slap <nick>` command, for accounts and guests. |
| `file` | `""` | TOML file with your own phrases; empty = the built-in ones. Re-read when it changes. With a mistake in it, the log says what's wrong and the previous phrases stay. |

Start from [`examples/slaps.toml`](../examples/slaps.toml), the built-in list
(`slaps.example.toml` in release archives):

```toml
slaps = [
  "slaps {nick} around a bit with {fish}",
  "chases {nick} around {channel} waving {object}",
]

[words]                    # each list gives a {name} to use in phrases
fish = ["a large trout", "a wet mackerel"]
object = ["a rubber chicken", "a keyboard"]
```

Also available: `{me}` (your nick), `{network}` and `{randnick}` (someone else
in the channel). Phrases that can't be filled in are skipped, like `{channel}`
in a private conversation. The phrases are sent as written, so write them in
your community's language.

## `[radio]`

A radio player at the top of the channel list, for accounts and guests. People
can hide it in Settings → Appearance.

| Key | Default | |
|---|---|---|
| `enabled` | `false` | Show the player. `false` keeps the stations in the file for later. |
| `volume` | `0.5` | Volume from `0` to `1`, until people pick their own. |

One `[[radio.station]]` block per station; with more than one, people pick
from a list:

| Key | Default | |
|---|---|---|
| `name` | required | Shown in the player. |
| `stream` | required | The sound. Browsers play it themselves: none of it goes through LoungeChat, and the radio sees the listeners' addresses. Use `https://`; browsers may block anything else on an HTTPS page. |
| `now_playing` | `""` | Where to find the song. Empty = only the name is shown. |
| `channels` | `[]` | Channels shown as links, e.g. `["#radio"]`. They open on the network where you already have that channel, otherwise on the one you're looking at. |

LoungeChat asks `now_playing` itself, at most every 15 seconds for everyone
together and only while someone has the page open, so the radio needs no CORS
setup. It may be `http://` and on a private address. It works out from the answer what it is:

| Radio | `now_playing` |
|---|---|
| AzuraCast | `https://<host>/api/nowplaying/<station>` |
| Icecast | `https://<host>/status-json.xsl`. With several streams, the one whose mount is at the end of `stream`. |
| Shoutcast 2 | `http://<host>:8000/stats?sid=1&json=1` |
| Shoutcast 1 | `http://<host>:8000/7.html` |
| Others | JSON with `title` (and `artist`), or one line of plain text |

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
