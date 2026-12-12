package core

import (
	"fmt"

	"context"
	"loungechat/internal/config"
	"regexp"
	"strings"
)

// Avatars come from IRCv3 metadata (the "avatar" key), on networks whose
// server offers draft/metadata. The browser loads other people's pictures
// through LoungeChat's image proxy, so their hosts never see viewers.

const maxAvatars = 20000

// metadataStart subscribes to avatars and publishes ours. Caller holds n.mu.
func (n *NetConn) metadataStart() {
	if !n.caps["draft/metadata"] {
		return
	}
	n.conn.Writef("METADATA * SUB avatar")
	if url := n.u.avatarURL(); url != "" {
		n.conn.Writef("METADATA * SET avatar :%s", ircSafe(url))
	}
}

// metadata handles one key/value. Caller holds n.mu.
func (n *NetConn) metadata(target, key string, rest []string, hasValue bool) {
	if key != "avatar" || target == "" || target == "*" || n.isChannel(target) {
		return
	}
	val := ""
	if hasValue && len(rest) > 0 {
		val = rest[len(rest)-1]
	}
	if !strings.HasPrefix(val, "https://") && !strings.HasPrefix(val, "http://") {
		val = ""
	}
	if len(val) > 400 {
		val = ""
	}
	if val == "" {
		val = n.cloud[fold(target)] // an IRCCloud picture, if any, takes over
	}
	n.avatarSet(target, val)
}

// avatarSet records (or clears) a nick's avatar and tells browsers.
// Caller holds n.mu.
func (n *NetConn) avatarSet(nick, url string) {
	if n.avatars == nil {
		n.avatars = map[string]string{}
	}
	k := fold(nick)
	if n.avatars[k] == url {
		return
	}
	if url == "" {
		if _, ok := n.avatars[k]; !ok {
			return
		}
		delete(n.avatars, k)
	} else {
		if len(n.avatars) >= maxAvatars {
			return
		}
		n.avatars[k] = url
	}
	n.avatarNotify(nick)
}

// avatarNotify tells browsers a nick's avatar and IRCCloud fallback.
// Caller holds n.mu.
func (n *NetConn) avatarNotify(nick string) {
	k := fold(nick)
	url, fb := n.avatars[k], n.cloud[k] // fb set even when it's url: browsers tell IRCCloud pictures apart
	n.u.broadcast(Event{Type: "avatar", NetworkID: n.cfg.ID, Nick: nick, Avatar: url, Fallback: fb})
}

func (n *NetConn) avatarRename(from, to string) {
	if url, ok := n.cloud[fold(from)]; ok {
		delete(n.cloud, fold(from))
		n.cloud[fold(to)] = url
	}
	if url, ok := n.avatars[fold(from)]; ok && fold(from) != fold(to) {
		delete(n.avatars, fold(from))
		n.avatars[fold(to)] = url
		n.u.broadcast(Event{Type: "avatar", NetworkID: n.cfg.ID, Nick: from, Avatar: ""})
		n.u.broadcast(Event{Type: "avatar", NetworkID: n.cfg.ID, Nick: to, Avatar: url})
	}
}

func (u *UserState) avatarURL() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.avatar == nil {
		v := u.m.store.Avatar(context.Background(), u.User.ID)
		u.avatar = &v
	}
	return *u.avatar
}

// SetAvatar stores the user's avatar URL and publishes it on every network
// that supports metadata ("" removes it).
func (u *UserState) SetAvatar(url string) error {
	if err := u.m.store.SetAvatar(context.Background(), u.User.ID, url); err != nil {
		return err
	}
	u.mu.Lock()
	u.avatar = &url
	u.mu.Unlock()
	for _, n := range u.netList() {
		n.mu.Lock()
		ok := n.connected && n.caps["draft/metadata"]
		n.mu.Unlock()
		if !ok {
			continue
		}
		if url == "" {
			n.send("METADATA * SET avatar")
		} else {
			n.send("METADATA * SET avatar :" + ircSafe(url))
		}
	}
	u.broadcast(Event{Type: "my_avatar", Avatar: url, Locked: u.AvatarLocked()})
	return nil
}

// AvatarLocked: an admin set the avatar and the user can't change it.
func (u *UserState) AvatarLocked() bool {
	return u.m.store.AvatarLocked(context.Background(), u.User.ID)
}

// SetAvatarLocked locks or unlocks the user's avatar (admins only).
func (u *UserState) SetAvatarLocked(locked bool) error {
	if err := u.m.store.SetAvatarLocked(context.Background(), u.User.ID, locked); err != nil {
		return err
	}
	u.broadcast(Event{Type: "my_avatar", Avatar: u.avatarURL(), Locked: locked})
	return nil
}

// AvatarURLForWeb is the user's current avatar URL.
func (u *UserState) AvatarURLForWeb() string { return u.avatarURL() }

// IRCCloud users connect with the ident uid<n> or sid<n> (~ when identd
// isn't answered), and IRCCloud serves their avatar at a fixed address.
var irccloudIdent = regexp.MustCompile(`^~?[us]id(\d+)$`)

func irccloudAvatar(ident string) string {
	if m := irccloudIdent.FindStringSubmatch(ident); m != nil {
		return "https://static.irccloud-cdn.com/avatar-redirect/" + m[1]
	}
	return ""
}

// LoungeChat users connect with lc<user id> when [identd] ident = "id"; this
// instance serves their avatar at /avatar-redirect/<id>. Anyone can use that
// ident (another LoungeChat's user 1 is lc1 too), so it's believed only when
// the nick is that user's live nick on the same server (Manager.live).
var loungeIdent = regexp.MustCompile(`^~?lc(\d+)$`)

// setLive records (on) or forgets our current nick on this server, so
// other users' connections can tell our lc<id> ident is really us. Caller
// holds n.mu.
func (n *NetConn) setLive(on bool) {
	m := n.u.m
	if n.liveKey != "" {
		m.live.CompareAndDelete(n.liveKey, n.u.User.ID)
		n.liveKey = ""
	}
	if on && n.nick != "" {
		n.liveKey = strings.ToLower(serverHost(n.cfg.Host)) + "\x00" + fold(n.nick)
		m.live.Store(n.liveKey, n.u.User.ID)
	}
}

// LiveUser is the user of this instance who is nick on server right now
// (server: a host name, or a ws:// / wss:// URL).
func (m *Manager) LiveUser(server, nick string) (int64, bool) {
	v, ok := m.live.Load(strings.ToLower(serverHost(server)) + "\x00" + fold(nick))
	if !ok {
		return 0, false
	}
	return v.(int64), true
}

// ownLoungeUser reports whether nick, seen with ident on this connection's
// server, is user id of this instance.
func (n *NetConn) ownLoungeUser(nick, ident string) bool {
	m := loungeIdent.FindStringSubmatch(ident)
	if m == nil {
		return false
	}
	id, ok := n.u.m.LiveUser(n.cfg.Host, nick)
	return ok && fmt.Sprint(id) == m[1]
}

func loungeAvatar(ident string) string {
	if m := loungeIdent.FindStringSubmatch(ident); m != nil {
		return "/avatar-redirect/" + m[1]
	}
	return ""
}

// IdentFor is the ident a user connects with (see [identd] ident).
func IdentFor(cfg *config.Config, id int64, username string) string {
	if cfg.Identd.Ident == "id" {
		return fmt.Sprintf("lc%d", id)
	}
	return identName(username)
}

// cloudSeen records an IRCCloud user's avatar; browsers show it only when
// the user turned IRCCloud avatars on. A metadata avatar wins. Caller holds
// n.mu.
func (n *NetConn) cloudSeen(nick, ident string) {
	if url := loungeAvatar(ident); url != "" { // metadata wins
		cur, has := n.avatars[fold(nick)]
		if own := n.ownLoungeUser(nick, ident); !has && own {
			n.avatarSet(nick, url)
		} else if has && !own && strings.HasPrefix(cur, "/avatar-redirect/") {
			n.avatarSet(nick, "") // the user it vouched for has gone; this is someone else
		}
		return
	}
	url := irccloudAvatar(ident)
	if url == "" {
		return
	}
	k := fold(nick)
	if n.cloud == nil {
		n.cloud = map[string]string{}
	}
	if n.cloud[k] == url {
		return
	}
	n.cloud[k] = url
	if _, has := n.avatars[k]; !has {
		n.avatarSet(nick, url)
	} else {
		n.avatarNotify(nick) // fallback for when the metadata picture fails
	}
}
