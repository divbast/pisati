-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

-- Stage 4's schema: federation. The site's switches for it, the lists of
-- servers, the accounts of this site that sign and the accounts of other
-- servers that are known, who follows what, what was liked and boosted,
-- and the activities that wait to be sent. Every table is STRICT, every
-- timestamp is an INTEGER count of milliseconds since the Unix epoch, UTC,
-- and every column that holds one of a closed set's spellings is checked
-- against the set, as in the migrations before this one. No table holds
-- the address of a visitor.

-- +goose Up

-- The site's switches: whether it federates, whether it takes every server
-- but those blocked or only those listed, whether its NodeInfo shows its
-- counts of use, and the mode its addresses were last made in, which tells
-- a change of mode at the next start. federated_mode is empty until the
-- first start with federation on.
ALTER TABLE site_settings ADD COLUMN federation INTEGER NOT NULL DEFAULT 0 CHECK (federation IN (0, 1));
ALTER TABLE site_settings ADD COLUMN federation_mode TEXT NOT NULL DEFAULT 'open' CHECK (federation_mode IN ('open', 'allow-list'));
ALTER TABLE site_settings ADD COLUMN nodeinfo_usage INTEGER NOT NULL DEFAULT 0 CHECK (nodeinfo_usage IN (0, 1));
ALTER TABLE site_settings ADD COLUMN federated_mode TEXT NOT NULL DEFAULT '' CHECK (federated_mode IN ('', 'multi', 'single'));

-- A post's object, as other servers know it: its number goes up each time
-- the post becomes public from not being public, and its likes and boosts
-- belong to that number. object_published_at is when the current object
-- went public, NULL before the first time. counts_changed_at is when its
-- likes or boosts last changed, so that a page's validators follow them.
ALTER TABLE posts ADD COLUMN object_number INTEGER NOT NULL DEFAULT 0 CHECK (object_number >= 0);
ALTER TABLE posts ADD COLUMN object_published_at INTEGER;
ALTER TABLE posts ADD COLUMN counts_changed_at INTEGER NOT NULL DEFAULT 0;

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
