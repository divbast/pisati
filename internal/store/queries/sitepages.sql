-- name: SitePage :one
-- SitePage returns the page which, About or Privacy: its Markdown and
-- version, and its render with what it was made by, and when it was
-- saved. No row for a page that does not exist.
SELECT markdown, version, stamp, html, frame_origins, media_origins, needs_styles, renderer_version, rendered_role,
    updated_at
FROM site_pages
WHERE which = ?;

-- name: SitePageExists :one
-- SitePageExists says whether the page which exists, 1, or not, 0.
SELECT EXISTS (SELECT 1 FROM site_pages WHERE which = ?);

-- name: SaveSitePage :exec
-- SaveSitePage writes the page which as it is saved at version, with its
-- render, at updated_at by updated_by, NULL for the command line, in
-- place of the page it holds, if any.
INSERT INTO site_pages (
    which, markdown, version, stamp, html, excerpt_html, summary, display_title, tags, needs_maths, needs_code,
    needs_styles, frame_origins, media_origins, signature_hidden, maths_failed, renderer_version, rendered_role,
    updated_at, updated_by
) VALUES (
    sqlc.arg(which), sqlc.arg(markdown), sqlc.arg(version), sqlc.arg(stamp), sqlc.arg(html), sqlc.arg(excerpt_html),
    sqlc.arg(summary), sqlc.arg(display_title), sqlc.arg(tags), sqlc.arg(needs_maths), sqlc.arg(needs_code),
    sqlc.arg(needs_styles), sqlc.arg(frame_origins), sqlc.arg(media_origins), sqlc.arg(signature_hidden),
    sqlc.arg(maths_failed), sqlc.arg(renderer_version), sqlc.arg(rendered_role), sqlc.arg(updated_at),
    sqlc.arg(updated_by)
)
ON CONFLICT (which) DO UPDATE SET
    markdown = excluded.markdown, version = excluded.version, stamp = excluded.stamp, html = excluded.html,
    excerpt_html = excluded.excerpt_html, summary = excluded.summary, display_title = excluded.display_title,
    tags = excluded.tags, needs_maths = excluded.needs_maths, needs_code = excluded.needs_code,
    needs_styles = excluded.needs_styles, frame_origins = excluded.frame_origins,
    media_origins = excluded.media_origins, signature_hidden = excluded.signature_hidden,
    maths_failed = excluded.maths_failed, renderer_version = excluded.renderer_version,
    rendered_role = excluded.rendered_role, updated_at = excluded.updated_at, updated_by = excluded.updated_by;

-- name: SetSitePageRender :execrows
-- SetSitePageRender replaces the render of the page which, drawn again,
-- and returns how many rows it changed: 0 when the page does not exist.
-- Its text, version and editor stay as they are.
UPDATE site_pages
SET stamp = sqlc.arg(stamp), html = sqlc.arg(html), excerpt_html = sqlc.arg(excerpt_html), summary = sqlc.arg(summary),
    display_title = sqlc.arg(display_title), tags = sqlc.arg(tags), needs_maths = sqlc.arg(needs_maths),
    needs_code = sqlc.arg(needs_code), needs_styles = sqlc.arg(needs_styles), frame_origins = sqlc.arg(frame_origins),
    media_origins = sqlc.arg(media_origins), signature_hidden = sqlc.arg(signature_hidden),
    maths_failed = sqlc.arg(maths_failed), renderer_version = sqlc.arg(renderer_version),
    rendered_role = sqlc.arg(rendered_role)
WHERE which = sqlc.arg(which);

-- name: DeleteSitePage :execrows
-- DeleteSitePage removes the page which, and returns how many rows it
-- removed: 1, or 0 when there was none.
DELETE FROM site_pages WHERE which = ?;

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
