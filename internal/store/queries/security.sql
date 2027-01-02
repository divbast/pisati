-- name: InsertSecurityEvent :exec
-- InsertSecurityEvent adds an event to the security log of user_id, as
-- the entry numbered seq of its chain, after the entry whose MAC is
-- prev_mac, with its own MAC, mac.
INSERT INTO security_events (user_id, seq, prev_mac, mac, kind, method, factor, detail, actor, agent_browser,
    agent_system, at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: SecurityLogHead :one
-- SecurityLogHead returns the public ID of the account id and the head of
-- its security log's chain: no row when there is no such account.
SELECT public_id, log_seq, log_mac, log_swept, log_acknowledged, log_head_mac FROM users WHERE id = ?;

-- name: SetSecurityLogHead :execrows
-- SetSecurityLogHead replaces the head of the security log's chain of the
-- account id, and returns how many rows it changed: 1, or 0 when there is
-- no such account.
UPDATE users SET log_seq = sqlc.arg(seq), log_mac = sqlc.arg(mac), log_swept = sqlc.arg(swept),
    log_acknowledged = sqlc.arg(acknowledged), log_head_mac = sqlc.arg(head_mac)
WHERE id = sqlc.arg(id);

-- name: HighestSecurityEvent :one
-- HighestSecurityEvent returns the highest number of an event stored in
-- the security log of user_id, 0 when it has none.
SELECT CAST(coalesce(max(seq), 0) AS INTEGER) FROM security_events WHERE user_id = ?;

-- name: ChainSecurityEvents :many
-- ChainSecurityEvents returns at most most of the events in the security
-- log of user_id numbered after after, in the order of their numbers,
-- each with every column its MAC covers.
SELECT seq, prev_mac, mac, kind, method, factor, detail, actor, agent_browser, agent_system, at
FROM security_events
WHERE user_id = sqlc.arg(user_id) AND seq > sqlc.arg(after)
ORDER BY seq
LIMIT sqlc.arg(most);

-- name: ChainAccounts :many
-- ChainAccounts returns at most most of the IDs of the accounts above
-- after, in order.
SELECT id FROM users WHERE id > sqlc.arg(after) ORDER BY id LIMIT sqlc.arg(most);

-- name: NewestSecurityEvents :many
-- NewestSecurityEvents returns at most most of the events in the security
-- log of user_id that happened after after, the newest first, each with
-- its number in the chain. Its columns are AllSecurityEvents', so that one
-- function reads both.
SELECT seq, kind, method, factor, detail, actor, agent_browser, agent_system, at
FROM security_events
WHERE user_id = sqlc.arg(user_id) AND at > sqlc.arg(after)
ORDER BY at DESC, id DESC
LIMIT sqlc.arg(most);

-- name: AllSecurityEvents :many
-- AllSecurityEvents returns every event in the security log of user_id
-- that happened after after, the oldest first, each with its number in
-- the chain.
SELECT seq, kind, method, factor, detail, actor, agent_browser, agent_system, at
FROM security_events
WHERE user_id = sqlc.arg(user_id) AND at > sqlc.arg(after)
ORDER BY at, id;

-- name: SweepableAccounts :many
-- SweepableAccounts returns at most most of the IDs of the accounts whose
-- oldest event, by its number, happened at before or earlier, in order:
-- those whose log the retention's sweep can shorten. It reads the events
-- past the retention by their time, which, between two sweeps, are few,
-- and each one's account's oldest by its chain's index. The unary plus
-- keeps SQLite from reading every event by its account to save the sort,
-- which TestSecurityLogQueryPlans pins.
SELECT DISTINCT old.user_id FROM security_events AS old
WHERE old.at <= sqlc.arg(before)
    AND old.seq = (SELECT min(first.seq) FROM security_events AS first WHERE first.user_id = old.user_id)
ORDER BY +old.user_id
LIMIT sqlc.arg(most);

-- name: SweepableSecurityEvents :many
-- SweepableSecurityEvents returns at most most of the oldest events in the
-- security log of user_id, in the order of their numbers, each with every
-- column its MAC covers: those that happened at before or earlier, and
-- that no event after before comes ahead of, so that the sweep removes
-- the start of the chain and never a piece of its middle.
SELECT old.seq, old.prev_mac, old.mac, old.kind, old.method, old.factor, old.detail, old.actor, old.agent_browser,
    old.agent_system, old.at
FROM security_events AS old
WHERE old.user_id = sqlc.arg(user_id) AND old.at <= sqlc.arg(before)
    AND old.seq < coalesce((
        SELECT min(kept.seq) FROM security_events AS kept
        WHERE kept.user_id = sqlc.arg(user_id) AND kept.at > sqlc.arg(before)
    ), 9223372036854775807)
ORDER BY old.seq
LIMIT sqlc.arg(most);

-- name: DeleteSweptSecurityEvents :execrows
-- DeleteSweptSecurityEvents deletes the events in the security log of
-- user_id numbered through, or lower, and returns how many it deleted.
DELETE FROM security_events WHERE user_id = sqlc.arg(user_id) AND seq <= sqlc.arg(through);

-- name: SecurityLogKey :one
-- SecurityLogKey returns the key the security log is chained under,
-- sealed: no row before Pisati has made it.
SELECT sealed FROM security_log_key WHERE id = 1;

-- name: InsertSecurityLogKey :exec
-- InsertSecurityLogKey stores sealed, the new key the security log is
-- chained under, sealed.
INSERT INTO security_log_key (id, sealed) VALUES (1, ?);

-- name: InsertNotice :one
-- InsertNotice raises a notice for user_id, which its sessions show until
-- expires_at, naming the browser and system of what it tells of, when its
-- kind names one, and the flow whose sign-in to the account would
-- withdraw it, NULL for none; it returns the notice's ID.
INSERT INTO notices (public_id, user_id, kind, agent_browser, agent_system, withdrawn_by, created_at, expires_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- name: PassNoticeWithdrawal :exec
-- PassNoticeWithdrawal hands the notices the flow whose ID hashes to
-- old_hash would withdraw to the flow whose ID hashes to new_hash, which
-- replaces it in its browser.
UPDATE notices SET withdrawn_by = sqlc.arg(new_hash) WHERE withdrawn_by = sqlc.arg(old_hash);

-- name: WithdrawNotices :execrows
-- WithdrawNotices deletes the notices of user_id that the flow whose ID
-- hashes to withdrawn_by withdraws, as it signs that account in, and
-- returns how many it deleted.
DELETE FROM notices WHERE withdrawn_by = sqlc.arg(withdrawn_by) AND user_id = sqlc.arg(user_id);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
