-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

-- Stage 2's schema: blogs, their posts and what goes with them, and the
-- changes they need in the tables before them. Every table is STRICT,
-- every timestamp is an INTEGER count of milliseconds since the Unix
-- epoch, UTC, and every column that holds one of a closed set's spellings
-- is checked against the set, as in the migrations before this one.

-- +goose Up

-- session_id is the signed-in session that began the flow, for a flow a
-- change on the sign-in and security page begins once its current
-- credential is checked, so that the same form sent again by that session
-- finds it; NULL for every other flow, and once the session has ended.
ALTER TABLE flows ADD COLUMN session_id INTEGER REFERENCES sessions (id) ON DELETE SET NULL;

-- For the second of a form sent twice, which finds the flow its session
-- began, and for the deletion of a session, which clears the column.
CREATE INDEX flows_by_session ON flows (session_id) WHERE session_id IS NOT NULL;

-- The site's settings for blogs: how many blogs an account may have, and
-- the visibility a new blog starts with, which is never password, as a
-- new blog has no password yet.
ALTER TABLE site_settings ADD COLUMN blogs_per_account INTEGER NOT NULL DEFAULT 1
    CHECK (blogs_per_account BETWEEN 1 AND 10);
ALTER TABLE site_settings ADD COLUMN default_visibility TEXT NOT NULL DEFAULT 'unlisted'
    CHECK (default_visibility IN ('public', 'unlisted', 'private'));

-- The security log gains the kinds of a share link made and withdrawn.
-- SQLite cannot change a CHECK in place, so the table is made again under
-- a new name, given every row as it was, ID and MAC alike, so that each
-- chain still holds, and takes the old one's name and indexes. Nothing
-- refers to security_events, so dropping it moves no other row.
CREATE TABLE security_events_new (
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
        'approved', 'share-made', 'share-withdrawn'
    )),
    method TEXT CHECK (method IN (
        'passkey', 'password+totp', 'password', 'password+recovery', 'recovered', 'provider+mfa',
        'provider+totp', 'provider', 'enrolment'
    )),
    factor TEXT CHECK (factor IN ('passkey', 'password', 'totp')),
    detail TEXT,
    actor TEXT NOT NULL CHECK (actor IN ('account', 'operator-cli')),
    agent_browser TEXT CHECK (agent_browser IN ('other', 'firefox', 'chrome', 'safari', 'edge', 'opera', 'samsung')),
    agent_system TEXT CHECK (agent_system IN ('other', 'windows', 'macos', 'ios', 'android', 'linux', 'chromeos')),
    at INTEGER NOT NULL,
    UNIQUE (user_id, seq)
) STRICT;

INSERT INTO security_events_new (id, user_id, seq, prev_mac, mac, kind, method, factor, detail, actor, agent_browser,
    agent_system, at)
SELECT id, user_id, seq, prev_mac, mac, kind, method, factor, detail, actor, agent_browser, agent_system, at
FROM security_events;

DROP TABLE security_events;

ALTER TABLE security_events_new RENAME TO security_events;

-- For an account's log, newest first.
CREATE INDEX security_events_by_user ON security_events (user_id, at);

-- For the sweep, which finds the accounts with an event past its
-- retention by that event's time.
CREATE INDEX security_events_by_time ON security_events (at);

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
