# User guide

LoungeChat keeps your IRC networks connected while you're away. Close the
tab, come back later, and everything said in the meantime is there.

## Guest chat

If the server offers it, `/public` is a guest webchat: pick a nick (and tick
**I have an account** to log in to your services account; leave Account empty
to use your nick, so only the password is needed), and you're
connected, directly or through the LoungeChat server (the page says which).
If your browser can't connect, the chat says why. Nothing is kept once you
close the tab (the browser asks first, except on iPhones), and files you send are deleted after a day (the page says
how long). The rest of this guide applies too, except what needs an account:
push notifications, the PM blocker and the ignore list. Search and the
highlights list (the **@** button) only cover the time the page is open;
search looks through the last 2,000 lines of each conversation.

With more than one network on offer, the **+** at the bottom of the channel
list connects you to another one, with its own nick and account. If a network
drops, `/connect` or **Connect** in its menu brings it back, with the
channels you were in. **Disconnect** and **Remove** are there too.

## Networks

Add one with the **+** at the bottom of the sidebar. The form has four panes:

- **Connection:** name, server, port, TLS (with **Skip server certificate
  verification** for servers with a self-signed certificate). A `ws://` or `wss://` URL as the
  server connects over WebSocket (`wss://` = TLS). Enter `wss://host` or
  `wss://host/path`, without a port; the port goes in the Port box.
  **Fallback encoding** decodes lines that aren't UTF-8 (old clients
  sending their local character set, e.g. Turkish Windows-1254); UTF-8
  lines are always read as UTF-8. Default: Western European
  (Windows-1252). **Also send in this encoding** is only for networks where
  everyone uses it.
- **Identity:** nick, username, real name, server password, SASL account and
  password, and a **services password** used with `/NS IDENTIFY` on
  networks without SASL. **Client certificate:** generate one (the form
  shows its fingerprints and the `/NS CERT ADD` hint) or upload a `.pem`
  with certificate and unencrypted key concatenated, as ZNC uses. With a
  certificate, SASL EXTERNAL is tried first.
- **On connect:** **Perform** (commands run after connecting, one per line;
  `/commands` as typed, other lines sent raw, `$nick` = your current nick),
  **join delay** (seconds to wait before joining channels, e.g. until your
  cloak is set), and **rejoin after kick**.
- **Blocked users:** the PM blocker for this network (below).

**Order:** drag a network by its name in the sidebar, or pick **Reorder
networks…** in its menu (right-click, or long-press on a phone) and drag them
by the handle, or use the arrow keys there. The order is saved with your account,
so every device shows the same.

**Shield:** the shield after a network's name shows how LoungeChat talks to
it: green with a check for TLS, yellow with an exclamation mark for TLS
with **Skip server certificate verification** on, red with an x for
plaintext. While connecting or waiting to reconnect it's replaced by
spinning arrows, and by a grey unplugged icon when disconnected.

**Icon:** networks that advertise an icon (IRCv3 `draft/ICON`) show it
before their name.

**Raw buffer:** **Raw buffer** in a network's right-click menu (or
`/server raw` in one of its buffers, as in WeeChat) adds a **raw** buffer
right below the network. It shows the IRC lines sent (`>>`) and received
(`<<`) while it's open, for debugging. It exists only in that browser tab:
nothing is saved, and closing it (its **×**) stops it. Passwords (`PASS`,
SASL, `OPER`, `/NS IDENTIFY` and the like) show as `***`; its input line
sends raw lines like `/quote`. **Pause**, **Copy** and **Clear** work on
what's shown.

If your admin locked the networks, the Connection pane shows a **Network**
dropdown instead of name, server, port and TLS; everything else is yours to
set.

### Networks without SASL

- **Undernet** has no SASL; its Login on Connect (LoC) uses the server
  password instead. Leave SASL empty and set **Password** (Connection pane)
  to one of:
  - `+x! username password`: connect only when X is online, and hide your
    IP.
  - `-x! username password`: connect anytime and log in if possible, but
    don't hide your IP.
  - `-!+x username password`: always connect, even if X is offline, and
    hide your IP (`+x`) only if possible.
- **Networks with services but no SASL** (ircd-hybrid and others): leave
  SASL empty and fill in the **services password**. LoungeChat sends
  `/NS IDENTIFY` after connecting.

Right-click a network for Edit, Join a channel, List all channels,
Connect/Disconnect (**Cancel connecting** while it's still connecting or
waiting to reconnect), Mute, Ignored users, Blocked users and Remove.
A network you disconnect stays disconnected, also after LoungeChat restarts,
until you connect it again.

When a server name has several addresses (like `irc.libera.chat` or
`irc6.undernet.org`), LoungeChat goes back to the address that worked last
time, also after a restart. It only tries the others when that one fails to
connect or never sends the welcome. The certificate is still checked against
the server name you entered.

A nick you pick with `/nick` (here or from an IRC client) becomes the
network's nick, so it's used again after a restart. Forced renames (nick in
use, services' Guest nick) are not saved.

If your nick is taken when connecting, LoungeChat uses another one and takes
yours back when it becomes free. If services force a nick change on you, it
stops trying until the next reconnect, so it doesn't fight a ghost.

## Channels and queries

Right-click (or click) a channel, query or nick for their menus: topic,
ban list, clear history, mute, leave; user information, direct message,
slap, never highlight, op/voice/kick for the modes you're allowed to set,
ignore. A nick's menu
starts with a card (their picture when they have one, real name,
user@host, account) and ends with **Send a message**. **Shift+right-click**
gives the browser's own menu.

`#channels` in messages are clickable. The user list has a search box.
On phones, **swipe right** for the channel list and **swipe left** for the
user list; tap outside to close them.
**Pin to top** (in a channel's or query's menu) keeps it above the others in
its network, in the order you pinned them.

The **?** button at the bottom of the sidebar opens Help: keyboard
shortcuts, every command and the version.

### Downloading your logs

**Download logs…** in a network's menu prepares its logs, or those of all your
networks; **Settings → Account → Download my logs** does the same for any
network you pick. You get a ZIP of the history it has stored, with a
folder per network and a file per channel and conversation. You can close the
page meanwhile, or prepare several. Preparing the same choice again replaces
its old ZIP. Dates and times are in your browser's time zone.

When a ZIP is ready, LoungeChat shows it in a dialog. If you're not looking
at LoungeChat you also get a browser notification, or a push notification
on devices that have them on (**Settings → Notifications**).

A ZIP stays there for 24 hours, or an hour after you've downloaded it, unless
you delete it sooner. It also goes at once if you delete history it may
contain. Only you can download it, while signed in. History that was already
deleted isn't in it, and guests have none.

## Writing

- **Enter** sends, **Shift+Enter** adds a line (several lines go out as one
  message on networks with IRCv3 multiline, else one by one), **Tab** completes nicks,
  **↑/↓** recall what you sent (each conversation has its own list). What you
  haven't sent stays with its conversation, also after a reload, in this
  browser only. Lines that may hold a password aren't saved, and signing out
  deletes the rest. **Ctrl+K** jumps to any channel or query. **Alt+↑/↓** go to the previous/next one in the
  sidebar.
- **Autocomplete:** typing `/` at the start suggests commands with their
  usage, `@` suggests nicks in the channel, `#` your channels. ↑/↓ to pick,
  Tab or Enter to insert, Esc to close.
- **Nicks as you type:** on phones and tablets, matching nicks also show from
  the second letter of a word, without `@`; tap one to insert it. With a
  keyboard, ↓ goes into the list; until then Enter, Tab and ↑ work as usual.
  **Settings → Appearance → Suggest nicknames as you type** turns it on or off,
  separately on each device (off on computers at first). Symbols at the start of
  a nick don't matter: `ko` finds `[Koragg]`, with Tab and `@` too.
- Click your nick left of the input to change it.
- The **emoji** button (desktop) has an Emoticons tab with kaomoji.
- **Colours and formatting:** the palette button picks colours and
  bold/italic/underline/strike/monospace/reverse for the selection; **Keep
  for next messages** applies the style to everything you send until you
  press **Clear formatting**. The square with the red line removes only the
  colour from there on. Ctrl+B/I/U work too. **More colours** opens another 83; some
  older IRC clients only know the first 16 and show those differently, or not
  at all.
- **Long pastes** (more than 3 lines by default) offer to go out as a text
  file link instead of flooding the channel. Lines that do go out are
  paced, so you're not disconnected for flooding.

### Commands

| Command | |
|---|---|
| `/me <action>` | Action. |
| `/format <text>` | Sends the text with formatting: `__bold__` (or `**bold**`), `_italic_`, `~~strikethrough~~`, `` `monospace` `` and `\|\|spoiler\|\|` (black on black: click it to show or hide it). A backslash before a marker sends it as typed; markers inside a word, like `snake_case`, and in links are left alone. `/format /me …` works too. |
| `/boast` | Counts your networks, channels and private conversations and puts it in the message box, to edit or send. Only numbers, no names. |
| `/markall [-network]` | Marks all networks as read, or with `-network` only the one you're in. The same as in the network's menu. |
| `/slap <nick>` | Slap someone with a random phrase, sent as an action (in a private conversation, the nick is optional). |
| `/msg <nick> <text>`, `/query <nick>` (`/q`) | Private message; open a query. |
| `/notice <target> <text>` | Notice. |
| `/join <#chan> [key]` (`/j`), `/part [reason]` (`/leave`), `/close` | Channels. |
| `/topic [text \| -clear]`, `/mode …`, `/umode [modes]` (your own), `/invite <nick>`, `/kick <nick> [reason]` | |
| `/op`, `/deop`, `/voice`, `/devoice <nick…>` | |
| `/banlist`, `/list` | |
| `/whois <nick>` (`/wi`), `/wii <nick>` | User information; `/wii` asks their server too, for idle and sign-on time. In a query the nick can be left out. Where the reply goes is set in **Settings → General → WHOIS replies**: a popup only (default, like IRCCloud), a query with them, or the popup plus the lines in the server buffer. |
| `/away [message]`, `/ctcp <nick> <what>` | |
| `/nick <new>` | |
| `/ignore [mask] [duration] [#chan…]`, `/unignore <nick\|mask\|number>` | Ignore list; `/ignore` alone lists it. |
| `/allow [nick]`, `/unallow <nick>` | PM blocker allow list; `/allow` alone lists it. |
| `/quote <line>` (`/raw`) | Send a raw IRC line. |
| `/server raw` | Open the network's raw buffer (see Networks). |
| `/connect`, `/disconnect` (`/quit`) | |

Anything else is sent to the server as is, so `/ns identify`, `/cs op` and
similar work.

## Reply threads

On networks with IRCv3 message tags, replies (`+draft/reply`) are shown the
IRCCloud way: the original message and its replies get a speech bubble in the
margin. Click it to open **Thread from #channel** beside the chat, with the
whole thread and an input to reply in it. Hover any message and click the
reply arrow on the right to start a thread. **Collapse threads** (in the panel or **Settings →
Appearance**) hides replies from the channel; the original then shows "3
replies: Fox, Teco", which opens the thread.

## Reactions

On networks that pass IRCv3 reactions (`+draft/react`), reactions show as
chips under the message (`👍 3`); hover one to see who reacted, click it to
add or take back yours. Hover a message and click the smiley for a quick
picker.

## Message menu

Right-click a message, or long-press it on a phone. Like IRCCloud's Android
app, the menu starts with who said it (`nick (user@host)`), then **Copy link**
and **Share link…** for each link in it (Share only where the device has a
share sheet), then **Reply in thread**,
**React…**, **Select text**
(shows the message on its own so you can select part of it, with the phone's
usual handles), **Copy message** (copies `[12:34] <nick> text`) and **Quote** (puts `> <nick> text` in the input box, IRCCloud style, ready
to keep typing).

Text between `backticks` is shown as inline code and text between
```triple backticks``` as a code block, like IRCCloud. Only the display
changes; turn it off in Settings → Appearance → Show code formatting.
On a computer, links, pictures and selected text keep the browser's own
menu, and Shift+right-click always does.

## New messages line

When you open a buffer with unread lines, a red **New messages** line marks
where you stopped reading. It moves when you leave and come back.

## Search and highlights

The **magnifier** in the channel header (or **Ctrl+F**) searches this
channel, this network or everywhere (**Ctrl+Shift+F** starts with
everywhere). Add `from:nick` to limit it to one person. The **@** button
opens **Highlights**: every mention of you across all networks, newest
first. Click any result to jump to it with the lines around it; **Jump to
latest messages** takes you back.

When you scroll up in a channel, a **↓** button takes you back to the
bottom.

## Uploads

Upload with the paperclip button, by dragging files onto the window, or by
pasting: take a screenshot (Print Screen, or Win+Shift+S on Windows) and
press Ctrl+V in the message box. The link is inserted into the input.

By default files are stored on this server. If your admin set up other hosts
(Litterbox, Catbox, Jirafeau, their own filehost…), choose one in **Settings →
Files**, along with its options (how long to keep files, a
download password, one-time downloads…). Files you sent to other hosts are
listed there, with Delete where the host allows it. If a host is down, the
file is stored on this server instead and you're told.

Your files on this server are listed in the same place under **On this
server**, with how much of your quota they use: copy a link, **Delete** one,
or **Delete all**. A deleted file is gone at once, and links to it in chat
stop working.

## Previews

Links get a small ▸ after them; click it to see a preview (page title and
image, pictures, videos, audio, text files). Pictures and pages are fetched
by the server, so the sites never see your IP. Click a picture (or a video's
⤢ button) to see it full size; Esc, a click outside or a swipe down closes
it. **Open** opens the link in a new tab. **Settings → Appearance**:
auto-expand media and/or websites.

## PM blocker

Per network, from the network's menu (**Blocked users…**). When on, private
messages from people you haven't talked to are held back:

- only each person's **first** message is kept, so nobody can flood you;
- the channel you're looking at shows `nick tried to start a query with
  you: …` with a clickable `/allow nick` (at most once a minute per nick);
- they get an automatic reply once per connection, which you can edit or
  turn off: *"[Auto message] I'm using a PM blocker, {nick}. Please ask me
  on a channel to whitelist you"*.

In **Blocked users…**: **Accept** allows them and opens a query with their
first message; **Dismiss** drops it. The allow list is there too, with
Revoke.

## Ignore list

**Ignored users…** in the network menu, **Ignore user** in a nick's menu, or
`/ignore`. A rule is a nick, `nick!user@host` or `*!*@host` with `*` and `?`
wildcards (a nick is turned into `*!*@host` when the host is known), and can
be limited to some channels, expire, and carry a note.

Ignored messages are **stored but hidden**: a run of them shows as *"3
ignored messages · Show"*. They never count as unread, highlight or notify.
An ignore hides what someone says (messages, notices, actions, CTCPs,
invites, typing), not where they are: their joins, parts, quits, nick
changes, kicks, modes and topics stay visible. Ignored private messages go quietly
to the server buffer. **Settings → Appearance → Show ignored messages**
always shows them greyed out (handy for channel operators). They're also in
exports of your history, and in the plain-text logs if the admin turned
those on.

## Away

**Settings → General → Away:** *Set me away when I'm not connected* (off by
default) marks you away on every network while no browser or IRC client is
attached, with your own message, and back when one connects. It waits a
minute first, so reloading a tab or restarting LoungeChat doesn't show
others "away" and "back" seconds apart; an `/away` you set yourself is left
alone.

## Leaving

**Settings → General → Leaving → Part message** is the reason others see
when you leave a channel (`/part` without a reason, or **Leave** in the
channel's menu). Empty = your server's default, if it has one. A reason typed after `/part` wins.
**Quit message** is the one for leaving a network: `/quit` or `/disconnect`
without a reason, removing the network, and when the server running
LoungeChat restarts. Empty = your server's default, normally its name (and
"shutting down" on a restart).

## User list

The user list is grouped by rank (owners, admins, ops, halfops, voiced,
members), each group under a coloured header with its count. **Settings →
Appearance → Group users by rank** turns it back into one list.
Nicks show their highest rank symbol in the rank's colour, in the user
list, in messages and before your own nick in the input. Bots (IRCv3 bot
mode) get a small robot, IRC operators a small shield, and away users are faded and in italics.

## Avatars

Upload yours in **Settings → Account**; it's shown to others on networks that
support IRCv3 metadata. Other people's avatars show in messages and the user
list (people without one get a coloured initial). **Settings → Appearance →
Show avatars** turns them off, and **Avatar shape** picks round or square.
If an admin locked your avatar, **Settings → Account** shows it without the
upload and remove buttons.

IRCCloud users' own avatars are shown too; **Settings → Appearance → Show
IRCCloud avatars** turns them off. They load through LoungeChat, so IRCCloud
never sees who's looking. IRCCloud users are recognised by their
`uid`/`sid` ident, which anyone can fake, so on networks that don't kill fake
IRCCloud idents (PTirc does) a picture may not be the person's. An IRCv3
metadata avatar takes precedence; one that fails to load gives way to the
IRCCloud picture.

LoungeChat users work the same way when the admin sets `[identd] ident = "id"`:
they connect as `lc<id>`, and their profile picture shows up for other
LoungeChat users on the same instance automatically, with no setting. Since
anyone can pick that ident (and another instance's user 1 is `lc1` too),
LoungeChat only believes it when the nick on that server really is that
user of this instance right now; everyone else's avatars come from IRCv3
metadata, which LoungeChat always publishes where the network supports it.
Other webchats can show it from `/avatar-redirect/<id>` on the instance.

## Notifications and highlights

**Typing:** others see when you're typing and you see when they are (*"Fox is
typing…"* above the input), on networks that support IRCv3 client tags.
**Settings → General → Share typing status** turns both off.

**Settings → Notifications:** browser notifications (shown by the open page, for
channels and queries you're not looking at, even with the tab focused), how long they
stay on screen, sound (LoungeChat's beep or IRCCloud's) and its volume, notify for all messages. Extra **highlight words** and **exceptions** are applied by the
server, so they count even while you're away. Muted channels and networks
never notify. Invites only have the highlight colour, in the server tab: bots
spam them, so they don't notify.

**Never highlight from** stops chosen nicks from highlighting you in channels,
handy for bots that repeat your nick. It takes nicks or masks (`Duckie`,
`*bot`, `*!*@bots.example.org`), or use **Never highlight from them** in a
nick's menu. Their messages still show and count as unread, and private
messages still notify. To hide someone, use **Ignore user** instead.

**Push notifications on this device** reach you even when LoungeChat is
closed (needs HTTPS). In **Brave**, first enable *Use Google services for
push messaging* in `brave://settings/privacy` and restart Brave. Signing out
turns push off on that device; turn it on again after signing in.

While you're using LoungeChat, only the device you're on gets pushes, for the
conversations you're not looking at, so your phone stays quiet while you chat on
the computer. If that device has browser notifications on, you get those
instead, not both.

A push notification stays in your device's list until you open the channel or
private conversation it came from. Opening LoungeChat alone doesn't clear it:
you haven't read that message yet, and the notification is your reminder.
iPhones may keep them all until nothing is unread.

If you read it on another device, the notification goes away the next time you
open LoungeChat on this one, or when its next notification arrives. It can't go
right away: Apple only lets web apps receive a push if it shows a notification.

Push belongs to the login: it stops when you sign out on that device or end its
session from another one.

On an iPhone, the installed app's icon shows how many mentions and private
messages are unread. If you read them on another device, the number stays until
you open the app. Android shows its own dot instead, while a notification waits.

## Plugins

**Settings → Plugins** lists what your admin installed: what each can do,
its commands and settings. **Load**/**Unload** it for yourself (Global
plugins are always loaded), and pick **Networks** to limit it to some of
them: on the others it sees and does nothing.

## Appearance

**Settings → Appearance:** theme (Auto follows your system with Light or Dark; or pick Lounge, Light,
Dark, Teal, or Cloud with palettes, including IRCCloud's light Dawn),
message layout (**Extended** is the default, unless the admin chose another.
**Compact**: time, nick and message on one line, wrapping
under the avatar on phones; **Extended**: a header with avatar and nick, then
that person's messages underneath, grouped while they keep talking; joins and
quits in between don't break the group, and the avatar stays in view while
you scroll through a long group; **Show real names** adds the sender's real
name beside the nick, once the network has told LoungeChat), font
(**Default** or **Monospace** for messages, user list and input), font
size (12–20 px),
timestamps (left or right), link previews, status messages (show, condense, hide), unread counts in the sidebar (all, not
for muted channels, dots instead of numbers, or none, IRCCloud-style with a bar beside
unread channels; mentions always count), coloured
nicks, avatars, the radio player (when the admin set one up), and your own CSS.

## Language

Settings → General → Language picks the interface language for this device
(English and Portuguese for now); by default it follows the browser. The page
reloads to apply it. LoungeChat's own wording is translated, including the
lines it writes itself ("Connecting to…", ignore and PM blocker messages);
messages from IRC servers (MOTD, notices, errors) are always shown as sent.
Want to add your language? See [TRANSLATING.md](TRANSLATING.md).

## Settings sync and sessions

Settings sync across your browsers and devices unless you turn that off in
**Settings → General**. Always separate on each device: push, browser
notifications and how long they stay, the sound's switch and volume, and
nicks suggested as you type. **Settings → Account** changes your password (which
signs out your other sessions) and lists your sessions, each with Sign out.
Unless your admin turned it off, you can also delete your account there, with
all its networks, history and files. That can't be undone.

## Using other IRC clients

You can also attach WeeChat, Goguma, irssi and others to your LoungeChat
account: see [IRC-CLIENTS.md](IRC-CLIENTS.md).
There, `/msg *bouncer help` lists commands for your networks, logins, ignore
list and more: see [the table](IRC-CLIENTS.md#commands-from-an-irc-client-bouncer).
