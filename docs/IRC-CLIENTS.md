# Attaching IRC clients

LoungeChat can act as a bouncer: IRC clients connect to it instead of to the
networks, and share your connections, history and settings with the web
interface. Lines you send from one client show up in the others.

The admin enables it in `config.toml`:

```toml
[listener]
listen = "127.0.0.1:6667"     # plain text: keep it local or on a VPN
listen_tls = ":6697"
tls_cert = "/etc/letsencrypt/live/chat.example.org/fullchain.pem"
tls_key  = "/etc/letsencrypt/live/chat.example.org/privkey.pem"
```

The certificate files are re-read when they change, so renewals need no
restart. The user running LoungeChat needs read access to them: either
group permissions on `/etc/letsencrypt/archive`, or a certbot deploy hook
that copies them. [examples/certbot-loungechat.sh](../examples/certbot-loungechat.sh)
is such a hook. Set the domain, user, group and folder at the top, put it in
`/etc/letsencrypt/scripts/`, and pass it to certbot once with
`--deploy-hook`. Certbot remembers it for every renewal. Then point
`tls_cert`/`tls_key` at the copies, e.g.
`/home/chat/loungechat/certs/fullchain.pem` and `privkey.pem`.

## IRCv3 capabilities

LoungeChat offers its own capabilities to every client (`server-time`,
`message-tags`, `echo-message`, `batch`, `cap-notify`, `sasl`,
`soju.im/bouncer-networks`, `soju.im/bouncer-networks-notify`,
`draft/chathistory`, `draft/read-marker`,
`draft/extended-isupport`, `draft/pre-away`, `causal.agency/passive`), and
relays the network's own: `away-notify`, `account-notify`, `account-tag`,
`extended-join`, `chghost`, `invite-notify`, `setname`, `multi-prefix`,
`userhost-in-names`, `standard-replies`, `extended-monitor` and
`draft/account-registration` (once connected) are offered
only when the network has them. Clients usually ask before saying which
network they want, so they're offered all of them first; once bound,
clients with `cap-notify` get `CAP DEL` for the ones the network lacks, and
`CAP NEW`/`CAP DEL` when the network's set changes after a reconnect.
Message tags, including client-only ones like typing, replies and
reactions, pass through in both directions.

## Logging in

Use your LoungeChat username and password:

| Method | Username / password |
|---|---|
| SASL PLAIN (preferred) | `user/network@device` / your password |
| Server password (PASS) | `user/network@device:password` |

- `/network` picks one of your networks by name (as shown in the sidebar).
  Leave it out with clients that support `soju.im/bouncer-networks` to get
  all your networks over one login.
- `@device` is optional and tells devices apart (for backlog of clients
  without chathistory, e.g. `@laptop`, `@phone`).

Without `/network` and without bouncer-networks support, you get your first
network.

What a client gets when it attaches:

- your current nick, channels, topics and user lists (no new connection to
  the network is made);
- **`draft/chathistory`** served from LoungeChat's database, and
  **`draft/read-marker`** shared with the web interface: reading a channel in
  one place marks it read everywhere;
- clients without chathistory get each buffer's unread lines (up to 100) when
  they attach;
- your ignore list and PM blocker apply here too;
- replies to your client's own queries (`/who`, `/whois`, `/names`, `/list`,
  `/mode #chan`, `/motd`…) go to that client only, not to the web interface
  or your other clients.

Networks can be added, connected and removed with `*bouncer`, below. All
their settings are in the web interface.

## Commands from an IRC client: `*bouncer`

LoungeChat answers messages to `*bouncer` itself. They never reach the
network, your other clients or the history. (No one can have that nick, as
nicks can't start with `*`.)

```
/msg *bouncer ignore add bob
/msg *bouncer ignore add *!*@bad.example.org 7d #chan
/msg *bouncer ignore list
/msg *bouncer ignore del 2
/msg *bouncer help
```

| Command | |
|---|---|
| `help` | Lists these commands. |
| `history <#channel\|nick> [lines]` | Sends you its last messages again (50, at most 500), for clients without chathistory, like WeeChat. |
| `clients` | The browsers and IRC clients connected to your account, and from where. |
| `channels [network]` | Your channels, also those you left or couldn't join. |
| `ignore add [network] <nick\|mask> [duration] [#chan…]` | Without a channel, the whole network is covered. Durations: `30m`, `2h`, `1d`, `1w`; without one it stays until you remove it. |
| `ignore list [network]` | On a connection that isn't for one network, lists them all. |
| `ignore del [network] <nick\|mask\|number>` | The number is the one in the list. |
| `network list` | Your networks, whether they're connected and your nick there. |
| `network connect [network]` | Connects it, now and after a restart. |
| `network disconnect [network]` | It stays off, also after a restart, until you connect it again. Your client stays attached. |
| `network add <name> <host>[/port] [nick] [-notls]` | Connects right away, with TLS on port 6697 unless you say otherwise (6667 with `-notls`). Where the admin only allows some networks, the name is enough. |
| `network del <network>` | Deletes the network **and its history**, for good. It answers with a code: repeat the command with it within 5 minutes. |
| `network set [network] host\|port\|tls\|name <value>` | `host` can be `host/port`; `tls` is `on` or `off`, and changes port 6697 to 6667 or back. A new server reconnects. |
| `identity show [network]` | Your nick, username, real name, and what's set to log in. Never the passwords. |
| `identity set [network] nick\|username\|realname <value>` | Changes one of them on that network. A real name can have spaces. |
| `identity sasl [network] <account> <password>` | Or `off`. LoungeChat uses SCRAM-SHA-256 where the network has it, else PLAIN. |
| `identity nickserv [network] <password>` | Or `off`. For networks without SASL, or when it fails. |
| `identity cert [network] new\|off` | Makes a client certificate and shows its fingerprints, to add to your NickServ account (`/ns cert add <fingerprint>`). |

`[network]` can be left out when the connection is for a single one. Write
spaces in its name as `_`. The ignore list and the networks are the same as
in the web interface, and so are the admin's rules (allowed networks, how
many you may have).

A changed username, real name, SASL account or certificate reconnects the
network; a new password alone is used the next time it connects.

**Passwords:** LoungeChat doesn't log them, and hides them in the copy it
sends back to clients with `echo-message`. Your client may still show and log
what you type. They're refused on a connection without TLS, unless it comes
from the same computer. A certificate needs no password at all.

## Apps that don't count as you being here

With auto-away on, any attached app keeps you from being marked away. One
that's always connected, like a logger or a notifier, can request
`causal.agency/passive` (from [pounce](https://git.causal.agency/pounce/about/)):
it gets everything as usual but doesn't count. Apps that send `AWAY *`
(`draft/pre-away`) don't count until they send `AWAY` again.

## WeeChat

With the [soju.py](https://github.com/weechat/scripts) script, WeeChat
creates one server per LoungeChat network automatically:

```
/script install soju.py
/server add lounge chat.example.org/6697 -tls
/set irc.server.lounge.sasl_mechanism plain
/set irc.server.lounge.sasl_username "alice@laptop"
/set irc.server.lounge.sasl_password "${sec.data.lounge}"
/secure set lounge <your password>
/connect lounge
```

soju.py then adds one WeeChat server per LoungeChat network, named after it
(e.g. `Libera`), each bound to that network.

Without soju.py, add one server per network with
`sasl_username "alice/Libera@laptop"`.

WeeChat doesn't support `draft/chathistory` or `draft/read-marker`
(as of 5.0-dev), so it gets each buffer's unread lines (up to 100) when it
attaches, and reading in WeeChat doesn't mark lines read in the web
interface. Don't add these two to `irc.server.*.capabilities` by hand:
WeeChat would enable them without using them, and then gets no missed lines
at all (and errors about `MARKREAD`).

## Goguma

Add a server: host `chat.example.org`, port `6697`, TLS on, username
`alice@phone`, password your LoungeChat password. Goguma supports
bouncer-networks, chathistory and read markers, so all your networks appear
and read state follows the web interface.

## irssi

```
/network add -sasl_mechanism PLAIN -sasl_username alice/Libera@irssi -sasl_password <password> libera-lc
/server add -tls -network libera-lc chat.example.org 6697
/connect libera-lc
```

irssi has no chathistory, so it gets unread lines when it attaches.

## Other clients

Anything that can do SASL PLAIN or a server password works. Clients that
support `soju.im/bouncer-networks` (Goguma, gamja, Senpai, WeeChat with
soju.py…) get all networks over one login; the rest use one login per
network.

## Limits

Before login, each IP (IPv6 per /64) may have 8 connections and the
listener 256 overall. More from the same IP, like an app that opens all its
networks at once, wait up to 30 seconds for their turn (at most 64).
Failed logins are throttled like on the web.
Lines are limited to 8 KiB.
