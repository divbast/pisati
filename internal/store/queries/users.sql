-- name: UsernameUnavailable :one
-- UsernameUnavailable reports whether name is an account's username, or a
-- deleted account's, whose tombstone keeps it.
SELECT CAST(
    EXISTS (SELECT 1 FROM users AS u WHERE u.username = sqlc.arg(name))
    OR EXISTS (SELECT 1 FROM username_tombstones AS t WHERE t.username = sqlc.arg(name))
    AS INTEGER) AS unavailable;

-- name: OwnerID :one
-- OwnerID returns the ID of the site's owner, or no row when there is
-- none.
SELECT id FROM users WHERE role = 'owner';

-- name: InsertUser :one
-- InsertUser stores a new account, with no sign-in method, and returns
-- its ID: with the invite that made it, and its application's note, each
-- NULL for none.
INSERT INTO users (public_id, username, role, state, origin, invite_id, application_note, webauthn_handle, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- name: AccountByUsername :one
-- AccountByUsername returns the account named username, with the sign-in
-- methods it holds counted: of its links to OIDC providers, only those at
-- issuer, the issuer of the provider the site offers, NULL for none, so
-- that a link to a provider the site no longer offers is no way in. Its
-- columns are AccountByID's and ListAccounts', so that one function reads
-- all three.
SELECT
    u.id, u.public_id, u.username, u.role, u.state, u.created_at,
    (SELECT count(*) FROM passkeys AS p WHERE p.user_id = u.id) AS passkeys,
    (SELECT count(*) FROM oidc_identities AS o WHERE o.user_id = u.id AND o.issuer = sqlc.narg(issuer)) AS providers,
    u.password_hash IS NOT NULL AS has_password,
    u.totp_secret IS NOT NULL AS has_totp
FROM users AS u
WHERE u.username = sqlc.arg(username);

-- name: AccountForSignIn :one
-- AccountForSignIn returns the account named username as AccountByUsername
-- does, and its password hash, in its PHC form: NULL when it has none. A
-- sign-in reads both in this one statement, for every name it is given,
-- so that a name no account has costs the read that an account's does.
SELECT
    u.id, u.public_id, u.username, u.role, u.state, u.created_at,
    (SELECT count(*) FROM passkeys AS p WHERE p.user_id = u.id) AS passkeys,
    (SELECT count(*) FROM oidc_identities AS o WHERE o.user_id = u.id AND o.issuer = sqlc.narg(issuer)) AS providers,
    u.password_hash IS NOT NULL AS has_password,
    u.totp_secret IS NOT NULL AS has_totp,
    u.password_hash
FROM users AS u
WHERE u.username = sqlc.arg(username);

-- name: AccountByID :one
-- AccountByID returns the account id, as AccountByUsername does.
SELECT
    u.id, u.public_id, u.username, u.role, u.state, u.created_at,
    (SELECT count(*) FROM passkeys AS p WHERE p.user_id = u.id) AS passkeys,
    (SELECT count(*) FROM oidc_identities AS o WHERE o.user_id = u.id AND o.issuer = sqlc.narg(issuer)) AS providers,
    u.password_hash IS NOT NULL AS has_password,
    u.totp_secret IS NOT NULL AS has_totp
FROM users AS u
WHERE u.id = sqlc.arg(id);

-- name: ListAccounts :many
-- ListAccounts returns at most batch of the accounts whose usernames come
-- after after, as AccountByUsername does, in the order of their
-- usernames: one page of the list, which the next page continues from its
-- last username.
SELECT
    u.id, u.public_id, u.username, u.role, u.state, u.created_at,
    (SELECT count(*) FROM passkeys AS p WHERE p.user_id = u.id) AS passkeys,
    (SELECT count(*) FROM oidc_identities AS o WHERE o.user_id = u.id AND o.issuer = sqlc.narg(issuer)) AS providers,
    u.password_hash IS NOT NULL AS has_password,
    u.totp_secret IS NOT NULL AS has_totp
FROM users AS u
WHERE u.username > sqlc.arg(after)
ORDER BY u.username
LIMIT sqlc.arg(batch);

-- name: UserExists :one
-- UserExists reports whether there is an account id.
SELECT CAST(EXISTS (SELECT 1 FROM users WHERE id = ?) AS INTEGER) AS found;

-- name: UserStanding :one
-- UserStanding returns the role and the state of the account id.
SELECT role, state FROM users WHERE id = ?;

-- name: UserEnrolled :one
-- UserEnrolled reports whether the account id has set up how it signs in.
SELECT enrolled_at IS NOT NULL AS enrolled FROM users WHERE id = ?;

-- name: OwnerEnrolled :one
-- OwnerEnrolled reports whether the site's owner has set up how it signs
-- in, or gives no row when the site has no owner.
SELECT enrolled_at IS NOT NULL AS enrolled FROM users WHERE role = 'owner';

-- name: SetUserRole :execrows
-- SetUserRole gives the account id the role role, and returns how many
-- rows it changed: 1, or 0 when there is no such account.
UPDATE users SET role = ? WHERE id = ?;

-- name: SetUserState :execrows
-- SetUserState puts the account id in the state state, and returns how
-- many rows it changed: 1, or 0 when there is no such account.
UPDATE users SET state = ? WHERE id = ?;

-- name: MarkFirstSignIn :execrows
-- MarkFirstSignIn records now as when the account id first finished a
-- sign-in, unless it has before, and returns how many rows it changed: 1
-- for its first sign-in ever, 0 for any other.
UPDATE users SET first_signed_in_at = CAST(sqlc.arg(now) AS INTEGER) WHERE id = sqlc.arg(id) AND first_signed_in_at IS NULL;

-- name: MarkEnrolled :execrows
-- MarkEnrolled records now as when the account id set up how it signs
-- in, unless it has before, and returns how many rows it changed: 1 for
-- its first enrolment, 0 for any other.
UPDATE users SET enrolled_at = CAST(sqlc.arg(now) AS INTEGER) WHERE id = sqlc.arg(id) AND enrolled_at IS NULL;

-- name: UnenrolledAccounts :many
-- UnenrolledAccounts returns at most batch of the accounts that have not
-- set up how they sign in, made at made_before or earlier, but those the
-- operator made with the CLI, and an owner but the one the setup page
-- made, the oldest first, each with its public ID and the invite that made
-- it, if any.
SELECT id, public_id, invite_id FROM users
WHERE enrolled_at IS NULL
    AND origin IN ('signup', 'invite', 'provider', 'setup')
    AND (role <> 'owner' OR origin = 'setup')
    AND created_at <= sqlc.arg(made_before)
ORDER BY created_at, id
LIMIT sqlc.arg(batch);

-- name: GiveBackInviteUse :exec
-- GiveBackInviteUse counts one use fewer of the invite id, as when the
-- account it made is deleted before it was ever set up.
UPDATE invites SET uses = uses - 1 WHERE id = ? AND uses > 0;

-- name: DeleteUser :execrows
-- DeleteUser deletes the account id, and with it every row of it but its
-- username's tombstone, and returns how many rows it deleted: 1, or 0 when
-- there is no such account.
DELETE FROM users WHERE id = ?;

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
