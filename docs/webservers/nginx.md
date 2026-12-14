# nginx

Two stages: first a plain HTTP site so certbot can get the certificate, then
certbot turns it into HTTPS by itself. **Don't write any `listen 443`,
`ssl_certificate` or redirect lines yourself before the certificate exists**:
nginx refuses to start when the certificate files it points to aren't there
yet, and certbot can't run without nginx.

## Step 1: before the certificate

Create `/etc/nginx/sites-available/loungechat` with exactly this:

```nginx
 Once per nginx, outside any server { } block. Without it:
 unknown "connection_upgrade" variable.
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

## Step 2: get the certificate

```sh
certbot --nginx -d chat.example.org
```

When asked, choose to redirect HTTP to HTTPS. certbot edits the file from
step 1 by itself; don't touch it while doing this.

## Step 3: after the certificate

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
(see [README.md](README.md)) and restart LoungeChat. Renewals (`certbot renew`) keep working
without any change.

[← Web servers](README.md)
