-- name: CountOpenReportsFrom :one
-- CountOpenReportsFrom returns how many open reports the server at host
-- has sent.
SELECT count(*) FROM fed_reports WHERE host = sqlc.arg(host) AND state = 'open';

-- name: InsertReport :one
-- InsertReport stores a new open report from the server at host about
-- the blog blog_id, with its comment, made at made_at, and returns its
-- row.
INSERT INTO fed_reports (public_id, blog_id, host, comment, made_at)
VALUES (sqlc.arg(public_id), sqlc.arg(blog_id), sqlc.arg(host), sqlc.arg(comment), sqlc.arg(made_at))
RETURNING id;

-- name: InsertReportPost :exec
-- InsertReportPost stores that the report report_id names the post
-- post_id; a post it names already is no error.
INSERT INTO fed_report_posts (report_id, post_id) VALUES (sqlc.arg(report_id), sqlc.arg(post_id))
ON CONFLICT DO NOTHING;

-- name: ReportByPublicID :one
-- ReportByPublicID returns the report whose public ID is public_id, with
-- what the panel shows of its blog, and the blog's writer.
SELECT r.id, r.public_id, r.host, r.comment, r.state, r.made_at, b.public_id AS blog_public_id, b.name AS blog_name,
    b.user_id AS writer
FROM fed_reports AS r
JOIN blogs AS b ON b.id = r.blog_id
WHERE r.public_id = ?;

-- name: ReportsAfter :many
-- ReportsAfter returns at most batch of the reports in state whose rows
-- come after after, in the order they arrived, each with what the panel
-- shows of its blog, and the blog's writer.
SELECT r.id, r.public_id, r.host, r.comment, r.state, r.made_at, b.public_id AS blog_public_id, b.name AS blog_name,
    b.user_id AS writer
FROM fed_reports AS r
JOIN blogs AS b ON b.id = r.blog_id
WHERE r.state = sqlc.arg(state) AND r.id > sqlc.arg(after)
ORDER BY r.id
LIMIT sqlc.arg(batch);

-- name: ReportPosts :many
-- ReportPosts returns the posts the report report_id names, in the order
-- they were made: each one's public ID and state, its blog's visibility
-- and standing, and the title and the title drawn from its text of the
-- copy its readers see, each empty when it has no public copy.
SELECT p.public_id, p.state, b.visibility, b.standing, coalesce(v.title, '') AS title,
    coalesce(v.display_title, '') AS display_title
FROM fed_report_posts AS rp
JOIN posts AS p ON p.id = rp.post_id
JOIN blogs AS b ON b.id = p.blog_id
LEFT JOIN revisions AS v ON v.post_id = p.id AND v.role = 'public'
WHERE rp.report_id = ?
ORDER BY p.id;

-- name: CloseReport :execrows
-- CloseReport closes the report id, when it is open, at at, by the
-- account by, NULL for the operator, and returns how many rows it
-- changed.
UPDATE fed_reports SET state = 'closed', closed_at = sqlc.arg(at), closed_by = sqlc.narg(by)
WHERE id = sqlc.arg(id) AND state = 'open';

-- name: ReopenReport :execrows
-- ReopenReport opens the report id again, when it is closed, and returns
-- how many rows it changed.
UPDATE fed_reports SET state = 'open', closed_at = NULL, closed_by = NULL
WHERE id = sqlc.arg(id) AND state = 'closed';

-- name: SweepReports :execrows
-- SweepReports deletes at most batch of the reports closed before
-- before, the earliest closed first, and returns how many it deleted.
DELETE FROM fed_reports
WHERE id IN (
    SELECT old.id FROM fed_reports AS old
    WHERE old.closed_at < sqlc.arg(before)
    ORDER BY old.closed_at
    LIMIT sqlc.arg(batch)
);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
