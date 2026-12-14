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

## Reverse proxy and HTTPS

Keep `listen = "127.0.0.1:9000"` and put a web server in front for TLS. Then
set in `config.toml`:

```toml
secure_cookies = true   # session cookie only over HTTPS
trust_proxy = true      # real client IPs (login throttling, WEBIRC, sessions list)
```

The proxy must pass WebSocket upgrades on `/ws` and allow large request
bodies on `/api/upload` and `/api/avatar` (at least `uploads.max_size_mb`).

### Apache

If you already have a certificate, this is the whole config. If you don't,
skip it and follow **With certbot** below: Apache won't start with
`SSLCertificateFile` lines that point to files that don't exist yet.

```apache
<VirtualHost *:80>
    ServerName chat.example.org
    Redirect permanent / https://chat.example.org/
</VirtualHost>

<VirtualHost *:443>
    ServerName chat.example.org
    # SSLEngine/certificates as usual (certbot --apache)

    ProxyPreserveHost On
    RequestHeader set X-Forwarded-Proto "https"
    ProxyPass        /ws ws://127.0.0.1:9000/ws
    ProxyPassReverse /ws ws://127.0.0.1:9000/ws
    ProxyPass        /   http://127.0.0.1:9000/
    ProxyPassReverse /   http://127.0.0.1:9000/
    LimitRequestBody 0
    # Keep idle WebSockets open (Apache's default drops them after ~60 s)
    ProxyTimeout 3600
</VirtualHost>
```

Needs `mod_proxy`, `mod_proxy_http`, `mod_proxy_wstunnel` and `mod_headers`
(`a2enmod proxy proxy_http proxy_wstunnel headers`). No PHP is needed:
Apache only forwards requests to LoungeChat.

#### With certbot

On Debian/Ubuntu, the usual way is to let certbot write the HTTPS vhost and
the redirect, then add the proxy lines to it.

1. **Before the certificate.** Create `/etc/apache2/sites-available/loungechat.conf` with only the HTTP
   vhost:

   ```apache
   <VirtualHost *:80>
       ServerName chat.example.org
       ErrorLog ${APACHE_LOG_DIR}/loungechat-error.log
       CustomLog ${APACHE_LOG_DIR}/loungechat-access.log combined
   </VirtualHost>
   ```

2. **Get the certificate.** Enable the site and run certbot:

   ```sh
   a2enmod proxy proxy_http proxy_wstunnel headers rewrite ssl
   a2ensite loungechat && systemctl reload apache2
   certbot --apache -d chat.example.org
   ```

   certbot creates `loungechat-le-ssl.conf` with the `:443` vhost and adds
   the HTTP→HTTPS redirect (`RewriteEngine` / `RewriteRule … R=permanent`)
   to the `:80` vhost by itself; older versions ask first, answer
   "redirect".

3. **After the certificate.** Add the proxy lines to `/etc/apache2/sites-available/loungechat-le-ssl.conf`,
   above certbot's `Include` and `SSLCertificate*` lines, which stay as they
   are:

   ```apache
   <IfModule mod_ssl.c>
   <VirtualHost *:443>
       ServerName chat.example.org
       ErrorLog ${APACHE_LOG_DIR}/loungechat-error.log
       CustomLog ${APACHE_LOG_DIR}/loungechat-access.log combined

       ProxyPreserveHost On
       RequestHeader set X-Forwarded-Proto "https"
       ProxyPass        /ws ws://127.0.0.1:9000/ws
       ProxyPassReverse /ws ws://127.0.0.1:9000/ws
       ProxyPass        /   http://127.0.0.1:9000/
       ProxyPassReverse /   http://127.0.0.1:9000/
       LimitRequestBody 0
       ProxyTimeout 3600

   Include /etc/letsencrypt/options-ssl-apache.conf
   SSLCertificateFile /etc/letsencrypt/live/chat.example.org/fullchain.pem
   SSLCertificateKeyFile /etc/letsencrypt/live/chat.example.org/privkey.pem
   </VirtualHost>
   </IfModule>
   ```

4. `apache2ctl configtest && systemctl reload apache2`.

No `DocumentRoot` is needed: every request goes to LoungeChat. Renewals
(`certbot renew`) leave the proxy lines alone.

### nginx

Two stages: first a plain HTTP site so certbot can get the certificate, then
certbot turns it into HTTPS by itself. **Don't write any `listen 443`,
`ssl_certificate` or redirect lines yourself before the certificate exists**:
nginx refuses to start when the certificate files it points to aren't there
yet, and certbot can't run without nginx.

#### Step 1: before the certificate

Create `/etc/nginx/sites-available/loungechat` with exactly this:

```nginx
# Once per nginx, outside any server { } block. Without it:
# unknown "connection_upgrade" variable.
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}

server {
    listen 80;
    listen [::]:80;
    server_name chat.example.org;

    client_max_body_size 50m;   # at least uploads.max_size_mb

    location / {
        proxy_pass http://127.0.0.1:9000;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
        proxy_read_timeout 1h;
    }
}
```

Enable it, check it and load it:

```sh
ln -s /etc/nginx/sites-available/loungechat /etc/nginx/sites-enabled/
nginx -t && systemctl reload nginx
```

`http://chat.example.org` should now show LoungeChat (without the padlock).
If it doesn't, fix that first: DNS must point at this server and port 80
must be open, or certbot fails in the next step.

#### Step 2: get the certificate

```sh
certbot --nginx -d chat.example.org
```

When asked, choose to redirect HTTP to HTTPS. certbot edits the file from
step 1 by itself; don't touch it while doing this.

#### Step 3: after the certificate

The file now looks like this (certbot's lines are marked `# managed by
Certbot`). You don't have to change anything; this is only so you can check:

```nginx
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}

server {
    server_name chat.example.org;

    client_max_body_size 50m;

    location / {
        proxy_pass http://127.0.0.1:9000;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
        proxy_read_timeout 1h;
    }

    listen [::]:443 ssl ipv6only=on; # managed by Certbot
    listen 443 ssl; # managed by Certbot
    ssl_certificate /etc/letsencrypt/live/chat.example.org/fullchain.pem; # managed by Certbot
    ssl_certificate_key /etc/letsencrypt/live/chat.example.org/privkey.pem; # managed by Certbot
    include /etc/letsencrypt/options-ssl-nginx.conf; # managed by Certbot
    ssl_dhparam /etc/letsencrypt/ssl-dhparams.pem; # managed by Certbot
}

server {
    if ($host = chat.example.org) {
        return 301 https://$host$request_uri;
    } # managed by Certbot

    listen 80;
    listen [::]:80;
    server_name chat.example.org;
    return 404; # managed by Certbot
}
```

Now set `secure_cookies = true` and `trust_proxy = true` in `config.toml`
(see above) and restart LoungeChat. Renewals (`certbot renew`) keep working
without any change.

### Caddy

```caddy
chat.example.org {
    reverse_proxy 127.0.0.1:9000
}
```

Caddy gets the certificate, redirects HTTP to HTTPS, passes WebSockets and
sets `X-Forwarded-For`/`X-Forwarded-Proto` by itself. It has no upload size
limit by default.

### Links in uploads and avatars

Upload and avatar links are built from the request's host and scheme. If
they come out wrong (another host name, `http` behind a proxy that doesn't
send `X-Forwarded-Proto`), set `uploads.public_url = "https://chat.example.org"`.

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
run automatically on start and only ever add to the schema. Take a backup
first anyway.

`loungechat -v` prints the version you're running, and
[CHANGELOG.md](../CHANGELOG.md) lists what changed in each release.

## Backups

Everything lives in two places:

- the database: the SQLite file (copy it while LoungeChat is stopped, or use
  `sqlite3 loungechat.db ".backup backup.db"` while it runs), or a
  `pg_dump` of the PostgreSQL database;
- `uploads.dir`: uploaded files and `avatars/`.

Plus `config.toml`, and client certificates are stored in the database.

## Optional pieces

- **IRC listener** for WeeChat/Goguma/irssi: [IRC-CLIENTS.md](IRC-CLIENTS.md)
- **Per-user IPv6**, **identd**, **WEBIRC**, **upload hosts**, **plugins**:
  [ADMIN.md](ADMIN.md)
