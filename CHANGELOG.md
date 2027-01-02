LoungeChat 0.2.5 (unreleased)
=============================

### Before you update:
- Guests can't send files any more unless you set `uploads = true` under `[public]`. They can still send a long paste as a text link; `pastes = false` turns that off too, also if you already had `uploads = false`. Accounts aren't affected.

### Enhancements:
- Radio player at the top of the channel list, for accounts and guests, with the song that's playing. It works with AzuraCast, Icecast and Shoutcast: see `[radio]` in docs/CONFIG.md. Requested by a user.
- `[branding] default_layout`: the message layout for people who haven't picked one, `"extended"` or `"compact"`.
- `[public] pastes`: guests can send long pastes as a link while their file uploads are off. Only text, up to `paste_max_kb` (256), and it always opens as plain text. On by default.
- The colour palette has "More colours": the other 83 IRC colours (16 to 98), which LoungeChat could already show. The first 16 say their name when you point at them, and to screen readers.
- The colour palette starts with a tall empty square with a red line: no text colour, or no background. They go back to normal from there on and leave bold and the rest as they are.

### Changes:
- IRCCloud users' avatars are shown by default, also for people who already use LoungeChat. They load through LoungeChat, so IRCCloud never sees who's looking. Settings → Appearance → Show IRCCloud avatars turns them off. Requested by a user.
- The Extended message layout is the default for new accounts and guests. If you already use LoungeChat, you keep the layout you have. Requested by a user.
- Building the web client needs 72 fewer npm packages, and `npm audit` has nothing to report. What browsers get is the same.
- `[public] uploads` is off by default: with it on, anyone on the internet can put files on your server, not only people in the chat. Requested by a user.
- IRC listener: an app that connects to more than 8 networks at once, like WeeChat at its start, had some of them refused until it tried again. They wait for their turn now.
- Colour palette: "Reset" is called "Clear formatting" now.

### Fixes:
- Guest mode: capabilities a network adds while you're connected (`CAP NEW`) are used right away, as for accounts. Only SASL was.
- Colour palette: "Keep for next messages" ignored the colours and formatting you had already picked. It keeps those now.
- Colour palette: "Clear formatting" did nothing to the message while "Keep for next messages" was on. With nothing kept, it works on the message now.
- Colour palette: picking a background in the middle of coloured text removed the text colour.

LoungeChat 0.2.4
================

### Before you update:
- Make a copy of the database first, in case you want to go back: 0.2.4 changes it at the first start, and going back to 0.2.3 without the copy isn't supported. Run this as the user LoungeChat runs as, in its folder; it also works while LoungeChat is running. `umask 077` keeps the copy private. How to put it back is in docs/INSTALL.md.
  - SQLite: `umask 077; sqlite3 loungechat.db ".backup loungechat-0.2.3.db"`
  - PostgreSQL: `umask 077; pg_dump -Fc -f loungechat-0.2.3.dump "postgres://lounge@localhost/loungechat"`, with the user, host and database from `dsn` in your config. It asks for the password.
- Usernames become lower case at the first start. Nobody has to do anything: logging in works with or without capitals.
- If you use address pools (`[upstream] user_ip`), users now connect only from their pool address. Remove `strict_pools = false` from your config if it came from the example file.
- The SQLite database can only be read by the user LoungeChat runs as. A backup that runs as another user (not root) has to run as that one.

### Enhancements:
- Settings → Users: admins can suspend an account, with a reason, and lift it again. The user is disconnected everywhere and can't log in; nothing is deleted.
- Settings → Users: admins can remove one network from a user, and tick "Don't let them add it again".
- `[private] remove_never_used` and `remove_inactive` delete accounts that never logged in, or that nobody used for a while, e.g. `"90d"`. Off by default; admins and suspended accounts are never removed.
- Settings → Users shows when each account was last used.
- Account requests: people type `!request` on IRC, and admins approve or deny them in Settings → Requests, where they see the services account and when it was registered. Approving sends an invite link; `!check` gives people their answer again, and with `memo = true` those who are away get a memo. Off until you set `[requests]`.
- Invite links: "Invite someone…" in Settings → Users makes a link that creates one account, valid for 1 to 30 days. The person picks their own username and password. Unused links can be revoked.
- Settings → Users: a note per account that only admins see. An invite's note goes to the account made with it.
- Settings → Users warns when two accounts were used from the same IPv4 address or IPv6 /64, a hint that one person has several. For that, addresses are remembered for 90 days; `[private] address_history` changes it, `"0"` turns it off.
- `[branding] name_accent`: the part of your name shown in the theme's accent colour, like "Chat" in the LoungeChat logo.
- `[branding] status_icon`: your own symbol for notifications in Android's status bar, instead of LoungeChat's.
- `[branding] welcome_message`: the first line IRC apps get when they connect. Without it, they see `[branding] name` instead of LoungeChat.
- `loungechat deluser <name>` deletes a user from the command line, also while the server runs.
- A new dark theme, Teal.
- `[branding] default_theme` sets the theme for people who haven't picked one.
- `[branding] quit_message` and `part_message`: what others on IRC see when a user without their own message leaves. The default quit message uses `[branding] name` instead of LoungeChat.
- Users can delete their own account in Settings → Account, with their password. `[private] delete_account = false` turns it off.
- `[branding] login_text` can have links: `[here](https://example.com)` or just the address.
- How many networks each user may have, like ZNC's `MaxNetworks`: `[networks] max_per_user` for everyone, and another number per user in Settings → Users. At the limit, users can't add networks but can delete one to add another. With `lock`, they can only pick from the allowed list.
- Plugins can be added, removed or changed in `config.toml` with a reload (`systemctl reload loungechat`) instead of a restart, so nobody's IRC connections drop. Plugins that didn't change keep running, and users' settings and stored data stay.
- The colour palette has buttons for monospace and reverse colours. It stays open while you type and pick, until you send, press Esc or click elsewhere, and selected text stays selected, so you can add more to it. Styles that are on are filled in, and the Text and Background tabs show their colour.
- `/format` sends text with formatting: `__bold__`, `_italic_`, `~~strikethrough~~`, `` `monospace` `` and `||spoiler||`.
- Spoilers (text in its own background colour, from any IRC client) are shown and hidden with a click. A link in one has no preview until it's shown.
- IRC apps that support `soju.im/bouncer-networks-notify` see networks you add, change or remove right away, and whether each is connected.
- iPhone: the number of unread mentions and private messages is on the app's icon, with push notifications on. It's also there on computers where LoungeChat is installed as an app.
- A red dot on the menu button when the channel list is closed and there's an unread mention or private message in another conversation.
- `/boast` counts your networks, channels and conversations and puts the result in the message box, like WeeChat's `weestats.py`. Only numbers, no names.
- `/markall` marks all networks as read, and `/markall -network` only the one you're in, like the items in the network's menu.
- Help: a search box for commands, shortcuts and tips, by name or by what they do, and the commands are in groups. Ctrl+F goes to the box; pressed again, it opens the browser's own search. Requested by a user.
- `/shrug [text]` sends `¯\_(ツ)_/¯`, after any text. Requested by a user.
- The colour palette has a close button. Requested by a user.
- Nicks are suggested as you type, from the second letter of a word, without `@`. On for phones and tablets, off on computers; Settings → Appearance changes it for each device. Requested by a user.
- Completing nicks with Tab or `@` skips symbols at the start of a nick: `ko` finds `[Koragg]`.
- IRC apps that request `causal.agency/passive` (loggers, notifiers) don't count as you being here, so auto-away still works while they're connected.
- Your ignore list from any IRC app: `/msg *bouncer ignore add|list|del`, and `/msg *bouncer help`. LoungeChat answers it itself; nothing is sent to the network. See `docs/IRC-CLIENTS.md`.
- Networks from any IRC app: `/msg *bouncer network list|connect|disconnect|add|set|del`. Deleting one, which deletes its history too, asks for a code first.
- Who you are on a network, from any IRC app: `/msg *bouncer identity show|set|sasl|nickserv|cert` for the nick, username, real name, SASL account, NickServ password and client certificate.
- `/msg *bouncer history #channel [lines]` sends its last messages again, for IRC apps without chathistory, like WeeChat. `clients` lists the browsers and apps connected to your account, and `channels` your channels, also those you couldn't join.
- Phones: the user list slides in and out like the channel list, and the dark background behind both fades. With "Reduce motion" on in the phone's settings, neither moves. Requested by a user.
- Guest mode: the highlights list (the @ button), with the mentions and private messages since the page was opened, up to 1,000. Requested by a user.
- Guest mode: search (the magnifier, or Ctrl+F), in the last 2,000 lines of each conversation since the page was opened. Requested by a user.
- Guest mode: connect to more of the server's networks from inside the chat, with the + at the bottom of the channel list. `/connect` brings back a network that dropped, with its channels; that needed a reload of the page.
- Links in real names can be clicked: in joins, beside the nick in the Extended layout, in the nick menu and in WHOIS, also without `https://`, like `linktr.ee/name`. Requested by a user.
- Guest mode: the browser asks before the page is closed or reloaded while you're connected. iPhones can't ask. Requested by a user.

### Changes:
- Less memory: what's known about someone (host, real name, account) is forgotten when they leave the last channel you share, instead of being kept until the network reconnects. `/ban nick`, `/ignore nick` and the nick menu take the host of someone who left from their last join, part or quit in the history, also after a restart.
- Invites don't highlight or notify any more, because bots spam them. They still show in the server tab, in the highlight colour. Requested by a user.
- Network menu: "Reorder networks…" opens a list where you drag them into order, instead of "Move up" and "Move down". Dragging them in the channel list with the mouse still works.
- A line between the results in the highlights list and in search.
- The plain-text logs (`[logs] text`) and history exports also have what ignored people say, like the database. Their private messages are under their nick in the logs, and marked "(private message)" in the export's server file.
- `/helpop`, `/motd`, `/version`, `/stats`, `/rules` and other commands about the server answer in the server tab again, not in the channel you typed them in. Errors still show where you typed.
- Browser notifications, how long they stay, and the sound's switch and volume are set separately on each device, even with settings sync on. Each device keeps what it has now. Turning them on on the computer used to turn them on on the phone too.
- Push notifications also come while you're using LoungeChat, for conversations you're not looking at, and only on the device you're on. Before, with browser notifications off, you got nothing for them.
- The SQLite database files are readable only by the user LoungeChat runs as; existing ones are changed at the next start. If a backup runs as another user (not root), it needs to run as that one.
- With both `logo` and `name` set under `[branding]`, both are shown; the logo used to replace the name.
- `config.example.toml` and docs/CONFIG.md are in a new order, by topic. No option changed its name; your config keeps working as it is.
- With `[upstream] user_ip` pools, users only connect from their pool address: `strict_pools` is on by default now. With just an IPv6 pool, connections could go out over IPv4 from the server's own address. If your config has `strict_pools = false` from the example file, remove that line.
- Settings → Users shows the address each connected network really uses, not the planned one.
- Usernames are lower case now: `Bob` and `bob` are the same account, and capitals don't matter when logging in. Existing names are changed at the first start.
- Deleting a user or removing a network also deletes their plain-text logs (`[logs] text`).
- Old messages are deleted every 12 hours instead of every hour (one log line twice a day instead of up to 24). `[retention] interval` changes it, e.g. `"1h"`.
- Network settings: the note about WebSocket addresses is right under the Server and Port boxes it explains, instead of below the encoding.
- When a network asks for TLS (STS) but its certificate isn't valid, the server tab says how to connect anyway.
- Every password box has an eye inside it to show or hide what's typed, and long passwords slide sideways (caret, swipe or mouse wheel).
- The font size setting changes all text now (channel list, header, menus, settings, dialogs…), not only messages, user list and message box.

### Fixes:
- Ctrl+F on the Help page and in the network forms opened the message search behind them, so it was only seen after going back.
- Phones: a long-press on a network in the channel list started moving it instead of opening its menu.
- Extended layout: copying a nick or real name, or part of one, copied the whole message instead.
- Nick menu: right-click on selected text closed the menu, so it couldn't be copied that way.
- The log said `ws read … EOF` when a browser went away without closing its connection, which isn't an error.
- `/join #a, #b`, with a space after the comma, joins both channels, not one called `#`.
- `/join #a,#b key` opened one tab named "#a,#b". `/join` alone in a channel joins it again; it sent `JOIN #`.
- When you message someone who's away, their away message shows in that conversation, not in the server tab.
- `/kick`, `/op` and `/invite` without a channel, `/ctcp` without a command and `/cap req` without a capability say how they're used.
- On networks with `echo-message`, `/ctcp nick version` made LoungeChat answer itself.
- Guest mode: commands with something missing, like `/kick` alone, did nothing. They say how they're used now.
- Guest mode: `/part #channel` left the channel you were in instead, and `/invite nick #channel` invited to it. `/join name` adds the missing `#`, and `/join` and `/cycle` remember the channel's key.
- Guest mode: answers to `/ctcp`, your own nick changes, your away state and your IRC operator badge are shown, and `/whowas` looks like `/whois`.
- Guest mode: `/cap`, `/cap ls`, `/cap list` and `/cap req` showed nothing (also with `/quote`). The answers are in the server tab now, as for accounts, and so are capabilities the network adds or removes.
- `/connect` right after `/disconnect` could leave the network disconnected on a busy server.
- When the IRC listener can't find its certificate or key, the error shows the full path it tried. Relative paths start from the folder LoungeChat is run in; `docs/CONFIG.md` says so now.
- Private messages: only the ones that mention you (your nick or a highlight word) have the highlight colour, not every message you get. Badges and notifications are the same as before.
- Bots that announce link titles, and link previews, said "LoungeChat" even with `[branding] name` set.
- Notifications, and the installed app on iPhones, showed LoungeChat's icon even with `[branding] icon` set. They use yours now if it's a PNG (or JPEG). They can't show an SVG: the log says so at startup. A changed picture is used right away, also behind Cloudflare.
- What you were typing was lost when you opened Settings, Help or a network's settings, and moved to the other channel when you switched. Each conversation, and each reply thread, keeps its own unsent text now. A conversation's is also there after a reload, in the same browser, until you sign out; lines that may hold a password aren't saved.
- ↑ and then ↓ in the message box brings back what you were typing instead of an empty box.
- The link of an upload that finishes after you switched channels goes to the channel you sent it from.
- Android: browser notifications couldn't be shown while LoungeChat was open.
- Push notifications went on after signing out on a device, or after ending its session from another one, with the text of private messages. They stop with the login now. For devices that already have push on, this starts when LoungeChat is next opened there.
- Highlights and search stayed at "Searching…" until a page refresh when they were opened without a connection, e.g. while the server restarted.
- Phones: tapping a long topic showed it in a narrow column in the header. It has the whole width now.
- Colour palette: it was hard to see which format buttons were on, Reverse above all. They have a border in the theme's colour now.
- iPhone: going to a channel in the list took two taps.
- iPhone: push notifications could come for the conversation on the screen.
- Push notifications stayed in the device's list after reading the messages. Opening a channel or private conversation clears its own notifications now. Those from other conversations stay, because you haven't read them yet. iPhones may keep them until nothing is unread.
- Push notifications for messages read on another device stayed in the device's list. They go away when LoungeChat is opened there, or when its next notification arrives.
- A window nobody was looking at marked its open conversation as read when it reconnected, e.g. after a server restart. Its unread count was cleared on every device.
- With the Monospace font, the user list and the message box had slightly smaller text than the messages.
- iPhone: typing a message zoomed in, which cut off the send button and the times, and pushed the header off the screen. Held sideways, some text could get bigger than the font size setting.
- iPhone app: a link to a photo or file uploaded to LoungeChat filled the app with no way back. It opens in the photo viewer now, with a close button. Files that can't be shown, like a ZIP, have their name, size and a "Share or save" button.
- Emoji that some bots send in a broken form (as two halves) show as the emoji, instead of garbling the whole message.
- A reload said it applied `[previews]`, `[slap]` and the logo and icon in `[branding]`, but turning previews or `/slap` on, another phrases file and other images needed a restart. They don't any more, and docs/CONFIG.md has a table of what needs a reload or a restart.
- Settings → Users: the server default in "Networks allowed" was cut off.
- `config.example.toml`: `[networks]` isn't commented out any more. Removing the `#` from `max_per_user` alone put it in `[default_network]`, where it was ignored.
- With a kept background colour, the whole message box was filled, also when empty. Now only the text is.
- "Reset" in the colour palette deleted the selected text.
- Messages ending with a background colour or reverse filled the rest of the line in HexChat and similar clients.
- IRC apps could be told a network was connecting when it wasn't.
- Hosts with colours (some networks give out coloured vhosts) showed the codes as boxes in joins, quits, host changes, modes, WHOIS, the nick menu and the ban and ignore lists. They show the colours now.
- User list: without normal members in a channel, the colour of the last group (e.g. Ops) filled the rest of the list.
- Message box: with a nick in the text and a font size other than 15, the cursor was not where the text was.
- With `[networks] lock = true`, nobody could add a network: the form closed and nothing happened.
- Errors when adding the first network were never shown.
- Settings → Users: "Add user…" said passwords need 6 characters, but the server asks for 8. The number of open browser tabs can be translated now, and "not signed in" is "not here now".
- IRC apps stayed attached to LoungeChat after their user or network was deleted; they're disconnected now.
- "Chat" in the logo was hard to read on the login page in the Lounge theme, and in the sidebar in Cloud.
- Dark theme: "Chat" in the LoungeChat logo was dark blue on almost black; it's readable now, also on the login page.
- An avatar that arrived or changed while its owner was already on screen only showed after a reload, e.g. for the people in a channel you had just joined. The same for a changed real name in the Extended layout.
- With the Monospace chat font, the font size setting only changed the messages; the user list and the message box follow it now too.
- With the Monospace chat font, `>=`, `=>`, `!=`, `->` and similar showed as single symbols (≥ ⇒ ≠ →); text now shows exactly as typed.
- A plugin that crashed while a program it had started was still running was never restarted. Stopping a plugin now stops the programs it started too, and LoungeChat stops its plugins when it shuts down.
- The "join a channel" form and the topic box took the focus back every time something changed on screen, e.g. while you typed the channel's password.

LoungeChat 0.2.3
================

### Enhancements:
- "Register an account…" in a network's menu, on networks with IRCv3 `draft/account-registration` (e.g. Ergo): name, email and password in a window, and the code if the network sends one. The account is saved in the network's settings. Guests and attached IRC apps can register too.
- SASL `SCRAM-SHA-256`, used before `PLAIN` where the network has it: your password isn't sent, and the server has to prove that it knows it. Guests too, on HTTPS.
- IRCv3 `draft/pre-away`: with auto-away on and nobody here, a reconnect shows you away from the start, on networks that have it. IRC apps that connect in the background (`AWAY *`, e.g. Goguma) don't count as you being here.
- `UTF8ONLY`: on networks that only accept UTF-8, messages are always sent in it, whatever encoding the network's settings have. LoungeChat's IRC listener announces it too.
- `[public] ident`: guests can have a fixed ident, e.g. `"guest"`, instead of the code made from their IP (still the default). Networks with `shared_ip` and no `[[webirc]]` block keep the code, so ops can ban one guest.
- STS: when a network asks to be reached only over TLS, LoungeChat switches to it and remembers, also if TLS is off in the network's settings. The policy can be cleared there. LoungeChat's own IRC listener can ask the same of its clients (`sts` in `[listener]`).
- What the network supports can change while connected: LoungeChat follows it and tells attached IRC apps, which can also ask for the list (IRCv3 `draft/extended-isupport`).
- Private conversations show when the other person is away or offline, also without a channel in common, on networks with `MONITOR`. Attached IRC apps have `MONITOR` lists of their own.
- Login when services come back: if they were down when you connected, LoungeChat logs in (SASL) as soon as the network offers it again.
- A bot's private reply to a command shows in the channel where it was typed, marked "Only you", when the bot says which channel that is (IRCv3 `channel-context`) and is in it.
- Netsplits: everyone who quits in one, and who comes back after it, is one line per channel that opens on click, also with "Show all". Attached IRC apps get the network's `netsplit` and `netjoin` batches.
- IRCv3 `draft/multiline` (UnrealIRCd has it on since 6.2.6): text with several lines, or too long for one IRC line, is sent and shown as one message where the network supports it. Clients without it get separate lines, as before.
- Download your logs: "Download logs…" in a network's menu, or Settings → Account → Download my logs, prepares a ZIP of one network or of everything stored, in the background, and tells you when it's ready: in a dialog, or a browser or push notification if you're not looking at LoungeChat. Only you can download it, while signed in, and it's deleted an hour after that, after 24 hours, or when you press Delete.
- "Mark network as read" and "Mark all as read" in the network menu, when something is unread (IRCCloud style).
- The channel menu shows the channel's modes at the bottom, explaining those that mean the same on every network (IRCCloud style).
- The lines you sent in each channel (Up/Down in the message box) survive a reload: the last 20 per channel are kept in this browser, until you sign out. Lines that may hold a password or a channel key are never saved. Guests' lines are only kept while the page is open.
- New commands: `/ban`, `/unban` and `/kickban` (`/kb`) take a nick (turned into `*!*@host` when known) or a mask, with an optional `#channel`; `/ban` alone opens the ban list. `/cycle` leaves and rejoins the channel. `/back` clears away, as in HexChat.
- Clicking the channel topic shows it in full, wrapped over several lines; click again to fold it (IRCCloud style). Double-click still edits it.
- Settings → Account → Delete old history: everyone can delete their own history older than a number of days, after seeing how much that is. Admins can also do it for every account. If there are text logs, choose the database, the text logs or both.
- New command `loungechat purge <age> [db|text|both] [-yes]`: deletes history older than e.g. `90d` from the database, the text logs, or both. Without `-yes` it only shows how much would go.
- "List banned users" and /banlist open a window with each ban, who set it and when, or "No bans in effect." (IRCCloud style), instead of printing to the server tab. Half-ops and up get an Unban button.
- Compact layout: the nick column is wider (it fits about 16 characters, and grows with the font size). Settings → Appearance: "Nick position" (Column, or Inline: the text follows the nick, IRCCloud style), "Nick width" (10, 16, 20 or 30 characters) and "Line spacing" (Normal or Relaxed).
- A red edge at the top or bottom of the channel list shows that a mention is scrolled out of view; clicking it scrolls there (IRCCloud style).
- Clicking a nick that isn't in the channel any more shows "→ left" on their card, or "→ now <newnick>" (clickable) if they changed nick (IRCCloud style).
- Settings → Files: admins see every file stored on this server, grouped by account or guest IP, and can delete one file or everything from one uploader (abuse clean-up). Deletions are logged.
* On an instance served over plain HTTP, LoungeChat now says why notifications, push and installing as an app are missing, instead of failing silently: a note in Settings → Notifications (with the switch turned off), a one-time notice for admins, and a warning in the server log at startup when the web UI is reachable from other machines without HTTPS.

### Changes:
- The log says when a guest network set to `tls = false` asks for TLS (STS).
- `/query nick` goes to the conversation it opens, as in WeeChat.
- Joins show the person's account and real name when the network sends them: `nick [account] (real name) (user@host) joined`. Text logs too.
- Replies and errors to what you type show up in the tab you typed it in, on networks with `labeled-response`: `/mode #channel +b`, "Cannot send to channel" and so on. Other networks work as before.
- Extended layout: every message shows its time, at the right edge of its own line (the first one too, instead of beside the nick), as in the IRCCloud app. Settings → Appearance: the side of the timestamps is now a choice for the Compact layout only.
- `/umode` and `/mode <your nick>` answer "Your user modes: +iwx" in the server tab, instead of only the letters. For IRC operators, the line after it reads "Server notice mask: +bcdf".
- Closing a private conversation, or a channel you are no longer in, asks first, like leaving a channel does; the question now says that the history is deleted too. `/close` still closes at once.
- Switching channels keeps your place: a channel left scrolled up opens at the same line again, with the button to jump to the bottom, instead of always at the newest message (IRCCloud style).
- User list grouped by rank: the whole group is softly coloured, with a stripe down its left edge, instead of only its title. Nicks in the list are plain, and muted when away, instead of each having its own colour (IRCCloud style).
- Desktop and push notifications always name the network: "nick in #channel (Network)". Before, only push did, and only with more than one network.
- Mode changes: only ops, voices and other ranks are condensed or hidden with the status messages. Channel settings, bans and your own user modes always show (IRCCloud style).
- Your own away/back lines in the server tab are condensed (also with "Show all") or hidden with the other status messages, and no longer bring up the "New messages" line.
- Dates are shown as 2026-12-14 (and 2026-12-14 18:00:00 with a time) in every language, instead of the browser's locale format (12/14/2026 in English). Topic and WHOIS sign-on dates too.
- Guest idents now differ per network (the network's host is hashed in too), so a guest can't be followed across networks that cloak hosts; bans on one network still work. Bans set on a guest's ident before this version no longer match and need to be set again, once.
- Long paste "Send as text file" puts the link in the message box instead of sending it, so you can add text or a nick first.
* "Select text" in a message's menu is now only offered on touch screens, where a long-press opens LoungeChat's menu. On desktop, select text by dragging as usual.

### Fixes:
- `/away` and `/back` show the network's answer in the tab where you typed them; being back was only counted in a condensed line of the server tab.
- When your logs can't be prepared, you're told as when they're ready: a window, a browser notification or a push. The error used to vanish as soon as the window opened.
- Getting your nick back as soon as it's free now works on networks with `MONITOR` when whoever has it isn't in a channel with you.
- SASL passwords of about 290 characters or more work now.
- Attached IRC apps that ask for capabilities the old way (`CAP LS` without a version) are offered `sasl` as they expect it.
- A line that arrived just while a channel was being opened could be missing until the page was reloaded.
- Typing in a channel that doesn't let you speak no longer fills the server tab with errors, on networks with `labeled-response`.
- Guests' messages too long for one IRC line are no longer cut off by the server.
- Text sent with "Send as … lines" can be brought back with the Up arrow.
- The nick of a message that wraps over several lines is next to its first line, not in the middle.
- `/mode #channel` (and `/quote MODE #channel`) shows the reply in the tab you typed it in, or in the server tab for a channel you are not in. Guest mode: `/mode +m` in a channel works without naming the channel.
- Extended layout: on `/me` lines, the initial of someone without an avatar sat lower than the text; it now lines up like a picture.
- `/names` showed nothing; it now lists the users ("Users on #chan (N): …", then the server's "End of /NAMES list.") in the tab you typed it in, or in the server tab for a channel you are not in, and refreshes the user list. An empty reply says that invisible users are only listed to people in the channel.
- `/topic #channel` set the topic to "#channel" instead of showing it; `/topic #channel [text]` now names the channel, as in WeeChat. The reply shows in the tab you typed it in, or in the server tab for a channel you are not in. `/quote TOPIC #channel` now shows the reply.
- Notifications no longer play the system's sound on top of LoungeChat's own. With "Enable notification sound" off, they make no sound at all.
- Guest mode: /whois follows the WHOIS display setting (popup, query or server buffer) like accounts, and shows "No such nick" and the "is connecting from" (country/AS) lines.
- Guest mode: /server now says it isn't available instead of sending SERVER to the IRC server ("You may not reregister").
* Copy message, Copy link and the raw log's Copy work on instances served over plain HTTP. Browsers only offer the clipboard API on HTTPS, so these silently copied nothing there (reported by Koragg).

LoungeChat 0.2.2
================

This release fixes several security issues. Upgrading is recommended for all instances, especially those with guest mode (`[public]`) or the IRC listener enabled.

### Security fixes:
* Guest limits (requests per minute and the upload quota) now count a whole IPv6 /64 as one guest, so switching addresses no longer gets around them. The limit table no longer forgets everyone at once when it fills up.
* With `[private] enabled = false`, accounts are now fully off: existing web sessions, the IRC listener's logins and the accounts' networks stop too, not only new web logins. Turning it off or on by reload applies straight away.
* A reload (SIGHUP) no longer rewrites the config while requests and connections are reading it. It swaps in a new copy, so a request can't crash when a reload removes a `[[public.networks]]` entry while a guest is connecting.
* `/avatar-redirect/<id>` only redirects to this server's own `/avatar/…` file. Before, without `uploads.public_url`, the uploader's request decided the host it pointed to.

### Fixes:
* An IRC client attached through the listener that sends `WHO #chan` just as LoungeChat rejoins it no longer gets the end of the list too early, and LoungeChat no longer drops the end of your next `/who` afterwards.

LoungeChat 0.2.1
================

### Enhancements:
* **Guest webchat (`/public`):** a KiwiIRC-style public mode next to the
  bouncer (now at `/private`; `/` goes to whichever is on). Guests pick a
  nick, optionally log in with SASL, and their **browser connects straight
  to the network over WebSocket**, so the ircd sees their own IP without
  WEBIRC. Same interface as the bouncer; nothing is kept on the server, and
  settings stay in the browser. Guest uploads are on by default with their
  own limits (24 h, 10 MB per file, 50 MB per IP), and `[private] enabled =
  false` makes an instance guest-only. See CONFIG.md.
  Tested on the UnrealIRCd network (`wss://irc.unrealircd.org`). Guests
  follow the network's `CLIENTTAGDENY` like the bouncer does (no react button
  where reactions are blocked), and WHOIS idle times read as in WeeChat.
* **Guest webchat on any network:** a `[[public.networks]]` with a plain host
  (`irc.example.org`) connects through LoungeChat with WEBIRC, for networks
  without WebSocket or with a self-signed certificate. It needs a `[[webirc]]`
  block, or `shared_ip = true` (guests then share the server's IP). It reaches
  only the networks in the config, and is limited per IP
  (`relay_max_per_ip`). `wss://` hosts still connect straight from the browser.
* **Guest idents** are a hash of the guest's IP (an IPv6 `/64`), like
  `g3k7x2ab9`, so ops can recognise and ban one guest.
* **Guest chat says why it can't connect:** an expired, self-signed or
  mismatched certificate (with a link to accept it), a site the network
  doesn't allow, or no answer.
* **`/slap <nick>`** sends a random phrase as an action, for accounts and
  guests. Admins can use their own phrases and word lists from a TOML file
  (`[slap] file`, re-read when it changes; start from `examples/slaps.toml`).
  Also in a nick's menu as **Slap**.
* **Never highlight from:** nicks or masks whose channel messages never
  highlight you (Settings → Notifications, or a nick's menu).
* **Network locking:** with `[networks] lock = true`, users can only connect
  to the networks listed under `[[networks.allowed]]`. The form shows a
  dropdown of those networks; server, port and TLS come from the admin's
  list and can't be changed (checked on the server, not only hidden).
  Everything else (nick, identity, SASL, certificate, perform…) stays
  editable. Existing networks that aren't on the list don't connect, and
  ones that are follow the admin's server if it changes. See CONFIG.md.
* **Tighter preview cards:** a picture or video card is as wide as the media
  (a long file name gets "…", full name and size on hover), and in the
  Extended layout cards line up under the message text instead of far to
  the right.
  A video's enlarge button sits on the video, faint until you hover it.
  Several previews sit side by side and wrap, like words, instead of one
  under the other: about 4-5 pictures per row on a desktop, 2 on a phone.
* **Attached IRC clients get the network's own IRCv3 capabilities:**
  LoungeChat's own are always offered. `away-notify`, `account-tag`,
  `setname`, `invite-notify`, `standard-replies`, `extended-monitor` and the
  others are relayed only when the network has them, with `CAP NEW`/`CAP DEL`
  to `cap-notify` clients when that changes. See IRC-CLIENTS.md.
* **Invites** show as "X invited you to #chan" in the server buffer
  (highlighted) instead of a raw line, and, on networks with
  `invite-notify`, invites to others show in the channel.
* **IRCCloud notification sound:** Settings → Notifications can play
  IRCCloud's alert sound instead of LoungeChat's beep, at the same volume
  choices. The file comes from IRCCloud's Android app (Apache-2.0) and is
  served by LoungeChat. Requested by a user.
* **Away users fade** (in italics) in the user list, as in IRCCloud (hover says
  "(away)"), from the WHOX query on join and IRCv3 `away-notify`.
* Hovering a message shows a **reply arrow** on the right, next to the
  time (beside the reaction smiley), as in IRCCloud, instead of a bubble in
  the left margin.
* **Cloud Dawn** theme: IRCCloud's light theme (white and blue), with its
  colours from IRCCloud's Android app (Apache-2.0). Requested by a user.
* **Alt+↑ / Alt+↓** go to the previous / next channel or query in the
  sidebar's order, as in TheLounge (collapsed networks are skipped).
* **Reactions** (IRCv3 `+draft/react`/`+draft/unreact`): chips under a
  message, like `👍 3`, with who reacted on hover; click one to add or take
  back yours. Hover a message for the smiley button and a quick picker.
  Reactions are stored (new `reactions` table on upgrade) and shown on older
  messages too. Needs a network that passes the tag (not every
  `CLIENTTAGDENY` does). As in IRCCloud's clients, the react button is
  hidden where `CLIENTTAGDENY` blocks `draft/react` (UnrealIRCd has no
  module for it), and starting a thread where both reply tags are blocked.
* Hovering a nick in the user list shows `nick (user@host)`, as IRCCloud does.
* **Reply threads** (IRCv3 `+draft/reply`), IRCCloud style: messages in a
  thread get a speech bubble in the margin; click it for the *Thread from
  #channel* panel, with its own input to reply. Hover any message for the
  bubble to start a thread. *Collapse threads* (Settings → Appearance, or the
  panel) keeps replies out of the channel and shows "3 replies: Fox, Teco"
  under the original instead. Replies are stored, so threads survive
  restarts. The database gets two columns on upgrade.
* **WHOIS replies** (Settings → General): *Popup* (default, IRCCloud
  style: name and account, mask, server, bot/secure, channels grouped by
  rank, clickable, idle time), *Query* (the lines go to a query with that
  person, TheLounge style) or *Server buffer* (WeeChat style). They no longer
  fill the channel you typed `/whois` in.
* `loungechat -v` prints the version, like `-version` and `version`
  already did. All three are now listed in the help.
* **Reply routing for IRC clients** (like ZNC's route_replies): the replies
  to a client's queries (`WHO`, `MODE #chan`, ban lists, `NAMES`, `TOPIC`,
  `WHOIS`, `WHOWAS`, `LIST`, `USERHOST`, `ISON`, `LUSERS`, `MOTD`, `TIME`,
  `LINKS`, `MAP`) go to that client only. They no longer show up in the web
  interface's server buffer or in other attached clients; WeeChat's `WHO`
  and `MODE` on every attach used to.
* `/lusers` and `/motd` from an attached client now get an answer.
* Clicking the Settings or Help icon again closes it.
* **IRCCloud-style messages:**
  * Nicks carry their channel rank symbol (`~ & @ % +`) in the rank's
    colour, in messages, the user list and before your nick in the input.
  * A small `BOT` badge for bots (IRCv3 bot mode), as in IRCCloud, found with a
    WHOX query on join and from the `bot` message tag.
  * **Nick card:** a nick's menu starts with their picture (when they have
    one), nick, real name, user@host and account, and ends with a *Send a
    message* box.
  * Extended layout: a bigger avatar beside the name, with the messages
    lined up under it. In a long run of messages the avatar stays in view
    while you scroll through them.
  * Condensed joins/parts/quits name people, `→ moonlight joined ← Bruno43
    quit ↔ hugo popped in`, and no longer split someone's run of messages.
  * *Timestamps: Left/Right* in Settings → Appearance.
* **Font size** for messages, the user list and the input (12–20 px), in
  Settings → Appearance.
* **User list grouped by rank**, IRCCloud style (as in ptirc-webchat):
  owners, admins, ops, halfops, voiced and members under coloured headers
  with their count. *Group users by rank* in Settings → Appearance turns it
  back into one list.
* **Copying messages** across lines gives one line per message,
  `12:34 <nick> text`, also in the Extended layout (where the nick has its
  own row) and without preview cards. Selecting inside one message copies
  just that text, as before.
* **Avatar shape:** round or square, in Settings → Appearance.
* **IRCCloud avatars:** IRCCloud users' own pictures, found from their
  `uid`/`sid` ident, with *Show IRCCloud avatars* in Settings → Appearance.
  Off by default: anyone can fake such an ident, so on networks that don't
  kill fake IRCCloud idents a picture may not be the person's. Metadata
  avatars take precedence, but one that fails to load gives way to the
  IRCCloud picture.
* Builds between releases are versioned as the next release plus `-git`
  and the commit, e.g. `v0.2.1-git+b10d984` instead of `v0.2.0-1-gb10d984`.
  The next version comes from the first heading of this file.

* `[identd] ident = "id"`: users connect as `lc<user id>`, IRCCloud-style.
  Their avatar is served at `/avatar-redirect/<id>`, and other LoungeChat
  users on the instance see it automatically (`~lc<n>` counts too).

* **Settings → Users** shows each user's avatar. Admins can set or remove
  it (the file is deleted and the avatar unset on every network) and
  **lock** it so the user can't upload or remove one themselves, e.g. after
  repeated inappropriate pictures.

* Missing directories are created on startup (the SQLite database's
  folder, uploads and avatars), with a log line for each, so a fresh
  install doesn't need any `mkdir` first.

* `examples/certbot-loungechat.sh`: a certbot deploy hook that copies the
  renewed certificate to where the IRC listener reads it, owned by the
  LoungeChat user (see IRC-CLIENTS.md).

* Part and quit lines show the user's `user@host`, like WeeChat:
  `<-- nick (user@host) quit (reason)`.
* Message menu: right-click a message, or long-press it on a phone, for
  `nick (user@host)` on top, Copy link / Share link for its links, Reply in
  thread, React, Select text (to copy part of it on a phone) and Quote (puts
  `[time] <nick> text` in the input box).
* A red "New messages" line shows where you stopped reading.
* Guest mode: with "I have an account" ticked, the Account field may stay
  empty and your nick is used, so most people only type the password.
* "User information" in the nick and query menus asks the user's own server
  (`WHOIS nick nick`), so idle and sign-on time show for remote users too.
* The session cookie is marked `Secure` whenever the page was reached over
  HTTPS, even if `secure_cookies` was left off.
* Passwords must now be at least 8 characters (was 6). Existing passwords
  keep working.
* At most 16 media-proxy requests and 3 uploads in flight per IP (IPv6 /64)
  at once; idle HTTP keep-alive connections close after 2 minutes.
* `[public] upload_ttl`, `upload_max_mb` and `upload_quota_mb` must be more
  than 0 when guest uploads are on; LoungeChat refuses to start otherwise.
* Docs: plugins run as LoungeChat's OS user (the API limits are not a
  sandbox); with `ident = "id"`, log in to bouncers with SASL.
* **Code formatting:** like IRCCloud, text between `backticks` shows as inline code and ```triple backticks``` as a code block (Settings → Appearance → Show code formatting, on by default). Only the display changes.
* **Message menu:** Copy message is back (`[12:34] <nick> text`), and Quote now puts `> <nick> text` in the input box, like IRCCloud.

* **Languages:** the interface can now be translated, starting with English (US) and Portuguese (Portugal). Pick it in Settings → General → Language (per device; the browser's language by default). LoungeChat's own lines ("Connecting to…", ignore and PM blocker messages, errors) are shown in each user's language; anything from the IRC server stays as sent. New guide: docs/TRANSLATING.md.
* **Network order:** drag networks in the sidebar, or Move up / Move down
  in a network's menu. The order is saved with the account.
* **Raw buffer:** like WeeChat's `/server raw`: **Raw buffer** in a
  network's menu (or `/server raw`) adds a buffer below the network with the
  IRC lines sent and received while it's open (passwords hidden, nothing
  saved), and an input line for raw lines. For any account, to help with
  debugging.
* **Host and login changes** (IRCv3 `chghost` and `account-notify`) show
  in the channels you share with that person, like WeeChat: "alice
  (~a@old.host) changed host to ~a@new.cloak", "alice is now logged in as
  Alice", "alice logged out of their account". They follow the join/part
  setting (condensed: "2 host changes", "1 login change"). For accounts and
  guests.
* **Your own quit in the channels:** when LoungeChat quits a network
  (shutting down, `/disconnect`, a reconnect), each channel you were in shows
  "you quit (reason)" like everyone else saw, not only the server buffer.
* **Part and quit messages** (Settings → General → Leaving): the reasons
  sent when you leave a channel or a network without typing one. The quit
  message is also used when a network is removed or LoungeChat restarts.
* **Plain-text logs** (`[logs] text = true`): every account's chat is also
  written to `logs/<account>/<network>/<channel>/YYYY-MM-DD.log`, like
  TheLounge's text storage, with IRCCloud-style lines
  (`16:59:53 <@nick> message`). Off by default; see CONFIG.md. Lines still
  queued when LoungeChat stops are written before it exits.
* **Copying lines** gives the same format, `16:59:53 <@nick> message`, in
  both layouts: in Extended, selecting a whole message copies the full line;
  part of one message still copies just that part.

* **TLS at a glance**: a shield after each network's name, and its colour:
  green with a check for TLS, yellow with an exclamation mark for TLS with
  certificate checks skipped, red with an x for plaintext. While connecting
  or waiting to reconnect, spinning arrows take its place; when disconnected,
  a grey unplugged icon (and grey name, no longer red) (suggested by Koragg).
* **Real names in the Extended layout**: the sender's real name is shown
  dimmed beside the nick, IRCCloud style, once the network has told
  LoungeChat (on join with extended-join, WHO, WHOIS or SETNAME). Settings →
  Appearance → Show real names turns it off (suggested by Koragg).
* **IRC operator badge**: a small shield after an IRC operator's nick in the
  user list and on their nick card, from LoungeChat's WHO on join (the `*`
  flag), WHOIS (313) and the IRCv3 `draft/oper` message tag (oper-tag, e.g.
  the third/oper-tag module for UnrealIRCd). Networks with an oper prefix
  (`!`, e.g. InspIRCd's operprefix) list them in their own
  "Opers" group, at the top, in magenta (suggested by Koragg).
* **Unread counts setting**: show the numbers in the sidebar for all
  channels, not for muted ones, as dots (a coloured dot for mentions, as
  TheLounge's custom-CSS recipe does), or none, which looks like IRCCloud:
  unread channels get a bar on the left, mentions keep their number
  (suggested by Koragg).
* **Network icons**: a network that advertises its icon (IRCv3
  `draft/ICON`, e.g. UnrealIRCd's `set::network-icon`) shows it, text-sized,
  before its name in the sidebar. Loaded through the image proxy; SVG icons
  aren't shown (suggested by Koragg).
* The LoungeChat logo now has its icon before the name, in the sidebar and
  on the sign-in pages; with custom branding, the admin's icon is used, or
  LoungeChat's when none is set (`[icon] Network Webchat`).

* `/umode [modes]`: shows or sets your own user modes, like `/mode
  <your nick>` (suggested by Koragg).

* Extended layout: /me actions are one line like IRCCloud: small avatar,
  — nick, then the action in italics (suggested by Koragg).

* Settings → Files lists your files on this server ("On this
  server": size, date, expiry, quota used) with Copy link, Delete and
  Delete all, like IRCCloud's file manager (suggested by Koragg).

* Nick completion (Tab and the @ list) offers whoever spoke last first,
  then everyone else alphabetically, your own nick last.

* `systemctl reload loungechat` (SIGHUP) re-reads config.toml: the IRC
  listener, guest mode, uploads limits, retention, logs, branding and more
  apply at once; the log names anything that still needs a restart
  (suggested by Koragg). The example systemd units gain `ExecReload=`.

* Long pastes sent as a file get their own name (`paste-k3x9q2.txt`)
  instead of always `paste.txt`.

* Network form: typing port 6697 or 443 ticks "Use secure connection
  (TLS)", 6667 unticks it (suggested by Koragg).

* Fun: "comic sans" in a message is shown in Comic Sans (as in IRCCloud),
  and `/tableflip`, `/unflip` and `/lenny` send the classic emoticons. The effect can
  be turned off: Settings → Appearance → Fun text effects (suggested by
  Koragg).

* The server buffer gets the "New messages" line too, above what arrived
  since you last looked (notices, WHOIS and command replies).

* Up/Down in the message box recall what you sent in that buffer only,
  like WeeChat, instead of one history for every buffer (Koragg).

* Per-network **fallback encoding** for lines that aren't UTF-8 (e.g.
  Turkish Windows-1254 on Zurna.NET), with an option to also send in it.
  Before, those letters showed as `�`.
* Very dark mIRC text colours (navy, black, maroon…) are lifted on dark
  themes so they stay readable; text with its own background colour is
  left as sent.

* Nicks typed or completed in the message box, and nicks mentioned in
  messages, are shown in their nick colour, like IRCCloud (follows the
  "Coloured nicks" setting); a mentioned nick opens its menu on click.

* A private chat with someone you ignore is marked: struck-through name
  with an eye icon in the sidebar and an "Ignored" tag in the header
  (suggested by Koragg).

* While typing a command (first character `/`), the nick button in the
  message box is hidden, like IRCCloud, so a stray space before the `/`
  shows (suggested by Koragg).

* Message lines starting with "> " are shown as quotes, with a bar instead of the ">" (IRCCloud style). Display only: other clients still see the "> ".

### Fixes:

* "User information" on a nick that's no longer online showed nothing; it
  now shows "No such nick", like `/whois` (reported by Koragg).

* Scrolling up into older messages could jump far back (up to a day) as
  they loaded; the line you were reading now stays in place.

* `/cap ls` and `/cap list` showed nothing; the answer now appears in the
  server buffer (reported by Koragg). `/cap` works as in WeeChat: alone it
  lists what the server supports and what is enabled; `ls`, `list`, `req <caps>` (`-cap` to drop
  one) and `end`, with ACK/NAK shown. CAP NEW and DEL from the server are
  shown too.

* Rejoining many channels on connect sent one JOIN per channel at once,
  which got users with lots of channels killed for "Excess Flood" (Libera).
  Channels are now joined several per line (Koragg).

* Channel names in messages are clickable only for the network's own
  channel types (ISUPPORT CHANTYPES): `&chan` isn't a link on UnrealIRCd,
  and `+chan` is one where the network has `+` channels (Koragg).

* Video and audio previews over 25 MB failed ("no video with supported
  format"): the proxy now streams them in 8 MB ranges, any size.

* Avatars and previews from port 9000 (LoungeChat's default, without a
  reverse proxy) load through the image proxy instead of failing with 502.

* Your own nick changes now show in the server buffer too, not only in
  channels and private chats (reported by I_Am_Smart).

* Quiet networks (OFTC and others that ping rarely) were dropped every
  4 minutes as a "ping timeout", and WebSocket networks every few minutes
  after that. LoungeChat now pings the server itself
  after `[upstream] ping_interval` (default 90 s) of silence and only gives
  up if that goes unanswered (reported by Koragg).

* Colour picker: picking a text colour and then a background (or the other
  way round) combines them; the second pick used to reset the first.

* Setting yourself as a bot (`/umode +B`, ISUPPORT `BOT`) or opering up now
  shows your own badge at once; `-B` / `-o` remove it.

* Sidebar: channels you're not actually in (banned, kicked, join failed)
  and every channel of a disconnected network are greyed out; until now a
  failed join looked like a joined channel (reported by Koragg).
* Sidebar: channels sort like IRCCloud: the ones you're in first, then by
  name ignoring the channel-type prefix (#, &, + …). A network whose last
  connection failed shows red while it retries.

* A saved server, SASL or services password can now be removed when editing
  a network ("Clear password"); an empty box keeps it (reported by Koragg).
  Password boxes also get an eye button that shows what you typed or, for
  a saved password, fetches and shows it.
* Changing a network's server or SASL password no longer reconnects it;
  the new one is used at the next connection (reported by Koragg).

* Auto-away set you away and back again seconds apart after a LoungeChat
  restart (networks reconnect before the browsers do) or a tab reload. It
  now waits a minute with nobody attached, and only undoes an away it set
  itself (reported by Koragg).
* Messages and actions sent only to a channel's ops or voiced (`@#chan`,
  `+#chan`: STATUSMSG) looked like ordinary channel messages; they're now
  marked IRCCloud-style with the rank they were sent to (`@Ops`,
  `+Voiced`, in its colour), and so are such notices. `/msg @#chan …` on servers
  without echo-message no longer opens a private window named "@#chan".
* A cleared topic showed as "changed the topic to:" with nothing after it;
  it now reads "cleared the topic". `/topic -clear` clears it (as in
  WeeChat), and so does emptying the topic in the channel header.
* A channel's URL (numeric 328, sent on join by DALnet and others) went to
  the server buffer; it's now shown in the channel (reported by Koragg).
* Ignoring someone no longer hides their joins, parts, quits, nick changes,
  kicks, modes and topic changes; it hides what they say (messages,
  notices, actions, CTCPs, invites, typing) (suggested by Koragg).
* The emoji picker was empty on instances served over plain `http://`
  (other than localhost): static files now carry an ETag, so the picker no
  longer needs `crypto.subtle`, which browsers only offer over HTTPS
  (reported by Koragg).
* Changing a network's real name no longer reconnects on servers with IRCv3
  setname; it is sent with SETNAME instead (reported by Koragg).
* `lc<id>` idents (`[identd] ident = "id"`) no longer give anyone this
  instance's user's avatar: another LoungeChat's `lc1`, or anyone choosing
  that ident, showed user 1's picture. The ident is now believed only when
  the nick is that user's live nick on the same server (guests too).
* Uploaded avatars with a transparent background keep it (saved as PNG)
  instead of getting a white one; other pictures are still saved as JPEG.
* Quit reasons reach the network: LoungeChat closed the connection right
  after sending `QUIT`, so others often saw "Connection closed" instead of
  the reason. It now lets the server close it (2 seconds at most).
* Menus opened near the right edge aren't cut off, and Escape and the arrow
  keys work in them right away.
* The **New messages** marker is centred, like the date line.
* Guest chat follows the custom highlight words and exceptions in Settings.
* Guest chat shows IRCCloud avatars too (the setting was there, but did
  nothing), and those of LoungeChat accounts with an `lc<id>` ident.
* CONFIG.md and `config.example.toml` explain who connects to the IRC network
  in each mode, and what that means for self-signed certificates
  (`tls_insecure`), IPs and WEBIRC. The example config's comments are clearer.
* The **Auto** theme switches between Light and Dark (it was Lounge and Lounge
  Dark).
* The guest page's Connect button and account link are translated.
* A read marker can only point at a line of its own buffer (a crafted id of
  another user's message could reveal when it was sent).
* Ignored users could still highlight you (and send a push) with INVITE.
* Locked networks: the WEBIRC hostname was looked up before the network's
  host was filled in, so it was missing.
* Attached IRC clients could silently lose capabilities (away-notify,
  multi-prefix…) when they reattached while the network was reconnecting.
  `CAP LS 302` now also counts as cap-notify.
* Guest page: the `[public] nick` pattern was ignored on a first visit.
* Guest mode: a taken nick no longer loops on NICK until the server drops
  the connection when the network's NICKLEN is short.
* Guest mode: backslashes in reply/react tag values are escaped.
* WHOIS in popup mode no longer also prints every line in the server buffer
  (like IRCCloud); the "Server buffer" choice is now "Popup + server buffer".
* On phones, a long-press with the keyboard open now opens the message menu
  on the first try (Chrome's own long-press closed the keyboard and lost it).
* The Select text dialog had no background.
* The `@` nick popup (handy on phones) adds the nick postfix (`:` by
  default) when the nick starts the line, like Tab does.
* Copying across a collapsed group of joins/parts/modes now includes its
  summary line (e.g. `-- → nick joined, 2 modes set`); expanded groups copy
  each line.
* 265/266 (local and global users) no longer repeat their counts before the
  text on UnrealIRCd, Solanum and Ergo (InspIRCd already sent text only).
* Guest chat: history played back on joining a `+H` channel now sits above
  your join line instead of after it.
* Hovering a message in the Extended layout hid the avatar beside it.
* Attached clients were offered `invite-notify`, `setname` and
  `account-tag` but LoungeChat never requested them from the network, so
  those events never arrived.
* Phones: the screen flickered while typing once the message wrapped to a
  second line. The input is now sized by the browser (`field-sizing`)
  instead of being collapsed and measured on every keystroke.
* Phones: typing could scroll the channel up a little, so the newest
  lines slipped behind the input. Only your own scrolling (touch, wheel,
  keys, scrollbar) now moves the list off the bottom.
* Phones: the on-screen keyboard pushed the channel header off the screen
  and covered the bottom of the input (Chrome/Brave on Android scroll the page
  instead of resizing it). The page now shrinks above the keyboard.
* Phones: the nick button hides while you type, so the message gets the
  input's full width, as in IRCCloud.
* Only the first 3 links of a message could open a preview: the caret on
  the 4th and later did nothing. Up to 10 can be opened now; auto-expand
  still opens only the first 3.
* The reply and react buttons that show on hover covered the end of a
  message's first row, hiding a link's preview caret there. They now float
  just above the line.
* Your own `/away` didn't fade your nick in the user list: servers send no
  away-notify about yourself, so the away replies (305/306) are used too.
* A line without a sender (some server notices) crashed the page while
  drawing its avatar or nick colour, leaving the view stuck on that buffer
  (seen when moving with Alt+↑/↓ through server buffers).
* IRCCloud avatars set through metadata (with a `{size}` placeholder in the
  URL) failed to load.
* Reply routing could hand LoungeChat's own WHOX query (bot flags, hosts) to
  an attached client that had a `WHO` pending, losing the BOT icons.
  `MODE #chan +be` from a client leaked the second list, and a `TOPIC` query
  on an ircd without `333` kept its route open for a minute.
* Tab-completing a nick in the middle of the line (e.g. before an upload
  link) no longer moves the cursor to the end of the line.
* Phones ignored *Timestamps: Right*: with it, the Extended layout on
  phones now matches the desktop (avatar column, messages under the nick,
  times on the right), and Compact puts the time at the right edge.
* No gap between a rank symbol and the nick in the Extended layout.
* The input's placeholder no longer wraps onto a second line on phones.
* The user list no longer scrolls sideways: long nicks end in "…", with
  the full nick on hover.
* Reconnects and restarts no longer repeat `Topic:` and `Topic set by` in
  every channel: the last topic shown is saved, so they appear again only
  when the topic changed while LoungeChat was away (after upgrading, once
  more per channel). Your own rejoin is still shown, as confirmation.
* After a restart the user list could stay at 0 users until it was closed
  and opened again.
* A network you disconnected (Disconnect, Cancel connecting or
  `/disconnect`) stays disconnected after a restart, until you connect it
  again.
* Your own avatar could be missing from Settings → Account while still
  showing in chat, when it was saved under another host name or `http://`.
* `MARKREAD` is sent before the end of the user list (366) as the
  read-marker spec requires, also for channels joined after a client
  attached, which got none before.

LoungeChat 0.2.0
================

This release is mostly about connecting reliably to networks with many
servers behind one name (like Undernet), CertFP, notifications and phones.

Upgrading: pull, run `make` and restart. The database is upgraded
automatically on start (one new column). No config changes are needed, but
see *Changes* about upload hosts.

### Enhancements:
* **Server addresses:** when a server name resolves to several addresses
  (`irc.libera.chat`, `irc6.undernet.org`…):
  * Each reconnect tries the next address, alternating IPv6 and IPv4 with a
    6 s timeout per address, so a broken address family costs one short wait.
  * The address that sent the welcome is saved and tried first on every
    reconnect and after a restart. The others are tried only when it fails.
  * A server that never sends the welcome is dropped after 2 minutes and
    the next address is tried. That leaves room for slow auth checks
    (Undernet takes 30-90 s).
  * The certificate is still checked against the name you entered, not
    the IP.
  * "Connected to" shows which address was used.
* **Cancel connecting** in the network menu, while connecting or waiting to
  reconnect.
* **`/join` switches to the channel**, also from the Join dialog.
* **Skip certificate verification** per network, for servers with
  self-signed certificates.
* **CertFP:**
  * The client certificate is always sent when the server asks for one,
    even when its request names CAs the certificate doesn't match.
  * A warning when the server doesn't ask for a certificate at all, e.g.
    an UnrealIRCd port with `no-client-certificate` (common on WebSocket
    ports). CertFP and SASL EXTERNAL can't work on such a port.
* **Typing notifications (IRCv3):** "X is typing…" under the input, and
  your own typing is shared. A *Share typing status* setting turns both off.
* **Phones:** swipe right for the channel list, left for the user list; tap
  outside to close.
* **Previews:** click a picture, or a video's expand button, for a
  full-size viewer. Esc, a click outside, ✕ or a swipe down closes it.
  *Open* still opens a new tab.
* **Notifications:**
  * Also for buffers you're not looking at, not only when the tab is hidden.
  * They close after a time you choose (or never).
  * The unread counter turns red when it has a highlight.
  * The sound is louder, with Quiet, Normal and Loud.
  * Android shows a proper badge icon instead of a blank square.
  * Brave's disabled push service is explained instead of showing a raw
    error.
* **Topics:** shown in the channel on join ("No topic is set" when empty),
  with "Topic set by X on <date>".
* **Disconnect reasons** are readable: closed by LoungeChat, server closed
  the connection, timeout, reset.
* **The Help window** links to the project on GitHub.

### Changes:
* A nick you pick with `/nick` becomes the network's nick and is used again
  after a restart. Forced renames (nick in use, services' Guest nick) are
  not saved.
* Topic lines are shown on the first join, on `/topic` and when the topic
  changes, not again on every rejoin after a reconnect.
* **Upload hosts:** 0x0.st and x0.at are down, and envs.sh is now a parked
  domain that redirects visitors to ads. They were removed from the docs
  and the example config. The `0x0` type stays, for self-hosted
  single_php_filehost or compatible hosts. **If your config has a provider
  pointing at one of them, remove it:** whoever owns envs.sh now could
  receive your users' files.
* Fetched history that is already past `retention` is no longer stored,
  then pruned and fetched again on every connect.

### Fixes:
* The server buffer's unread count didn't clear after a reconnect.
* History arriving in a background tab marked the buffer read.
* Saving the network form undid a `/nick` made after the form was opened.
* The server and SASL password fields said "(unchanged)" even when no
  password was set.
* Typing notifications were printed as raw lines in the server buffer.
* Typing on `@#channel` targets didn't show in the channel.
* `keep_lines = 0` still kept one expired history line.

### Documentation:
* INSTALL: running as a systemd user service (lingering, ports without root,
  identd via oidentd), and reverse proxy setups for Apache (step by step
  with certbot), nginx and Caddy, with HTTP→HTTPS redirects.
* User guide: networks without SASL (Undernet's LoC in the server password,
  services passwords), server addresses, Cancel connecting.
* This changelog.

LoungeChat 0.1.0
================

First public release.
