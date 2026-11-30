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
