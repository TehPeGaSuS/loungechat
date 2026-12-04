#!/usr/bin/env python3
"""LoungeChat example plugin: /roll, :shrug: expansion, per-channel line
counts and a small stats page. Standard library only.

Protocol: one JSON object per line on stdin/stdout (see docs/PLUGINS.md).
"""
import html
import json
import random
import re
import sys
import threading

lock = threading.Lock()
seq = 0
waiting = {}  # request id -> [event, result]


def out(obj):
    with lock:
        sys.stdout.write(json.dumps(obj) + "\n")
        sys.stdout.flush()


def request(obj, timeout=5):
    """Send a request that LoungeChat answers with {"type":"result","id":…}."""
    global seq
    with lock:
        seq += 1
        rid = "r%d" % seq
    ev = threading.Event()
    waiting[rid] = [ev, None]
    obj["id"] = rid
    out(obj)
    ev.wait(timeout)
    return waiting.pop(rid)[1] or {}


def reply(msg, **kw):
    out({"type": "reply", "id": msg["id"], **kw})


DICE = re.compile(r"^(\d{0,2})d(\d{1,4})([+-]\d{1,4})?$")


def handle(msg):
    t = msg.get("type")
    if t == "hello":
        out({
            "type": "register",
            "version": "1.0",
            "description": "Dice rolls, :shrug: and channel activity stats.",
            "scopes": ["commands", "send", "print", "filter_out", "events", "storage", "http"],
            "commands": [{"name": "roll", "usage": "[NdM[+K]]", "help": "Roll dice in the current channel"}],
            "settings": [
                {"key": "announce", "label": "Show rolls to the channel", "type": "bool", "default": True,
                 "help": "Off: only you see the result"},
                {"key": "shrug", "label": "Expand :shrug:", "type": "bool", "default": True},
            ],
        })
    elif t == "command" and msg["command"] == "roll":
        spec = (msg.get("args") or "1d6").strip().lower()
        m = DICE.match(spec)
        buf = msg.get("buffer") or {}
        if not m:
            request({"type": "print", "user": msg["user"], "buffer": buf.get("id", 0),
                     "network": msg["network"]["id"], "text": "usage: /roll [NdM[+K]], e.g. /roll 2d6+1"})
            return reply(msg)
        n, sides, mod = int(m.group(1) or 1), int(m.group(2)), int(m.group(3) or 0)
        n = max(1, min(n, 20))
        rolls = [random.randint(1, max(sides, 2)) for _ in range(n)]
        text = "rolled %s: %s = %d" % (spec, " + ".join(map(str, rolls)) + (" %+d" % mod if mod else ""), sum(rolls) + mod)
        s = request({"type": "settings", "user": msg["user"]}).get("settings", {})
        if s.get("announce", True) and buf.get("kind") in ("channel", "query"):
            request({"type": "say", "user": msg["user"], "buffer": buf["id"], "text": text, "action": True})
        else:
            request({"type": "print", "user": msg["user"], "buffer": buf.get("id", 0),
                     "network": msg["network"]["id"], "text": "you " + text})
        reply(msg)
    elif t == "filter_out":
        s = request({"type": "settings", "user": msg["user"]}).get("settings", {})
        text = msg["text"]
        if s.get("shrug", True):
            text = text.replace(":shrug:", "¯\\_(ツ)_/¯")
        reply(msg, text=text)
    elif t == "event" and msg.get("event") == "line":
        m, buf = msg["msg"], msg.get("buffer") or {}
        if m.get("type") in ("message", "action") and buf.get("kind") == "channel":
            key = "count:%s:%s" % (msg["network"]["name"], buf["name"])
            cur = request({"type": "kv_get", "user": msg["user"], "key": key})
            request({"type": "kv_set", "user": msg["user"], "key": key,
                     "value": str(int(cur.get("value") or 0) + 1)})
    elif t == "http":
        if not msg.get("user"):
            return reply(msg, status=403, body="log in to LoungeChat first")
        keys = request({"type": "kv_keys", "user": msg["user"], "prefix": "count:"}).get("keys", [])
        rows = []
        for k in keys:
            v = request({"type": "kv_get", "user": msg["user"], "key": k}).get("value", "0")
            rows.append((int(v), k[len("count:"):]))
        rows.sort(reverse=True)
        body = "<!doctype html><meta charset=utf-8><title>Activity</title>" \
               "<style>body{font:15px system-ui;margin:2em;color:#ddd;background:#222}td{padding:2px 12px}</style>" \
               "<h1>Lines seen per channel</h1><table>" + \
               "".join("<tr><td>%s</td><td>%d</td></tr>" % (html.escape(c), n) for n, c in rows) + "</table>"
        reply(msg, body=body)
    elif t in ("http", "filter_in", "command"):
        reply(msg)


def main():
    for line in sys.stdin:
        try:
            msg = json.loads(line)
        except ValueError:
            continue
        if msg.get("type") == "result" and msg.get("id") in waiting:
            waiting[msg["id"]][1] = msg
            waiting[msg["id"]][0].set()
            continue
        threading.Thread(target=handle, args=(msg,), daemon=True).start()


main()
