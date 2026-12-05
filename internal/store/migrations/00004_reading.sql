-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

-- Stage 3's schema: what reading and search need. The site's and each
-- blog's reading settings, the tokens of readers who unlocked a password
-- blog, the documents search reads with their two full-text indexes, and
-- the indexes the reading pages walk. Every table is STRICT but the two
-- full-text indexes, which SQLite's FTS5 makes as virtual tables, every
-- timestamp is an INTEGER count of milliseconds since the Unix epoch, UTC,
-- and every column that holds one of a closed set's spellings is checked
-- against the set, as in the migrations before this one.

-- +goose Up

-- The site's name and description, shown on its own pages and feeds; its
-- three switches, each 0 (off) or 1 (on): the reader, the chorus and
-- members-only; and when any of them last changed, for Last-Modified.
ALTER TABLE site_settings ADD COLUMN site_name TEXT NOT NULL DEFAULT 'Pisati';
ALTER TABLE site_settings ADD COLUMN site_description TEXT NOT NULL DEFAULT '';
ALTER TABLE site_settings ADD COLUMN reader INTEGER NOT NULL DEFAULT 0 CHECK (reader IN (0, 1));
ALTER TABLE site_settings ADD COLUMN chorus INTEGER NOT NULL DEFAULT 0 CHECK (chorus IN (0, 1));
ALTER TABLE site_settings ADD COLUMN members_only INTEGER NOT NULL DEFAULT 0 CHECK (members_only IN (0, 1));
ALTER TABLE site_settings ADD COLUMN changed_at INTEGER NOT NULL DEFAULT 0;

-- What a blog's feeds carry of each post, whole or its excerpt, and when
-- anything its readers see of the blog itself last changed.
ALTER TABLE blogs ADD COLUMN feed_content TEXT NOT NULL DEFAULT 'full' CHECK (feed_content IN ('full', 'excerpt'));
ALTER TABLE blogs ADD COLUMN changed_at INTEGER NOT NULL DEFAULT 0;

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
CREATE VIRTUAL TABLE search_trigram USING fts5 (
    title, tags, body, content = 'search_docs', content_rowid = 'id', tokenize = 'trigram'
);

-- A deleted or changed document's entries are removed from each index at
-- once, rather than left in the file until a merge.
INSERT INTO search_words (search_words, rank) VALUES ('secure-delete', 1);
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

-- When each post sits in its blog's order: the writer's date, else when it
-- first went public. A blog's home, tag and archive pages walk it from
-- either end, by the index below, so that no page sorts every post.
ALTER TABLE posts ADD COLUMN ordered_at INTEGER GENERATED ALWAYS AS (coalesce(writer_date, first_public_at)) VIRTUAL;

CREATE INDEX posts_by_blog_order ON posts (blog_id, kind, state, ordered_at, id);

-- When a revision's render was last drawn again and stored, 0 for the one
-- its save made, whose time is saved_at: a page's Last-Modified moves
-- when what it shows is drawn again.
ALTER TABLE revisions ADD COLUMN rendered_at INTEGER NOT NULL DEFAULT 0;
