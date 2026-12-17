-- name: FederationSettings :one
-- FederationSettings returns the site's federation switches, from their
-- one row: whether it federates, the mode it takes servers in, whether its
-- NodeInfo shows its counts of use, and the mode its addresses were last
-- made in, empty before the first start with federation on.
SELECT federation, federation_mode, nodeinfo_usage, federated_mode FROM site_settings WHERE id = 1;

-- name: SetFederationSettings :execrows
-- SetFederationSettings replaces the site's federation switches, and
-- returns how many rows it changed: 1, as the migration makes the one row.
UPDATE site_settings SET federation = ?, federation_mode = ?, nodeinfo_usage = ? WHERE id = 1;

-- name: SetFederatedMode :execrows
-- SetFederatedMode records the mode the site's addresses were made in, and
-- returns how many rows it changed: 1, as the migration makes the one row.
UPDATE site_settings SET federated_mode = ? WHERE id = 1;

-- name: FederationDomainsOfList :many
-- FederationDomainsOfList returns the domains of one list, after the
-- domain after, in order, at most limit of them.
SELECT domain, added_at FROM federation_domains WHERE list = sqlc.arg(list) AND domain > sqlc.arg(after)
ORDER BY domain LIMIT sqlc.arg(max);

-- name: FederationDomainListed :one
-- FederationDomainListed reports whether domain is on the list, 1 or 0.
SELECT CAST(EXISTS (SELECT 1 FROM federation_domains WHERE domain = sqlc.arg(domain) AND list = sqlc.arg(list))
    AS INTEGER) AS listed;

-- name: CountFederationDomainsOfList :one
-- CountFederationDomainsOfList returns how many domains the list holds.
SELECT count(*) FROM federation_domains WHERE list = ?;

-- name: InsertFederationDomain :execrows
-- InsertFederationDomain puts domain on the list, and returns 1, or 0 when
-- it was on it already.
INSERT INTO federation_domains (domain, list, added_at) VALUES (?, ?, ?) ON CONFLICT (domain, list) DO NOTHING;

-- name: DeleteFederationDomain :execrows
-- DeleteFederationDomain takes domain off the list, and returns 1, or 0
-- when it was not on it.
DELETE FROM federation_domains WHERE domain = ? AND list = ?;

-- name: LocalActorByPublicID :one
-- LocalActorByPublicID returns the local actor whose public ID is
-- public_id: a blog's, or 'site' for the site's own. A departed actor is
-- returned too, with its departed_at.
SELECT id, public_id, blog_id, public_key, private_key, made_at, rotated_at, departed_at
FROM local_actors WHERE public_id = ?;

-- name: LocalActorByID :one
-- LocalActorByID returns the local actor id, for a job that names it by its
-- ID; a departed actor too.
SELECT id, public_id, blog_id, public_key, private_key, made_at, rotated_at, departed_at
FROM local_actors WHERE id = ?;

-- name: LocalActorOfBlog :one
-- LocalActorOfBlog returns the local actor of the blog blog_id, and no row
-- when the blog has none yet.
SELECT id, public_id, blog_id, public_key, private_key, made_at, rotated_at, departed_at
FROM local_actors WHERE blog_id = ?;

-- name: LocalActorsOfUser :many
-- LocalActorsOfUser returns the local actors of the blogs of the account
-- user_id: what a deletion of the account departs. has_key is 1 for one
-- that holds a key pair.
SELECT a.id, a.public_id, a.blog_id, CAST(a.public_key IS NOT NULL AS INTEGER) AS has_key
FROM blogs AS b JOIN local_actors AS a ON a.blog_id = b.id
WHERE b.user_id = ?
ORDER BY a.id;

-- name: InsertLocalActor :execrows
-- InsertLocalActor makes the local actor public_id of the blog blog_id (NULL
-- for the site's own), with no key yet, and returns 1, or 0 when the actor
-- or the blog has a row already: two requests at once make one.
INSERT INTO local_actors (public_id, blog_id, made_at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING;

-- name: SetLocalActorKey :execrows
-- SetLocalActorKey gives the actor id its key pair, when it has none and
-- has not departed, and returns 1, or 0 when another request was first.
UPDATE local_actors SET public_key = ?, private_key = ?
WHERE id = sqlc.arg(id) AND public_key IS NULL AND departed_at IS NULL;

-- name: RotateLocalActorKey :execrows
-- RotateLocalActorKey replaces the key pair of the actor id, which has one
-- and has not departed, and returns 1, or 0 when it has none.
UPDATE local_actors SET public_key = ?, private_key = ?, rotated_at = ?
WHERE id = sqlc.arg(id) AND public_key IS NOT NULL AND departed_at IS NULL;

-- name: DepartLocalActor :execrows
-- DepartLocalActor marks the actor id as gone at departed_at, keeping its
-- key until its last activity is sent, and returns 1, or 0 when it had
-- departed already.
UPDATE local_actors SET departed_at = ? WHERE id = sqlc.arg(id) AND departed_at IS NULL;

-- name: DepartLocalActorUnsigned :execrows
-- DepartLocalActorUnsigned marks the actor id as gone at departed_at and
-- erases its key at once, as it has nothing left to sign, and returns 1,
-- or 0 when it had departed already.
UPDATE local_actors SET departed_at = ?, public_key = NULL, private_key = NULL
WHERE id = sqlc.arg(id) AND departed_at IS NULL;

-- name: EraseDepartedActorKey :execrows
-- EraseDepartedActorKey erases the key of the departed actor id when no
-- activity of it is left to send, and returns 1, or 0 when one is left or
-- the actor has not departed. What stays is its public ID and when it left.
UPDATE local_actors SET public_key = NULL, private_key = NULL
WHERE local_actors.id = sqlc.arg(id) AND departed_at IS NOT NULL AND (public_key IS NOT NULL OR private_key IS NOT NULL)
    AND NOT EXISTS (SELECT 1 FROM outbox WHERE outbox.actor_id = sqlc.arg(id));

-- name: EraseDepartedKeys :execrows
-- EraseDepartedKeys erases the keys of at most limit departed actors that
-- have no activity left to send, and returns how many it erased: the sweep
-- of those whose last activity went without a delivery that erased it.
UPDATE local_actors SET public_key = NULL, private_key = NULL
WHERE id IN (
    SELECT a.id FROM local_actors AS a
    WHERE a.departed_at IS NOT NULL AND a.public_key IS NOT NULL
        AND NOT EXISTS (SELECT 1 FROM outbox AS o WHERE o.actor_id = a.id)
    LIMIT sqlc.arg(max)
);

-- name: DeleteLocalActor :execrows
-- DeleteLocalActor deletes the actor id, with what it was to send, and
-- returns 1, or 0 when it had a key or departed: such a row stays, as its
-- address must still answer. A blog that never signed leaves nothing.
DELETE FROM local_actors
WHERE id = ? AND public_key IS NULL AND departed_at IS NULL;

-- name: RemoteActorByIRI :one
-- RemoteActorByIRI returns the remote account whose address is iri.
SELECT id, iri, host, handle, inbox, shared_inbox, key_id, public_key, fetched_at, refetch, used_at
FROM remote_actors WHERE iri = ?;

-- name: RemoteActorByKeyID :one
-- RemoteActorByKeyID returns the remote account whose key's address is
-- key_id.
SELECT id, iri, host, handle, inbox, shared_inbox, key_id, public_key, fetched_at, refetch, used_at
FROM remote_actors WHERE key_id = ?;

-- name: RemoteActorByID :one
-- RemoteActorByID returns the remote account id, for a job that names it by
-- its ID.
SELECT id, iri, host, handle, inbox, shared_inbox, key_id, public_key, fetched_at, refetch, used_at
FROM remote_actors WHERE id = ?;

-- name: UpsertRemoteActor :one
-- UpsertRemoteActor stores a remote account as it was fetched, or replaces
-- what is known of the one with its address, and returns its ID. A fetch
-- clears the account's refetch mark.
INSERT INTO remote_actors (iri, host, host_key, handle, inbox, shared_inbox, key_id, public_key, fetched_at, refetch, used_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, sqlc.arg(fetched_at), 0, sqlc.arg(fetched_at))
ON CONFLICT (iri) DO UPDATE SET host = excluded.host, host_key = excluded.host_key, handle = excluded.handle, inbox = excluded.inbox,
    shared_inbox = excluded.shared_inbox, key_id = excluded.key_id, public_key = excluded.public_key,
    fetched_at = excluded.fetched_at, refetch = 0, used_at = max(remote_actors.used_at, excluded.used_at)
RETURNING id;

-- name: MarkRemoteActorRefetch :execrows
-- MarkRemoteActorRefetch marks the account whose address is iri to be
-- fetched again when next needed, and returns 1, or 0 when Pisati holds
-- nothing of it.
UPDATE remote_actors SET refetch = 1 WHERE iri = ?;

-- name: TouchRemoteActor :execrows
-- TouchRemoteActor records that a row named the account id at used_at,
-- never moving that back, and returns 1, or 0 when it is gone.
UPDATE remote_actors SET used_at = max(used_at, CAST(sqlc.arg(used_at) AS INTEGER)) WHERE id = sqlc.arg(id);

-- name: DeleteRemoteActorByIRI :execrows
-- DeleteRemoteActorByIRI deletes the account whose address is iri, with its
-- follows, likes and boosts, and returns 1, or 0 when Pisati holds nothing
-- of it.
DELETE FROM remote_actors WHERE iri = ?;

-- name: RemoteActorIDsOfDomain :many
-- RemoteActorIDsOfDomain returns a page of the accounts of a domain and its
-- subdomains, in the order of their host keys and then their IDs, after the
-- account whose key is after_key and ID after_id (an empty key and 0 for the
-- first page), at most limit of them, each with its host key. key_from is
-- the domain's host key, as Domain.Key makes it, and key_to the same with
-- its last dot changed to a slash, so that the range holds the domain and
-- every subdomain, and no other domain that ends in the same letters. The
-- order is the index's, so no page sorts the domain.
SELECT id, host_key FROM remote_actors
WHERE host_key >= sqlc.arg(key_from) AND host_key < sqlc.arg(key_to)
    AND (host_key, id) > (CAST(sqlc.arg(after_key) AS TEXT), CAST(sqlc.arg(after_id) AS INTEGER))
ORDER BY host_key, id LIMIT sqlc.arg(max);

-- name: DeleteUnusedRemoteActors :execrows
-- DeleteUnusedRemoteActors deletes at most limit accounts no row names, a
-- follow, a reaction or a mention, that were last used before used_before,
-- the longest unused first, and returns how many it deleted.
DELETE FROM remote_actors WHERE id IN (
    SELECT a.id FROM remote_actors AS a
    WHERE a.used_at < sqlc.arg(used_before)
        AND NOT EXISTS (SELECT 1 FROM followers AS f WHERE f.actor_id = a.id)
        AND NOT EXISTS (SELECT 1 FROM reactions AS r WHERE r.actor_id = a.id)
        AND NOT EXISTS (SELECT 1 FROM post_mentions AS m WHERE m.actor_id = a.id)
    ORDER BY a.used_at LIMIT sqlc.arg(max)
);

-- name: DeleteRemoteActorsOnlyPostNames :execrows
-- DeleteRemoteActorsOnlyPostNames deletes at most limit accounts that the
-- post post_id names, by a reaction or a mention, and that no other row
-- names: no follow, and no reaction to or mention in another post, as
-- DeleteUnusedRemoteActors judges them, before the post is deleted. It
-- returns how many it deleted.
DELETE FROM remote_actors WHERE id IN (
    SELECT a.id FROM remote_actors AS a
    WHERE a.id IN (
            SELECT r.actor_id FROM reactions AS r WHERE r.post_id = sqlc.arg(post_id)
            UNION
            SELECT m.actor_id FROM post_mentions AS m WHERE m.post_id = sqlc.arg(post_id) AND m.actor_id IS NOT NULL
        )
        AND NOT EXISTS (SELECT 1 FROM followers AS f WHERE f.actor_id = a.id)
        AND NOT EXISTS (SELECT 1 FROM reactions AS r WHERE r.actor_id = a.id AND r.post_id <> sqlc.arg(post_id))
        AND NOT EXISTS (SELECT 1 FROM post_mentions AS m WHERE m.actor_id = a.id AND m.post_id <> sqlc.arg(post_id))
    LIMIT sqlc.arg(max)
);

-- name: RemoteHost :one
-- RemoteHost returns what is known of the server host: since when its
-- deliveries have been failing, on how many days they failed and the last
-- of those days, and when one last arrived, no row when nothing is.
SELECT host, failing_since, failing_days, last_failed_day, delivered_at FROM remote_hosts WHERE host = ?;

-- name: RecordDelivered :exec
-- RecordDelivered records that a delivery to the server host arrived at
-- delivered_at, and that it is no longer failing: its failing days start
-- again from none.
INSERT INTO remote_hosts (host, delivered_at) VALUES (?, ?)
ON CONFLICT (host) DO UPDATE SET
    failing_since = NULL, failing_days = NULL, last_failed_day = NULL, delivered_at = excluded.delivered_at;

-- name: RecordFailed :exec
-- RecordFailed records that a delivery to the server host failed at
-- failed_at, on the UTC day failed_day: failing_since keeps the time of
-- the first failure since a delivery last arrived, and failing_days goes
-- up by one only for a day later than the last it counted, so that many
-- failures on one day count once.
INSERT INTO remote_hosts (host, failing_since, failing_days, last_failed_day)
VALUES (sqlc.arg(host), sqlc.arg(failed_at), 1, sqlc.arg(failed_day))
ON CONFLICT (host) DO UPDATE SET
    failing_since = coalesce(remote_hosts.failing_since, excluded.failing_since),
    failing_days = CASE
        WHEN remote_hosts.failing_days IS NULL THEN 1
        WHEN excluded.last_failed_day > remote_hosts.last_failed_day THEN remote_hosts.failing_days + 1
        ELSE remote_hosts.failing_days
    END,
    last_failed_day = max(coalesce(remote_hosts.last_failed_day, excluded.last_failed_day), excluded.last_failed_day);

-- name: DeadHosts :many
-- DeadHosts returns the servers whose deliveries failed on days or more
-- different days since one last arrived, at most max of them. A caller
-- that dealt with a server deletes its row, so that the next call returns
-- the next.
SELECT host FROM remote_hosts WHERE failing_days >= sqlc.arg(days)
ORDER BY failing_days, host LIMIT sqlc.arg(max);

-- name: DeleteRemoteHost :execrows
-- DeleteRemoteHost forgets the server host, as when its followers are
-- removed, and returns 1, or 0 when nothing was known of it.
DELETE FROM remote_hosts WHERE host = ?;

-- name: FailingHosts :many
-- FailingHosts returns the servers whose deliveries are failing, the
-- longest first, at most limit of them: the operator's list.
SELECT host, failing_since FROM remote_hosts WHERE failing_since IS NOT NULL ORDER BY failing_since, host LIMIT ?;

-- name: FederationBlogByID :one
-- FederationBlogByID returns what decides whether the blog id is on the
-- fediverse: its public ID, its name, its visibility, the state of the
-- account that writes it, and its standing.
SELECT b.id, b.public_id, b.name, b.visibility, u.state, b.standing
FROM blogs AS b JOIN users AS u ON u.id = b.user_id WHERE b.id = ?;

-- name: FederationBlogByName :one
-- FederationBlogByName returns the same of the blog named name, for the
-- operator's commands, which name a blog as its readers do.
SELECT b.id, b.public_id, b.name, b.visibility, u.state, b.standing
FROM blogs AS b JOIN users AS u ON u.id = b.user_id WHERE b.name = ?;

-- name: CountFederatingBlogs :one
-- CountFederatingBlogs returns how many blogs are public and written by an
-- active account, and not suspended: those that are on the fediverse while
-- federation is on.
SELECT count(*) FROM blogs AS b JOIN users AS u ON u.id = b.user_id
WHERE b.visibility = 'public' AND u.state = 'active' AND b.standing <> 'suspended';

-- name: CountFollowers :one
-- CountFollowers returns how many follows every blog holds together.
SELECT count(*) FROM followers;

-- name: CountFollowerServers :one
-- CountFollowerServers returns on how many servers the accounts that follow
-- a blog are, over all blogs.
SELECT count(DISTINCT a.host) FROM followers AS f JOIN remote_actors AS a ON a.id = f.actor_id;

-- name: CountFailingHosts :one
-- CountFailingHosts returns how many servers have deliveries failing.
SELECT count(*) FROM remote_hosts WHERE failing_since IS NOT NULL;

-- name: FederationBlogByPublicID :one
-- FederationBlogByPublicID returns what FederationBlogByID does, of the
-- blog whose public ID is public_id: what an address that names a blog by
-- its public ID needs to decide whether the blog is on the fediverse.
SELECT b.id, b.public_id, b.name, b.visibility, u.state, b.standing
FROM blogs AS b JOIN users AS u ON u.id = b.user_id WHERE b.public_id = ?;

-- name: CountPublicPostsOfBlog :one
-- CountPublicPostsOfBlog returns how many published posts, not pages, the
-- blog blog_id holds: the count its outbox gives.
SELECT count(*) FROM posts WHERE blog_id = ? AND kind = 'post' AND state = 'published';

-- name: CountActiveAccounts :one
-- CountActiveAccounts returns how many accounts are active: the total
-- NodeInfo shows with its usage on.
SELECT count(*) FROM users WHERE state = 'active';

-- name: CountPostingAccountsSince :one
-- CountPostingAccountsSince returns how many active accounts wrote a post
-- that went public at or after since, in a public blog not suspended: the
-- accounts NodeInfo shows as active in a month or half a year.
SELECT count(DISTINCT b.user_id)
FROM posts AS p
JOIN blogs AS b ON b.id = p.blog_id
JOIN users AS u ON u.id = b.user_id
WHERE p.state = 'published' AND p.kind = 'post' AND p.first_public_at >= sqlc.arg(since)
    AND b.visibility = 'public' AND b.standing <> 'suspended' AND u.state = 'active';

-- name: CountPublicPosts :one
-- CountPublicPosts returns how many published posts, not pages, public
-- blogs of active accounts that are not suspended hold together: the
-- count NodeInfo shows with its usage on.
SELECT count(*)
FROM posts AS p
JOIN blogs AS b ON b.id = p.blog_id
JOIN users AS u ON u.id = b.user_id
WHERE p.state = 'published' AND p.kind = 'post' AND b.visibility = 'public' AND b.standing <> 'suspended'
    AND u.state = 'active';

-- name: PostMentionTargets :many
-- PostMentionTargets returns the mentions found in the post post_id, by
-- the text the writer wrote, each with the actor address of the remote
-- account it names, or the public ID of the blog of this site it names;
-- one of the two is NULL, and both are when neither is there any more. A
-- blog also gives its visibility, its writer's state and its standing,
-- which decide whether it is on the fediverse. A remote account also gives
-- its host, and whether the blog of the post blocked it.
SELECT m.written, a.iri AS actor_iri, a.host AS actor_host,
    CAST(EXISTS (
        SELECT 1 FROM posts AS p JOIN blog_blocks AS k ON k.blog_id = p.blog_id
        WHERE p.id = m.post_id AND k.actor_iri = a.iri
    ) AS INTEGER) AS actor_blocked,
    b.public_id AS blog_public_id, b.visibility AS blog_visibility, u.state AS blog_state,
    b.standing AS blog_standing
FROM post_mentions AS m
LEFT JOIN remote_actors AS a ON a.id = m.actor_id
LEFT JOIN blogs AS b ON b.id = m.blog_id
LEFT JOIN users AS u ON u.id = b.user_id
WHERE m.post_id = ?
ORDER BY m.written;

-- name: AnnouncedBlogs :many
-- AnnouncedBlogs returns, after the blog after, in order, at most limit of
-- the blogs that are public, not suspended, written by an active account,
-- and followed by at least one account: those whose actors a change of the
-- site's mode tells their followers of.
SELECT b.id FROM blogs AS b JOIN users AS u ON u.id = b.user_id
WHERE b.id > sqlc.arg(after) AND b.visibility = 'public' AND b.standing <> 'suspended' AND u.state = 'active'
    AND EXISTS (SELECT 1 FROM followers AS f WHERE f.blog_id = b.id)
ORDER BY b.id LIMIT sqlc.arg(max);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
