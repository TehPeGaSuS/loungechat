// Package store persists users, networks, buffers and scrollback in
// SQLite or PostgreSQL through database/sql. Queries are written with "?"
// placeholders and rebound to "$n" for PostgreSQL.
package store

import (
	"loungechat/internal/fsutil"
	"path/filepath"

	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

type Store struct {
	db       *sql.DB
	postgres bool
}

func Open(driver, dsn string) (*Store, error) {
	var (
		db  *sql.DB
		err error
	)
	switch driver {
	case "sqlite":
		if d := filepath.Dir(dsn); d != "" && d != "." {
			if err := fsutil.EnsureDir(d, 0o750); err != nil {
				return nil, err
			}
		}
		if err := privateFiles(dsn); err != nil {
			return nil, err
		}
		db, err = sql.Open("sqlite", "file:"+dsn+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)")
		if err == nil {
			db.SetMaxOpenConns(1) // single writer; avoids SQLITE_BUSY
		}
	case "postgres":
		db, err = sql.Open("pgx", dsn)
	default:
		return nil, fmt.Errorf("unknown driver %q", driver)
	}
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, postgres: driver == "postgres"}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

// q rebinds "?" placeholders for PostgreSQL.
func (s *Store) q(query string) string {
	if !s.postgres {
		return query
	}
	var b strings.Builder
	n := 0
	for _, r := range query {
		if r == '?' {
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (s *Store) exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return s.db.ExecContext(ctx, s.q(query), args...)
}
func (s *Store) queryRow(ctx context.Context, query string, args ...any) *sql.Row {
	return s.db.QueryRowContext(ctx, s.q(query), args...)
}
func (s *Store) query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return s.db.QueryContext(ctx, s.q(query), args...)
}

func nowMs() int64 { return time.Now().UnixMilli() }

// ---- schema ----

var migrations = []string{
	`CREATE TABLE users (
		id {{PK}},
		username TEXT NOT NULL UNIQUE,
		password_hash TEXT NOT NULL,
		admin BOOLEAN NOT NULL DEFAULT FALSE,
		created_at BIGINT NOT NULL
	);
	CREATE TABLE sessions (
		token TEXT PRIMARY KEY,
		user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		created_at BIGINT NOT NULL,
		last_seen BIGINT NOT NULL
	);
	CREATE TABLE networks (
		id {{PK}},
		user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		host TEXT NOT NULL,
		port INTEGER NOT NULL,
		tls BOOLEAN NOT NULL,
		nick TEXT NOT NULL,
		username TEXT NOT NULL,
		realname TEXT NOT NULL,
		server_pass TEXT NOT NULL DEFAULT '',
		sasl_user TEXT NOT NULL DEFAULT '',
		sasl_pass TEXT NOT NULL DEFAULT '',
		enabled BOOLEAN NOT NULL DEFAULT TRUE
	);
	CREATE TABLE buffers (
		id {{PK}},
		network_id BIGINT NOT NULL REFERENCES networks(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		name_key TEXT NOT NULL,
		kind TEXT NOT NULL,
		joined BOOLEAN NOT NULL DEFAULT FALSE,
		chan_key TEXT NOT NULL DEFAULT '',
		last_read BIGINT NOT NULL DEFAULT 0,
		UNIQUE (network_id, name_key)
	);
	CREATE TABLE messages (
		id {{PK}},
		buffer_id BIGINT NOT NULL REFERENCES buffers(id) ON DELETE CASCADE,
		time BIGINT NOT NULL,
		type TEXT NOT NULL,
		nick TEXT NOT NULL DEFAULT '',
		text TEXT NOT NULL DEFAULT '',
		self BOOLEAN NOT NULL DEFAULT FALSE,
		highlight BOOLEAN NOT NULL DEFAULT FALSE
	);
	CREATE INDEX messages_buffer_id ON messages (buffer_id, id);`,
	`ALTER TABLE networks ADD COLUMN client_ip TEXT NOT NULL DEFAULT '';
	ALTER TABLE networks ADD COLUMN client_host TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE buffers ADD COLUMN muted BOOLEAN NOT NULL DEFAULT FALSE`,
	`CREATE TABLE uploads (
		id {{PK}},
		user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		token TEXT NOT NULL UNIQUE,
		name TEXT NOT NULL,
		mime TEXT NOT NULL,
		size BIGINT NOT NULL,
		created_at BIGINT NOT NULL
	);
	CREATE INDEX uploads_user ON uploads (user_id);
	CREATE INDEX uploads_created ON uploads (created_at)`,
	`ALTER TABLE users ADD COLUMN settings TEXT NOT NULL DEFAULT '{}';
	ALTER TABLE sessions ADD COLUMN ip TEXT NOT NULL DEFAULT '';
	ALTER TABLE sessions ADD COLUMN user_agent TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE messages ADD COLUMN msgid TEXT NOT NULL DEFAULT '';
	CREATE INDEX messages_buffer_time ON messages (buffer_id, time, id);
	CREATE INDEX messages_msgid ON messages (buffer_id, msgid)`,
	// bind_ip: outgoing address, set by an admin only (never by the user).
	`ALTER TABLE users ADD COLUMN bind_ip TEXT NOT NULL DEFAULT '';
	ALTER TABLE networks ADD COLUMN bind_ip TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE networks ADD COLUMN perform TEXT NOT NULL DEFAULT '';
	ALTER TABLE networks ADD COLUMN services_pass TEXT NOT NULL DEFAULT '';
	ALTER TABLE networks ADD COLUMN client_cert TEXT NOT NULL DEFAULT '';
	ALTER TABLE networks ADD COLUMN auto_rejoin BOOLEAN NOT NULL DEFAULT FALSE;
	ALTER TABLE networks ADD COLUMN join_delay INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE networks ADD COLUMN pm_block BOOLEAN NOT NULL DEFAULT FALSE;
	ALTER TABLE networks ADD COLUMN pm_allow TEXT NOT NULL DEFAULT '';
	ALTER TABLE networks ADD COLUMN pm_reply TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE networks ADD COLUMN pm_reply_off BOOLEAN NOT NULL DEFAULT FALSE`,
	// ignore list; ignored lines are stored and flagged with the mask that matched
	`CREATE TABLE ignores (
		id {{PK}},
		network_id BIGINT NOT NULL REFERENCES networks(id) ON DELETE CASCADE,
		mask TEXT NOT NULL,
		channels TEXT NOT NULL DEFAULT '',
		expires BIGINT NOT NULL DEFAULT 0,
		note TEXT NOT NULL DEFAULT '',
		created BIGINT NOT NULL
	);
	ALTER TABLE messages ADD COLUMN ignored TEXT NOT NULL DEFAULT ''`,
	// plugins: per-user opt-in + settings, and a per-user key/value store
	`CREATE TABLE plugin_users (
		user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		plugin TEXT NOT NULL,
		enabled BOOLEAN NOT NULL DEFAULT FALSE,
		settings TEXT NOT NULL DEFAULT '{}',
		PRIMARY KEY (user_id, plugin)
	);
	CREATE TABLE plugin_kv (
		user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		plugin TEXT NOT NULL,
		k TEXT NOT NULL,
		v TEXT NOT NULL,
		PRIMARY KEY (user_id, plugin, k)
	)`,
	// admin's Global / per-user choice per plugin (overrides config)
	`CREATE TABLE plugin_admin (
		plugin TEXT PRIMARY KEY,
		global BOOLEAN NOT NULL
	)`,
	// uploads sent to third-party hosts (for the list + delete)
	`CREATE TABLE remote_uploads (
		id {{PK}},
		user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		provider TEXT NOT NULL,
		url TEXT NOT NULL,
		name TEXT NOT NULL,
		size BIGINT NOT NULL,
		delete_info TEXT NOT NULL DEFAULT '',
		expires BIGINT NOT NULL DEFAULT 0,
		created BIGINT NOT NULL
	)`,
	// networks a plugin may act on for a user ("" = all; else comma-separated ids)
	`ALTER TABLE plugin_users ADD COLUMN networks TEXT NOT NULL DEFAULT ''`,
	// the user's own avatar (public URL, "" = none)
	`ALTER TABLE users ADD COLUMN avatar TEXT NOT NULL DEFAULT ''`,
	// server-wide key/value (VAPID keys…)
	`CREATE TABLE server_kv (k TEXT PRIMARY KEY, v TEXT NOT NULL)`,
	// Web Push subscriptions, one per device
	`CREATE TABLE push_subs (
		id {{PK}},
		user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		endpoint TEXT NOT NULL UNIQUE,
		p256dh TEXT NOT NULL,
		auth TEXT NOT NULL,
		label TEXT NOT NULL DEFAULT '',
		created BIGINT NOT NULL
	)`,
	// highlights window
	`CREATE INDEX messages_highlight ON messages (id) WHERE highlight`,
	// pinned channels: 0 = not pinned, else the pin time (order of pinning)
	`ALTER TABLE buffers ADD COLUMN pinned BIGINT NOT NULL DEFAULT 0`,
	// notice target shown in the prefix when it isn't the buffer (-bob:@#chan-)
	`ALTER TABLE messages ADD COLUMN target TEXT NOT NULL DEFAULT ''`,
	// accept self-signed/expired/wrong-name server certificates for this network
	`ALTER TABLE networks ADD COLUMN tls_insecure BOOLEAN NOT NULL DEFAULT FALSE`,
	// the server address that last sent a welcome; tried first next time
	`ALTER TABLE networks ADD COLUMN last_ip TEXT NOT NULL DEFAULT ''`,
	// show IRCCloud users' own avatars (found from their uid/sid ident)
	`ALTER TABLE networks ADD COLUMN irccloud_avatars BOOLEAN NOT NULL DEFAULT FALSE`,
	// the last topic shown in the channel, so a reconnect doesn't repeat it
	`ALTER TABLE buffers ADD COLUMN topic_seen TEXT NOT NULL DEFAULT ''`,
	// replies (IRCv3 +draft/reply): thread = the root message's msgid on a
	// reply; replies = how many replies a root has
	`ALTER TABLE messages ADD COLUMN thread TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE messages ADD COLUMN replies INTEGER NOT NULL DEFAULT 0`,
	`CREATE INDEX messages_thread ON messages (buffer_id, thread) WHERE thread <> ''`,
	// reactions (IRCv3 +draft/react) to a message, by its msgid
	`CREATE TABLE reactions (
		buffer_id BIGINT NOT NULL,
		msgid TEXT NOT NULL,
		nick TEXT NOT NULL,
		emoji TEXT NOT NULL,
		time BIGINT NOT NULL,
		PRIMARY KEY (buffer_id, msgid, nick, emoji)
	)`,
	// files sent by /public guests (no account); kept [public] upload_ttl
	`CREATE TABLE guest_uploads (
		token TEXT PRIMARY KEY,
		ip TEXT NOT NULL,
		name TEXT NOT NULL,
		mime TEXT NOT NULL,
		size BIGINT NOT NULL,
		created_at BIGINT NOT NULL
	)`,
	// an admin locked the user's avatar (no uploading or removing it)
	`ALTER TABLE users ADD COLUMN avatar_locked BOOLEAN NOT NULL DEFAULT FALSE`,
	// LoungeChat's own lines (status, errors) as a translation key plus its
	// values: JSON ["Connecting to {host}…", {"host": "…"}]; text keeps English
	`ALTER TABLE messages ADD COLUMN i18n TEXT NOT NULL DEFAULT ''`,
	// the user's order of networks in the sidebar (ties: oldest first)
	`ALTER TABLE networks ADD COLUMN position INTEGER NOT NULL DEFAULT 0`,
	// fallback encoding for lines that aren't UTF-8 ("" = windows-1252), and
	// whether to also send in it
	`ALTER TABLE networks ADD COLUMN encoding TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE networks ADD COLUMN encode_out BOOLEAN NOT NULL DEFAULT FALSE`,
	// IRCv3 STS policy: TLS port, duration (seconds), end (unix ms); 0 = none
	`ALTER TABLE networks ADD COLUMN sts_port INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE networks ADD COLUMN sts_duration BIGINT NOT NULL DEFAULT 0;
	 ALTER TABLE networks ADD COLUMN sts_until BIGINT NOT NULL DEFAULT 0`,
	// networks the user may add themselves: -1 = [networks] max_per_user,
	// 0 = no limit
	`ALTER TABLE users ADD COLUMN max_networks INTEGER NOT NULL DEFAULT -1`,
	// suspended by an admin since (unix ms; 0 = not suspended), and why
	`ALTER TABLE users ADD COLUMN suspended_at BIGINT NOT NULL DEFAULT 0;
	 ALTER TABLE users ADD COLUMN suspend_reason TEXT NOT NULL DEFAULT ''`,
	// networks an admin removed from a user, who can't add them again
	`CREATE TABLE network_blocks (
		id {{PK}},
		user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		host TEXT NOT NULL,
		UNIQUE (user_id, host)
	)`,
	// usernames are lower case; pairs like "Bob" and "bob" stay as they are
	`UPDATE users SET username = LOWER(username) WHERE username <> LOWER(username)
	 AND NOT EXISTS (SELECT 1 FROM users o WHERE o.id <> users.id AND LOWER(o.username) = LOWER(users.username))`,
	// when accounts were last used, see unused.go
	`ALTER TABLE users ADD COLUMN last_used BIGINT NOT NULL DEFAULT 0;
	 ALTER TABLE users ADD COLUMN idle_from BIGINT NOT NULL DEFAULT 0;
	 UPDATE users SET last_used = COALESCE((SELECT MAX(last_seen) FROM sessions WHERE sessions.user_id = users.id), -1);
	 CREATE TABLE server_state (last_run BIGINT NOT NULL)`,
	// invite links, see invites.go; note: about the account, for admins only
	`CREATE TABLE invites (
		id {{PK}},
		token_hash TEXT NOT NULL UNIQUE,
		note TEXT NOT NULL DEFAULT '',
		created_at BIGINT NOT NULL,
		expires_at BIGINT NOT NULL,
		used_at BIGINT NOT NULL DEFAULT 0,
		user_id BIGINT REFERENCES users(id) ON DELETE CASCADE
	);
	 ALTER TABLE users ADD COLUMN note TEXT NOT NULL DEFAULT ''`,
	// where accounts were used from, and pairs an admin is fine with
	`CREATE TABLE user_addrs (
		user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		addr TEXT NOT NULL,
		last_seen BIGINT NOT NULL,
		PRIMARY KEY (user_id, addr)
	);
	 CREATE INDEX user_addrs_addr ON user_addrs (addr);
	 CREATE TABLE addr_ok (
		user_a BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		user_b BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		PRIMARY KEY (user_a, user_b)
	)`,
	// account requests from IRC, see requests.go
	`CREATE TABLE requests (
		id {{PK}},
		network TEXT NOT NULL,
		network_id BIGINT NOT NULL,
		network_key TEXT NOT NULL,
		nick TEXT NOT NULL,
		userhost TEXT NOT NULL,
		account TEXT NOT NULL,
		account_key TEXT NOT NULL,
		registered_at BIGINT NOT NULL,
		info TEXT NOT NULL,
		message TEXT NOT NULL,
		created_at BIGINT NOT NULL,
		status TEXT NOT NULL,
		decided_at BIGINT NOT NULL DEFAULT 0,
		decided_by TEXT NOT NULL DEFAULT '',
		reason TEXT NOT NULL DEFAULT '',
		block BOOLEAN NOT NULL DEFAULT FALSE,
		told_at BIGINT NOT NULL DEFAULT 0,
		invite_id BIGINT NOT NULL DEFAULT 0
	);
	 CREATE INDEX requests_who ON requests (account_key)`,
	`ALTER TABLE requests ADD COLUMN channel TEXT NOT NULL DEFAULT '';
	 ALTER TABLE requests ADD COLUMN memo TEXT NOT NULL DEFAULT ''`,
	// the number on the app's icon, counted for every push (UnreadHighlights);
	// push notifications go with the login they were turned on in. NULL = from
	// before this, until LoungeChat is opened there again (KeepPushSub)
	`CREATE INDEX messages_unread_highlight ON messages (buffer_id, time, id) WHERE highlight;
	 ALTER TABLE push_subs ADD COLUMN session TEXT REFERENCES sessions(token) ON DELETE CASCADE;
	 CREATE INDEX push_subs_session ON push_subs (session)`,
}

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)`); err != nil {
		return err
	}
	var v int
	err := s.db.QueryRowContext(ctx, `SELECT version FROM schema_version`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO schema_version (version) VALUES (0)`); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	pk := "INTEGER PRIMARY KEY AUTOINCREMENT"
	if s.postgres {
		pk = "BIGSERIAL PRIMARY KEY"
	}
	for i := v; i < len(migrations); i++ {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		for _, stmt := range strings.Split(strings.ReplaceAll(migrations[i], "{{PK}}", pk), ";") {
			if strings.TrimSpace(stmt) == "" {
				continue
			}
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				tx.Rollback()
				return fmt.Errorf("migration %d: %w", i+1, err)
			}
		}
		if _, err := tx.ExecContext(ctx, s.q(`UPDATE schema_version SET version = ?`), i+1); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// ---- users & sessions ----

type User struct {
	ID           int64
	Username     string
	PasswordHash string
	Admin        bool
	BindIP       string // admin-assigned outgoing address ("" = pool/system default)
	MaxNetworks  int    // set by an admin: -1 = server default, 0 = no limit

	SuspendedAt   int64  // suspended by an admin since (unix ms); 0 = not suspended
	SuspendReason string // shown to them when they log in

	LastUsed int64 // unix ms; 0 = never, -1 = not known
	IdleFrom int64 // see unused.go

	Note string // written by admins, only they see it
}

// ErrUserExists: the name is taken, maybe with other capitals.
var ErrUserExists = errors.New("that username is taken")

// CreateUser stores the name in lower case: "Bob" and "bob" are one account.
func (s *Store) CreateUser(ctx context.Context, username, hash string, admin bool) (int64, error) {
	username = strings.ToLower(username)
	if _, err := s.UserByName(ctx, username); err == nil {
		return 0, ErrUserExists
	} else if !errors.Is(err, ErrNotFound) {
		return 0, err
	}
	var id int64
	now := nowMs()
	err := s.queryRow(ctx, `INSERT INTO users (username, password_hash, admin, created_at, idle_from) VALUES (?, ?, ?, ?, ?) RETURNING id`,
		username, hash, admin, now, now).Scan(&id)
	return id, err
}

func (s *Store) SetPassword(ctx context.Context, username, hash string) error {
	u, err := s.UserByName(ctx, username)
	if err != nil {
		return err
	}
	_, err = s.exec(ctx, `UPDATE users SET password_hash = ?, idle_from = ? WHERE id = ?`, hash, nowMs(), u.ID)
	return err
}

// UserByName ignores capitals. Where an old server still has both "Bob" and
// "bob", the exact name wins.
func (s *Store) UserByName(ctx context.Context, username string) (*User, error) {
	u := &User{}
	err := s.queryRow(ctx, `SELECT id, username, password_hash, admin, bind_ip, max_networks, suspended_at, suspend_reason, last_used, idle_from, note FROM users
		WHERE username = ? OR LOWER(username) = ? ORDER BY CASE WHEN username = ? THEN 0 ELSE 1 END, id LIMIT 1`, username, strings.ToLower(username), username).
		Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Admin, &u.BindIP, &u.MaxNetworks, &u.SuspendedAt, &u.SuspendReason, &u.LastUsed, &u.IdleFrom, &u.Note)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

func (s *Store) Users(ctx context.Context) ([]User, error) {
	rows, err := s.query(ctx, `SELECT id, username, password_hash, admin, bind_ip, max_networks, suspended_at, suspend_reason, last_used, idle_from, note FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Admin, &u.BindIP, &u.MaxNetworks, &u.SuspendedAt, &u.SuspendReason, &u.LastUsed, &u.IdleFrom, &u.Note); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) CreateSession(ctx context.Context, token string, userID int64, ip, ua string) error {
	if len(ua) > 300 {
		ua = ua[:300]
	}
	_, err := s.exec(ctx, `INSERT INTO sessions (token, user_id, created_at, last_seen, ip, user_agent) VALUES (?, ?, ?, ?, ?, ?)`, token, userID, nowMs(), nowMs(), ip, ua)
	return err
}

type Session struct {
	Token     string `json:"-"`
	ID        string `json:"id"` // short public handle derived from the token
	CreatedAt int64  `json:"createdAt"`
	LastSeen  int64  `json:"lastSeen"`
	IP        string `json:"ip"`
	UserAgent string `json:"userAgent"`
}

func (s *Store) Sessions(ctx context.Context, userID int64) ([]Session, error) {
	rows, err := s.query(ctx, `SELECT token, created_at, last_seen, ip, user_agent FROM sessions WHERE user_id = ? ORDER BY last_seen DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		var x Session
		if err := rows.Scan(&x.Token, &x.CreatedAt, &x.LastSeen, &x.IP, &x.UserAgent); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Store) DeleteUserSession(ctx context.Context, userID int64, token string) error {
	_, err := s.exec(ctx, `DELETE FROM sessions WHERE user_id = ? AND token = ?`, userID, token)
	return err
}

func (s *Store) DeleteOtherSessions(ctx context.Context, userID int64, keep string) error {
	_, err := s.exec(ctx, `DELETE FROM sessions WHERE user_id = ? AND token <> ?`, userID, keep)
	return err
}

func (s *Store) Settings(ctx context.Context, userID int64) (string, error) {
	var v string
	err := s.queryRow(ctx, `SELECT settings FROM users WHERE id = ?`, userID).Scan(&v)
	return v, err
}

func (s *Store) SetSettings(ctx context.Context, userID int64, v string) error {
	_, err := s.exec(ctx, `UPDATE users SET settings = ? WHERE id = ?`, v, userID)
	return err
}

func (s *Store) SetPasswordByID(ctx context.Context, userID int64, hash string) error {
	_, err := s.exec(ctx, `UPDATE users SET password_hash = ?, idle_from = ? WHERE id = ?`, hash, nowMs(), userID)
	return err
}

func (s *Store) SessionUser(ctx context.Context, token string) (*User, error) {
	u := &User{}
	// sessions idle for 180 days are gone (the cookie lives as long)
	cut := nowMs() - 180*24*3600*1000
	s.exec(ctx, `DELETE FROM sessions WHERE last_seen < ?`, cut)
	err := s.queryRow(ctx, `SELECT u.id, u.username, u.password_hash, u.admin FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.token = ? AND u.suspended_at = 0`, token).
		Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Admin)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err == nil {
		s.exec(ctx, `UPDATE sessions SET last_seen = ? WHERE token = ?`, nowMs(), token)
	}
	return u, err
}

func (s *Store) DeleteSession(ctx context.Context, token string) error {
	_, err := s.exec(ctx, `DELETE FROM sessions WHERE token = ?`, token)
	return err
}

// ---- networks ----

type Network struct {
	ID         int64  `json:"id"`
	UserID     int64  `json:"-"`
	Name       string `json:"name"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	TLS        bool   `json:"tls"`
	Nick       string `json:"nick"`
	Username   string `json:"username"`
	Realname   string `json:"realname"`
	ServerPass string `json:"serverPass,omitempty"`
	SASLUser   string `json:"saslUser,omitempty"`
	SASLPass   string `json:"saslPass,omitempty"`
	Enabled    bool   `json:"enabled"`
	// ClientIP/ClientHost are the browser user's address, sent via WEBIRC.
	ClientIP   string `json:"-"`
	ClientHost string `json:"-"`
	// BindIP is the admin-assigned outgoing address for this network only.
	BindIP string `json:"-"`
	// Perform: lines sent after connecting (one per line, "/cmd" or raw).
	Perform string `json:"perform"`
	// ServicesPass: NickServ password, used only when SASL isn't available
	// or failed. Write-only from the browser, like the other passwords.
	ServicesPass string `json:"servicesPass,omitempty"`
	// ClientCert: PEM certificate + private key for CertFP / SASL EXTERNAL.
	// Never sent to the browser (CertFP carries the fingerprint).
	ClientCert string `json:"-"`
	AutoRejoin bool   `json:"autoRejoin"`
	// JoinDelay: seconds to wait after connecting before joining channels
	// (WeeChat's autojoin_delay), e.g. to let a vhost or perform apply.
	JoinDelay int `json:"joinDelay"`
	// PM blocker (query_blocker.pl): private messages from nicks without an
	// open conversation and not in PMAllow (one nick per line) are held
	// back; PMReply is an optional one-time notice to them.
	PMBlock    bool   `json:"pmBlock"`
	PMAllow    string `json:"pmAllow"`
	PMReply    string `json:"pmReply"` // "" = the default text; {nick} = the sender
	PMReplyOff bool   `json:"pmReplyOff"`
	// TLSInsecure skips server certificate verification (self-signed servers).
	TLSInsecure bool `json:"tlsInsecure"`
	// Encoding decodes lines that aren't UTF-8 ("" = windows-1252);
	// EncodeOut also sends in it instead of UTF-8.
	Encoding  string `json:"encoding"`
	EncodeOut bool   `json:"encodeOut"`
	// The network's STS policy (SetSTS): only TLS, on STSPort, until STSUntil.
	STSPort     int   `json:"-"`
	STSDuration int64 `json:"-"`
	STSUntil    int64 `json:"stsUntil"`
	// IRCCloudAvatars: unused since 0.2.1 development (now a user setting);
	// the column stays so existing databases keep working.
	IRCCloudAvatars bool `json:"-"`
	// Position orders the user's networks (SetNetworkOrder); 0 = unset.
	Position int `json:"-"`
}

const networkCols = `id, user_id, name, host, port, tls, nick, username, realname, server_pass, sasl_user, sasl_pass, enabled, client_ip, client_host, bind_ip, perform, services_pass, client_cert, auto_rejoin, join_delay, pm_block, pm_allow, pm_reply, pm_reply_off, tls_insecure, irccloud_avatars, position, encoding, encode_out, sts_port, sts_duration, sts_until`

func scanNetwork(sc interface{ Scan(...any) error }) (*Network, error) {
	n := &Network{}
	err := sc.Scan(&n.ID, &n.UserID, &n.Name, &n.Host, &n.Port, &n.TLS, &n.Nick, &n.Username, &n.Realname, &n.ServerPass, &n.SASLUser, &n.SASLPass, &n.Enabled, &n.ClientIP, &n.ClientHost, &n.BindIP, &n.Perform, &n.ServicesPass, &n.ClientCert, &n.AutoRejoin, &n.JoinDelay, &n.PMBlock, &n.PMAllow, &n.PMReply, &n.PMReplyOff, &n.TLSInsecure, &n.IRCCloudAvatars, &n.Position, &n.Encoding, &n.EncodeOut, &n.STSPort, &n.STSDuration, &n.STSUntil)
	return n, err
}

func (s *Store) CreateNetwork(ctx context.Context, n *Network) error {
	return s.queryRow(ctx, `INSERT INTO networks (user_id, name, host, port, tls, nick, username, realname, server_pass, sasl_user, sasl_pass, enabled, client_ip, client_host, perform, services_pass, auto_rejoin, join_delay, pm_block, pm_allow, pm_reply, pm_reply_off, tls_insecure, irccloud_avatars, encoding, encode_out, position)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, (SELECT COALESCE(MAX(position), 0) + 1 FROM networks WHERE user_id = ?)) RETURNING id, position`,
		n.UserID, n.Name, n.Host, n.Port, n.TLS, n.Nick, n.Username, n.Realname, n.ServerPass, n.SASLUser, n.SASLPass, n.Enabled, n.ClientIP, n.ClientHost, n.Perform, n.ServicesPass, n.AutoRejoin, n.JoinDelay, n.PMBlock, n.PMAllow, n.PMReply, n.PMReplyOff, n.TLSInsecure, n.IRCCloudAvatars, n.Encoding, n.EncodeOut, n.UserID).Scan(&n.ID, &n.Position)
}

func (s *Store) UpdateNetwork(ctx context.Context, n *Network) error {
	_, err := s.exec(ctx, `UPDATE networks SET name=?, host=?, port=?, tls=?, nick=?, username=?, realname=?, server_pass=?, sasl_user=?, sasl_pass=?, enabled=?, client_ip=?, client_host=?, perform=?, services_pass=?, auto_rejoin=?, join_delay=?, pm_block=?, pm_allow=?, pm_reply=?, pm_reply_off=?, tls_insecure=?, irccloud_avatars=?, encoding=?, encode_out=? WHERE id=? AND user_id=?`,
		n.Name, n.Host, n.Port, n.TLS, n.Nick, n.Username, n.Realname, n.ServerPass, n.SASLUser, n.SASLPass, n.Enabled, n.ClientIP, n.ClientHost, n.Perform, n.ServicesPass, n.AutoRejoin, n.JoinDelay, n.PMBlock, n.PMAllow, n.PMReply, n.PMReplyOff, n.TLSInsecure, n.IRCCloudAvatars, n.Encoding, n.EncodeOut, n.ID, n.UserID)
	return err
}

func (s *Store) DeleteNetwork(ctx context.Context, userID, id int64) error {
	_, err := s.exec(ctx, `DELETE FROM networks WHERE id = ? AND user_id = ?`, id, userID)
	return err
}

// SetNetworkOrder stores the order of a user's networks: ids[0] first.
// Networks missing from ids keep their position.
func (s *Store) SetNetworkOrder(ctx context.Context, userID int64, ids []int64) error {
	for i, id := range ids {
		if _, err := s.exec(ctx, `UPDATE networks SET position = ? WHERE id = ? AND user_id = ?`, i+1, id, userID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) Networks(ctx context.Context, userID int64) ([]*Network, error) {
	rows, err := s.query(ctx, `SELECT `+networkCols+` FROM networks WHERE user_id = ? ORDER BY position, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Network
	for rows.Next() {
		n, err := scanNetwork(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// ---- buffers ----

type Buffer struct {
	ID        int64
	NetworkID int64
	Name      string
	Kind      string // "server", "channel", "query"
	Joined    bool
	ChanKey   string
	LastRead  int64
	Muted     bool
	Pinned    int64
	TopicSeen string
}

func (s *Store) Buffers(ctx context.Context, networkID int64) ([]*Buffer, error) {
	rows, err := s.query(ctx, `SELECT id, network_id, name, kind, joined, chan_key, last_read, muted, pinned, topic_seen FROM buffers WHERE network_id = ? ORDER BY id`, networkID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Buffer
	for rows.Next() {
		b := &Buffer{}
		if err := rows.Scan(&b.ID, &b.NetworkID, &b.Name, &b.Kind, &b.Joined, &b.ChanKey, &b.LastRead, &b.Muted, &b.Pinned, &b.TopicSeen); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) CreateBuffer(ctx context.Context, b *Buffer, key string) error {
	return s.queryRow(ctx, `INSERT INTO buffers (network_id, name, name_key, kind, joined, chan_key) VALUES (?, ?, ?, ?, ?, ?) RETURNING id`,
		b.NetworkID, b.Name, key, b.Kind, b.Joined, b.ChanKey).Scan(&b.ID)
}

func (s *Store) SetBufferJoined(ctx context.Context, id int64, joined bool, chanKey string) error {
	_, err := s.exec(ctx, `UPDATE buffers SET joined = ?, chan_key = ? WHERE id = ?`, joined, chanKey, id)
	return err
}

func (s *Store) SetTopicSeen(ctx context.Context, id int64, topic string) error {
	_, err := s.exec(ctx, `UPDATE buffers SET topic_seen = ? WHERE id = ?`, topic, id)
	return err
}

func (s *Store) RenameBuffer(ctx context.Context, id int64, name, key string) error {
	_, err := s.exec(ctx, `UPDATE buffers SET name = ?, name_key = ? WHERE id = ?`, name, key, id)
	return err
}

// SetLastRead moves the read marker forward. Messages are ordered by
// (time, id): history backfilled from the server can have a higher id than
// newer local messages, so ids alone are not chronological.
func (s *Store) SetLastRead(ctx context.Context, id, msgID int64) error {
	_, err := s.exec(ctx, `UPDATE buffers SET last_read = ? WHERE id = ? AND (
		last_read = 0 OR NOT EXISTS (SELECT 1 FROM messages r WHERE r.id = buffers.last_read) OR
		(SELECT time FROM messages WHERE id = ?) > (SELECT time FROM messages WHERE id = buffers.last_read) OR
		((SELECT time FROM messages WHERE id = ?) = (SELECT time FROM messages WHERE id = buffers.last_read) AND ? > buffers.last_read))`,
		msgID, id, msgID, msgID, msgID)
	return err
}

func (s *Store) SetPinned(ctx context.Context, id, pinned int64) error {
	_, err := s.exec(ctx, `UPDATE buffers SET pinned = ? WHERE id = ?`, pinned, id)
	return err
}

func (s *Store) SetMuted(ctx context.Context, id int64, muted bool) error {
	_, err := s.exec(ctx, `UPDATE buffers SET muted = ? WHERE id = ?`, muted, id)
	return err
}

func (s *Store) ClearHistory(ctx context.Context, bufferID int64) error {
	_, err := s.exec(ctx, `DELETE FROM messages WHERE buffer_id = ?`, bufferID)
	return err
}

func (s *Store) DeleteBuffer(ctx context.Context, id int64) error {
	_, err := s.exec(ctx, `DELETE FROM buffers WHERE id = ?`, id)
	return err
}

// Unread counts unread chat messages and highlights after last_read.
func (s *Store) Unread(ctx context.Context, bufferID, lastRead int64) (unread, highlights int, err error) {
	var rt, rid int64 = -1, 0
	if lastRead > 0 {
		if err := s.queryRow(ctx, `SELECT time, id FROM messages WHERE id = ?`, lastRead).Scan(&rt, &rid); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return 0, 0, err
		}
	}
	err = s.queryRow(ctx, `SELECT COUNT(*), COALESCE(SUM(CASE WHEN highlight THEN 1 ELSE 0 END), 0) FROM messages
		WHERE buffer_id = ? AND (time > ? OR (time = ? AND id > ?)) AND type IN ('message', 'action', 'notice') AND NOT self AND ignored = ''`,
		bufferID, rt, rt, rid).Scan(&unread, &highlights)
	return
}

// UnreadHighlights counts a user's unread highlights in all buffers that
// aren't muted: the sum of what Unread returns for each. waiting has the
// buffers with any, muted ones too.
func (s *Store) UnreadHighlights(ctx context.Context, userID int64) (n int, waiting []int64, err error) {
	rows, err := s.query(ctx, `SELECT b.id, b.muted, (SELECT COUNT(*) FROM messages m
			WHERE m.buffer_id = b.id AND m.highlight AND m.time >= COALESCE(r.time, -1) AND (m.time > COALESCE(r.time, -1) OR m.id > r.id)
			AND m.type IN ('message', 'action', 'notice') AND NOT m.self AND m.ignored = '')
		FROM buffers b JOIN networks n ON n.id = b.network_id LEFT JOIN messages r ON r.id = b.last_read
		WHERE n.user_id = ? ORDER BY b.id`, userID)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	waiting = []int64{}
	for rows.Next() {
		var id int64
		var muted bool
		var c int
		if err := rows.Scan(&id, &muted, &c); err != nil {
			return 0, nil, err
		}
		if c == 0 {
			continue
		}
		waiting = append(waiting, id)
		if !muted {
			n += c
		}
	}
	return n, waiting, rows.Err()
}

// ---- messages ----

type Message struct {
	ID        int64  `json:"id"`
	BufferID  int64  `json:"bufferId"`
	Time      int64  `json:"time"`
	Type      string `json:"type"`
	Nick      string `json:"nick,omitempty"`
	Text      string `json:"text,omitempty"`
	Self      bool   `json:"self,omitempty"`
	Highlight bool   `json:"highlight,omitempty"`
	MsgID     string `json:"msgid,omitempty"`
	// ReplyTo is the msgid a new message answers (not stored); Thread is the
	// thread's root msgid, Replies the number of replies a root has.
	ReplyTo string `json:"-"`
	Thread  string `json:"thread,omitempty"`
	Replies int    `json:"replies,omitempty"`
	// Reactions to this message, by emoji in first-reaction order
	Reactions []Reaction `json:"reactions,omitempty"`
	// Ignored is the ignore mask the sender matched when the line arrived
	// ("" = not ignored). Such lines are kept but hidden by the client.
	Ignored string `json:"ignored,omitempty"`
	// Target of a notice when it differs from the buffer (@#channel, a nick);
	// on a quit or join, the two servers of the netsplit it belongs to
	Target string `json:"target,omitempty"`
	// I18n is LoungeChat's own wording as a translation key plus values,
	// JSON ["key", {"name": "value"}]; Text has the English line.
	I18n string `json:"i18n,omitempty"`
}

func (s *Store) AddMessage(ctx context.Context, m *Message) error {
	if m.ReplyTo != "" && m.Thread == "" {
		// the thread's root: the parent's root, or the parent itself
		var parentThread string
		if err := s.queryRow(ctx, `SELECT thread FROM messages WHERE buffer_id = ? AND msgid = ? LIMIT 1`, m.BufferID, m.ReplyTo).Scan(&parentThread); err == nil && parentThread != "" {
			m.Thread = parentThread
		} else {
			m.Thread = m.ReplyTo
		}
	}
	if err := s.queryRow(ctx, `INSERT INTO messages (buffer_id, time, type, nick, text, self, highlight, msgid, ignored, target, thread, i18n) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		m.BufferID, m.Time, m.Type, m.Nick, m.Text, m.Self, m.Highlight, m.MsgID, m.Ignored, m.Target, m.Thread, m.I18n).Scan(&m.ID); err != nil {
		return err
	}
	if m.Thread != "" {
		_, err := s.exec(ctx, `UPDATE messages SET replies = replies + 1 WHERE buffer_id = ? AND msgid = ?`, m.BufferID, m.Thread)
		return err
	}
	return nil
}

// Reaction is one emoji on a message and who reacted with it.
type Reaction struct {
	Emoji string   `json:"emoji"`
	Nicks []string `json:"nicks"`
}

// React adds (or with remove, takes back) nick's emoji on a message.
// It reports whether anything changed.
func (s *Store) React(ctx context.Context, bufferID int64, msgid, nick, emoji string, t int64, remove bool) (bool, error) {
	var res sql.Result
	var err error
	if remove {
		res, err = s.exec(ctx, `DELETE FROM reactions WHERE buffer_id = ? AND msgid = ? AND nick = ? AND emoji = ?`, bufferID, msgid, nick, emoji)
	} else {
		res, err = s.exec(ctx, `INSERT INTO reactions (buffer_id, msgid, nick, emoji, time) VALUES (?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`, bufferID, msgid, nick, emoji, t)
	}
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// withReactions fills in the reactions of the messages that have a msgid.
func (s *Store) withReactions(ctx context.Context, bufferID int64, msgs []Message) []Message {
	idx := map[string]int{}
	var args []any
	args = append(args, bufferID)
	for i, m := range msgs {
		if m.MsgID != "" {
			idx[m.MsgID] = i
			args = append(args, m.MsgID)
		}
	}
	if len(idx) == 0 {
		return msgs
	}
	rows, err := s.query(ctx, `SELECT msgid, nick, emoji FROM reactions WHERE buffer_id = ? AND msgid IN (?`+strings.Repeat(",?", len(args)-2)+`) ORDER BY time`, args...)
	if err != nil {
		return msgs
	}
	defer rows.Close()
	for rows.Next() {
		var id, nick, emoji string
		if rows.Scan(&id, &nick, &emoji) != nil {
			continue
		}
		m := &msgs[idx[id]]
		j := slices.IndexFunc(m.Reactions, func(r Reaction) bool { return r.Emoji == emoji })
		if j < 0 {
			m.Reactions = append(m.Reactions, Reaction{Emoji: emoji})
			j = len(m.Reactions) - 1
		}
		m.Reactions[j].Nicks = append(m.Reactions[j].Nicks, nick)
	}
	return msgs
}

const msgCols = `id, buffer_id, time, type, nick, text, self, highlight, ignored, target, msgid, thread, replies, i18n`

func scanMsg(rows interface{ Scan(...any) error }, m *Message) error {
	return rows.Scan(&m.ID, &m.BufferID, &m.Time, &m.Type, &m.Nick, &m.Text, &m.Self, &m.Highlight, &m.Ignored, &m.Target, &m.MsgID, &m.Thread, &m.Replies, &m.I18n)
}

// Thread returns a thread's root message (when stored) and its replies, oldest first.
func (s *Store) Thread(ctx context.Context, bufferID int64, root string) ([]Message, error) {
	rows, err := s.query(ctx, `SELECT `+msgCols+` FROM messages WHERE buffer_id = ? AND (msgid = ? OR thread = ?) ORDER BY time, id LIMIT 500`, bufferID, root, root)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		if err := scanMsg(rows, &m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return s.withReactions(ctx, bufferID, out), nil
}

// HasMessage reports whether a history line is already stored: by msgid
// when the server provides one, otherwise by time+nick+text (±1 s, since
// a live copy may have been stamped locally).
func (s *Store) HasMessage(ctx context.Context, m *Message) (bool, error) {
	var n int
	var err error
	if m.MsgID != "" {
		err = s.queryRow(ctx, `SELECT COUNT(*) FROM messages WHERE buffer_id = ? AND msgid = ?`, m.BufferID, m.MsgID).Scan(&n)
		if err != nil || n > 0 {
			return n > 0, err
		}
	}
	err = s.queryRow(ctx, `SELECT COUNT(*) FROM messages WHERE buffer_id = ? AND type = ? AND nick = ? AND text = ? AND time BETWEEN ? AND ?`,
		m.BufferID, m.Type, m.Nick, m.Text, m.Time-1000, m.Time+1000).Scan(&n)
	return n > 0, err
}

// LastChatTime is the newest message/notice/action time in a buffer (0 if none).
func (s *Store) LastChatTime(ctx context.Context, bufferID int64) (int64, error) {
	var t int64
	err := s.queryRow(ctx, `SELECT COALESCE(MAX(time), 0) FROM messages WHERE buffer_id = ? AND type IN ('message', 'action', 'notice')`, bufferID).Scan(&t)
	return t, err
}

// OldestChatTime is the oldest message time in a buffer (0 if none).
func (s *Store) OldestChatTime(ctx context.Context, bufferID int64) (int64, error) {
	var t int64
	err := s.queryRow(ctx, `SELECT COALESCE(MIN(time), 0) FROM messages WHERE buffer_id = ? AND type IN ('message', 'action', 'notice')`, bufferID).Scan(&t)
	return t, err
}

// History returns up to limit messages older than message id before
// (0 = newest), oldest first, in (time, id) order.
func (s *Store) History(ctx context.Context, bufferID, before int64, limit int) ([]Message, error) {
	bt, bid := int64(1<<62), int64(1<<62)
	if before > 0 {
		if err := s.queryRow(ctx, `SELECT time, id FROM messages WHERE id = ? AND buffer_id = ?`, before, bufferID).Scan(&bt, &bid); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, nil
			}
			return nil, err
		}
	}
	rows, err := s.query(ctx, `SELECT `+msgCols+` FROM messages
		WHERE buffer_id = ? AND (time < ? OR (time = ? AND id < ?)) ORDER BY time DESC, id DESC LIMIT ?`, bufferID, bt, bt, bid, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		if err := scanMsg(rows, &m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return s.withReactions(ctx, bufferID, out), nil
}

// MessagesAfter returns up to limit messages after (time, id), oldest first.
// Reactions and thread counts are not filled in.
func (s *Store) MessagesAfter(ctx context.Context, bufferID, t, id int64, limit int) ([]Message, error) {
	rows, err := s.query(ctx, `SELECT `+msgCols+` FROM messages
		WHERE buffer_id = ? AND time >= ? AND (time > ? OR id > ?) ORDER BY time, id LIMIT ?`, bufferID, t, t, id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		if err := scanMsg(rows, &m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ---- uploads ----

type Upload struct {
	ID        int64  `json:"-"`
	UserID    int64  `json:"userId,omitempty"`
	Token     string `json:"token"`
	Name      string `json:"name"`
	MIME      string `json:"mime"`
	Size      int64  `json:"size"`
	CreatedAt int64  `json:"created"`
	URL       string `json:"url,omitempty"`     // filled in for the owner's list
	Owner     string `json:"owner,omitempty"`   // admin list: the username, "" for a guest
	IP        string `json:"ip,omitempty"`      // admin list: a guest's IP
	Expires   int64  `json:"expires,omitempty"` // ditto: created + ttl
}

// UserUploads lists a user's files on this server, newest first.
func (s *Store) UserUploads(ctx context.Context, userID int64) ([]Upload, error) {
	rows, err := s.query(ctx, `SELECT id, token, name, mime, size, created_at FROM uploads WHERE user_id = ? ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Upload{}
	for rows.Next() {
		u := Upload{UserID: userID}
		if err := rows.Scan(&u.ID, &u.Token, &u.Name, &u.MIME, &u.Size, &u.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// AllUploads lists every file on this server for admins, newest first:
// users' (with their username) and guests' (with their IP).
func (s *Store) AllUploads(ctx context.Context) ([]Upload, error) {
	rows, err := s.query(ctx, `SELECT u.user_id, u.token, u.name, u.mime, u.size, u.created_at, COALESCE(us.username, ''), ''
		FROM uploads u LEFT JOIN users us ON us.id = u.user_id
		UNION ALL SELECT 0, token, name, mime, size, created_at, '', ip FROM guest_uploads
		ORDER BY 6 DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Upload{}
	for rows.Next() {
		var u Upload
		if err := rows.Scan(&u.UserID, &u.Token, &u.Name, &u.MIME, &u.Size, &u.CreatedAt, &u.Owner, &u.IP); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) AddUpload(ctx context.Context, u *Upload) error {
	u.CreatedAt = nowMs()
	return s.queryRow(ctx, `INSERT INTO uploads (user_id, token, name, mime, size, created_at) VALUES (?, ?, ?, ?, ?, ?) RETURNING id`,
		u.UserID, u.Token, u.Name, u.MIME, u.Size, u.CreatedAt).Scan(&u.ID)
}

func (s *Store) UploadByToken(ctx context.Context, token string) (*Upload, error) {
	u := &Upload{}
	err := s.queryRow(ctx, `SELECT id, user_id, token, name, mime, size, created_at FROM uploads WHERE token = ?
		UNION ALL SELECT 0, 0, token, name, mime, size, created_at FROM guest_uploads WHERE token = ? LIMIT 1`, token, token).
		Scan(&u.ID, &u.UserID, &u.Token, &u.Name, &u.MIME, &u.Size, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

func (s *Store) UploadUsage(ctx context.Context, userID int64) (int64, error) {
	var n int64
	err := s.queryRow(ctx, `SELECT COALESCE(SUM(size), 0) FROM uploads WHERE user_id = ?`, userID).Scan(&n)
	return n, err
}

// ExpiredUploads returns tokens of uploads created before cutoff (ms).
func (s *Store) ExpiredUploads(ctx context.Context, cutoff int64) ([]string, error) {
	return s.tokens(ctx, `SELECT token FROM uploads WHERE created_at < ?`, cutoff)
}

func (s *Store) AllUploadTokens(ctx context.Context) ([]string, error) {
	return s.tokens(ctx, `SELECT token FROM uploads UNION ALL SELECT token FROM guest_uploads`)
}

// GuestUpload is a file sent by a /public guest.
type GuestUpload struct {
	Token, IP, Name, MIME string
	Size                  int64
}

func (s *Store) AddGuestUpload(ctx context.Context, u *GuestUpload) error {
	_, err := s.exec(ctx, `INSERT INTO guest_uploads (token, ip, name, mime, size, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		u.Token, u.IP, u.Name, u.MIME, u.Size, nowMs())
	return err
}

// GuestUsage is what an IP uploaded since a time: bytes and files.
func (s *Store) GuestUsage(ctx context.Context, ip string, since int64) (bytes, files int64, err error) {
	err = s.queryRow(ctx, `SELECT COALESCE(SUM(size), 0), COUNT(*) FROM guest_uploads WHERE ip = ? AND created_at >= ?`, ip, since).Scan(&bytes, &files)
	return
}

func (s *Store) ExpiredGuestUploads(ctx context.Context, cutoff int64) ([]string, error) {
	return s.tokens(ctx, `SELECT token FROM guest_uploads WHERE created_at < ?`, cutoff)
}

func (s *Store) tokens(ctx context.Context, q string, args ...any) ([]string, error) {
	rows, err := s.query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) DeleteUpload(ctx context.Context, token string) error {
	if _, err := s.exec(ctx, `DELETE FROM uploads WHERE token = ?`, token); err != nil {
		return err
	}
	_, err := s.exec(ctx, `DELETE FROM guest_uploads WHERE token = ?`, token)
	return err
}

// SetUserBindIP sets a user's outgoing address ("" clears it). Admin only.
func (s *Store) SetUserBindIP(ctx context.Context, username, ip string) error {
	u, err := s.UserByName(ctx, username)
	if err != nil {
		return err
	}
	_, err = s.exec(ctx, `UPDATE users SET bind_ip = ? WHERE id = ?`, ip, u.ID)
	return err
}

// SetNetworkBindIP sets the outgoing address of one of a user's networks
// (matched by name, case-insensitively). Admin only.
func (s *Store) SetNetworkBindIP(ctx context.Context, username, network, ip string) error {
	u, err := s.UserByName(ctx, username)
	if err != nil {
		return err
	}
	r, err := s.exec(ctx, `UPDATE networks SET bind_ip = ? WHERE LOWER(name) = LOWER(?) AND user_id = ?`, ip, network, u.ID)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UserByID(ctx context.Context, id int64) (*User, error) {
	u := &User{}
	err := s.queryRow(ctx, `SELECT id, username, password_hash, admin, bind_ip, max_networks, suspended_at, suspend_reason, last_used, idle_from, note FROM users WHERE id = ?`, id).
		Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Admin, &u.BindIP, &u.MaxNetworks, &u.SuspendedAt, &u.SuspendReason, &u.LastUsed, &u.IdleFrom, &u.Note)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

func (s *Store) SetAdmin(ctx context.Context, userID int64, admin bool) error {
	_, err := s.exec(ctx, `UPDATE users SET admin = ?, idle_from = ? WHERE id = ?`, admin, nowMs(), userID)
	return err
}

// SetSuspended suspends a user since at (unix ms), or lifts it (at = 0).
func (s *Store) SetSuspended(ctx context.Context, userID, at int64, reason string) error {
	_, err := s.exec(ctx, `UPDATE users SET suspended_at = ?, suspend_reason = ?, idle_from = ? WHERE id = ?`, at, reason, nowMs(), userID)
	return err
}

// ActiveUserIDs are the users who exist and aren't suspended.
func (s *Store) ActiveUserIDs(ctx context.Context) (map[int64]bool, error) {
	rows, err := s.query(ctx, `SELECT id FROM users WHERE suspended_at = 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// NetworkBlock is a network an admin doesn't let a user add.
type NetworkBlock struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Host string `json:"host"`
}

func (s *Store) NetworkBlocks(ctx context.Context, userID int64) ([]NetworkBlock, error) {
	rows, err := s.query(ctx, `SELECT id, name, host FROM network_blocks WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NetworkBlock{}
	for rows.Next() {
		var b NetworkBlock
		if err := rows.Scan(&b.ID, &b.Name, &b.Host); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) AddNetworkBlock(ctx context.Context, userID int64, name, host string) error {
	_, err := s.exec(ctx, `INSERT INTO network_blocks (user_id, name, host) VALUES (?, ?, ?) ON CONFLICT (user_id, host) DO UPDATE SET name = excluded.name`, userID, name, host)
	return err
}

func (s *Store) DeleteNetworkBlock(ctx context.Context, userID, id int64) error {
	_, err := s.exec(ctx, `DELETE FROM network_blocks WHERE id = ? AND user_id = ?`, id, userID)
	return err
}

func (s *Store) SetMaxNetworks(ctx context.Context, userID int64, n int) error {
	_, err := s.exec(ctx, `UPDATE users SET max_networks = ? WHERE id = ?`, n, userID)
	return err
}

func (s *Store) SetUserBindIPByID(ctx context.Context, userID int64, ip string) error {
	_, err := s.exec(ctx, `UPDATE users SET bind_ip = ? WHERE id = ?`, ip, userID)
	return err
}

func (s *Store) SetNetworkBindIPByID(ctx context.Context, networkID int64, ip string) error {
	_, err := s.exec(ctx, `UPDATE networks SET bind_ip = ? WHERE id = ?`, ip, networkID)
	return err
}

// CountAdmins counts the admins who can log in (not the suspended ones).
func (s *Store) CountAdmins(ctx context.Context) (int, error) {
	var n int
	err := s.queryRow(ctx, `SELECT COUNT(*) FROM users WHERE admin = ? AND suspended_at = 0`, true).Scan(&n)
	return n, err
}

// DeleteUser removes a user; sessions, networks, buffers, messages and
// upload records go with it (ON DELETE CASCADE).
func (s *Store) DeleteUser(ctx context.Context, userID int64) error {
	_, err := s.exec(ctx, `DELETE FROM users WHERE id = ?`, userID)
	return err
}

func (s *Store) SetClientCert(ctx context.Context, userID, networkID int64, pem string) error {
	_, err := s.exec(ctx, `UPDATE networks SET client_cert = ? WHERE id = ? AND user_id = ?`, pem, networkID, userID)
	return err
}

// Held-back private messages (PM blocker) live in the server buffer as
// type "blocked"; actions keep their "\x01ACTION " prefix.
const actionPrefix = "\x01ACTION "

type BlockedSender struct {
	Nick     string `json:"nick"`
	Count    int    `json:"count"`
	Last     string `json:"last"`
	LastTime int64  `json:"lastTime"`
}

func (s *Store) BlockedSenders(ctx context.Context, bufferID int64) ([]BlockedSender, error) {
	rows, err := s.query(ctx, `SELECT m.nick, c.n, m.text, m.time FROM messages m
		JOIN (SELECT LOWER(nick) AS k, COUNT(*) AS n, MAX(id) AS last FROM messages WHERE buffer_id = ? AND type = 'blocked' GROUP BY LOWER(nick)) c
		ON m.id = c.last ORDER BY m.time DESC`, bufferID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BlockedSender{}
	for rows.Next() {
		var b BlockedSender
		if err := rows.Scan(&b.Nick, &b.Count, &b.Last, &b.LastTime); err != nil {
			return nil, err
		}
		b.Last = strings.TrimPrefix(b.Last, actionPrefix)
		out = append(out, b)
	}
	return out, rows.Err()
}

// MoveBlocked turns a sender's held messages into normal messages of a
// conversation buffer (unread, as they were never seen).
func (s *Store) MoveBlocked(ctx context.Context, fromBuf int64, nick string, toBuf int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	where := ` WHERE buffer_id = ? AND type = 'blocked' AND LOWER(nick) = LOWER(?)`
	if _, err := tx.ExecContext(ctx, s.q(`UPDATE messages SET buffer_id = ?, type = 'action', text = SUBSTR(text, ?), highlight = ?`+where+` AND SUBSTR(text, 1, ?) = ?`),
		toBuf, len(actionPrefix)+1, true, fromBuf, nick, len(actionPrefix), actionPrefix); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.q(`UPDATE messages SET buffer_id = ?, type = 'message', highlight = ?`+where), toBuf, true, fromBuf, nick); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteBlocked drops a sender's held messages ("" = everyone's).
func (s *Store) DeleteBlocked(ctx context.Context, bufferID int64, nick string) error {
	if nick == "" {
		_, err := s.exec(ctx, `DELETE FROM messages WHERE buffer_id = ? AND type = 'blocked'`, bufferID)
		return err
	}
	_, err := s.exec(ctx, `DELETE FROM messages WHERE buffer_id = ? AND type = 'blocked' AND LOWER(nick) = LOWER(?)`, bufferID, nick)
	return err
}

// HasBlocked reports whether a sender already has a held message.
func (s *Store) HasBlocked(ctx context.Context, bufferID int64, nick string) (bool, error) {
	var n int
	err := s.queryRow(ctx, `SELECT COUNT(*) FROM messages WHERE buffer_id = ? AND type = 'blocked' AND LOWER(nick) = LOWER(?)`, bufferID, nick).Scan(&n)
	return n > 0, err
}

type Ignore struct {
	ID        int64  `json:"id"`
	NetworkID int64  `json:"networkId"`
	Mask      string `json:"mask"`
	Channels  string `json:"channels"` // space-separated; "" = everywhere
	Expires   int64  `json:"expires"`  // unix ms; 0 = never
	Note      string `json:"note"`
	Created   int64  `json:"created"`
}

func (s *Store) Ignores(ctx context.Context, networkID int64) ([]Ignore, error) {
	rows, err := s.query(ctx, `SELECT id, network_id, mask, channels, expires, note, created FROM ignores WHERE network_id = ? ORDER BY id`, networkID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Ignore{}
	for rows.Next() {
		var i Ignore
		if err := rows.Scan(&i.ID, &i.NetworkID, &i.Mask, &i.Channels, &i.Expires, &i.Note, &i.Created); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (s *Store) AddIgnore(ctx context.Context, i *Ignore) error {
	i.Created = nowMs()
	return s.queryRow(ctx, `INSERT INTO ignores (network_id, mask, channels, expires, note, created) VALUES (?, ?, ?, ?, ?, ?) RETURNING id`,
		i.NetworkID, i.Mask, i.Channels, i.Expires, i.Note, i.Created).Scan(&i.ID)
}

func (s *Store) DeleteIgnore(ctx context.Context, networkID, id int64) error {
	_, err := s.exec(ctx, `DELETE FROM ignores WHERE network_id = ? AND id = ?`, networkID, id)
	return err
}

// HostLines returns nick's newest line of each kind that has a user@host, among
// the last limit lines of a buffer.
func (s *Store) HostLines(ctx context.Context, bufferID int64, nick string, limit int) []Message {
	rows, err := s.query(ctx, `SELECT id, type, text FROM messages WHERE id IN (
		SELECT MAX(id) FROM (SELECT id, type, nick FROM messages WHERE buffer_id = ? ORDER BY id DESC LIMIT ?) AS l
		WHERE type IN ('join', 'part', 'quit', 'chghost') AND LOWER(nick) = ? GROUP BY type)`, bufferID, limit, strings.ToLower(nick))
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		if rows.Scan(&m.ID, &m.Type, &m.Text) == nil {
			out = append(out, m)
		}
	}
	return out
}

// ChatRange returns chat lines (message/action/notice, not ignored) of a
// buffer strictly between after and before (unix ms; 0 = unbounded),
// oldest first. newest=true takes the newest `limit` of that range,
// otherwise the oldest.
func (s *Store) ChatRange(ctx context.Context, bufferID, after, before int64, limit int, newest bool) ([]Message, error) {
	if before <= 0 {
		before = 1 << 62
	}
	order := "ASC"
	if newest {
		order = "DESC"
	}
	rows, err := s.query(ctx, `SELECT id, buffer_id, time, type, nick, text, self, highlight, msgid FROM messages
		WHERE buffer_id = ? AND time > ? AND time < ? AND type IN ('message', 'action', 'notice') AND ignored = ''
		ORDER BY time `+order+`, id `+order+` LIMIT ?`, bufferID, after, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.BufferID, &m.Time, &m.Type, &m.Nick, &m.Text, &m.Self, &m.Highlight, &m.MsgID); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if newest {
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	return out, rows.Err()
}

// MessageTimeByRef finds a message of the buffer by its IRC msgid or by
// LoungeChat's own "lc-<id>" and returns its time.
func (s *Store) MessageTimeByRef(ctx context.Context, bufferID int64, ref string) (int64, error) {
	var t int64
	if id, ok := strings.CutPrefix(ref, "lc-"); ok {
		err := s.queryRow(ctx, `SELECT time FROM messages WHERE buffer_id = ? AND id = ?`, bufferID, id).Scan(&t)
		return t, err
	}
	err := s.queryRow(ctx, `SELECT time FROM messages WHERE buffer_id = ? AND msgid = ? LIMIT 1`, bufferID, ref).Scan(&t)
	return t, err
}

// MessageTime returns a message's time (0 if unknown).
func (s *Store) MessageTime(ctx context.Context, id int64) int64 {
	var t int64
	s.queryRow(ctx, `SELECT time FROM messages WHERE id = ?`, id).Scan(&t)
	return t
}

// MessageAtOrBefore returns the id of the newest message at or before t.
func (s *Store) MessageAtOrBefore(ctx context.Context, bufferID, t int64) int64 {
	var id int64
	s.queryRow(ctx, `SELECT id FROM messages WHERE buffer_id = ? AND time <= ? ORDER BY time DESC, id DESC LIMIT 1`, bufferID, t).Scan(&id)
	return id
}

type PluginUser struct {
	Plugin   string `json:"plugin"`
	Enabled  bool   `json:"enabled"`
	Settings string `json:"settings"` // JSON object
	Networks string `json:"networks"` // "" = all, else comma-separated network ids
}

// PluginUsers returns a user's plugin rows (missing plugins = never touched).
func (s *Store) PluginUsers(ctx context.Context, userID int64) (map[string]PluginUser, error) {
	rows, err := s.query(ctx, `SELECT plugin, enabled, settings, networks FROM plugin_users WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]PluginUser{}
	for rows.Next() {
		var p PluginUser
		if err := rows.Scan(&p.Plugin, &p.Enabled, &p.Settings, &p.Networks); err != nil {
			return nil, err
		}
		out[p.Plugin] = p
	}
	return out, rows.Err()
}

func (s *Store) SetPluginUser(ctx context.Context, userID int64, p PluginUser) error {
	_, err := s.exec(ctx, `INSERT INTO plugin_users (user_id, plugin, enabled, settings, networks) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (user_id, plugin) DO UPDATE SET enabled = excluded.enabled, settings = excluded.settings, networks = excluded.networks`,
		userID, p.Plugin, p.Enabled, p.Settings, p.Networks)
	return err
}

func (s *Store) PluginKVGet(ctx context.Context, userID int64, plugin, k string) (string, bool, error) {
	var v string
	err := s.queryRow(ctx, `SELECT v FROM plugin_kv WHERE user_id = ? AND plugin = ? AND k = ?`, userID, plugin, k).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return v, err == nil, err
}

func (s *Store) PluginKVSet(ctx context.Context, userID int64, plugin, k, v string) error {
	_, err := s.exec(ctx, `INSERT INTO plugin_kv (user_id, plugin, k, v) VALUES (?, ?, ?, ?)
		ON CONFLICT (user_id, plugin, k) DO UPDATE SET v = excluded.v`, userID, plugin, k, v)
	return err
}

func (s *Store) PluginKVDelete(ctx context.Context, userID int64, plugin, k string) error {
	_, err := s.exec(ctx, `DELETE FROM plugin_kv WHERE user_id = ? AND plugin = ? AND k = ?`, userID, plugin, k)
	return err
}

func (s *Store) PluginKVKeys(ctx context.Context, userID int64, plugin, prefix string) ([]string, error) {
	rows, err := s.query(ctx, `SELECT k FROM plugin_kv WHERE user_id = ? AND plugin = ? AND SUBSTR(k, 1, LENGTH(?)) = ? ORDER BY k LIMIT 1000`,
		userID, plugin, prefix, prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Store) PluginKVSize(ctx context.Context, userID int64, plugin string) int64 {
	var n sql.NullInt64
	s.queryRow(ctx, `SELECT SUM(LENGTH(k) + LENGTH(v)) FROM plugin_kv WHERE user_id = ? AND plugin = ?`, userID, plugin).Scan(&n)
	return n.Int64
}

// PluginGlobals returns the admin's Global/per-user choices made in the web UI.
func (s *Store) PluginGlobals(ctx context.Context) (map[string]bool, error) {
	rows, err := s.query(ctx, `SELECT plugin, global FROM plugin_admin`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var p string
		var g bool
		if err := rows.Scan(&p, &g); err != nil {
			return nil, err
		}
		out[p] = g
	}
	return out, rows.Err()
}

func (s *Store) SetPluginGlobal(ctx context.Context, plugin string, global bool) error {
	_, err := s.exec(ctx, `INSERT INTO plugin_admin (plugin, global) VALUES (?, ?)
		ON CONFLICT (plugin) DO UPDATE SET global = excluded.global`, plugin, global)
	return err
}

// SessionTokens lists a user's session tokens.
func (s *Store) SessionTokens(ctx context.Context, userID int64) ([]string, error) {
	rows, err := s.query(ctx, `SELECT token FROM sessions WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

type RemoteUpload struct {
	ID         int64  `json:"id"`
	UserID     int64  `json:"-"`
	Provider   string `json:"provider"`
	URL        string `json:"url"`
	Name       string `json:"name"`
	Size       int64  `json:"size"`
	DeleteInfo string `json:"-"`
	CanDelete  bool   `json:"canDelete"`
	Expires    int64  `json:"expires"`
	Created    int64  `json:"created"`
}

func (s *Store) AddRemoteUpload(ctx context.Context, r *RemoteUpload) error {
	r.Created = nowMs()
	return s.queryRow(ctx, `INSERT INTO remote_uploads (user_id, provider, url, name, size, delete_info, expires, created) VALUES (?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		r.UserID, r.Provider, r.URL, r.Name, r.Size, r.DeleteInfo, r.Expires, r.Created).Scan(&r.ID)
}

func (s *Store) RemoteUploads(ctx context.Context, userID int64) ([]RemoteUpload, error) {
	// expired ones are just history: drop them
	s.exec(ctx, `DELETE FROM remote_uploads WHERE expires > 0 AND expires < ?`, nowMs())
	rows, err := s.query(ctx, `SELECT id, provider, url, name, size, delete_info, expires, created FROM remote_uploads WHERE user_id = ? ORDER BY id DESC LIMIT 200`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RemoteUpload{}
	for rows.Next() {
		var r RemoteUpload
		if err := rows.Scan(&r.ID, &r.Provider, &r.URL, &r.Name, &r.Size, &r.DeleteInfo, &r.Expires, &r.Created); err != nil {
			return nil, err
		}
		r.UserID, r.CanDelete = userID, r.DeleteInfo != ""
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) RemoteUpload(ctx context.Context, userID, id int64) (*RemoteUpload, error) {
	r := &RemoteUpload{}
	err := s.queryRow(ctx, `SELECT id, provider, url, name, size, delete_info, expires, created FROM remote_uploads WHERE user_id = ? AND id = ?`, userID, id).
		Scan(&r.ID, &r.Provider, &r.URL, &r.Name, &r.Size, &r.DeleteInfo, &r.Expires, &r.Created)
	r.UserID = userID
	return r, err
}

func (s *Store) DeleteRemoteUpload(ctx context.Context, userID, id int64) error {
	_, err := s.exec(ctx, `DELETE FROM remote_uploads WHERE user_id = ? AND id = ?`, userID, id)
	return err
}

func (s *Store) Avatar(ctx context.Context, userID int64) string {
	var v string
	s.queryRow(ctx, `SELECT avatar FROM users WHERE id = ?`, userID).Scan(&v)
	return v
}

func (s *Store) AvatarLocked(ctx context.Context, userID int64) bool {
	var v bool
	s.queryRow(ctx, `SELECT avatar_locked FROM users WHERE id = ?`, userID).Scan(&v)
	return v
}

func (s *Store) SetAvatarLocked(ctx context.Context, userID int64, locked bool) error {
	_, err := s.exec(ctx, `UPDATE users SET avatar_locked = ? WHERE id = ?`, locked, userID)
	return err
}

func (s *Store) SetAvatar(ctx context.Context, userID int64, url string) error {
	_, err := s.exec(ctx, `UPDATE users SET avatar = ? WHERE id = ?`, url, userID)
	return err
}

func (s *Store) ServerKV(ctx context.Context, k string) (string, bool) {
	var v string
	err := s.queryRow(ctx, `SELECT v FROM server_kv WHERE k = ?`, k).Scan(&v)
	return v, err == nil
}

func (s *Store) SetServerKV(ctx context.Context, k, v string) error {
	_, err := s.exec(ctx, `INSERT INTO server_kv (k, v) VALUES (?, ?) ON CONFLICT (k) DO UPDATE SET v = excluded.v`, k, v)
	return err
}

type PushSub struct {
	ID       int64
	UserID   int64
	Endpoint string
	P256dh   string
	Auth     string
	Label    string
	Session  string // the login's token: ending it deletes the subscription
}

// ErrPushTaken / ErrPushLimit: see AddPushSub.
var (
	ErrPushTaken = errors.New("this device is subscribed by another account")
	ErrPushLimit = errors.New("too many devices with push notifications (10 at most)")
)

// AddPushSub stores (or refreshes) a user's subscription. An endpoint that
// belongs to another account isn't taken over.
func (s *Store) AddPushSub(ctx context.Context, p PushSub) error {
	var owner int64
	err := s.queryRow(ctx, `SELECT user_id FROM push_subs WHERE endpoint = ?`, p.Endpoint).Scan(&owner)
	switch {
	case err == nil && owner != p.UserID:
		return ErrPushTaken
	case err == nil:
		_, err = s.exec(ctx, `UPDATE push_subs SET p256dh = ?, auth = ?, label = ?, session = ? WHERE endpoint = ? AND user_id = ?`,
			p.P256dh, p.Auth, p.Label, nullStr(p.Session), p.Endpoint, p.UserID)
		return err
	case err != sql.ErrNoRows:
		return err
	}
	var n int
	if err := s.queryRow(ctx, `SELECT COUNT(*) FROM push_subs WHERE user_id = ?`, p.UserID).Scan(&n); err != nil {
		return err
	}
	if n >= 10 {
		return ErrPushLimit
	}
	_, err = s.exec(ctx, `INSERT INTO push_subs (user_id, endpoint, p256dh, auth, label, created, session) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		p.UserID, p.Endpoint, p.P256dh, p.Auth, p.Label, nowMs(), nullStr(p.Session))
	return err
}

func nullStr(v string) sql.NullString { return sql.NullString{String: v, Valid: v != ""} }

// KeepPushSub ties a subscription the user already has to the login it's
// used in now. It never adds one.
func (s *Store) KeepPushSub(ctx context.Context, userID int64, endpoint, session string) error {
	_, err := s.exec(ctx, `UPDATE push_subs SET session = ? WHERE endpoint = ? AND user_id = ?`, nullStr(session), endpoint, userID)
	return err
}

func (s *Store) PushSubs(ctx context.Context, userID int64) ([]PushSub, error) {
	rows, err := s.query(ctx, `SELECT id, endpoint, p256dh, auth, label, COALESCE(session, '') FROM push_subs WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PushSub
	for rows.Next() {
		p := PushSub{UserID: userID}
		if err := rows.Scan(&p.ID, &p.Endpoint, &p.P256dh, &p.Auth, &p.Label, &p.Session); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// DeletePushSub removes a subscription; userID 0 = any user (expired endpoints).
func (s *Store) DeletePushSub(ctx context.Context, userID int64, endpoint string) error {
	if userID == 0 {
		_, err := s.exec(ctx, `DELETE FROM push_subs WHERE endpoint = ?`, endpoint)
		return err
	}
	_, err := s.exec(ctx, `DELETE FROM push_subs WHERE user_id = ? AND endpoint = ?`, userID, endpoint)
	return err
}

// eachPrunable calls f for every buffer (of one user, or all: 0) with lines that may go when the
// newest keep lines are kept; only ids up to limit may be deleted.
func (s *Store) eachPrunable(ctx context.Context, userID int64, keep int, f func(buffer, limit int64) error) error {
	rows, err := s.query(ctx, `SELECT b.id FROM buffers b JOIN networks n ON n.id = b.network_id WHERE ? = 0 OR n.user_id = ?`, userID, userID)
	if err != nil {
		return err
	}
	var bufs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		bufs = append(bufs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, b := range bufs {
		// newest line that may go: the (keep+1)th newest
		var limit int64 = 1 << 62
		if keep > 0 {
			err := s.queryRow(ctx, `SELECT id FROM messages WHERE buffer_id = ? ORDER BY id DESC LIMIT 1 OFFSET ?`, b, keep).Scan(&limit)
			if err == sql.ErrNoRows {
				continue // fewer than keep lines
			} else if err != nil {
				return err
			}
		}
		if err := f(b, limit); err != nil {
			return err
		}
	}
	return nil
}

// PruneMessages deletes lines of one user (0 = all) older than cutoff (unix ms), keeping the newest
// keep lines of every buffer. Deletes in batches so the database isn't
// locked for long. Returns how many lines went.
func (s *Store) PruneMessages(ctx context.Context, userID, cutoff int64, keep int) (int64, error) {
	var total int64
	err := s.eachPrunable(ctx, userID, keep, func(b, limit int64) error {
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			res, err := s.exec(ctx, `DELETE FROM messages WHERE id IN (
				SELECT id FROM messages WHERE buffer_id = ? AND id <= ? AND time < ? LIMIT 2000)`, b, limit, cutoff)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			total += n
			if n < 2000 {
				return nil
			}
		}
	})
	return total, err
}

// CountPrunable is what PruneMessages would delete: how many lines, out of
// how many, and the size of their text in bytes.
func (s *Store) CountPrunable(ctx context.Context, userID, cutoff int64, keep int) (lines, all, size int64, err error) {
	if err = s.queryRow(ctx, `SELECT COUNT(*) FROM messages WHERE ? = 0 OR buffer_id IN (
		SELECT b.id FROM buffers b JOIN networks n ON n.id = b.network_id WHERE n.user_id = ?)`, userID, userID).Scan(&all); err != nil {
		return
	}
	err = s.eachPrunable(ctx, userID, keep, func(b, limit int64) error {
		var n, sz int64
		err := s.queryRow(ctx, `SELECT COUNT(*), COALESCE(SUM(octet_length(text) + octet_length(nick)), 0)
			FROM messages WHERE buffer_id = ? AND id <= ? AND time < ?`, b, limit, cutoff).Scan(&n, &sz)
		lines, size = lines+n, size+sz
		return err
	})
	return
}

// PruneRemoteUploads forgets third-party uploads whose expiry has passed.
func (s *Store) PruneRemoteUploads(ctx context.Context) (int64, error) {
	res, err := s.exec(ctx, `DELETE FROM remote_uploads WHERE expires > 0 AND expires < ?`, nowMs())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// AvatarURLs lists every user's avatar URL (for orphan cleanup).
func (s *Store) AvatarURLs(ctx context.Context) ([]string, error) {
	rows, err := s.query(ctx, `SELECT avatar FROM users WHERE avatar <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// Hit is a search or highlights result: a message and where it was.
type Hit struct {
	Message
	NetworkID int64 `json:"networkId"`
}

const hitCols = `m.id, m.buffer_id, m.time, m.type, m.nick, m.text, m.self, m.highlight, b.network_id`

func scanHits(rows *sql.Rows) ([]Hit, error) {
	defer rows.Close()
	var out []Hit
	for rows.Next() {
		var h Hit
		if err := rows.Scan(&h.ID, &h.BufferID, &h.Time, &h.Type, &h.Nick, &h.Text, &h.Self, &h.Highlight, &h.NetworkID); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// SearchQuery: text to find (case-insensitive), optionally limited to a
// network, a buffer or a sender. Results are newest first, before the
// message id Before (0 = from the newest).
type SearchQuery struct {
	UserID, NetworkID, BufferID int64
	Text, From                  string
	Before                      int64
	Limit                       int
}

func likeEscape(s string) string {
	return "%" + strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_").Replace(s) + "%"
}

func (s *Store) Search(ctx context.Context, q SearchQuery) ([]Hit, error) {
	like := "LIKE"
	if s.postgres {
		like = "ILIKE"
	}
	where := []string{"n.user_id = ?", "m.type IN ('message', 'action', 'notice')", "m.ignored = ''"}
	args := []any{q.UserID}
	if q.Text != "" {
		where = append(where, "m.text "+like+" ? ESCAPE '\\'")
		args = append(args, likeEscape(q.Text))
	}
	if q.From != "" {
		where = append(where, "LOWER(m.nick) = LOWER(?)")
		args = append(args, q.From)
	}
	if q.NetworkID > 0 {
		where = append(where, "b.network_id = ?")
		args = append(args, q.NetworkID)
	}
	if q.BufferID > 0 {
		where = append(where, "m.buffer_id = ?")
		args = append(args, q.BufferID)
	}
	if q.Before > 0 {
		where = append(where, "m.id < ?")
		args = append(args, q.Before)
	}
	args = append(args, q.Limit)
	rows, err := s.query(ctx, `SELECT `+hitCols+` FROM messages m JOIN buffers b ON b.id = m.buffer_id JOIN networks n ON n.id = b.network_id
		WHERE `+strings.Join(where, " AND ")+` ORDER BY m.id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	return scanHits(rows)
}

// Highlights lists the user's highlights, newest first.
func (s *Store) Highlights(ctx context.Context, userID, before int64, limit int) ([]Hit, error) {
	if before <= 0 {
		before = 1 << 62
	}
	rows, err := s.query(ctx, `SELECT `+hitCols+` FROM messages m JOIN buffers b ON b.id = m.buffer_id JOIN networks n ON n.id = b.network_id
		WHERE m.highlight AND n.user_id = ? AND m.id < ? AND m.ignored = '' ORDER BY m.id DESC LIMIT ?`, userID, before, limit)
	if err != nil {
		return nil, err
	}
	return scanHits(rows)
}

// After returns up to limit lines of a buffer from message id (included)
// onwards, oldest first.
func (s *Store) After(ctx context.Context, bufferID, id int64, limit int) ([]Message, error) {
	var t int64
	if err := s.queryRow(ctx, `SELECT time FROM messages WHERE id = ? AND buffer_id = ?`, id, bufferID).Scan(&t); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	rows, err := s.query(ctx, `SELECT `+msgCols+` FROM messages
		WHERE buffer_id = ? AND (time > ? OR (time = ? AND id >= ?)) ORDER BY time, id LIMIT ?`, bufferID, t, t, id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		if err := scanMsg(rows, &m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return s.withReactions(ctx, bufferID, out), nil
}

// SetNetworkNick saves the nick the user chose with /nick as the network's nick.
// SetNetworkEnabled records whether a network connects on start.
func (s *Store) SetNetworkEnabled(ctx context.Context, id int64, on bool) error {
	_, err := s.exec(ctx, `UPDATE networks SET enabled=? WHERE id=?`, on, id)
	return err
}

// LastIP is the server address that last sent this network a welcome.
func (s *Store) LastIP(ctx context.Context, id int64) string {
	var ip string
	_ = s.queryRow(ctx, `SELECT last_ip FROM networks WHERE id=?`, id).Scan(&ip)
	return ip
}

func (s *Store) SetSASL(ctx context.Context, n *Network) error {
	_, err := s.exec(ctx, `UPDATE networks SET sasl_user=?, sasl_pass=? WHERE id=?`, n.SASLUser, n.SASLPass, n.ID)
	return err
}

func (s *Store) SetSTS(ctx context.Context, n *Network) error {
	_, err := s.exec(ctx, `UPDATE networks SET sts_port=?, sts_duration=?, sts_until=? WHERE id=?`, n.STSPort, n.STSDuration, n.STSUntil, n.ID)
	return err
}

func (s *Store) SetLastIP(ctx context.Context, id int64, ip string) error {
	_, err := s.exec(ctx, `UPDATE networks SET last_ip=? WHERE id=?`, ip, id)
	return err
}

func (s *Store) SetNetworkNick(ctx context.Context, id, userID int64, nick string) error {
	_, err := s.exec(ctx, `UPDATE networks SET nick=? WHERE id=? AND user_id=?`, nick, id, userID)
	return err
}

// IsLater reports whether message a comes after message b in (time, id)
// order, the order unread lines are counted in. b == 0 means "nothing read".
func (s *Store) IsLater(ctx context.Context, bufferID, a, b int64) bool {
	var at, bt int64
	// a must be a line of this buffer: a read marker can't point at (and so
	// reveal the time of) another user's message
	if s.queryRow(ctx, `SELECT time FROM messages WHERE id = ? AND buffer_id = ?`, a, bufferID).Scan(&at) != nil {
		return false
	}
	if b <= 0 {
		return true
	}
	if s.queryRow(ctx, `SELECT time FROM messages WHERE id = ?`, b).Scan(&bt) != nil {
		return true // the old marker is gone (retention): any real line is later
	}
	return at > bt || (at == bt && a > b)
}

// HasLines reports whether a buffer holds at least n messages.
func (s *Store) HasLines(ctx context.Context, bufferID int64, n int) bool {
	if n <= 0 {
		return true
	}
	var id int64
	err := s.queryRow(ctx, `SELECT id FROM messages WHERE buffer_id = ? ORDER BY id DESC LIMIT 1 OFFSET ?`, bufferID, max(n-1, 0)).Scan(&id)
	return err == nil
}
