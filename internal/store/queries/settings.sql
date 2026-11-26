-- name: SiteSettings :one
-- SiteSettings returns the site's settings, from their one row.
SELECT signup_mode, invite_makers, mfa_rule FROM site_settings WHERE id = 1;

-- name: SetSiteSettings :execrows
-- SetSiteSettings replaces the site's settings, and returns how many rows
-- it changed: 1, as the migration makes the one row.
UPDATE site_settings SET signup_mode = ?, invite_makers = ?, mfa_rule = ? WHERE id = 1;

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
