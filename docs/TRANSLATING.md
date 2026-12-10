# Translating LoungeChat

LoungeChat's interface can be shown in several languages. Each user picks
theirs in **Settings → General → Language**; by default the browser's
language is used when LoungeChat has it, and English otherwise.

Only LoungeChat's own wording is translated: menus, buttons, settings,
dialogs, and the lines LoungeChat itself writes ("Connecting to…",
"joined", "left"). Anything that comes from an IRC server (messages, the
MOTD, numerics, notices, error texts, quit reasons) is always shown exactly
as the server sent it, and so are the docs.

Languages available now:

| Code | Language | Status |
|---|---|---|
| `en-US` | English (US) | Base language, built into the code |
| `pt-PT` | Português (Portugal) | Complete, kept up to date with every release |

## How translations work

- The English text **is** the key. In the code a string looks like
  `t("Leave channel")`, and a catalog maps it to the translation.
- Catalogs are JSON files in `web/src/i18n/`, one per language, named after
  the language code: `pt-PT.json`, `de-DE.json`, `es-ES.json`…
- `web/src/i18n/en-US.json` is the base catalog: every string LoungeChat
  uses, each mapped to itself. It's generated from the code; don't edit it
  by hand.
- A string missing from a catalog (or left empty) is shown in English, so a
  partial translation still works.

## Adding a new language

You need Node.js 20 or newer to run the checker; you don't need Go, and you
don't need to build LoungeChat to translate it.

1. Fork the repository and clone your fork.
2. Copy the base catalog, using your language's
   [BCP 47 code](https://en.wikipedia.org/wiki/IETF_language_tag)
   (language-REGION, e.g. `de-DE`, `pt-BR`, `fr-FR`):

   ```sh
   cp web/src/i18n/en-US.json web/src/i18n/de-DE.json
   ```

3. Translate the **values** (right-hand side). Never change the keys
   (left-hand side):

   ```json
   "Leave channel": "Kanal verlassen",
   "Connecting to {host}…": "Verbinde mit {host}…",
   ```

4. Add your language to the `LANGUAGES` list at the top of
   `web/src/i18n.js`, with its name written in that language:

   ```js
   { code: "de-DE", label: "Deutsch (Deutschland)" },
   ```

5. Check it (see below), commit, and open a pull request.

## Updating an existing language

When LoungeChat gains new strings, `en-US.json` gets new keys. To see what
your language is missing:

```sh
cd web
npm ci          # once
npm run i18n
```

It prints, for each language, how many strings are translated, then the
missing ones, keys that are no longer used (safe to delete), and
translations that lost a `{placeholder}`. Add the missing keys to your file
(copy them from `en-US.json`) and translate them.

## Rules for translators

- **Placeholders** in braces, like `{host}`, `{nick}`, `{n}`, are filled in
  by LoungeChat. Keep each one exactly as written (same name, same braces);
  you may move it wherever your grammar needs it:

  ```json
  "{nick} changed the topic to:": "{nick} alterou o tópico para:"
  ```

- **Plurals:** a count comes as two keys, the English singular and plural.
  Translate both:

  ```json
  "{n} user": "{n} Benutzer",
  "{n} users": "{n} Benutzer"
  ```

  English picks the singular only for exactly 1. If your language needs more
  forms than two, translate both keys as well as you can and mention it in
  the pull request: we'll extend the plural support.

- **Keep IRC terms recognizable.** Commands (`/join`, `/NS IDENTIFY`),
  mode letters, numerics and protocol names (SASL, CTCP, WHOIS) stay as
  they are. Words like *channel*, *nick*, *query* and *buffer* should use the
  term IRC users of your language already know; when there's no common
  translation, keeping the English word is fine.
- **Keep the punctuation style**: `…` (one character) where the English has
  it, and your language's own quotation marks.
- **Be consistent**: the same English word should get the same translation
  everywhere. Search your file before choosing a new term.
- **Formal or informal?** Pick one register and use it throughout. pt-PT
  uses the formal register.
- Keys sometimes contain markup placeholders like `{cmd}` or `{link}`
  (a `<code>` or a link goes there): keep them, as with any placeholder.
- Don't translate the language names in `LANGUAGES` other than your own.

## Checking your work

```sh
cd web
npm run i18n            # report
npm run build           # make sure it still builds
```

To see it live, run LoungeChat (see [INSTALL.md](INSTALL.md)), or the web
client alone with `npm run dev` against a running LoungeChat, and pick your
language in **Settings → General → Language**. The page reloads to apply it.

## For developers

- Wrap every user-visible text in `t("…")` (from `web/src/i18n.js`), with
  `{placeholders}` for variable parts. Use `tn(n, "{n} item", "{n} items")`
  for counts, and `tx("Use {cmd} to…", { cmd: <code>…</code> })` when a
  sentence has markup inside. Keep whole sentences in one key: never build a
  sentence from translated fragments.
- Keys must be plain double-quoted literals (no template literals, variables
  or concatenation inside `t()`), or the collector won't find them.
- Lines the Go server writes into buffers use `n.statusL("…", "name", value)`
  or `msgL(type, "…", …)` (`internal/core/i18n.go`): the English text is
  stored as before (IRC clients attached to LoungeChat see it) and the key
  plus values travel to the browser, which shows them in each user's
  language. Fixed texts the browser translates by exact match, such as API
  errors, are marked with `i18n.T("…")` (`internal/i18n`).
- After adding or changing strings, run `npm run i18n` in `web/` and commit
  the updated `en-US.json`. Every new string also needs its pt-PT
  translation: CI runs `npm run i18n -- --check`, which fails when
  `en-US.json` is stale or `pt-PT.json` misses a key.
