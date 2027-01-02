-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

-- The schema Pisati starts from. Every table but the two search indexes is
-- STRICT, so that SQLite refuses a value of the wrong type rather than
-- storing it, and every timestamp is an INTEGER count of milliseconds since
-- the Unix epoch, UTC.
--
-- There is no Down section: Pisati never migrates a database down. A
-- database goes back to an earlier state by being restored from a backup.

-- +goose Up

-- One row an account. Its username is held in lower case, and is never
-- given to another account once this one is gone (username_tombstones).
-- AUTOINCREMENT keeps a deleted account's ID from ever going to a new
-- one, so that an ID names one account for as long as the database lives.
-- origin is how the account was made; invite_id the invite that made it,
-- while that invite is kept. webauthn_handle is the random user handle its
-- passkeys carry, which names no one. password_hash, totp_secret and
-- totp_last_step are NULL until the account has a password or a TOTP key;
-- enrolled_at is NULL until the account has set up how it signs in.
-- totp_drift is how far the code last accepted was from the step it was
-- checked in: 0 for that step's code, -1 for the step before's. It is a
-- record alone, and never moves which codes are taken. totp_recovered_at
-- is when a recovery set the TOTP key up, NULL for a key set up any other
-- way: such a key confirms who its user is, as a step-up does, only a day
-- after. first_signed_in_at
-- is when the account first finished a sign-in, NULL until then: a new
-- account's first sign-in tells of no new browser. The log_ columns are
-- the head of the account's security log's chain: the number of its
-- newest entry and that entry's MAC, NULL before the first; the highest
-- number the retention's sweep removed; and the head's own MAC over the
-- three, under the key security_log_key holds, NULL before the first
-- entry.
CREATE TABLE users (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    public_id TEXT NOT NULL UNIQUE,
    username TEXT NOT NULL UNIQUE,
    role TEXT NOT NULL CHECK (role IN ('owner', 'admin', 'trusted', 'user')),
    state TEXT NOT NULL CHECK (state IN ('pending', 'active', 'disabled')),
    origin TEXT NOT NULL CHECK (origin IN ('cli', 'setup', 'signup', 'invite', 'provider')),
    invite_id INTEGER REFERENCES invites (id) ON DELETE SET NULL,
    webauthn_handle BLOB NOT NULL UNIQUE,
    password_hash TEXT,
    totp_secret BLOB,
    totp_last_step INTEGER,
    totp_drift INTEGER NOT NULL DEFAULT 0 CHECK (totp_drift IN (-1, 0)),
    totp_recovered_at INTEGER CHECK (totp_recovered_at IS NULL OR totp_secret IS NOT NULL),
    application_note TEXT,
    created_at INTEGER NOT NULL,
    enrolled_at INTEGER,
    first_signed_in_at INTEGER,
    log_seq INTEGER NOT NULL DEFAULT 0 CHECK (log_seq >= 0),
    log_mac BLOB CHECK (length(log_mac) = 32),
    log_swept INTEGER NOT NULL DEFAULT 0 CHECK (log_swept BETWEEN 0 AND log_seq),
    log_head_mac BLOB CHECK (length(log_head_mac) = 32),
    -- An account's block on new blogs, 1 once a blog of it was deleted while
    -- suspended, until an admin lifts it; and its daily email to an admin
    -- or the owner, on until they turn it off, last sent at digest_at, NULL
    -- before the first.
    blogs_held INTEGER NOT NULL DEFAULT 0 CHECK (blogs_held IN (0, 1)),
    digest_on INTEGER NOT NULL DEFAULT 1 CHECK (digest_on IN (0, 1)),
    digest_at INTEGER,
    editor TEXT NOT NULL DEFAULT 'pad' CHECK (editor IN ('pad', 'rich')),
    -- 1 while the account's log begins again after the entry numbered
    -- log_swept: entries up to it may still be there, and are not proven.
    log_acknowledged INTEGER NOT NULL DEFAULT 0 CHECK (log_acknowledged IN (0, 1))
) STRICT;

-- The site has one owner at most: a transfer of ownership demotes the
-- owner before it promotes the next, in one transaction.
CREATE UNIQUE INDEX users_one_owner ON users (role) WHERE role = 'owner';

-- For the accounts of a role, whose invites a change of the site's
-- settings may withdraw.
CREATE INDEX users_by_role ON users (role);

-- For the accounts an invite made, which lose it when it is deleted, and
-- for the sweep, which gives back the use of an invite whose account it
-- deletes.
CREATE INDEX users_by_invite ON users (invite_id);

-- The usernames of deleted accounts, which no account may take again.
CREATE TABLE username_tombstones (
    username TEXT PRIMARY KEY
) STRICT, WITHOUT ROWID;

-- The site's settings: one row, which starts as the defaults.
CREATE TABLE site_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    signup_mode TEXT NOT NULL DEFAULT 'closed' CHECK (signup_mode IN ('closed', 'approval', 'open')),
    invite_makers TEXT NOT NULL DEFAULT 'admins' CHECK (invite_makers IN ('admins', 'everyone')),
    -- The site's settings for blogs: how many blogs an account may have, and
    -- the visibility a new blog starts with, which is never password, as a
    -- new blog has no password yet.
    blogs_per_account INTEGER NOT NULL DEFAULT 1
        CHECK (blogs_per_account BETWEEN 1 AND 10),
    default_visibility TEXT NOT NULL DEFAULT 'unlisted'
        CHECK (default_visibility IN ('public', 'unlisted', 'private')),
    -- The site's name and description, shown on its own pages and feeds; its
    -- three switches, each 0 (off) or 1 (on): the reader, the chorus and
    -- members-only; and when any of them last changed, for Last-Modified.
    site_name TEXT NOT NULL DEFAULT 'Pisati',
    site_description TEXT NOT NULL DEFAULT '',
    reader INTEGER NOT NULL DEFAULT 0 CHECK (reader IN (0, 1)),
    chorus INTEGER NOT NULL DEFAULT 0 CHECK (chorus IN (0, 1)),
    members_only INTEGER NOT NULL DEFAULT 0 CHECK (members_only IN (0, 1)),
    changed_at INTEGER NOT NULL DEFAULT 0,
    -- The site's switches: whether it federates, whether it takes every server
    -- but those blocked or only those listed, whether its NodeInfo shows its
    -- counts of use, and the mode its addresses were last made in, which tells
    -- a change of mode at the next start. federated_mode is empty until the
    -- first start with federation on.
    federation INTEGER NOT NULL DEFAULT 0 CHECK (federation IN (0, 1)),
    federation_mode TEXT NOT NULL DEFAULT 'open' CHECK (federation_mode IN ('open', 'allow-list')),
    nodeinfo_usage INTEGER NOT NULL DEFAULT 0 CHECK (nodeinfo_usage IN (0, 1)),
    federated_mode TEXT NOT NULL DEFAULT '' CHECK (federated_mode IN ('', 'multi', 'single')),
    -- The site's switch for subscriptions, 0 (off) or 1 (on), on until the
    -- operator turns it off.
    subscriptions INTEGER NOT NULL DEFAULT 1 CHECK (subscriptions IN (0, 1)),
    -- The site's switch for the API, 1 (on) until an admin turns it off.
    api INTEGER NOT NULL DEFAULT 1 CHECK (api IN (0, 1)),
    apps INTEGER NOT NULL DEFAULT 0 CHECK (apps IN (0, 1))
) STRICT;

INSERT INTO site_settings (id) VALUES (1);

-- An account's recovery codes, each kept only as its hash.
CREATE TABLE recovery_codes (
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    code_hash BLOB NOT NULL,
    PRIMARY KEY (user_id, code_hash)
) STRICT, WITHOUT ROWID;

-- An account's passkeys: each WebAuthn credential, as the library stores
-- it, with the name its user gave it. recovered_at is when a recovery
-- added the passkey, NULL for one added any other way: such a passkey
-- confirms who its user is, as a step-up does, only a day after.
CREATE TABLE passkeys (
    id INTEGER PRIMARY KEY,
    public_id TEXT NOT NULL UNIQUE,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    credential_id BLOB NOT NULL UNIQUE,
    credential BLOB NOT NULL,
    name TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    last_used_at INTEGER,
    recovered_at INTEGER
) STRICT;

CREATE INDEX passkeys_by_user ON passkeys (user_id);

-- The OIDC provider accounts linked to an account: one a provider, and
-- each provider account linked to one account at most.
CREATE TABLE oidc_identities (
    id INTEGER PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    issuer TEXT NOT NULL,
    subject TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    UNIQUE (issuer, subject),
    UNIQUE (user_id, issuer)
) STRICT;

-- Invites, each kept only as its token's hash. An account made one, or the
-- operator did, with the CLI, and an invite has a maker exactly when an
-- account made it. uses counts the accounts it has made, and last_used_at
-- is when it last made one, NULL until it has: an invite used up ended
-- then, as one withdrawn ended at revoked_at, and one run out of time at
-- expires_at.
CREATE TABLE invites (
    id INTEGER PRIMARY KEY,
    public_id TEXT NOT NULL UNIQUE,
    token_hash BLOB NOT NULL UNIQUE,
    maker_id INTEGER REFERENCES users (id) ON DELETE CASCADE,
    made_by TEXT NOT NULL CHECK (made_by IN ('user', 'operator')),
    max_uses INTEGER NOT NULL CHECK (max_uses BETWEEN 1 AND 100),
    uses INTEGER NOT NULL DEFAULT 0 CHECK (uses BETWEEN 0 AND max_uses),
    expires_at INTEGER NOT NULL,
    revoked_at INTEGER,
    last_used_at INTEGER,
    created_at INTEGER NOT NULL,
    CHECK ((made_by = 'user') = (maker_id IS NOT NULL))
) STRICT;

CREATE INDEX invites_by_maker ON invites (maker_id);

-- For the sweep, which deletes the invites that ended long enough ago:
-- an invite ends when it runs out of time, is withdrawn, or has its last
-- use taken, whichever comes first, and SweepInvites asks by that end in
-- these words.
CREATE INDEX invites_by_end ON invites (min(
    expires_at,
    coalesce(revoked_at, expires_at),
    CASE WHEN uses >= max_uses THEN coalesce(last_used_at, expires_at) ELSE expires_at END
));

-- The one-time links the CLI prints, each kept only as its token's hash:
-- one that sets up a new account (enrol), or one that, once it is used,
-- resets an account's password (password) or every way it signs in
-- (methods). An account has one at most: a new link replaces the one
-- before.
CREATE TABLE one_time_links (
    id INTEGER PRIMARY KEY,
    token_hash BLOB NOT NULL UNIQUE,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    purpose TEXT NOT NULL CHECK (purpose IN ('enrol', 'password', 'methods')),
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
) STRICT;

CREATE UNIQUE INDEX one_time_links_by_user ON one_time_links (user_id);

-- For the sweep, which deletes the links past their lifetime.
CREATE INDEX one_time_links_by_expiry ON one_time_links (expires_at);

-- The steps of a sign-in or a set-up in progress, one a browser, each
-- named by its ID's hash. payload is sealed with the keyring. The browser
-- and system are a coarse reading of the User-Agent the flow was started
-- from, never the string, which a notice of a second step never finished
-- names. first_factor is what a second step's sign-in proved before it,
-- as its sealed state says too, and NULL for every other kind, so that
-- the sweep tells a password's unfinished step from the provider's.
-- prev_hash is the ID's hash of the flow this one replaced in its browser,
-- NULL for none, so that a step begun twice at once in one browser leaves
-- one step, not two.
CREATE TABLE flows (
    id INTEGER PRIMARY KEY,
    id_hash BLOB NOT NULL UNIQUE,
    kind TEXT NOT NULL CHECK (kind IN ('second-step', 'totp-setup', 'passkey', 'provider', 'new-codes', 'provider-account', 'invite')),
    user_id INTEGER REFERENCES users (id) ON DELETE CASCADE,
    payload BLOB NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    spent_at INTEGER,
    first_factor TEXT CHECK (first_factor IN ('password', 'provider')),
    agent_browser TEXT NOT NULL CHECK (agent_browser IN ('other', 'firefox', 'chrome', 'safari', 'edge', 'opera', 'samsung')),
    agent_system TEXT NOT NULL CHECK (agent_system IN ('other', 'windows', 'macos', 'ios', 'android', 'linux', 'chromeos')),
    prev_hash BLOB,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    -- session_id is the signed-in session that began the flow, for a flow a
    -- change on the sign-in and security page begins once its current
    -- credential is checked, so that the same form sent again by that session
    -- finds it; NULL for every other flow, and once the session has ended.
    session_id INTEGER REFERENCES sessions (id) ON DELETE SET NULL,
    CHECK ((kind = 'second-step') = (first_factor IS NOT NULL))
) STRICT;

CREATE INDEX flows_by_user ON flows (user_id);

-- For the second steps a browser began from the same flow, which a new
-- one replaces.
CREATE INDEX flows_by_prev ON flows (prev_hash) WHERE prev_hash IS NOT NULL;

-- For the sweep, which deletes the flows that have expired.
CREATE INDEX flows_by_expiry ON flows (expires_at);

-- The failed sign-ins the throttle counts against each name typed at
-- sign-in, whether or not an account has it, so that every name is kept,
-- judged and forgotten alike. A name is kept as its HMAC-SHA-256 under
-- the key throttle_key holds, never as itself. A row with no failures is
-- deleted rather than kept.
CREATE TABLE name_failures (
    name_hash BLOB PRIMARY KEY,
    failures INTEGER NOT NULL,
    last_failed_at INTEGER NOT NULL
) STRICT, WITHOUT ROWID;

-- For the sweep, which deletes the failures the throttle has forgotten,
-- and for the cap, which drops the names whose last failure is the
-- oldest.
CREATE INDEX name_failures_by_time ON name_failures (last_failed_at);

-- How many names name_failures holds, kept by the two triggers below, so
-- that the cap reads one row rather than counting the table.
CREATE TABLE name_failure_count (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    names INTEGER NOT NULL
) STRICT;

INSERT INTO name_failure_count (id, names) VALUES (1, 0);

-- +goose StatementBegin
CREATE TRIGGER name_failures_counted AFTER INSERT ON name_failures BEGIN
    UPDATE name_failure_count SET names = names + 1 WHERE id = 1;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER name_failures_uncounted AFTER DELETE ON name_failures BEGIN
    UPDATE name_failure_count SET names = names - 1 WHERE id = 1;
END;
-- +goose StatementEnd

-- The key the names in name_failures are kept under: one row, made at the
-- first failure the throttle counts, 32 random bytes sealed with the
-- keyring for this row.
CREATE TABLE throttle_key (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    sealed BLOB NOT NULL
) STRICT;

-- The pepper every password hash is made under: one row, made when Pisati
-- first needs it, 32 random bytes sealed with the keyring for this row, so
-- that a copy of the database without the main key holds hashes no one
-- can check a guess against. Its id is its version, which each hash names.
CREATE TABLE password_pepper (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    sealed BLOB NOT NULL
) STRICT;

-- The key each account's security log is chained under: one row, made
-- when Pisati first needs it, 32 random bytes sealed with the keyring for
-- this row, and apart from the pepper. Every entry of the log carries an
-- HMAC-SHA-256 under it, so that whoever changes the database without the
-- main key cannot change, add or remove an entry unseen.
CREATE TABLE security_log_key (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    sealed BLOB NOT NULL
) STRICT;

-- The browsers that have signed in to an account, by their device
-- cookie's hash, each with its own count of failed sign-ins.
-- last_failed_at is NULL while it has none; created_at is when the
-- browser first signed in to the account, and expires_at a lifetime
-- after its last sign-in, which renews it.
CREATE TABLE device_cookies (
    token_hash BLOB NOT NULL,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    failures INTEGER NOT NULL DEFAULT 0,
    last_failed_at INTEGER,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    PRIMARY KEY (token_hash, user_id)
) STRICT, WITHOUT ROWID;

CREATE INDEX device_cookies_by_user ON device_cookies (user_id);

-- For the sweep, which deletes the rows past their lifetime.
CREATE INDEX device_cookies_by_expiry ON device_cookies (expires_at);

-- For the sweep, which deletes the accounts never set up, the oldest
-- first.
CREATE INDEX users_unenrolled ON users (created_at) WHERE enrolled_at IS NULL;

-- For the list of the applications waiting, the oldest first.
CREATE INDEX users_applications ON users (created_at, id) WHERE state = 'pending' AND enrolled_at IS NOT NULL;

-- The data keys: the one row holds Tink's EncryptedKeyset, in its binary
-- form, as Tink writes it: the keyset, encrypted by the main key, and no
-- list of its keys in the clear.
CREATE TABLE keyset (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    encrypted BLOB NOT NULL
) STRICT;

-- One row a signed-in browser, of one account. Only the SHA-256 of the
-- session's ID is kept, never the ID itself; public_id names the session
-- in pages. signed_in_at is when the session first signed in; method is
-- how it last proved who it is, at that sign-in or at its last new ID,
-- as a step-up or a recovery gives it one; step_up_at is when it last
-- stepped up, NULL if it never has. role_seen is the account's role when
-- the session got its ID: once the role is another, the session's next
-- request gives it a new ID. The browser and system are a coarse reading
-- of the User-Agent the session signed in from, never the string, and no
-- IP address is kept. from_link is 1 for a session that a one-time link
-- started, which ends once it has set its account up, so that the browser
-- signs in as any other does, and 0 for every other. link_hash is the hash
-- of the token of the one-time link that started it, NULL for every other
-- session, so that the link posted again from it is told apart from a
-- dead link.
CREATE TABLE sessions (
    id INTEGER PRIMARY KEY,
    public_id TEXT NOT NULL UNIQUE,
    id_hash BLOB NOT NULL UNIQUE,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    method TEXT NOT NULL CHECK (method IN (
        'passkey', 'password+totp', 'password', 'password+recovery', 'recovered', 'provider+mfa',
        'provider+totp', 'provider', 'enrolment'
    )),
    role_seen TEXT NOT NULL CHECK (role_seen IN ('owner', 'admin', 'trusted', 'user')),
    agent_browser TEXT NOT NULL CHECK (agent_browser IN ('other', 'firefox', 'chrome', 'safari', 'edge', 'opera', 'samsung')),
    agent_system TEXT NOT NULL CHECK (agent_system IN ('other', 'windows', 'macos', 'ios', 'android', 'linux', 'chromeos')),
    from_link INTEGER NOT NULL DEFAULT 0 CHECK (from_link IN (0, 1)),
    link_hash BLOB CHECK (link_hash IS NULL OR from_link = 1),
    signed_in_at INTEGER NOT NULL,
    step_up_at INTEGER,
    created_at INTEGER NOT NULL,
    last_seen_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
) STRICT;

-- For the sweep, which deletes the sessions that have expired.
CREATE INDEX sessions_by_expiry ON sessions (expires_at);

-- For an account's sessions: its list, its cap, and signing it out
-- everywhere.
CREATE INDEX sessions_by_user ON sessions (user_id);

-- The ID hashes of sessions that have ended, whatever ended them, and of
-- IDs a new one replaced, each kept until a cookie that held it can no
-- longer be sent: the session's absolute lifetime after it was made, as
-- its cookie's Max-Age is. A cookie that names one is a session that
-- ended, not an ID Pisati never issued. The two triggers keep the table:
-- 86400000 is the absolute lifetime, 24 hours, in milliseconds, as
-- auth.AbsoluteLimit says, which a test holds them to.
CREATE TABLE ended_sessions (
    id_hash BLOB PRIMARY KEY,
    ends_at INTEGER NOT NULL
) STRICT, WITHOUT ROWID;

-- For the sweep, which deletes those past their cookies' life.
CREATE INDEX ended_sessions_by_end ON ended_sessions (ends_at);

-- +goose StatementBegin
CREATE TRIGGER sessions_ended AFTER DELETE ON sessions BEGIN
    INSERT OR REPLACE INTO ended_sessions (id_hash, ends_at) VALUES (old.id_hash, old.created_at + 86400000);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER sessions_given_new_ids AFTER UPDATE OF id_hash ON sessions WHEN old.id_hash <> new.id_hash BEGIN
    INSERT OR REPLACE INTO ended_sessions (id_hash, ends_at) VALUES (old.id_hash, old.created_at + 86400000);
END;
-- +goose StatementEnd

-- For the second of a form sent twice, which finds the flow its session
-- began, and for the deletion of a session, which clears the column.
CREATE INDEX flows_by_session ON flows (session_id) WHERE session_id IS NOT NULL;

-- One row a blog, which goes with the account that owns it. Its name
-- shares one namespace with usernames and their tombstones, which the
-- transaction that takes a name checks. AUTOINCREMENT keeps a deleted
-- blog's ID from ever going to a new one. description_html and
-- signature_html are the description and signature rendered, by the
-- renderer of version renderer_version, with the libraries named by the
-- fingerprint renderer_fingerprint, for a writer of the role
-- rendered_role, with every other input named by render_stamp, so that a
-- render older than the renderer, made with other libraries or other
-- inputs, or made with more trust than the writer has now, is made again.
-- description_needs_styles, and signature_needs_styles,
-- signature_frame_origins and signature_media_origins, are what those two
-- renders need of the page that shows them, as a revision's needs_styles,
-- frame_origins and media_origins are: a description is one line, which
-- holds no frame or media. password_hash is the
-- hash of the password a password blog's readers type, and is held
-- exactly when the blog is one. verification_url is the link shown as
-- rel="me", NULL for none.
CREATE TABLE blogs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    public_id TEXT NOT NULL UNIQUE,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name TEXT NOT NULL UNIQUE,
    title TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    description_html TEXT NOT NULL DEFAULT '',
    visibility TEXT NOT NULL CHECK (visibility IN ('public', 'unlisted', 'private', 'password')),
    password_hash TEXT,
    format TEXT NOT NULL DEFAULT 'blog' CHECK (format IN ('blog', 'novel', 'notebook')),
    lang TEXT NOT NULL DEFAULT 'en' CHECK (length(lang) BETWEEN 1 AND 35),
    dir TEXT NOT NULL DEFAULT 'auto' CHECK (dir IN ('auto', 'ltr', 'rtl')),
    time_zone TEXT NOT NULL DEFAULT 'UTC',
    maths INTEGER NOT NULL DEFAULT 0 CHECK (maths IN (0, 1)),
    signature TEXT NOT NULL DEFAULT '',
    signature_html TEXT NOT NULL DEFAULT '',
    description_needs_styles INTEGER NOT NULL DEFAULT 0 CHECK (description_needs_styles IN (0, 1)),
    signature_needs_styles INTEGER NOT NULL DEFAULT 0 CHECK (signature_needs_styles IN (0, 1)),
    signature_frame_origins TEXT NOT NULL DEFAULT '',
    signature_media_origins TEXT NOT NULL DEFAULT '',
    accent_hue INTEGER NOT NULL DEFAULT 250 CHECK (accent_hue BETWEEN 0 AND 359),
    width TEXT NOT NULL DEFAULT 'medium' CHECK (width IN ('narrow', 'medium', 'wide')),
    scheme TEXT NOT NULL DEFAULT 'system' CHECK (scheme IN ('system', 'light', 'dark')),
    verification_url TEXT,
    renderer_version INTEGER NOT NULL,
    renderer_fingerprint TEXT NOT NULL,
    rendered_role TEXT NOT NULL CHECK (rendered_role IN ('owner', 'admin', 'trusted', 'user')),
    render_stamp TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    -- What a blog's feeds carry of each post, whole or its excerpt, and when
    -- anything its readers see of the blog itself last changed.
    feed_content TEXT NOT NULL DEFAULT 'full' CHECK (feed_content IN ('full', 'excerpt')),
    changed_at INTEGER NOT NULL DEFAULT 0,
    -- A blog's newsletter: whether its owner offers it, as HTML or plain
    -- text, with each post whole or its excerpt, held for so many minutes
    -- after a post goes public, with the postal address its footer shows,
    -- none when empty.
    mail_on INTEGER NOT NULL DEFAULT 0 CHECK (mail_on IN (0, 1)),
    mail_format TEXT NOT NULL DEFAULT 'html' CHECK (mail_format IN ('html', 'text')),
    mail_length TEXT NOT NULL DEFAULT 'full' CHECK (mail_length IN ('full', 'excerpt')),
    mail_hold_minutes INTEGER NOT NULL DEFAULT 10 CHECK (mail_hold_minutes BETWEEN 0 AND 1440),
    mail_postal TEXT NOT NULL DEFAULT '' CHECK (length(mail_postal) <= 300),
    -- A blog's Gopher switch, 0 (off) or 1 (on), on until its writer turns it
    -- off. The read rule still decides whether Gopher serves the blog.
    gopher_on INTEGER NOT NULL DEFAULT 1 CHECK (gopher_on IN (0, 1)),
    -- A blog's standing, which only the site's admins change: normal,
    -- hidden (left out of the site's lists and asked not to be indexed) or
    -- suspended (answered as a blog that does not exist). standing_reason is
    -- the reason the writer is shown, empty for none; standing_at is when an
    -- admin last changed the standing, NULL until one first does. It is
    -- apart from the writer's visibility, so lifting it leaves the blog as
    -- the writer left it.
    standing TEXT NOT NULL DEFAULT 'normal'
        CHECK (standing IN ('normal', 'hidden', 'suspended')),
    standing_reason TEXT NOT NULL DEFAULT '',
    standing_at INTEGER,
    CHECK ((visibility = 'password') = (password_hash IS NOT NULL))
) STRICT;

-- For an account's blogs, and the deletion of the account.
CREATE INDEX blogs_by_user ON blogs (user_id);

-- For the blogs whose description and signature an older renderer made,
-- or one with other libraries.
CREATE INDEX blogs_by_renderer ON blogs (renderer_version);

CREATE INDEX blogs_by_fingerprint ON blogs (renderer_fingerprint);

-- The name of each blog an account deleted, which username_tombstones
-- keeps for every account, so that the deletion sent again answers as the
-- first did for that account alone. A name is kept once, so it is the
-- key; the rows go with the account.
CREATE TABLE blog_tombstones (
    name TEXT PRIMARY KEY REFERENCES username_tombstones (username),
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE
) STRICT, WITHOUT ROWID;

-- For the deletion of the account.
CREATE INDEX blog_tombstones_by_user ON blog_tombstones (user_id);

-- The CSS file of a blog: one row for every blog, written when the blog
-- is made, with no custom CSS. source is the CSS its writer wrote, and
-- rewritten what the rewriter made of it for a writer of the role
-- rewritten_role, which loads remote fonts when remote_fonts is 1. hash
-- is the lower-case hex SHA-256 of the bytes served, the rule for the
-- blog's accent hue and then rewritten, which names the file.
CREATE TABLE blog_css (
    blog_id INTEGER PRIMARY KEY REFERENCES blogs (id) ON DELETE CASCADE,
    source TEXT NOT NULL,
    rewritten TEXT NOT NULL,
    hash TEXT NOT NULL CHECK (length(hash) = 64 AND hash NOT GLOB '*[^0-9a-f]*'),
    remote_fonts INTEGER NOT NULL CHECK (remote_fonts IN (0, 1)),
    rewritten_role TEXT NOT NULL CHECK (rewritten_role IN ('owner', 'admin', 'trusted', 'user')),
    updated_at INTEGER NOT NULL
) STRICT;

-- For the file a hash names.
CREATE INDEX blog_css_by_hash ON blog_css (hash);

-- One row a post or a page, which goes with its blog. Its columns from
-- title to dir are the working copy, which autosave writes, and version
-- counts its changes, so that a save based on an older one is refused.
-- slug is its current address in the blog, which post_slugs holds too.
-- writer_date is the date its writer gave it, NULL for none;
-- scheduled_at is when a scheduled post publishes, held exactly when it
-- is scheduled; first_public_at is when it first went public, kept once
-- it has, whatever its state. menu_place is a page's place in its blog's
-- menu, held exactly when it is a page. create_key is the random key of
-- the pad page that made it, so that the same form sent twice makes one
-- post; NULL for none.
-- AUTOINCREMENT keeps a deleted post's ID from ever going to a new one.
CREATE TABLE posts (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    public_id TEXT NOT NULL UNIQUE,
    blog_id INTEGER NOT NULL REFERENCES blogs (id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('post', 'page')),
    state TEXT NOT NULL CHECK (state IN ('draft', 'scheduled', 'published')),
    slug TEXT NOT NULL,
    writer_date INTEGER,
    scheduled_at INTEGER,
    first_public_at INTEGER,
    menu_place INTEGER CHECK (menu_place IS NULL OR menu_place BETWEEN 1 AND 50),
    create_key BLOB CHECK (create_key IS NULL OR length(create_key) = 16),
    title TEXT NOT NULL DEFAULT '',
    body TEXT NOT NULL DEFAULT '',
    font TEXT NOT NULL DEFAULT 'serif' CHECK (font IN ('serif', 'sans', 'mono', 'wrap', 'code')),
    lang TEXT NOT NULL CHECK (length(lang) BETWEEN 1 AND 35),
    dir TEXT NOT NULL CHECK (dir IN ('auto', 'ltr', 'rtl')),
    version INTEGER NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    -- When each post sits in its blog's order: the writer's date, else when it
    -- first went public. A blog's home, tag and archive pages walk it from
    -- either end, by the index below, so that no page sorts every post.
    ordered_at INTEGER GENERATED ALWAYS AS (coalesce(writer_date, first_public_at)) VIRTUAL,
    -- A post's object, as other servers know it: its number goes up each time
    -- the post becomes public from not being public, and its likes and boosts
    -- belong to that number. object_published_at is when the current object
    -- went public, NULL before the first time. counts_changed_at is when its
    -- likes or boosts last changed, so that a page's validators follow them.
    object_number INTEGER NOT NULL DEFAULT 0 CHECK (object_number >= 0),
    object_published_at INTEGER,
    counts_changed_at INTEGER NOT NULL DEFAULT 0,
    -- Whether a post's writer chose not to email it.
    mail_skip INTEGER NOT NULL DEFAULT 0 CHECK (mail_skip IN (0, 1)),
    rich INTEGER NOT NULL DEFAULT 0 CHECK (rich IN (0, 1)),
    UNIQUE (blog_id, create_key),
    CHECK ((state = 'scheduled') = (scheduled_at IS NOT NULL)),
    CHECK (state != 'published' OR first_public_at IS NOT NULL),
    CHECK ((kind = 'page') = (menu_place IS NOT NULL))
) STRICT;

-- For a blog's posts in a state, in the order of their writers' dates,
-- and the deletion of the blog.
CREATE INDEX posts_by_blog ON posts (blog_id, state, writer_date);

-- For a blog's posts in the order they were made, which its export reads
-- one at a time.
CREATE INDEX posts_by_blog_id ON posts (blog_id, id);

-- For the scheduled posts, by when each publishes.
CREATE INDEX posts_by_schedule ON posts (state, scheduled_at);

-- The revisions kept of a post, numbered from 1 within it, each with its
-- render. role is what it is to its post: saved, or the scheduled copy a
-- scheduled post publishes, or the public copy its readers see, at most
-- one of each of those two. Its columns from title to dir are the copy,
-- as posts holds the working copy; those from html on are its render,
-- made by the renderer of version renderer_version, with the libraries
-- named by renderer_fingerprint, for a writer of the role rendered_role,
-- with every input named by render_stamp. tags are
-- the spellings of its tags as written, in order, as a JSON array.
-- frame_origins and media_origins are the origins its frames and media
-- load from, each once, sorted, separated by spaces.
CREATE TABLE revisions (
    id INTEGER PRIMARY KEY,
    post_id INTEGER NOT NULL REFERENCES posts (id) ON DELETE CASCADE,
    number INTEGER NOT NULL CHECK (number > 0),
    role TEXT NOT NULL CHECK (role IN ('saved', 'scheduled', 'public')),
    title TEXT NOT NULL,
    body TEXT NOT NULL,
    font TEXT NOT NULL CHECK (font IN ('serif', 'sans', 'mono', 'wrap', 'code')),
    lang TEXT NOT NULL CHECK (length(lang) BETWEEN 1 AND 35),
    dir TEXT NOT NULL CHECK (dir IN ('auto', 'ltr', 'rtl')),
    saved_at INTEGER NOT NULL,
    html TEXT NOT NULL,
    excerpt_html TEXT,
    summary TEXT NOT NULL,
    display_title TEXT NOT NULL,
    tags TEXT NOT NULL CHECK (json_valid(tags) AND json_type(tags) = 'array'),
    needs_maths INTEGER NOT NULL CHECK (needs_maths IN (0, 1)),
    needs_code INTEGER NOT NULL CHECK (needs_code IN (0, 1)),
    needs_styles INTEGER NOT NULL CHECK (needs_styles IN (0, 1)),
    frame_origins TEXT NOT NULL DEFAULT '',
    media_origins TEXT NOT NULL DEFAULT '',
    signature_hidden INTEGER NOT NULL CHECK (signature_hidden IN (0, 1)),
    maths_failed INTEGER NOT NULL CHECK (maths_failed >= 0),
    renderer_version INTEGER NOT NULL,
    renderer_fingerprint TEXT NOT NULL,
    rendered_role TEXT NOT NULL CHECK (rendered_role IN ('owner', 'admin', 'trusted', 'user')),
    render_stamp TEXT NOT NULL,
    -- When a revision's render was last drawn again and stored, 0 for the one
    -- its save made, whose time is saved_at: a page's Last-Modified moves
    -- when what it shows is drawn again.
    rendered_at INTEGER NOT NULL DEFAULT 0,
    UNIQUE (post_id, number)
) STRICT;

-- A post has one public revision at most, and one scheduled.
CREATE UNIQUE INDEX revisions_one_public ON revisions (post_id) WHERE role = 'public';

CREATE UNIQUE INDEX revisions_one_scheduled ON revisions (post_id) WHERE role = 'scheduled';

-- For the revisions an older renderer rendered, or one with other
-- libraries.
CREATE INDEX revisions_by_renderer ON revisions (renderer_version);

CREATE INDEX revisions_by_fingerprint ON revisions (renderer_fingerprint);

-- For a post's revisions in the order of their IDs, which the job that
-- renders a post again walks.
CREATE INDEX revisions_by_post ON revisions (post_id);

-- The render of a post's working copy, kept for the preview and the share
-- view while the copy is at version and the inputs stamp names are the
-- same; its columns are a revision's render's.
CREATE TABLE working_renders (
    post_id INTEGER PRIMARY KEY REFERENCES posts (id) ON DELETE CASCADE,
    version INTEGER NOT NULL CHECK (version > 0),
    stamp TEXT NOT NULL,
    html TEXT NOT NULL,
    excerpt_html TEXT,
    summary TEXT NOT NULL,
    display_title TEXT NOT NULL,
    tags TEXT NOT NULL CHECK (json_valid(tags) AND json_type(tags) = 'array'),
    needs_maths INTEGER NOT NULL CHECK (needs_maths IN (0, 1)),
    needs_code INTEGER NOT NULL CHECK (needs_code IN (0, 1)),
    needs_styles INTEGER NOT NULL CHECK (needs_styles IN (0, 1)),
    frame_origins TEXT NOT NULL DEFAULT '',
    media_origins TEXT NOT NULL DEFAULT '',
    signature_hidden INTEGER NOT NULL CHECK (signature_hidden IN (0, 1)),
    maths_failed INTEGER NOT NULL CHECK (maths_failed >= 0),
    renderer_version INTEGER NOT NULL,
    rendered_role TEXT NOT NULL CHECK (rendered_role IN ('owner', 'admin', 'trusted', 'user'))
) STRICT;

-- The slugs of a blog's posts: each post's current one, and the old ones
-- of published posts, which no other post in the blog may take. A post
-- moved to another blog leaves its old slugs in the blog it left.
CREATE TABLE post_slugs (
    blog_id INTEGER NOT NULL REFERENCES blogs (id) ON DELETE CASCADE,
    slug TEXT NOT NULL,
    post_id INTEGER NOT NULL REFERENCES posts (id) ON DELETE CASCADE,
    current INTEGER NOT NULL CHECK (current IN (0, 1)),
    made_at INTEGER NOT NULL,
    PRIMARY KEY (blog_id, slug)
) STRICT, WITHOUT ROWID;

-- A post has one current slug at most.
CREATE UNIQUE INDEX post_slugs_one_current ON post_slugs (post_id) WHERE current = 1;

-- For a post's slugs, oldest first and by slug among those made at one
-- time, and the deletion of the post.
CREATE INDEX post_slugs_by_post ON post_slugs (post_id, made_at, slug);

-- The tags a post records, each by the key its spellings share, with the
-- spelling written first.
CREATE TABLE post_tags (
    post_id INTEGER NOT NULL REFERENCES posts (id) ON DELETE CASCADE,
    blog_id INTEGER NOT NULL REFERENCES blogs (id) ON DELETE CASCADE,
    tag_key TEXT NOT NULL,
    written TEXT NOT NULL,
    PRIMARY KEY (post_id, tag_key)
) STRICT, WITHOUT ROWID;

-- For a blog's posts of a tag, and the deletion of the blog.
CREATE INDEX post_tags_by_blog ON post_tags (blog_id, tag_key);

-- A draft's share link, one at most: the SHA-256 of its token, and when
-- it was made and stops working.
CREATE TABLE share_links (
    post_id INTEGER PRIMARY KEY REFERENCES posts (id) ON DELETE CASCADE,
    token_hash BLOB NOT NULL UNIQUE CHECK (length(token_hash) = 32),
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
) STRICT;

-- For the sweep, which deletes the links that have expired.
CREATE INDEX share_links_by_expiry ON share_links (expires_at);

-- The hosts whose frames and media a safe-set post may embed, each in
-- lower case, starting as the starter list.
CREATE TABLE embed_hosts (
    host TEXT PRIMARY KEY CHECK (length(host) BETWEEN 1 AND 253 AND host = lower(host))
) STRICT, WITHOUT ROWID;

INSERT INTO embed_hosts (host) VALUES
    ('www.youtube-nocookie.com'),
    ('player.vimeo.com'),
    ('w.soundcloud.com'),
    ('open.spotify.com');

-- For the sitemap and the reader, which read the public blogs.
CREATE INDEX blogs_by_visibility ON blogs (visibility);

-- The unlocks of password blogs: the SHA-256 of the token a reader's
-- cookie holds, for one blog, until it expires. They go with the blog.
CREATE TABLE blog_unlocks (
    token_hash BLOB PRIMARY KEY CHECK (length(token_hash) = 32),
    blog_id INTEGER NOT NULL REFERENCES blogs (id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
) STRICT, WITHOUT ROWID;

-- For the deletion of the blog, and of its unlocks when its password
-- changes.
CREATE INDEX blog_unlocks_by_blog ON blog_unlocks (blog_id);

-- For the sweep, which deletes the unlocks that have expired.
CREATE INDEX blog_unlocks_by_expiry ON blog_unlocks (expires_at);

-- The text search reads, once for each post and audience: public is its
-- public version, which readers search; writer its working copy, which
-- its writer searches. title, tags and body are plain text, with no
-- control character, so that no document holds the marks a snippet puts
-- around a match. The rows go with the post and with its blog.
CREATE TABLE search_docs (
    id INTEGER PRIMARY KEY,
    post_id INTEGER NOT NULL REFERENCES posts (id) ON DELETE CASCADE,
    blog_id INTEGER NOT NULL REFERENCES blogs (id) ON DELETE CASCADE,
    audience TEXT NOT NULL CHECK (audience IN ('public', 'writer')),
    title TEXT NOT NULL,
    tags TEXT NOT NULL,
    body TEXT NOT NULL,
    UNIQUE (post_id, audience)
) STRICT;

-- For a blog's search, and the deletion of the blog.
CREATE INDEX search_docs_by_blog ON search_docs (blog_id, audience);

-- The two full-text indexes over search_docs, which hold no copy of the
-- text: words, cut by Pisati's own tokenizer, and trigram, every run of
-- three characters, for parts of words. The triggers below keep both in
-- step with search_docs.
CREATE VIRTUAL TABLE search_words USING fts5 (
    title, tags, body, content = 'search_docs', content_rowid = 'id', tokenize = 'pisati'
);

-- A deleted or changed document's entries are removed from each index at
-- once, rather than left in the file until a merge.
INSERT INTO search_words (search_words, rank) VALUES ('secure-delete', 1);

CREATE VIRTUAL TABLE search_trigram USING fts5 (
    title, tags, body, content = 'search_docs', content_rowid = 'id', tokenize = 'trigram'
);

INSERT INTO search_trigram (search_trigram, rank) VALUES ('secure-delete', 1);

-- +goose StatementBegin
CREATE TRIGGER search_docs_ai AFTER INSERT ON search_docs BEGIN
    INSERT INTO search_words (rowid, title, tags, body) VALUES (new.id, new.title, new.tags, new.body);
    INSERT INTO search_trigram (rowid, title, tags, body) VALUES (new.id, new.title, new.tags, new.body);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER search_docs_ad AFTER DELETE ON search_docs BEGIN
    INSERT INTO search_words (search_words, rowid, title, tags, body) VALUES ('delete', old.id, old.title, old.tags, old.body);
    INSERT INTO search_trigram (search_trigram, rowid, title, tags, body)
    VALUES ('delete', old.id, old.title, old.tags, old.body);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER search_docs_au AFTER UPDATE ON search_docs BEGIN
    INSERT INTO search_words (search_words, rowid, title, tags, body) VALUES ('delete', old.id, old.title, old.tags, old.body);
    INSERT INTO search_trigram (search_trigram, rowid, title, tags, body)
    VALUES ('delete', old.id, old.title, old.tags, old.body);
    INSERT INTO search_words (rowid, title, tags, body) VALUES (new.id, new.title, new.tags, new.body);
    INSERT INTO search_trigram (rowid, title, tags, body) VALUES (new.id, new.title, new.tags, new.body);
END;
-- +goose StatementEnd

-- The versions the indexes were made with, in one row: the tokenizer's,
-- and that of the plain text taken from the posts. Pisati rebuilds an
-- index made with others. 0 is none yet, so the first start builds both.
CREATE TABLE search_state (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    tokenizer_version INTEGER NOT NULL,
    text_version INTEGER NOT NULL
) STRICT;

INSERT INTO search_state (id, tokenizer_version, text_version) VALUES (1, 0, 0);

-- For a tag's posts across blogs, the reader's tag pages.
CREATE INDEX post_tags_by_key ON post_tags (tag_key, post_id);

-- For the reader and its feed, which walk every published post from the
-- newest.
CREATE INDEX posts_by_first_public ON posts (first_public_at) WHERE state = 'published' AND kind = 'post';

-- For a blog's feed, its posts by when each first went public.
CREATE INDEX posts_by_blog_first_public ON posts (blog_id, kind, state, first_public_at);

CREATE INDEX posts_by_blog_order ON posts (blog_id, kind, state, ordered_at, id);

-- The servers the operator blocks or allows, each by its domain, which
-- covers its subdomains. A domain may be on both lists; a block wins.
CREATE TABLE federation_domains (
    domain TEXT NOT NULL CHECK (length(domain) BETWEEN 1 AND 253),
    list TEXT NOT NULL CHECK (list IN ('block', 'allow')),
    added_at INTEGER NOT NULL,
    PRIMARY KEY (domain, list)
) STRICT, WITHOUT ROWID;

-- For the operator's list of one kind.
CREATE INDEX federation_domains_by_list ON federation_domains (list, domain);

-- The accounts of this site that sign: each blog's, and the site's own,
-- whose public_id is 'site' and which has no blog. A row is made when
-- something first needs it, with no key; the key pair is made at the first
-- signature, the public key as PEM and the private key sealed by the
-- keyring. A blog's deletion leaves blog_id NULL: a row with a departed_at
-- is an account that is gone, whose address answers 410 and which holds
-- nothing else once its key is erased. rotated_at is when the key pair was
-- last replaced, NULL for one never replaced.
CREATE TABLE local_actors (
    id INTEGER PRIMARY KEY,
    public_id TEXT NOT NULL UNIQUE,
    blog_id INTEGER UNIQUE REFERENCES blogs (id) ON DELETE SET NULL,
    public_key TEXT,
    private_key BLOB,
    made_at INTEGER NOT NULL,
    rotated_at INTEGER,
    departed_at INTEGER,
    CHECK ((public_key IS NULL) = (private_key IS NULL))
) STRICT;

-- For the departed actors that still hold a key, whose keys the sweep
-- erases once they have nothing left to send.
CREATE INDEX local_actors_departed_keyed ON local_actors (departed_at) WHERE departed_at IS NOT NULL AND public_key IS NOT NULL;

-- The accounts of other servers that are known: where each takes what it
-- is sent, and the key it signs with, as fetched at fetched_at. refetch is
-- 1 once the account's own server told of a change, so that the key and
-- the inboxes are fetched again when next needed. used_at is when a row
-- last named it, for the sweep of those no row names. host_key is the
-- host's labels in reverse order, each followed by a dot, so that a.b.example
-- is example.b.a.: the accounts of a domain and its subdomains are then the
-- keys from the domain's key up to, but not with, the key with its last dot
-- changed to the next byte, a range of an index and no scan.
CREATE TABLE remote_actors (
    id INTEGER PRIMARY KEY,
    iri TEXT NOT NULL UNIQUE CHECK (length(iri) <= 2048),
    host TEXT NOT NULL CHECK (length(host) BETWEEN 1 AND 253),
    host_key TEXT NOT NULL CHECK (length(host_key) = length(host) + 1),
    handle TEXT NOT NULL CHECK (length(handle) <= 512),
    inbox TEXT NOT NULL CHECK (length(inbox) <= 2048),
    shared_inbox TEXT CHECK (length(shared_inbox) <= 2048),
    key_id TEXT NOT NULL UNIQUE CHECK (length(key_id) <= 2048),
    public_key TEXT NOT NULL,
    fetched_at INTEGER NOT NULL,
    refetch INTEGER NOT NULL DEFAULT 0 CHECK (refetch IN (0, 1)),
    used_at INTEGER NOT NULL
) STRICT;

-- For a server's accounts, which a dead server removes, for the accounts a
-- domain covers, which a block removes, and for the sweep of the accounts
-- that were used longest ago.
CREATE INDEX remote_actors_by_host ON remote_actors (host);

CREATE INDEX remote_actors_by_host_key ON remote_actors (host_key);

CREATE INDEX remote_actors_by_used ON remote_actors (used_at);

-- What Pisati knows of a server it sends to: since when its deliveries
-- have been failing, on how many different UTC days they failed since
-- one last arrived, and the last of those days, as days since 1970, all
-- three NULL when they are not failing; and when one last arrived.
CREATE TABLE remote_hosts (
    host TEXT PRIMARY KEY CHECK (length(host) BETWEEN 1 AND 253),
    failing_since INTEGER,
    failing_days INTEGER CHECK (failing_days >= 1),
    last_failed_day INTEGER,
    delivered_at INTEGER,
    CHECK ((failing_since IS NULL) = (failing_days IS NULL) AND (failing_days IS NULL) = (last_failed_day IS NULL))
) STRICT, WITHOUT ROWID;

-- For the servers whose deliveries have been failing the longest.
CREATE INDEX remote_hosts_by_failing ON remote_hosts (failing_since) WHERE failing_since IS NOT NULL;

-- For the servers whose deliveries failed on the most days.
CREATE INDEX remote_hosts_by_failing_days ON remote_hosts (failing_days, host) WHERE failing_days IS NOT NULL;

-- Who follows a blog: an account follows a blog once, by the Follow whose
-- address follow_iri is, which an Accept or a Reject names. They go with
-- the blog and with the account.
CREATE TABLE followers (
    id INTEGER PRIMARY KEY,
    public_id TEXT NOT NULL UNIQUE,
    blog_id INTEGER NOT NULL REFERENCES blogs (id) ON DELETE CASCADE,
    actor_id INTEGER NOT NULL REFERENCES remote_actors (id) ON DELETE CASCADE,
    follow_iri TEXT NOT NULL CHECK (length(follow_iri) <= 2048),
    created_at INTEGER NOT NULL,
    UNIQUE (blog_id, actor_id)
) STRICT;

-- For a blog's followers, a page at a time in the order they followed.
CREATE INDEX followers_by_blog ON followers (blog_id, id);

-- For an account's follows, which go when the account does.
CREATE INDEX followers_by_actor ON followers (actor_id);

-- The accounts a blog's writer blocked, by address, whether or not
-- Pisati holds the account. They go with the blog.
CREATE TABLE blog_blocks (
    id INTEGER PRIMARY KEY,
    public_id TEXT NOT NULL UNIQUE,
    blog_id INTEGER NOT NULL REFERENCES blogs (id) ON DELETE CASCADE,
    actor_iri TEXT NOT NULL CHECK (length(actor_iri) <= 2048),
    handle TEXT NOT NULL CHECK (length(handle) <= 512),
    created_at INTEGER NOT NULL,
    UNIQUE (blog_id, actor_iri)
) STRICT;

-- The likes and boosts of a post's object, one for each account, by the
-- post and the object's number, so that a post published again starts with
-- none. activity_iri is the Like or Announce an Undo names. They go with
-- the post and with the account.
CREATE TABLE reactions (
    post_id INTEGER NOT NULL REFERENCES posts (id) ON DELETE CASCADE,
    number INTEGER NOT NULL CHECK (number >= 0),
    kind TEXT NOT NULL CHECK (kind IN ('like', 'boost')),
    actor_id INTEGER NOT NULL REFERENCES remote_actors (id) ON DELETE CASCADE,
    activity_iri TEXT NOT NULL CHECK (length(activity_iri) <= 2048),
    created_at INTEGER NOT NULL,
    PRIMARY KEY (post_id, number, kind, actor_id)
) STRICT, WITHOUT ROWID;

-- For an Undo, which names the activity and the account that made it, and
-- for an account's reactions, which go when it does or when a blog blocks
-- it.
CREATE INDEX reactions_by_activity ON reactions (activity_iri, actor_id);

CREATE INDEX reactions_by_actor ON reactions (actor_id);

-- The mentions of a post that were found, by the text the writer wrote: the
-- account of another server, or the blog of this site, each as far as the
-- row still names it, and the address its link points to. They go with the
-- post; a deleted account or blog leaves the link.
CREATE TABLE post_mentions (
    post_id INTEGER NOT NULL REFERENCES posts (id) ON DELETE CASCADE,
    written TEXT NOT NULL CHECK (length(written) <= 512),
    actor_id INTEGER REFERENCES remote_actors (id) ON DELETE SET NULL,
    blog_id INTEGER REFERENCES blogs (id) ON DELETE SET NULL,
    link TEXT NOT NULL CHECK (length(link) <= 2048),
    resolved_at INTEGER NOT NULL,
    PRIMARY KEY (post_id, written),
    CHECK (actor_id IS NULL OR blog_id IS NULL)
) STRICT, WITHOUT ROWID;

-- For the accounts and blogs a deletion leaves out of a mention.
CREATE INDEX post_mentions_by_actor ON post_mentions (actor_id);

CREATE INDEX post_mentions_by_blog ON post_mentions (blog_id);

-- The activities to send, each from one local actor, until each of its
-- inboxes is done. A create or an update names its post and the number of
-- the object, and goes with the post, so that its body, which holds the
-- post's text, goes with it. A delete names the object by its address and
-- no post, so that it outlives the post it tells of, and holds none of its
-- text. An accept and a reject name the follow and the account that
-- followed; a quote's reject names the quote request in follow_iri, its
-- account in follower_iri and the object it asked to quote. body is NULL until the activity is built, when it is fanned out
-- to its inboxes: fanned_at is then the time.
CREATE TABLE outbox (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    actor_id INTEGER NOT NULL REFERENCES local_actors (id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('create', 'update', 'delete', 'accept', 'reject', 'quote-reject', 'actor-update', 'actor-delete')),
    post_id INTEGER REFERENCES posts (id) ON DELETE CASCADE,
    number INTEGER CHECK (number >= 0),
    object_iri TEXT CHECK (length(object_iri) <= 2048),
    follow_iri TEXT CHECK (length(follow_iri) <= 2048),
    follower_iri TEXT CHECK (length(follower_iri) <= 2048),
    body BLOB,
    created_at INTEGER NOT NULL,
    fanned_at INTEGER,
    CHECK (kind NOT IN ('create', 'update') OR (post_id IS NOT NULL AND number IS NOT NULL)),
    CHECK (kind <> 'delete' OR (post_id IS NULL AND object_iri IS NOT NULL)),
    CHECK (kind NOT IN ('accept', 'reject', 'quote-reject') OR (follow_iri IS NOT NULL AND follower_iri IS NOT NULL)),
    CHECK (kind <> 'quote-reject' OR (post_id IS NULL AND object_iri IS NOT NULL))
) STRICT;

-- For an actor's activities, and the deletion of the actor; for a post's,
-- and the deletion of the post; and for the sweep of the oldest.
CREATE INDEX outbox_by_actor ON outbox (actor_id);

CREATE INDEX outbox_by_post ON outbox (post_id);

CREATE INDEX outbox_by_created ON outbox (created_at);

-- The inboxes an activity is still to reach, one for each server that
-- offers a shared inbox and one for each account of the rest. A row goes
-- when its delivery is done or refused for good. Its ID, as the
-- activity's, is never given again: a delivery job names the two, and one
-- kept as done must never name a later activity's.
CREATE TABLE outbox_inboxes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    outbox_id INTEGER NOT NULL REFERENCES outbox (id) ON DELETE CASCADE,
    inbox TEXT NOT NULL CHECK (length(inbox) <= 2048),
    host TEXT NOT NULL CHECK (length(host) BETWEEN 1 AND 253),
    UNIQUE (outbox_id, inbox)
) STRICT;

-- For an activity's inboxes a batch at a time, and a server's, which a block
-- drops.
CREATE INDEX outbox_inboxes_by_outbox ON outbox_inboxes (outbox_id, id);

CREATE INDEX outbox_inboxes_by_host ON outbox_inboxes (host);

-- The notices a change to an account's sign-in methods, a recovery, a
-- right password whose second step was never finished, or a sign-in from
-- a new browser raises, which every session of the account shows until
-- they expire; so does a change of the account's address. created_at is when
-- what it tells of happened. A second step never finished and a new browser
-- name the browser and system it happened from, a coarse reading of the
-- User-Agent, never the string; the other kinds name none.
CREATE TABLE notices (
    id INTEGER PRIMARY KEY,
    public_id TEXT NOT NULL UNIQUE,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('method-changed', 'recovery', 'second-step-failed', 'new-browser', 'address-changed')),
    agent_browser TEXT CHECK (agent_browser IN ('other', 'firefox', 'chrome', 'safari', 'edge', 'opera', 'samsung')),
    agent_system TEXT CHECK (agent_system IN ('other', 'windows', 'macos', 'ios', 'android', 'linux', 'chromeos')),
    withdrawn_by BLOB,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    CHECK ((kind IN ('second-step-failed', 'new-browser')) = (agent_browser IS NOT NULL AND agent_system IS NOT NULL)),
    CHECK ((agent_browser IS NULL) = (agent_system IS NULL)),
    CHECK (withdrawn_by IS NULL OR kind = 'second-step-failed')
) STRICT;

-- The notices each session has dismissed: a notice shows in every session
-- of its account until that session dismisses it, or it expires.
CREATE TABLE notice_dismissals (
    notice_id INTEGER NOT NULL REFERENCES notices (id) ON DELETE CASCADE,
    session_id INTEGER NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    PRIMARY KEY (notice_id, session_id)
) STRICT, WITHOUT ROWID;

CREATE INDEX notices_by_user ON notices (user_id);

-- For the notices a sign-in withdraws: withdrawn_by is the ID's hash of
-- the flow that replaced, in the same browser, the second step a notice
-- tells of, and a sign-in to the account by that flow withdraws it.
CREATE INDEX notices_by_withdrawer ON notices (withdrawn_by) WHERE withdrawn_by IS NOT NULL;

-- For the sweep, which deletes the notices that have expired.
CREATE INDEX notices_by_expiry ON notices (expires_at);

-- For the end of a session, which deletes its dismissals.
CREATE INDEX notice_dismissals_by_session ON notice_dismissals (session_id);

-- The key mail's lookups and unsubscribe links are made under: one row,
-- made when Pisati first needs it, 32 random bytes sealed with the keyring
-- for this row. Two keys are derived from it, one for the keyed hash of
-- each address, account and name a window or a table looks up, and one
-- for the MAC of each unsubscribe link.
CREATE TABLE mail_key (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    sealed BLOB NOT NULL
) STRICT;

-- Each account's confirmed address, sealed for the account's row, and its
-- keyed hash, which no two accounts share. An address waiting for its
-- confirmation is an address change, never a row here.
CREATE TABLE account_addresses (
    user_id INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    address BLOB NOT NULL,
    lookup BLOB NOT NULL UNIQUE CHECK (length(lookup) = 32),
    confirmed_at INTEGER NOT NULL
) STRICT, WITHOUT ROWID;

-- The changes of an account's address: an add, which has no old address;
-- a change, which has both; and a removal, which has no new one and takes
-- effect at once. Each address is sealed for the change's row. A change
-- waits for its confirmation until confirm_by, by the token its
-- confirmation link carries; the old address's notice carries the token
-- of its report link, which works until report_by. Each token is made
-- when its message is sent, and the confirm token goes once the change is
-- confirmed. An account has at most one change waiting. A report ends
-- the change it reports and every later change of the account, at
-- ended_at: neither of their links works again.
CREATE TABLE address_changes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    public_id TEXT NOT NULL UNIQUE,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('add', 'change', 'remove')),
    new_address BLOB,
    new_lookup BLOB CHECK (new_lookup IS NULL OR length(new_lookup) = 32),
    old_address BLOB,
    confirm_token BLOB UNIQUE CHECK (confirm_token IS NULL OR length(confirm_token) = 32),
    report_token BLOB UNIQUE CHECK (report_token IS NULL OR length(report_token) = 32),
    created_at INTEGER NOT NULL,
    confirm_by INTEGER NOT NULL,
    report_by INTEGER NOT NULL,
    confirmed_at INTEGER,
    ended_at INTEGER,
    CHECK ((new_address IS NULL) = (new_lookup IS NULL)),
    CHECK ((kind = 'remove') = (new_address IS NULL)),
    CHECK ((kind = 'add') = (old_address IS NULL)),
    CHECK (confirmed_at IS NULL OR confirm_token IS NULL),
    CHECK (ended_at IS NULL OR (confirmed_at IS NOT NULL AND confirm_token IS NULL AND report_token IS NULL))
) STRICT;

-- One change waiting an account.
CREATE UNIQUE INDEX address_changes_one_pending ON address_changes (user_id) WHERE confirmed_at IS NULL;

-- For an account's changes, and the deletion of the account.
CREATE INDEX address_changes_by_user ON address_changes (user_id);

-- For the sweep, which deletes the changes past their report links.
CREATE INDEX address_changes_by_report ON address_changes (report_by);

-- Each account's reset link, one at a time: a new one replaces it.
CREATE TABLE reset_tokens (
    user_id INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    token BLOB NOT NULL UNIQUE CHECK (length(token) = 32),
    made_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
) STRICT, WITHOUT ROWID;

-- For the sweep, which deletes the links that have expired.
CREATE INDEX reset_tokens_by_expiry ON reset_tokens (expires_at);

-- Each blog's subscribers. A subscriber is an address, sealed for its
-- row and found by its keyed hash, or, on a members-only site, a member,
-- whose mail goes to the account's confirmed address: one or the other,
-- never both, and each at most once a blog. An address waits for its
-- confirmation until expires_at, by the token its confirmation link
-- carries; once confirmed it has no token and no end, and has the nonce
-- its unsubscribe link is made from. A member is confirmed when the row
-- is made. refusal_days counts the UTC days on which the relay refused a
-- message to it, the last of them last_refusal_day.
CREATE TABLE subscribers (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    public_id TEXT NOT NULL UNIQUE,
    blog_id INTEGER NOT NULL REFERENCES blogs (id) ON DELETE CASCADE,
    user_id INTEGER REFERENCES users (id) ON DELETE CASCADE,
    address BLOB,
    lookup BLOB CHECK (lookup IS NULL OR length(lookup) = 32),
    confirm_token BLOB UNIQUE CHECK (confirm_token IS NULL OR length(confirm_token) = 32),
    nonce BLOB CHECK (nonce IS NULL OR length(nonce) = 16),
    created_at INTEGER NOT NULL,
    expires_at INTEGER,
    confirmed_at INTEGER,
    refusal_days INTEGER NOT NULL DEFAULT 0 CHECK (refusal_days >= 0),
    last_refusal_day INTEGER,
    UNIQUE (blog_id, lookup),
    CHECK ((address IS NULL) = (lookup IS NULL)),
    CHECK ((address IS NULL) != (user_id IS NULL)),
    CHECK ((confirmed_at IS NULL) = (expires_at IS NOT NULL)),
    CHECK ((confirmed_at IS NULL) = (nonce IS NULL)),
    CHECK (confirmed_at IS NULL OR confirm_token IS NULL)
) STRICT;

-- For a blog's confirmed subscribers: their count, their pages and the
-- newsletter's recipients.
CREATE INDEX subscribers_by_blog ON subscribers (blog_id, confirmed_at);

-- For the sweep, which deletes the addresses never confirmed in time.
CREATE INDEX subscribers_by_expiry ON subscribers (expires_at) WHERE expires_at IS NOT NULL;

-- One subscription for each member and blog.
CREATE UNIQUE INDEX subscribers_one_member ON subscribers (blog_id, user_id) WHERE user_id IS NOT NULL;

-- For a member's subscriptions, which go when the member's address or
-- account does.
CREATE INDEX subscribers_by_user ON subscribers (user_id);

-- Each blog's reply-to address, sealed for the blog's row. A new one
-- waits for its confirmation until expires_at, by the token its
-- confirmation link carries, made when the link is sent; once confirmed
-- it has neither.
CREATE TABLE blog_reply_to (
    blog_id INTEGER PRIMARY KEY REFERENCES blogs (id) ON DELETE CASCADE,
    address BLOB NOT NULL,
    token BLOB UNIQUE CHECK (token IS NULL OR length(token) = 32),
    expires_at INTEGER,
    confirmed_at INTEGER,
    CHECK (confirmed_at IS NULL OR (token IS NULL AND expires_at IS NULL)),
    CHECK (token IS NULL OR expires_at IS NOT NULL)
) STRICT, WITHOUT ROWID;

-- For the sweep, which deletes the addresses never confirmed in time.
CREATE INDEX blog_reply_to_by_expiry ON blog_reply_to (expires_at) WHERE expires_at IS NOT NULL;

-- The windows that limit mail of one purpose to one address, account or
-- name, by its keyed hash: count messages since window_start, the last
-- request at last_at. Every request of the purpose writes its row,
-- whether or not a message goes.
CREATE TABLE mail_windows (
    lookup BLOB NOT NULL CHECK (length(lookup) = 32),
    purpose TEXT NOT NULL CHECK (purpose IN ('subscribe', 'reset', 'taken', 'change', 'test', 'reply-to')),
    count INTEGER NOT NULL CHECK (count >= 0),
    window_start INTEGER NOT NULL,
    last_at INTEGER NOT NULL,
    PRIMARY KEY (lookup, purpose)
) STRICT, WITHOUT ROWID;

-- For the sweep, which deletes the windows long past.
CREATE INDEX mail_windows_by_last ON mail_windows (last_at);

-- The text of an admin message, until its mailing ends.
CREATE TABLE admin_messages (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    subject TEXT NOT NULL CHECK (length(subject) BETWEEN 1 AND 200),
    body BLOB CHECK (body IS NULL OR length(body) <= 65536),
    created_at INTEGER NOT NULL
) STRICT;

-- The mail sent in chunks: a post's newsletter, at most one a post, or an
-- admin message. It waits until due_at, is sent, and ends sent, partly
-- sent or dropped, with the reason when not all went; past cutoff_at what
-- is left is dropped. Its subject and parts are rendered once, when it
-- starts sending, with placeholder, made for it alone, where each
-- recipient's unsubscribe link goes. It keeps only counts of what went,
-- never who got it.
CREATE TABLE mailings (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    public_id TEXT NOT NULL UNIQUE,
    kind TEXT NOT NULL CHECK (kind IN ('newsletter', 'admin')),
    post_id INTEGER UNIQUE REFERENCES posts (id) ON DELETE CASCADE,
    blog_id INTEGER REFERENCES blogs (id) ON DELETE CASCADE,
    message_id INTEGER REFERENCES admin_messages (id) ON DELETE CASCADE,
    state TEXT NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'sending', 'sent', 'partly', 'dropped')),
    reason TEXT NOT NULL DEFAULT '' CHECK (reason IN (
        '', 'mail-off', 'site-off', 'blog-off', 'not-public', 'writer-off', 'skipped', 'relay-failing', 'no-smtputf8'
    )),
    due_at INTEGER NOT NULL,
    cutoff_at INTEGER NOT NULL,
    subject TEXT,
    html BLOB,
    text BLOB,
    placeholder TEXT,
    total INTEGER NOT NULL DEFAULT 0 CHECK (total >= 0),
    sent INTEGER NOT NULL DEFAULT 0 CHECK (sent >= 0),
    refused INTEGER NOT NULL DEFAULT 0 CHECK (refused >= 0),
    dropped INTEGER NOT NULL DEFAULT 0 CHECK (dropped >= 0),
    finished_at INTEGER,
    CHECK (kind <> 'newsletter' OR (post_id IS NOT NULL AND blog_id IS NOT NULL AND message_id IS NULL)),
    CHECK (kind <> 'admin' OR (message_id IS NOT NULL AND post_id IS NULL AND blog_id IS NULL)),
    CHECK ((state IN ('sent', 'partly', 'dropped')) = (finished_at IS NOT NULL))
) STRICT;

-- For the deletion of a blog, and of an admin message.
CREATE INDEX mailings_by_blog ON mailings (blog_id);

CREATE INDEX mailings_by_message ON mailings (message_id);

-- For the sweep, which ends the mailings left unfinished past their
-- cut-off.
CREATE INDEX mailings_open ON mailings (cutoff_at) WHERE finished_at IS NULL;

-- Who a mailing is still to reach, a chunk at a time: a subscriber of a
-- newsletter, or an account of an admin message, each once. A row goes as
-- soon as the relay accepts or refuses its message; tries counts the
-- relay's temporary refusals and failures while it waits.
CREATE TABLE mailing_recipients (
    id INTEGER PRIMARY KEY,
    mailing_id INTEGER NOT NULL REFERENCES mailings (id) ON DELETE CASCADE,
    chunk INTEGER NOT NULL CHECK (chunk >= 0),
    subscriber_id INTEGER REFERENCES subscribers (id) ON DELETE CASCADE,
    user_id INTEGER REFERENCES users (id) ON DELETE CASCADE,
    tries INTEGER NOT NULL DEFAULT 0 CHECK (tries >= 0),
    CHECK ((subscriber_id IS NULL) != (user_id IS NULL))
) STRICT;

-- Each subscriber, and each account, once a mailing.
CREATE UNIQUE INDEX mailing_recipients_one_subscriber ON mailing_recipients (mailing_id, subscriber_id)
    WHERE subscriber_id IS NOT NULL;

CREATE UNIQUE INDEX mailing_recipients_one_account ON mailing_recipients (mailing_id, user_id) WHERE user_id IS NOT NULL;

-- For a chunk's recipients, and whether any are left.
CREATE INDEX mailing_recipients_by_chunk ON mailing_recipients (mailing_id, chunk);

-- For the deletion of a subscriber, and of an account.
CREATE INDEX mailing_recipients_by_subscriber ON mailing_recipients (subscriber_id);

CREATE INDEX mailing_recipients_by_user ON mailing_recipients (user_id);

-- For Gopher's list of blogs, A to Z by title ignoring case: the public
-- blogs in normal standing whose writers left the switch on.
CREATE INDEX blogs_for_gopher ON blogs (title COLLATE NOCASE, id)
    WHERE visibility = 'public' AND gopher_on = 1 AND standing = 'normal';

-- A report another server sent of a blog of this site: the server, by
-- its host, the comment as plain text, and when it came. It is open
-- until an admin closes it, and closed exactly when it has a closing
-- time; closed_by is the admin who closed it, NULL once their account
-- is gone. A report goes with its blog.
CREATE TABLE fed_reports (
    id INTEGER PRIMARY KEY,
    public_id TEXT NOT NULL UNIQUE,
    blog_id INTEGER NOT NULL REFERENCES blogs (id) ON DELETE CASCADE,
    host TEXT NOT NULL,
    comment TEXT NOT NULL DEFAULT '',
    state TEXT NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'closed')),
    made_at INTEGER NOT NULL,
    closed_at INTEGER,
    closed_by INTEGER REFERENCES users (id) ON DELETE SET NULL,
    CHECK ((state = 'closed') = (closed_at IS NOT NULL))
) STRICT;

-- For the panel's lists, the reports of one state in the order they
-- arrived, a page at a time from the last one shown.
CREATE INDEX fed_reports_by_state ON fed_reports (state, id);

-- For the count of a server's open reports, which a limit caps.
CREATE INDEX fed_reports_by_host ON fed_reports (host, state);

-- For the sweep, which erases closed reports past their time.
CREATE INDEX fed_reports_by_closed ON fed_reports (closed_at);

-- For the deletion of a blog, and of the account that closed a report.
CREATE INDEX fed_reports_by_blog ON fed_reports (blog_id);

CREATE INDEX fed_reports_by_closer ON fed_reports (closed_by) WHERE closed_by IS NOT NULL;

-- The posts a report names, each once; a row goes with its report and
-- with its post.
CREATE TABLE fed_report_posts (
    report_id INTEGER NOT NULL REFERENCES fed_reports (id) ON DELETE CASCADE,
    post_id INTEGER NOT NULL REFERENCES posts (id) ON DELETE CASCADE,
    PRIMARY KEY (report_id, post_id)
) STRICT, WITHOUT ROWID;

-- For the deletion of a post.
CREATE INDEX fed_report_posts_by_post ON fed_report_posts (post_id);

-- The panel's history: one entry for each change, made by an admin in
-- the panel or on the command line, by_user and by_public naming the
-- admin; of a kind; on an account, blog, report, setting, server,
-- invite, message, page or the site, named by target_user or
-- target_blog while the row exists, by target_public always, and by
-- target_name, the username or blog name at the time, shown only while
-- the row it names exists; with the old and new value of a setting, and
-- the reason given, if any. Nothing edits an entry but the deletion of
-- the account or blog it names, which clears its target_name, so that
-- the entry then names it by its public ID alone: the sweep alone removes
-- an entry, past its time.
CREATE TABLE admin_history (
    id INTEGER PRIMARY KEY,
    at INTEGER NOT NULL,
    by_kind TEXT NOT NULL CHECK (by_kind IN ('admin', 'operator-cli')),
    by_user INTEGER REFERENCES users (id) ON DELETE SET NULL,
    by_public TEXT,
    kind TEXT NOT NULL CHECK (kind IN (
        'account-created', 'account-reset', 'everyone-signed-out', 'role-changed', 'account-disabled',
        'account-enabled', 'signed-out', 'account-deleted', 'ownership-moved', 'blogs-allowed', 'signup-approved',
        'signup-declined', 'invite-withdrawn', 'blog-standing', 'report-closed', 'report-reopened',
        'setting-changed', 'embed-host-added', 'embed-host-removed', 'server-blocked', 'server-unblocked',
        'server-allowed', 'server-disallowed', 'message-sent', 'page-saved'
    )),
    target_kind TEXT NOT NULL CHECK (target_kind IN (
        'account', 'blog', 'report', 'setting', 'server', 'invite', 'message', 'page', 'site'
    )),
    target_user INTEGER REFERENCES users (id) ON DELETE SET NULL,
    target_blog INTEGER REFERENCES blogs (id) ON DELETE SET NULL,
    target_public TEXT,
    target_name TEXT,
    old_value TEXT,
    new_value TEXT,
    reason TEXT
) STRICT;

-- For the history, newest first, and the sweep, oldest first.
CREATE INDEX admin_history_by_time ON admin_history (at);

-- For the deletion of an account, and of a blog, an entry names.
CREATE INDEX admin_history_by_actor ON admin_history (by_user) WHERE by_user IS NOT NULL;

CREATE INDEX admin_history_by_target_user ON admin_history (target_user) WHERE target_user IS NOT NULL;

CREATE INDEX admin_history_by_target_blog ON admin_history (target_blog) WHERE target_blog IS NOT NULL;

-- The deletion of an account or a blog clears the name the history's
-- entries know it by, in the same transaction, before its foreign keys
-- set target_user and target_blog to NULL: a blog deleted with its
-- account's deletion included.
-- +goose StatementBegin
CREATE TRIGGER admin_history_user_gone BEFORE DELETE ON users BEGIN
    UPDATE admin_history SET target_name = NULL WHERE target_user = old.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER admin_history_blog_gone BEFORE DELETE ON blogs BEGIN
    UPDATE admin_history SET target_name = NULL WHERE target_blog = old.id;
END;
-- +goose StatementEnd

-- The site's About and Privacy pages: the Markdown written in the panel,
-- at version, and its render, whose columns are a working copy's
-- render's; saved at updated_at by updated_by, NULL once that account is
-- gone. A page exists exactly while it has a row.
CREATE TABLE site_pages (
    which TEXT PRIMARY KEY CHECK (which IN ('about', 'privacy')),
    markdown TEXT NOT NULL,
    version INTEGER NOT NULL CHECK (version > 0),
    stamp TEXT NOT NULL,
    html TEXT NOT NULL,
    excerpt_html TEXT,
    summary TEXT NOT NULL,
    display_title TEXT NOT NULL,
    tags TEXT NOT NULL CHECK (json_valid(tags) AND json_type(tags) = 'array'),
    needs_maths INTEGER NOT NULL CHECK (needs_maths IN (0, 1)),
    needs_code INTEGER NOT NULL CHECK (needs_code IN (0, 1)),
    needs_styles INTEGER NOT NULL CHECK (needs_styles IN (0, 1)),
    frame_origins TEXT NOT NULL DEFAULT '',
    media_origins TEXT NOT NULL DEFAULT '',
    signature_hidden INTEGER NOT NULL CHECK (signature_hidden IN (0, 1)),
    maths_failed INTEGER NOT NULL CHECK (maths_failed >= 0),
    renderer_version INTEGER NOT NULL,
    rendered_role TEXT NOT NULL CHECK (rendered_role IN ('owner', 'admin', 'trusted', 'user')),
    updated_at INTEGER NOT NULL,
    updated_by INTEGER REFERENCES users (id) ON DELETE SET NULL
) STRICT, WITHOUT ROWID;

-- For the deletion of the account that last saved a page.
CREATE INDEX site_pages_by_editor ON site_pages (updated_by) WHERE updated_by IS NOT NULL;

-- Each account and blog message waiting to be sent: its kind, and what it
-- is about, by internal ID, each row going with any of them; detail is a
-- closed value its kind reads. It is tried at next_at, and dropped past
-- cutoff_at.
CREATE TABLE mail_outbox (
    id INTEGER PRIMARY KEY,
    kind TEXT NOT NULL CHECK (kind IN (
        'method-changed', 'recovery-used', 'second-step-failed', 'new-browser', 'admin-reset', 'reset',
        'address-confirm', 'address-changing', 'address-removed', 'address-taken', 'address-reported',
        'subscribe-confirm', 'reply-to-confirm', 'test', 'blog-standing', 'admin-digest', 'token-made'
    )),
    user_id INTEGER REFERENCES users (id) ON DELETE CASCADE,
    change_id INTEGER REFERENCES address_changes (id) ON DELETE CASCADE,
    subscriber_id INTEGER REFERENCES subscribers (id) ON DELETE CASCADE,
    blog_id INTEGER REFERENCES blogs (id) ON DELETE CASCADE,
    post_id INTEGER REFERENCES posts (id) ON DELETE CASCADE,
    notice_id INTEGER REFERENCES notices (id) ON DELETE CASCADE,
    detail TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    cutoff_at INTEGER NOT NULL,
    tries INTEGER NOT NULL DEFAULT 0 CHECK (tries >= 0),
    next_at INTEGER NOT NULL
) STRICT;

-- For the messages due, oldest first.
CREATE INDEX mail_outbox_by_next ON mail_outbox (next_at);

-- For the sweep, which deletes the messages past their cut-off while mail
-- is off.
CREATE INDEX mail_outbox_by_cutoff ON mail_outbox (cutoff_at);

-- For the deletion of each thing a message is about.
CREATE INDEX mail_outbox_by_user ON mail_outbox (user_id);

CREATE INDEX mail_outbox_by_change ON mail_outbox (change_id);

CREATE INDEX mail_outbox_by_subscriber ON mail_outbox (subscriber_id);

CREATE INDEX mail_outbox_by_blog ON mail_outbox (blog_id);

CREATE INDEX mail_outbox_by_post ON mail_outbox (post_id);

CREATE INDEX mail_outbox_by_notice ON mail_outbox (notice_id);

-- A personal token of an account: public_id names it in the panel and in
-- the API's answers, never the token; digest is the SHA-256 of the token,
-- which the site never keeps, and is the only way to find a token. The
-- five may_ columns are what it may do, at least one of them; all_blogs
-- is 1 for a token of every blog its account has, now and later, and 0
-- for one limited to the blogs api_token_blogs names. It is made at
-- created_at and stops working at expires_at; last_used_at is when it was
-- last used, kept to the nearest of the interval the site chooses, NULL
-- before its first use. It ends, by its account's choice or by a reset,
-- at ended_at for the ended_why, both NULL or both set; refused_logged_at
-- is when a refused use of it was last written to the security log, so
-- that the log holds one in a day. A token goes with its account.
CREATE TABLE api_tokens (
    id INTEGER PRIMARY KEY,
    public_id TEXT NOT NULL UNIQUE,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    digest BLOB NOT NULL UNIQUE CHECK (length(digest) = 32),
    may_read INTEGER NOT NULL CHECK (may_read IN (0, 1)),
    may_create INTEGER NOT NULL CHECK (may_create IN (0, 1)),
    may_update INTEGER NOT NULL CHECK (may_update IN (0, 1)),
    may_delete INTEGER NOT NULL CHECK (may_delete IN (0, 1)),
    all_blogs INTEGER NOT NULL CHECK (all_blogs IN (0, 1)),
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL CHECK (expires_at > created_at),
    last_used_at INTEGER,
    ended_at INTEGER,
    ended_why TEXT CHECK (ended_why IN ('revoked', 'reset')),
    refused_logged_at INTEGER,
    may_draft INTEGER NOT NULL DEFAULT 0 CHECK (may_draft IN (0, 1)),
    app_client_id TEXT,
    app_name TEXT,
    CHECK ((app_client_id IS NULL) = (app_name IS NULL)),
    CHECK (may_read + may_create + may_update + may_delete + may_draft > 0),
    CHECK ((ended_at IS NULL) = (ended_why IS NULL))
) STRICT;

-- For an account's tokens, in the order they were made, and the deletion
-- of an account.
CREATE INDEX api_tokens_by_user ON api_tokens (user_id, created_at);

-- For the sweep, which deletes the tokens past their expiry, and the
-- tokens it ended, past their time.
CREATE INDEX api_tokens_by_expiry ON api_tokens (expires_at);

CREATE INDEX api_tokens_by_end ON api_tokens (ended_at);

-- The blogs a token limited to some blogs may reach, each once; a row
-- goes with its token and with its blog.
CREATE TABLE api_token_blogs (
    token_id INTEGER NOT NULL REFERENCES api_tokens (id) ON DELETE CASCADE,
    blog_id INTEGER NOT NULL REFERENCES blogs (id) ON DELETE CASCADE,
    PRIMARY KEY (token_id, blog_id)
) STRICT, WITHOUT ROWID;

-- For the deletion of a blog.
CREATE INDEX api_token_blogs_by_blog ON api_token_blogs (blog_id);

CREATE TABLE app_codes (
    id INTEGER PRIMARY KEY,
    digest BLOB NOT NULL UNIQUE CHECK (length(digest) = 32),
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    blog_id INTEGER NOT NULL REFERENCES blogs (id) ON DELETE CASCADE,
    client_id TEXT NOT NULL,
    client_name TEXT NOT NULL,
    redirect_uri TEXT NOT NULL,
    challenge TEXT NOT NULL,
    may_read INTEGER NOT NULL CHECK (may_read IN (0, 1)),
    may_create INTEGER NOT NULL CHECK (may_create IN (0, 1)),
    may_update INTEGER NOT NULL CHECK (may_update IN (0, 1)),
    may_delete INTEGER NOT NULL CHECK (may_delete IN (0, 1)),
    may_draft INTEGER NOT NULL CHECK (may_draft IN (0, 1)),
    profile INTEGER NOT NULL CHECK (profile IN (0, 1)),
    life TEXT,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL CHECK (expires_at > created_at),
    used_at INTEGER,
    token_id INTEGER REFERENCES api_tokens (id) ON DELETE SET NULL,
    CHECK ((life IS NULL) = (may_read + may_create + may_update + may_delete + may_draft = 0))
) STRICT;

-- Foreign-key checks on account and blog deletion use these indexes.
CREATE INDEX app_codes_by_user ON app_codes (user_id);

CREATE INDEX app_codes_by_blog ON app_codes (blog_id);

CREATE INDEX app_codes_by_time ON app_codes (created_at);

CREATE INDEX app_codes_by_token ON app_codes (token_id);

-- Each account's security log: what happened to its sign-in methods and
-- its sessions, who did it, from which browser and system, and never an
-- IP address. method is the method of a sign-in, factor the factor added
-- or removed, and detail what else the kind of event names, such as the
-- role given. The browser and system are NULL for the operator's actions.
-- Each account's events form a chain: seq numbers them 1, 2, 3 and on, in
-- the order they were made; prev_mac is the MAC of the one before, 32 zero
-- bytes for the first; and mac is the event's own, an HMAC-SHA-256 under
-- the key security_log_key holds, over the account's ID, seq, prev_mac and
-- every other column. The account's row holds the chain's head.
CREATE TABLE security_events (
    id INTEGER PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    seq INTEGER NOT NULL CHECK (seq > 0),
    prev_mac BLOB NOT NULL CHECK (length(prev_mac) = 32),
    mac BLOB NOT NULL CHECK (length(mac) = 32),
    kind TEXT NOT NULL CHECK (kind IN (
        'account-created', 'signed-in', 'method-added', 'method-removed', 'password-changed',
        'recovery-codes-made', 'recovery-code-used', 'recovery-completed', 'provider-linked',
        'provider-unlinked', 'session-revoked', 'other-sessions-revoked', 'signed-out-everywhere',
        'exported', 'role-changed', 'disabled', 'enabled', 'reset', 'became-owner', 'gave-ownership',
        'approved', 'share-made', 'share-withdrawn', 'address-added', 'address-changed', 'address-removed',
        'address-reported', 'password-reset', 'new-blogs-allowed', 'token-made', 'token-revoked', 'tokens-ended',
        'token-refused', 'app-approved', 'app-signed-in', 'token-code-reused', 'log-acknowledged',
        'provider-replaced'
    )),
    method TEXT CHECK (method IN (
        'passkey', 'password+totp', 'password', 'password+recovery', 'recovered', 'provider+mfa',
        'provider+totp', 'provider', 'enrolment'
    )),
    factor TEXT CHECK (factor IN ('passkey', 'password', 'totp')),
    detail TEXT,
    actor TEXT NOT NULL CHECK (actor IN ('account', 'operator-cli', 'admin')),
    agent_browser TEXT CHECK (agent_browser IN ('other', 'firefox', 'chrome', 'safari', 'edge', 'opera', 'samsung')),
    agent_system TEXT CHECK (agent_system IN ('other', 'windows', 'macos', 'ios', 'android', 'linux', 'chromeos')),
    at INTEGER NOT NULL,
    UNIQUE (user_id, seq)
) STRICT;

-- For an account's log, newest first.
CREATE INDEX security_events_by_user ON security_events (user_id, at);

-- For the sweep, which finds the accounts with an event past its
-- retention by that event's time.
CREATE INDEX security_events_by_time ON security_events (at);
