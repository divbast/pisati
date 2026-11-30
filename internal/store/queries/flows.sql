-- name: DeleteFlow :many
-- DeleteFlow deletes the flow whose token hashes to id_hash, if there is
-- one, and returns it: its kind, account, when it was spent, if it was,
-- its first factor, the browser and system it was started from, and
-- when.
DELETE FROM flows WHERE id_hash = ?
RETURNING kind, user_id, spent_at, first_factor, agent_browser, agent_system, created_at;

-- name: InsertFlow :one
-- InsertFlow stores a new flow and returns its ID. Its payload is empty,
-- for SetFlowPayload to replace in the same transaction: the payload is
-- sealed for the row's ID, which is known only now.
INSERT INTO flows (
    id_hash, kind, user_id, payload, first_factor, agent_browser, agent_system, prev_hash, session_id, created_at,
    expires_at
)
VALUES (?, ?, ?, x'', ?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- name: DeleteTwinSecondSteps :execrows
-- DeleteTwinSecondSteps deletes the account user_id's unspent second
-- steps begun from the flow whose ID hashes to prev_hash, as a step begun
-- again from the same flow, in the same browser, replaces them, and
-- returns how many it deleted.
DELETE FROM flows
WHERE prev_hash = sqlc.arg(prev_hash) AND user_id = sqlc.arg(user_id) AND kind = 'second-step' AND spent_at IS NULL;

-- name: FlowBegunBy :one
-- FlowBegunBy returns the ID hash, and when it began, of the account
-- user_id's newest flow of kind that the session session_id began, unless
-- it is spent or has expired at now: the flow the first of a form sent
-- twice began, which the second, sent by the same session, finds.
SELECT id_hash, created_at FROM flows
WHERE session_id = sqlc.arg(session_id) AND user_id = sqlc.arg(user_id) AND kind = sqlc.arg(kind) AND spent_at IS NULL
    AND expires_at > sqlc.arg(now)
ORDER BY id DESC
LIMIT 1;

-- name: SetFlowPayload :execrows
-- SetFlowPayload stores payload, sealed, as the state of the flow id, and
-- first_factor as the first factor that state names, if any, and returns
-- how many rows it changed.
UPDATE flows SET payload = ?, first_factor = ? WHERE id = ?;

-- name: GetFlow :one
-- GetFlow returns the flow of kind whose token hashes to id_hash, unless
-- it has expired at now.
SELECT id, user_id, payload, attempts, spent_at, first_factor, agent_browser, agent_system, created_at
FROM flows
WHERE id_hash = sqlc.arg(id_hash) AND kind = sqlc.arg(kind) AND expires_at > sqlc.arg(now);

-- name: ClaimFlow :one
-- ClaimFlow marks the flow of kind whose token hashes to id_hash spent at
-- now, unless it is spent already or has expired, and returns its ID: no
-- row when it does not change one, so of two claims at once only one gets
-- the ID.
UPDATE flows SET spent_at = CAST(sqlc.arg(now) AS INTEGER)
WHERE id_hash = sqlc.arg(id_hash) AND kind = sqlc.arg(kind) AND spent_at IS NULL AND expires_at > sqlc.arg(now)
RETURNING id;

-- name: FailClaimedFlow :one
-- FailClaimedFlow counts a failed attempt on the flow id, while its claim
-- is still the one made at claimed_at, and gives the flow back, unspent,
-- unless the attempts then reach tries. It returns the attempts counted:
-- no row when the claim is no longer that one, or the flow is gone.
UPDATE flows
SET attempts = attempts + 1,
    spent_at = CASE WHEN attempts + 1 >= CAST(sqlc.arg(tries) AS INTEGER) THEN spent_at ELSE NULL END
WHERE id = sqlc.arg(id) AND spent_at = CAST(sqlc.arg(claimed_at) AS INTEGER)
RETURNING attempts;

-- name: SaveClaimedFlow :execrows
-- SaveClaimedFlow stores payload, sealed, as the state of the flow id,
-- and first_factor as the first factor that state names, if any, and
-- gives the flow back, unspent, while its claim is still the one made at
-- claimed_at, and returns how many rows it changed: 1, or 0 when the
-- claim is no longer that one, or the flow is gone.
UPDATE flows SET payload = sqlc.arg(payload), first_factor = sqlc.arg(first_factor), spent_at = NULL
WHERE id = sqlc.arg(id) AND spent_at = CAST(sqlc.arg(claimed_at) AS INTEGER);

-- name: FlowClaimHeld :one
-- FlowClaimHeld reports whether the flow id is still spent by the claim
-- made at claimed_at.
SELECT EXISTS (SELECT 1 FROM flows WHERE id = sqlc.arg(id) AND spent_at = CAST(sqlc.arg(claimed_at) AS INTEGER)) AS held;

-- name: SweepFlows :many
-- SweepFlows deletes at most batch of the flows that expire at now or
-- before, those that expired first first, and returns each it deleted:
-- its kind, account, when it was spent, if it was, the browser and system
-- it was started from, and when.
DELETE FROM flows
WHERE id IN (
    SELECT old.id FROM flows AS old
    WHERE old.expires_at <= sqlc.arg(now)
    ORDER BY old.expires_at
    LIMIT sqlc.arg(batch)
)
RETURNING kind, user_id, spent_at, first_factor, agent_browser, agent_system, created_at;

-- name: DeleteSetUpFlow :exec
-- DeleteSetUpFlow deletes the flow whose token hashes to id_hash when it
-- sets something up, an authenticator app or a new set of recovery codes,
-- as a sign-in or a proof ends the browser's set-up.
DELETE FROM flows WHERE id_hash = ? AND kind IN ('totp-setup', 'new-codes');

-- name: DeleteUserSecondSteps :many
-- DeleteUserSecondSteps deletes every second step of a sign-in of the
-- account user_id, and returns each as DeleteFlow returns a flow.
DELETE FROM flows WHERE user_id = ? AND kind = 'second-step'
RETURNING kind, user_id, spent_at, first_factor, agent_browser, agent_system, created_at;

-- name: DeletePasswordSecondSteps :many
-- DeletePasswordSecondSteps deletes every second step of a sign-in of the
-- account user_id that followed its password, and returns each as
-- DeleteFlow returns a flow.
DELETE FROM flows WHERE user_id = ? AND kind = 'second-step' AND first_factor = 'password'
RETURNING kind, user_id, spent_at, first_factor, agent_browser, agent_system, created_at;

-- name: DeleteProviderSecondSteps :many
-- DeleteProviderSecondSteps deletes every second step of a sign-in of the
-- account user_id that followed the OIDC provider, and returns each as
-- DeleteFlow returns a flow.
DELETE FROM flows WHERE user_id = ? AND kind = 'second-step' AND first_factor = 'provider'
RETURNING kind, user_id, spent_at, first_factor, agent_browser, agent_system, created_at;

-- name: FailClaimedFlowSaving :one
-- FailClaimedFlowSaving counts a failed attempt on the flow id, as
-- FailClaimedFlow does, and stores payload, sealed, and first_factor as
-- its state, in the one statement, so that the state the failure leaves
-- holds nothing the attempt used. It returns the attempts counted: no row
-- when the claim is no longer the one made at claimed_at, or the flow is
-- gone.
UPDATE flows
SET attempts = attempts + 1,
    spent_at = CASE WHEN attempts + 1 >= CAST(sqlc.arg(tries) AS INTEGER) THEN spent_at ELSE NULL END,
    payload = sqlc.arg(payload), first_factor = sqlc.arg(first_factor)
WHERE id = sqlc.arg(id) AND spent_at = CAST(sqlc.arg(claimed_at) AS INTEGER)
RETURNING attempts;

-- name: LiveFlowKind :one
-- LiveFlowKind returns the kind of the flow whose token hashes to id_hash,
-- unless it is spent or has expired at now: no row when there is no such
-- flow.
SELECT kind FROM flows WHERE id_hash = sqlc.arg(id_hash) AND spent_at IS NULL AND expires_at > sqlc.arg(now);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
