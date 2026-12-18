-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

-- Stage 7a's schema: the admin panel. Each blog's standing, each
-- account's block on new blogs and its daily email, the kinds the
-- security log and the account mail gain, the reports other servers send,
-- the panel's history, and the site's About and Privacy pages. Every
-- table is STRICT, every timestamp is an INTEGER count of milliseconds
-- since the Unix epoch, UTC, and every column that holds one of a closed
-- set's spellings is checked against the set, as in the migrations before
-- this one.

-- +goose Up

-- A blog's standing, which only the site's admins change: normal,
-- hidden (left out of the site's lists and asked not to be indexed) or
-- suspended (answered as a blog that does not exist). standing_reason is
-- the reason the writer is shown, empty for none; standing_at is when an
-- admin last changed the standing, NULL until one first does. It is
-- apart from the writer's visibility, so lifting it leaves the blog as
-- the writer left it.
ALTER TABLE blogs ADD COLUMN standing TEXT NOT NULL DEFAULT 'normal'
    CHECK (standing IN ('normal', 'hidden', 'suspended'));
ALTER TABLE blogs ADD COLUMN standing_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE blogs ADD COLUMN standing_at INTEGER;

-- Gopher's list of blogs leaves out a blog whose standing is not normal,
-- so its index holds only the blogs it may list.
DROP INDEX blogs_for_gopher;
CREATE INDEX blogs_for_gopher ON blogs (title COLLATE NOCASE, id)
    WHERE visibility = 'public' AND gopher_on = 1 AND standing = 'normal';

-- An account's block on new blogs, 1 once a blog of it was deleted while
-- suspended, until an admin lifts it; and its daily email to an admin
-- or the owner, on until they turn it off, last sent at digest_at, NULL
-- before the first.
ALTER TABLE users ADD COLUMN blogs_held INTEGER NOT NULL DEFAULT 0 CHECK (blogs_held IN (0, 1));
ALTER TABLE users ADD COLUMN digest_on INTEGER NOT NULL DEFAULT 1 CHECK (digest_on IN (0, 1));
ALTER TABLE users ADD COLUMN digest_at INTEGER;

-- The security log gains the actor of a change an admin made in the
-- panel, and the kind of new blogs allowed again. The table is made
-- again, as stage 2's migration made it, given every row as it was, ID
-- and MAC alike, so that each chain still holds. Nothing refers to
-- security_events, so dropping it moves no other row.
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
        'approved', 'share-made', 'share-withdrawn', 'address-added', 'address-changed', 'address-removed',
        'address-reported', 'password-reset', 'new-blogs-allowed'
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

-- The account mail gains the kinds of a blog's standing changed, told to
-- its writer, and of the daily email to an admin. The table is made
-- again, as stage 5's migration made it, given every row as it was.
-- Nothing refers to mail_outbox, so dropping it moves no other row.
CREATE TABLE mail_outbox_new (
    id INTEGER PRIMARY KEY,
    kind TEXT NOT NULL CHECK (kind IN (
        'method-changed', 'recovery-used', 'second-step-failed', 'new-browser', 'admin-reset', 'reset',
        'address-confirm', 'address-changing', 'address-removed', 'address-taken', 'address-reported',
        'subscribe-confirm', 'reply-to-confirm', 'test', 'blog-standing', 'admin-digest'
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

INSERT INTO mail_outbox_new (id, kind, user_id, change_id, subscriber_id, blog_id, post_id, notice_id, detail,
    created_at, cutoff_at, tries, next_at)
SELECT id, kind, user_id, change_id, subscriber_id, blog_id, post_id, notice_id, detail, created_at, cutoff_at, tries,
    next_at
FROM mail_outbox;

DROP TABLE mail_outbox;

ALTER TABLE mail_outbox_new RENAME TO mail_outbox;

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
