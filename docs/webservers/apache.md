# Apache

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

## With certbot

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

Then set `secure_cookies = true` and `trust_proxy = true` in `config.toml`
(see [README.md](README.md)) and restart LoungeChat.

[← Web servers](README.md)
