# LoungeChat
> [!IMPORTANT]
> **LoungeChat is developed with AI assistance** (Claude). Every change is reviewed and tested by a human on real networks before it is released, but if that is a deal-breaker for you, The Lounge is a great choice.
>
> **LoungeChat is not affiliated with or endorsed by The Lounge, IRCCloud, soju or ZNC.** Please report LoungeChat problems here, not in their channels or issue trackers.

A self-hosted IRC client for the browser that is also a bouncer. Think
TheLounge's interface, soju's always-on connections and IRCv3 support, and
ZNC's modules, in one small Go binary.

- **Always connected.** Your networks stay connected when you close the tab;
  scrollback is kept in SQLite or PostgreSQL and loads as you scroll up.
- **Any client.** Use the web interface, or attach WeeChat, Goguma, irssi
  and others through the built-in IRC listener, with `draft/chathistory`,
  read markers shared with the web UI and `soju.im/bouncer-networks`.
  From there, `/msg *bouncer help` manages networks, logins and ignores
  ([commands](docs/IRC-CLIENTS.md#commands-from-an-irc-client-bouncer)).
- **IRC over TCP, TLS or WebSocket**, with SASL (PLAIN or EXTERNAL with a
  client certificate), WEBIRC, per-user outgoing IPv6/IPv4 addresses and an
  identd.
- **Quality of life:** link and media previews fetched by the server, file
  uploads (built-in storage, Litterbox, Catbox, Jirafeau or your own
  filehost), a PM blocker, an ignore list that hides rather than deletes,
  avatars (IRCv3 metadata), an emoji picker, themes, auto-away.
- **Plugins** in any language, as separate processes with permissions the
  admin grants, limited per user and per network.

About 34k lines of Go and Preact; the browser downloads ~120 KB gzipped.

## Quick start

Requirements: Go 1.27+ and Node.js 20+ (only to build the web client).

```sh
make                                  # builds web/ and the loungechat binary
cp config.example.toml config.toml    # adjust: database, listen address…
./loungechat adduser alice -admin     # asks for a password
./loungechat serve
```

Open http://127.0.0.1:9000 and sign in. For a real deployment (systemd,
PostgreSQL) see **[docs/INSTALL.md](docs/INSTALL.md)**; for HTTPS see
**[docs/webservers](docs/webservers/README.md)**.

### Changing the config

After editing `config.toml`, a reload is enough for most options, and keeps
everyone's IRC connections: `systemctl reload loungechat` (or
`kill -HUP <pid>`). These need a restart:

- `listen`, `secure_cookies` and `trust_proxy`
- `[database]` and `[identd]`
- `enabled` and `dir` in `[uploads]`

The [full table](docs/CONFIG.md#reload-or-restart) has every section.

## Documentation

| | |
|---|---|
| [docs/webservers](docs/webservers/README.md) | HTTPS with Caddy, nginx or Apache, step by step |
| [docs/INSTALL.md](docs/INSTALL.md) | Building, systemd (system or user), PostgreSQL, upgrades, backups |
| [docs/CONFIG.md](docs/CONFIG.md) | Every option in `config.toml` |
| [docs/ADMIN.md](docs/ADMIN.md) | Users, admins, outgoing addresses, identd, WEBIRC, upload hosts, plugins |
| [docs/USER-GUIDE.md](docs/USER-GUIDE.md) | Using LoungeChat: networks, commands, PM blocker, ignore list, uploads… |
| [docs/IRC-CLIENTS.md](docs/IRC-CLIENTS.md) | Attaching WeeChat, Goguma, irssi and other IRC clients |
| [docs/PLUGINS.md](docs/PLUGINS.md) | Writing plugins: protocol, scopes, examples |
| [docs/TRANSLATING.md](docs/TRANSLATING.md) | Translating the interface: adding or updating a language |
| [CHANGELOG.md](CHANGELOG.md) | What changed in each release, and how to upgrade |

## Command line

```
loungechat [-config file] <command>

  serve                          run the server
  adduser <name> [-admin]        create a user (password prompted, or read from stdin)
  deluser <name> [-yes]          delete a user with their networks and history (asks for the name again)
  passwd <name>                  change a user's password
  admin <name> on|off            grant or revoke admin rights
  setip <name> <addr|-> [network]  pin a user's (or one network's) outgoing address
  purge <age> [db|text|both] [-yes]  delete history older than e.g. 90d (only a preview without -yes)
```

`-config` defaults to `config.toml` in the working directory; a missing file
means all defaults.
