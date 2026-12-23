# LoungeChat plugins

Plugins are separate programs, in any language, that talk to LoungeChat with
**one JSON object per line** on stdin (from LoungeChat) and stdout (to it).
stderr goes to LoungeChat's log. A crashed plugin is restarted, with a
growing delay up to a minute. To stop a plugin (removed or changed in the
config, or LoungeChat shutting down), LoungeChat sends `SIGTERM` to it and
everything it started, and `SIGKILL` 3 seconds later.

The admin installs a plugin and decides what it may do. Users then **Load**
it for themselves in *Settings → Plugins*, or the admin marks it **Global**:
then it's loaded for everyone and users can't unload it.

```toml
[[plugin]]
name = "dice"                                  # a-z 0-9 _ -, max 32
command = ["python3", "/opt/lc-plugins/dice.py"]
dir = "/opt/lc-plugins"                        # optional working directory
scopes = ["commands", "send", "print", "filter_out", "events", "storage", "http"]
global = false        # default for the Global/Per user switch (admins can flip it in the web UI)
default_on = false    # loaded for users who never touched it (they can unload it)
config = { api_key = "…" }   # handed to the plugin in "hello"
env = { TZ = "Europe/Lisbon" }  # the plugin gets a minimal environment plus these
```

See [`examples/plugins/dice.py`](../examples/plugins/dice.py) for a complete
plugin in plain Python.

## What a plugin can never do

- See passwords, SASL or services credentials, client certificates, bind
  addresses or other secrets. They are never sent.
- Act for, or receive anything about, a user who hasn't loaded it. Every
  request names a `user` and is refused otherwise.
- Touch the database, other users' data, or the upstream socket directly.
- Send `PASS USER CAP AUTHENTICATE QUIT WEBIRC SERVER PING PONG OPER`. CR,
  LF and NUL are flattened, so one request is always one IRC line. Lines go
  through the same paced send queue as the user's own.
- Run code in the web UI. Its pages are served with a CSP `sandbox` and
  have no access to LoungeChat's cookies or API.
- See lines from users the user ignores, or private messages the PM
  blocker held back.

These limits are what the **plugin API** allows. A plugin is still a
program running as the same OS user as LoungeChat, not a sandbox: a
malicious one could read files that account can read (the config, the
database) and open its own network connections. Only install plugins you
trust, as you would any program on the server, or run LoungeChat (and so its
plugins) under a dedicated account, container or systemd unit with
`ProtectHome=`, `ReadOnlyPaths=` and similar restrictions.

## Scopes

| scope | gives |
|---|---|
| `events` | `line`, `connected`, `disconnected` events; the `state` request |
| `raw` | every raw upstream line (`raw` events) |
| `commands` | registers `/commands` |
| `send` | `send` (a raw IRC line) and `say` (a message or action in a buffer) |
| `print` | `print` local lines into a buffer (20 per 10 s per user) |
| `filter_in` | rewrite or drop incoming PRIVMSG/NOTICE (300 ms budget); a multiline message comes whole, with `\n` in its text |
| `filter_out` | rewrite or drop text the user sends (2 s budget); called once per line |
| `storage` | a per-user key/value store (5 MiB per user and plugin) |
| `http` | pages under `/plugins/<name>/` |

A plugin asks for scopes in `register`. It gets the ones the admin granted;
the rest are listed as `refused` in the `registered` reply and in the log.

## Messages from LoungeChat

```json
{"type":"hello","api":1,"name":"dice","config":{…},"scopes":[…admin-granted…]}
{"type":"registered","scopes":["send",…],"refused":["raw"]}
{"type":"event","event":"line","user":"vitor","network":{"id":1,"name":"Libera","nick":"vitor"},
 "buffer":{"id":3,"name":"#chan","kind":"channel"},"msg":{"id":42,"time":1796000000000,"type":"message","nick":"bob","text":"hi","self":false,"highlight":false}}
{"type":"event","event":"raw","user":"vitor","network":{…},"line":"@time=… :bob!b@h PRIVMSG #chan :hi"}
{"type":"event","event":"connected"|"disconnected","user":"vitor","network":{…}}
{"type":"event","event":"user_enabled"|"user_disabled","user":"vitor","settings":{…}}
```

Line `type`s: `message action notice join part quit kick nick topic mode
motd status error ctcp`.

A `join` has the `user@host` as its `text`, plus `account` (when logged in) and
`realname` on networks with `extended-join`:
`"msg":{…,"type":"join","nick":"bob","text":"b@h","account":"Bob","realname":"Bob B"}`.

Requests that need an answer carry an `id`; answer with
`{"type":"reply","id":"…", …}`:

```json
{"type":"command","id":"7","user":"vitor","network":{…},"buffer":{…},"command":"roll","args":"2d6"}
→ {"type":"reply","id":"7"}                       // or "error":"…" to show the user

{"type":"filter_in","id":"8","user":"vitor","network":{…},"target":"#chan","from":"bob!b@h","command":"PRIVMSG","text":"hi","tags":{…}}
{"type":"filter_out","id":"9","user":"vitor","network":{…},"target":"#chan","text":":shrug:"}
→ {"type":"reply","id":"9","text":"¯\\_(ツ)_/¯"}  // or "drop":true, or nothing to keep it

{"type":"http","id":"10","user":"vitor","method":"GET","path":"/","query":"a=1","body":""}
→ {"type":"reply","id":"10","status":200,"content_type":"text/html; charset=utf-8","body":"<h1>…</h1>",
   "cache_control":"max-age=60","location":"/plugins/dice/other"}
```

Pages are sandboxed, so the browser doesn't send LoungeChat's session
cookie with their own `POST`s or `fetch()` calls: those arrive with
`user: ""`. Use GET links (or `http_public` plus your own token) for
anything interactive.

`user` is `""` for visitors who aren't logged in (only reaching the plugin
when it registered `"http_public": true`).

## Requests to LoungeChat

Add an `id` to get `{"type":"result","id":…}` back (with `error` on failure).
Requests run concurrently: wait for a request's result before sending one
that depends on it.

```json
{"type":"register","version":"1.0","description":"…","scopes":[…],
 "commands":[{"name":"roll","usage":"[NdM]","help":"…"}],
 "settings":[{"key":"announce","label":"Show rolls to the channel","type":"bool","default":true,"help":"…"}],
 "http_public":false}
{"type":"send","user":"vitor","network":1,"line":"MODE #chan +b *!*@bad"}
{"type":"say","user":"vitor","buffer":3,"text":"hello","action":false}
{"type":"print","user":"vitor","buffer":3,"text":"only you see this"}   // buffer 0 + "network" = server buffer
{"type":"settings","user":"vitor"}                → {"settings":{…}}
{"type":"state","user":"vitor"}                   → {"networks":[{id,name,nick,connected,buffers:[{id,name,kind,joined,topic,users}]}]}
{"type":"kv_get","user":"vitor","key":"k"}        → {"value":"…","found":true}
{"type":"kv_set","user":"vitor","key":"k","value":"v"}
{"type":"kv_delete","user":"vitor","key":"k"}
{"type":"kv_keys","user":"vitor","prefix":"count:"} → {"keys":[…]}
{"type":"users"}                                   → {"users":["vitor",…]}  // who loaded it
{"type":"log","text":"…"}
```

Setting types: `text password bool number select textarea`. Password
values are never sent back to the browser.

Register again at any time to change commands or settings. Read stdin
continuously: messages to a plugin that falls behind are dropped.

## Networks

Each user can limit a plugin to some of their networks (Settings → Plugins →
Networks; none picked = all, including networks added later). On other
networks the plugin gets no events, raw lines or filter calls, its
`/commands` fall through to the server, `say`/`print`/`send` are refused,
and `state` only lists the allowed networks. Global plugins can be narrowed
the same way by each user.
