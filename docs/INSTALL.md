# Installing LoungeChat

## Building

You need Go 1.27 or newer, and Node.js 20+ with npm to build the web client.
The result is one static binary with the web client embedded; Node isn't
needed at run time.

```sh
git clone <repository> loungechat && cd loungechat
make            # = make web server
```

`make web` builds the client into `internal/web/dist`, `make server` builds
`./loungechat` (`CGO_ENABLED=0`, so it runs on any Linux of the same
architecture). Cross-compiling works the usual Go way:
`GOOS=linux GOARCH=arm64 make server`.

## Layout on a server

LoungeChat resolves relative paths (`dsn`, `uploads.dir`) against its
working directory. A simple layout:

```
/opt/loungechat/loungechat        the binary
/opt/loungechat/config.toml
/var/lib/loungechat/              working directory: loungechat.db, uploads/ (incl. uploads/avatars/)
```

Create a system user and the first admin:

```sh
sudo useradd --system --home /var/lib/loungechat --create-home loungechat
sudo cp config.example.toml /opt/loungechat/config.toml   # then edit it
cd /var/lib/loungechat
sudo -u loungechat /opt/loungechat/loungechat -config /opt/loungechat/config.toml adduser alice -admin
```

## systemd

```ini
# /etc/systemd/system/loungechat.service
[Unit]
Description=LoungeChat
After=network-online.target postgresql.service
Wants=network-online.target

[Service]
User=loungechat
WorkingDirectory=/var/lib/loungechat
ExecStart=/opt/loungechat/loungechat -config /opt/loungechat/config.toml serve
ExecReload=/bin/kill -HUP $MAINPID
Restart=on-failure
# Hardening (works as is; drop what conflicts with your plugins)
NoNewPrivileges=yes
ProtectSystem=strict
ReadWritePaths=/var/lib/loungechat
PrivateTmp=yes
# Only to run identd on port 113 directly (instead of behind oidentd):
#AmbientCapabilities=CAP_NET_BIND_SERVICE

[Install]
WantedBy=multi-user.target
```

```sh
sudo systemctl daemon-reload && sudo systemctl enable --now loungechat
journalctl -u loungechat -f
```

### As a user service (no root)

To run LoungeChat as an ordinary user, for example a dedicated `loungechat`
account, with the binary and config in its home directory:

```ini
# ~/.config/systemd/user/loungechat.service
[Unit]
Description=LoungeChat
After=network-online.target
Wants=network-online.target

[Service]
WorkingDirectory=%h/loungechat
ExecStart=%h/loungechat/loungechat -config %h/loungechat/config.toml serve
ExecReload=/bin/kill -HUP $MAINPID
Restart=on-failure
NoNewPrivileges=yes

[Install]
WantedBy=default.target
```

```sh
systemctl --user daemon-reload && systemctl --user enable --now loungechat
journalctl --user -u loungechat -f
```

User services stop when the user logs out, unless lingering is on. Enable it
once so LoungeChat starts at boot and keeps running without a login:

```sh
loginctl enable-linger              # as the user (allowed on current Debian/Ubuntu)
sudo loginctl enable-linger loungechat   # or as root, if your system refuses
```

If you log in as that user with `su` or `sudo -u`, `systemctl --user` may
fail with "Failed to connect to bus". Log in over SSH instead, or use
`sudo machinectl shell loungechat@`.

A user service can't bind ports below 1024. Keep `listen` on a high port
behind the reverse proxy, and run identd behind oidentd as described in
`config.example.toml` (`listen = "127.0.0.1:1133"`, plus the
`force forward` line in oidentd's config for that user).

On shutdown LoungeChat sends `QUIT` to every network and closes attached
clients cleanly.

## HTTPS

To reach LoungeChat over HTTPS (needed for notifications, push and
installing as an app), put a web server in front of it: see
**[docs/webservers](webservers/README.md)** for Caddy, nginx and Apache.

## PostgreSQL

```sh
sudo -u postgres createuser lounge --pwprompt
sudo -u postgres createdb -O lounge loungechat
```

```toml
[database]
driver = "postgres"
dsn = "postgres://lounge:secret@localhost/loungechat?sslmode=disable"
```

The schema is created on first start. Over a Unix socket:
`dsn = "postgres:///loungechat?host=/run/postgresql"`.

## Upgrading

Stop the service, replace the binary, start it again. Database migrations
run automatically on start. [Copy the database](#copying-the-database) first:
an older version can't be relied on to work with a newer database.

`loungechat -v` prints the version you're running, and
[CHANGELOG.md](../CHANGELOG.md) lists what changed in each release.

## Backups

Everything lives in two places:

- the database (SQLite file or PostgreSQL);
- `uploads.dir`: uploaded files and `avatars/`.

Keep the backups private: anyone who can read one can read the users' network
passwords and messages.

Plus `config.toml`, and client certificates are stored in the database.

### Copying the database

No root needed: run these as the user LoungeChat runs as, in its working
directory. They also work while LoungeChat is running. If that user can't log
in, as with the system user above, put `sudo -u loungechat` in front of each
command. `umask 077` makes the copy readable only by you; with `sudo`, run
`sudo -u loungechat chmod 600 <copy>` afterwards instead.

```sh
umask 077
# SQLite
sqlite3 loungechat.db ".backup backup.db"
# PostgreSQL: user, host and database as in `dsn`; it asks for the password
pg_dump -Fc -f backup.dump "postgres://lounge@localhost/loungechat"
```

Don't use `cp` on the SQLite file while LoungeChat runs: the newest messages
can still be in `loungechat.db-wal`. `pg_dump` has to be the same version as the
PostgreSQL server, or newer.

### Putting a copy back

Stop LoungeChat first. This replaces everything in the database with the copy.
To go back to an older version, put its binary back too, before you start it.

SQLite, also removing what's left of the old database:

```sh
umask 077
rm -f loungechat.db loungechat.db-wal loungechat.db-shm
cp backup.db loungechat.db
```

PostgreSQL. The first command empties the database: it deletes everything the
user `lounge` owns in it, so only use it if LoungeChat has the database to
itself.

```sh
psql "postgres://lounge@localhost/loungechat" -c "DROP OWNED BY lounge"
pg_restore --no-owner -d "postgres://lounge@localhost/loungechat" backup.dump
```

## Optional pieces

- **IRC listener** for WeeChat/Goguma/irssi: [IRC-CLIENTS.md](IRC-CLIENTS.md)
- **Per-user IPv6**, **identd**, **WEBIRC**, **upload hosts**, **plugins**:
  [ADMIN.md](ADMIN.md)
