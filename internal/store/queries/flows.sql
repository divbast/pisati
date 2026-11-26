-- name: DeleteFlow :exec
-- DeleteFlow deletes the flow whose token hashes to id_hash, if there is
-- one.
DELETE FROM flows WHERE id_hash = ?;

-- name: InsertFlow :one
-- InsertFlow stores a new flow and returns its ID. Its payload is empty,
-- for SetFlowPayload to replace in the same transaction: the payload is
-- sealed for the row's ID, which is known only now.
INSERT INTO flows (id_hash, kind, user_id, payload, created_at, expires_at)
VALUES (?, ?, ?, x'', ?, ?)
RETURNING id;

-- name: SetFlowPayload :execrows
-- SetFlowPayload stores payload, sealed, as the state of the flow id, and
-- returns how many rows it changed.
UPDATE flows SET payload = ? WHERE id = ?;

-- name: GetFlow :one
-- GetFlow returns the flow of kind whose token hashes to id_hash, unless
-- it has expired at now.
SELECT id, user_id, payload, attempts, spent_at
FROM flows
WHERE id_hash = sqlc.arg(id_hash) AND kind = sqlc.arg(kind) AND expires_at > sqlc.arg(now);

-- name: UnspentFlowID :one
-- UnspentFlowID returns the ID of the flow of kind whose token hashes to
-- id_hash, unless it is spent or has expired at now.
SELECT id
FROM flows
WHERE id_hash = sqlc.arg(id_hash) AND kind = sqlc.arg(kind) AND spent_at IS NULL AND expires_at > sqlc.arg(now);

-- name: ClaimFlow :execrows
-- ClaimFlow marks the flow whose token hashes to id_hash spent at now,
-- unless it is spent already or has expired, and returns how many rows it
-- changed: of two claims at once, only one changes the row.
UPDATE flows SET spent_at = CAST(sqlc.arg(now) AS INTEGER)
WHERE id_hash = sqlc.arg(id_hash) AND spent_at IS NULL AND expires_at > sqlc.arg(now);

-- name: SpendFlow :execrows
-- SpendFlow marks the flow whose token hashes to id_hash spent at now,
-- keeping the time it was spent at when it is spent already, unless it
-- has expired, and returns how many rows it changed.
UPDATE flows SET spent_at = coalesce(spent_at, CAST(sqlc.arg(now) AS INTEGER))
WHERE id_hash = sqlc.arg(id_hash) AND expires_at > sqlc.arg(now);

-- name: FlowAttempts :one
-- FlowAttempts returns the failed attempts on the flow whose token hashes
-- to id_hash, and when it was spent, NULL when it is not, unless it has
-- expired at now.
SELECT attempts, spent_at
FROM flows
WHERE id_hash = sqlc.arg(id_hash) AND expires_at > sqlc.arg(now);

-- name: SetFlowAttempts :execrows
-- SetFlowAttempts stores attempts and spent_at for the flow whose token
-- hashes to id_hash, and returns how many rows it changed.
UPDATE flows SET attempts = ?, spent_at = ? WHERE id_hash = ?;

-- name: SweepFlows :execrows
-- SweepFlows deletes at most batch of the flows that expire at now or
-- before, those that expired first first, and returns how many it
-- deleted.
DELETE FROM flows
WHERE id IN (
    SELECT old.id FROM flows AS old
    WHERE old.expires_at <= sqlc.arg(now)
    ORDER BY old.expires_at
    LIMIT sqlc.arg(batch)
);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
