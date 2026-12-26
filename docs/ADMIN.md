# Administration

## Users and admins

Accounts are created by an admin; there's no public sign-up.

From the command line (the server may be running):

```sh
loungechat adduser alice            # asks for a password (or reads it from stdin)
loungechat adduser bob -admin
loungechat passwd alice
loungechat admin alice on|off       # the last admin can't be demoted
loungechat deluser alice            # asks for the name again; -yes skips that
```

Usernames are lower case, and capitals don't matter when logging in: `Bob`
and `bob` are the same account. When updating from 0.2.3 or older, existing
names are changed to lower case at the first start. If two accounts differ
only in capitals, both keep their exact names and keep working, until you
delete one of them.

Or in the web interface: **Settings → Users** (admins only). There you can
add and delete users, grant or revoke admin rights, reset passwords, set
outgoing addresses, and manage avatars: set or remove a user's picture,
and **Lock avatar** so they can't upload or remove it themselves (you
still can). For someone who keeps uploading inappropriate pictures: set a
safe one, then lock it. Avatars are always uploads stored on this server,
never links to other sites. Admin rights are checked on every action, so revoking
them takes effect immediately. Admins can't remove their own admin rights.

### Invite links

**Invite someone…** in **Settings → Users** makes a link for one person. They
open it, choose their own username and password, and are logged in, so you
never know their password. A link works once and for 1 to 30 days. **Revoke**
cancels one that wasn't used.

The link is shown only when you create it: the database has just a hash of it.
The code comes after the `#`, which browsers don't send, so it isn't in your
proxy's log either. Anyone who gets the link can use it, so send it privately.

What you write in "Who it's for", e.g. `Libera / alice`, becomes the account's
**Note**. Only admins see notes, and you can change them any time.

### Account requests

People can ask for an account on IRC, and you answer in the browser.

1. Make an account for the bot, e.g. `requestbot`. It shouldn't be an admin.
   Log in as it once, add the networks, log it in to services there, and join
   the channels where people should ask. With `max_per_user`, allow it more
   networks in **Settings → Users**.
2. Tell LoungeChat about it and reload:

   ```toml
   [requests]
   account = "requestbot"
   url = "https://chat.example.org"           # for the invite links
   staff_channel = "Libera.Chat/#my-staff"    # optional
   ```

With `channels = ["Libera.Chat/#chat"]`, `!request` only works in those channels.
In a private message the bot then says where to type it; `!check` works everywhere.

**Settings → Requests** says on which networks the bot answers, or what's missing.
Then `!request`, in one of those channels or in a private message to the bot,
does this:

- The bot takes the person's services account from the message itself (IRCv3
  `account-tag`), or looks it up with `WHOIS` on networks without that. Without one they're
  told to log in first. It then asks NickServ about the account (`/NS INFO`).
- Admins see a number on the Settings button, and the request in **Settings →
  Requests**: who, where, their account, when it was registered (if the bot could
  read that) and what they wrote after `!request`. NickServ's full answer is there
  too.
- **Approve** sends them an [invite link](#invite-links) that works for 7 days. The
  account's note says where it came from, e.g. `Libera.Chat / alice`. **Deny…** sends
  your reason. They can ask again after 30 days
  (`ask_again`), unless you tick **Don't let them ask again**. Once they've been
  told, a denied request is no longer listed, except those: you can lift them
  there.
- Before it sends an answer, the bot checks that the nick is still logged in to the
  same services account. If they're gone, they get the answer when they type
  `!check`. That also gives a new link when the first one wasn't used (the old one
  stops working then).
- With `memo = true`, someone who's gone also gets a memo from the bot, through the
  network's MemoServ (`/MS`). A denial is in the memo; for an approval it says to
  type `!check`, as memos are short and services keep them. If MemoServ says
  anything else than that it's sent, the request shows its words; when it asks to
  wait, the bot tries again a few times. The bot's nick has to be registered on the network.

The account name decides, not the nick: one request per services account and
network. Networks without services accounts can't be used. The optional staff channel gets a line for each request and each
answer. The bot's account isn't removed by `remove_inactive`. Approved requests are kept for a year, denied ones until the person can ask again, refusals for good until you lift them.

### Accounts with the same address

**Settings → Users** warns when two accounts were used from the same IPv4
address or the same IPv6 /64, in a browser or an IRC app, within the last 90
days (`address_history` under [`[private]`](CONFIG.md#public-and-private)).
Suspended accounts are compared too, so you notice someone who comes back with a
new account.

It's a hint, not proof, and nobody is blocked: families, schools and mobile
networks share addresses, and a VPN hides them. When two accounts are fine, click
**That's fine** and that pair isn't shown as a warning again.

Behind a reverse proxy this needs `trust_proxy = true`, or everyone seems to come
from the proxy. Private and local addresses are never compared.

### Suspending, removing networks, deleting

All in **Settings → Users**, for handling abuse:

- **Suspend…** disconnects the user from every network, signs them out
  (browsers and IRC apps) and refuses new logins until you **Unsuspend**
  them. Nothing is deleted, and it lasts across restarts. The optional reason
  is shown to them when they log in with the right password; other people
  can't tell that the account is suspended. The networks only see a normal
  quit. After unsuspending, the networks that were on connect again.
- **Remove**, next to a network, takes it off the user's account together with
  its history. Tick **Don't let them add it again** to block it: they can't
  add it or point another network at the same server, until you click
  **Allow again**. The block is on the server's name, so without `lock` in
  [`[networks]`](CONFIG.md#networks) they could still use another name or the
  IP address of the same network. With `lock` they can't.
- **Delete** (or `loungechat deluser`) removes the account with its networks
  and history for good. A running server notices `deluser` within a few
  seconds and disconnects the user. Plain-text logs
  (`[logs] text`) are deleted too, for a removed network and for a deleted
  account. The exceptions: old accounts whose names only differ in capitals share their files, so those stay until the last one is deleted,
  and a network's files from before it was renamed go with the account.
  Suspend instead if you still need the logs for an abuse report.

Users can also delete their own account in **Settings → Account**, with their
password, unless you set `delete_account = false` under `[private]`. That
removes the blocks on their account too, so keep it in mind when they ask for a
new one. You can't suspend yourself, and the last admin who can log in can't be
suspended or deleted.

### Passwords and sessions

Changing a password signs out the user's other sessions; an admin reset
signs out all of them. Users see and revoke their own sessions in
**Settings → Account**. Sessions idle for 180 days expire.

Failed logins are throttled per IP (IPv6 per /64): 10 failures in 10 minutes
blocks further attempts for a while. Behind a reverse proxy, set
`trust_proxy = true`, or everyone shares the proxy's address.

## Outgoing addresses

By default every IRC connection leaves from the server's own address. To
give each user their own address (so a network can ban one user without
hitting everyone), use pools and/or pins.

**Pools** (`[upstream] user_ip`): user N connects from base + N in the pool of
the matching address family.

```toml
[upstream]
user_ip = ["2001:db8:1::/64"]    # user 7 → 2001:db8:1::7
```

**Pins** override the pool, for a user or one of their networks:

```sh
loungechat setip alice 2001:db8:1::beef            # all of alice's networks
loungechat setip alice 2001:db8:1::cafe Libera     # only her network "Libera"
loungechat setip alice -                           # clear
```

The same is available in **Settings → Users**, where changes apply
immediately (the affected networks reconnect). The CLI needs a restart.
Users never see or change their addresses.

Neither pools nor pins fall back to the server's own address: with only an
IPv6 pool, users always connect over IPv6 and can't reach a network that only
has IPv4. For such networks add an IPv4 pool, pin an IPv4 address on that
network, or set `strict_pools = false`: then those connections use the
server's own IPv4 address, also on networks that have both.

**Settings → Users** shows the address each connected network really uses.

### Making the addresses usable

The kernel must accept connections from those addresses and deliver the
replies. Route the prefix locally once at boot:

```sh
ip -6 route add local 2001:db8:1::/64 dev lo
```

For example as a systemd unit:

```ini
# /etc/systemd/system/loungechat-route.service
[Unit]
Description=Local route for LoungeChat's per-user IPv6 pool
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
ExecStart=/sbin/ip route add local 2001:db8:1::/64 dev lo
RemainAfterExit=yes

[Install]
WantedBy=multi-user.target
```

The route alone is enough: `net.ipv6.ip_nonlocal_bind` and `freebind` are
then unnecessary. `freebind` only helps when the addresses reach the host by
other means. Your provider must route the prefix to the server (Hetzner,
OVH and most VPS providers route the /64); if it only answers neighbour
discovery for configured addresses, you also need proxy NDP (`ndppd`).

If you also run soju with `upstream-user-ip`, give LoungeChat a different
range: both assign base + user ID, so they'd hand out the same addresses.

Reverse DNS for the range (a wildcard or generated zone) makes the vhosts
look nicer on networks.

## identd

```toml
[identd]
enabled = true
listen = "127.0.0.1:1133"
```

It answers with the user's login name (lowercased, `a-z 0-9 - _`, 10
characters at most), and only to the server the connection goes to.
Queries from loopback are trusted as coming from a local forwarder.

Behind oidentd, in `/etc/oidentd.conf`:

```
user loungechat {
    default {
        force forward 127.0.0.1 1133
    }
}
```

Or standalone: `listen = ":113"` with `AmbientCapabilities=CAP_NET_BIND_SERVICE`
in the systemd unit.

## WEBIRC

So a network sees each browser user's real IP and hostname (accounts, and
guests on [relayed `/public` networks](CONFIG.md#public-and-private)):

```toml
[[webirc]]
host = "irc.example.org"
password = "secret"
gateway = "loungechat"
```

The ircd needs a matching block for LoungeChat's IP. The user's address is
the one their browser connected from (or `X-Forwarded-For` with
`trust_proxy`). It's saved with the network, so reconnects after a restart
send it too. WEBIRC overrides the outgoing address as far as the ircd is
concerned.

## Private addresses

By default users can't connect networks on loopback, private, link-local
or similar addresses; otherwise they could make the server talk to internal
services. For an ircd on the same host or LAN:

```toml
[upstream]
allow_private = true
```

## Uploads

Files uploaded to this server are served at `/u/<token>/<name>`, deleted
after `ttl`, and limited by `max_size_mb` and `quota_mb`. A janitor also
removes files the database doesn't know about.

Third-party hosts are defined with `[[uploads.provider]]` blocks (see
[CONFIG.md](CONFIG.md#uploadsprovider)). Users pick one, or this server, in
**Settings → Files**, with only the options the host supports.
They see the files they sent elsewhere, with Delete where the host allows
it. If a host fails, the file is stored here instead (`fallback = true`),
within this server's limits.

## Log downloads

Everyone can download their own stored history: a ZIP of one
network or of all of them, from the network's menu
or **Settings → Account → Download my logs**. Admins can't download other people's.

ZIPs are built in the background in `<uploads dir>/exports` (also with
uploads turned off), readable only by LoungeChat's OS user and never behind a
public link. An account has at most one per network plus one of everything
(a new one replaces the old), and at most two are built at a time. Each is
deleted an hour after a complete download, 24 hours after it was made, when
its owner deletes it, or at once when the account or any history it can hold
is deleted (**Delete old history**, `loungechat purge`, clearing or closing a
channel or query, removing a network). None is built with less than
256 MB of free disk space (checked on Linux).

## Deleting old history

`[retention]` in [CONFIG.md](CONFIG.md#retention) deletes old history on a
schedule. To do it once, or to see how much an age would free before you
choose one, use `purge` (the server may be running):

```sh
loungechat purge 90d                # only shows what would go
loungechat purge 90d -yes           # deletes it from the database, for good
loungechat purge 90d text -yes      # the plain-text logs instead
loungechat purge 90d both -yes      # both
```

In the web interface it's **Settings → Account → Delete old history**: users
delete their own history (including their text logs), and admins can also
pick every account.

The command covers every account. Run it from LoungeChat's own directory, as its user
and with its `-config`, like the commands above. In the database, the newest
`keep_lines` of every channel and query stay whatever their age. Text logs
are deleted a whole day at a time.

On networks that keep their own history (`CHATHISTORY`), scrolling to the top
of a channel can fetch deleted lines again if they're newer than
`retention.messages`. If you settle on the shorter age, set it there too.

## Avatars

Users upload their own picture in **Settings → Account**. LoungeChat crops
it to a square, scales it to 256 px and re-encodes it as JPEG (dropping
EXIF/GPS data). It's served at `/avatar/<random>.jpg` and published with
IRCv3 `METADATA` on every network whose server supports `draft/metadata`.

Other people's avatars come from the same metadata. Browsers load them
through LoungeChat's image-only proxy (login required, 2 MB, images only),
so avatar URLs can't be used to track your users.

For UnrealIRCd, the `third/metadata` module (or a renamed copy) provides
`draft/metadata`.

## Plugins

Plugins are installed in `config.toml` (see [PLUGINS.md](PLUGINS.md)):

```toml
[[plugin]]
name = "dice"
command = ["python3", "/opt/loungechat/plugins/dice.py"]
scopes = ["commands", "send", "print", "events", "storage", "http"]
```

Adding, removing or changing a `[[plugin]]` block takes effect on a reload
(`systemctl reload loungechat`), without dropping anyone's IRC connections.
Users' settings and stored data stay, also if a plugin is removed and added
back later.

In **Settings → Plugins** admins switch each plugin between **Global** (on
for everyone, users can't unload it) and **Per user** (each user loads it).
Users can limit any plugin, Global ones included, to some of their
networks. A plugin that crashes is restarted with backoff; its output
appears in the server log.

Plugins never see passwords, certificates or outgoing addresses, can't act
for users who haven't loaded them, and can't send `QUIT`, `PASS`, `CAP`,
`OPER` and similar commands.
