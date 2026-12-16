-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

-- Stage 6's schema: Gopher. Each blog's switch, by which its writer keeps
-- it off Gopher whoever may read it on the web, and the index Gopher's
-- list of blogs walks, as in the migrations before this one.

-- +goose Up

-- A blog's Gopher switch, 0 (off) or 1 (on), on until its writer turns it
-- off. The read rule still decides whether Gopher serves the blog.
ALTER TABLE blogs ADD COLUMN gopher_on INTEGER NOT NULL DEFAULT 1 CHECK (gopher_on IN (0, 1));

-- For Gopher's list of blogs, A to Z by title ignoring case: the public
-- blogs whose writers left the switch on.
CREATE INDEX blogs_for_gopher ON blogs (title COLLATE NOCASE, id) WHERE visibility = 'public' AND gopher_on = 1;
