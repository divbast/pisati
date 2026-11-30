-- name: EmbedHosts :many
-- EmbedHosts returns the hosts a safe-set post may embed from, sorted.
SELECT host FROM embed_hosts ORDER BY host;

-- name: AddEmbedHost :execrows
-- AddEmbedHost adds host to the embed hosts, and returns how many rows it
-- added: 1, or 0 when the list holds it already.
INSERT INTO embed_hosts (host) VALUES (?) ON CONFLICT (host) DO NOTHING;

-- name: RemoveEmbedHost :execrows
-- RemoveEmbedHost removes host from the embed hosts, and returns how many
-- rows it removed: 1, or 0 when the list does not hold it.
DELETE FROM embed_hosts WHERE host = ?;

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
