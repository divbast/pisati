-- name: PostByPublicID :one
-- PostByPublicID returns the post whose public ID is public_id, with the
-- blog it is in now and the number of its object, for a reaction to find
-- the blog it belongs to; no row for a post that is not there.
SELECT p.id, p.public_id, p.blog_id, p.kind, p.state, p.object_number, p.object_published_at, p.counts_changed_at,
    b.public_id AS blog_public_id
FROM posts AS p JOIN blogs AS b ON b.id = p.blog_id
WHERE p.public_id = ?;

-- name: PostObject :one
-- PostObject returns the object of the post id: its blog, its number, when
-- it went public, and when its counts last changed.
SELECT p.id, p.public_id, p.blog_id, p.state, p.kind, p.object_number, p.object_published_at, p.counts_changed_at,
    b.public_id AS blog_public_id
FROM posts AS p JOIN blogs AS b ON b.id = p.blog_id
WHERE p.id = ?;

-- name: NewPostObject :one
-- NewPostObject starts a new object of the post id, as the post becomes
-- public from not being public, or moves to another blog while it is: its
-- number goes up by one, and its time is object_published_at. It returns
-- the new number, and no row for a post that is gone.
UPDATE posts SET object_number = object_number + 1, object_published_at = ? WHERE id = sqlc.arg(id)
RETURNING object_number;

-- name: SetPostCountsChanged :execrows
-- SetPostCountsChanged records that the counts of the post id changed at
-- counts_changed_at, never moving that back, and returns 1, or 0 when it is
-- gone.
UPDATE posts SET counts_changed_at = max(counts_changed_at, CAST(sqlc.arg(changed_at) AS INTEGER)) WHERE id = sqlc.arg(id);

-- name: FollowerByActor :one
-- FollowerByActor returns the follow of the blog blog_id by the remote
-- account actor_id, and no row when it does not follow.
SELECT id, public_id, blog_id, actor_id, follow_iri, created_at FROM followers WHERE blog_id = ? AND actor_id = ?;

-- name: UpsertFollower :one
-- UpsertFollower stores that the remote account actor_id follows the blog
-- blog_id, by the Follow follow_iri, or replaces the Follow of the follow it
-- has, and returns its ID and its public ID.
INSERT INTO followers (public_id, blog_id, actor_id, follow_iri, created_at) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (blog_id, actor_id) DO UPDATE SET follow_iri = excluded.follow_iri
RETURNING id, public_id;

-- name: CountFollowersOfBlog :one
-- CountFollowersOfBlog returns how many accounts follow the blog blog_id.
SELECT count(*) FROM followers WHERE blog_id = ?;

-- name: FollowersOfBlog :many
-- FollowersOfBlog returns a page of the followers of the blog blog_id, in
-- the order they followed, after the follower after, at most limit of them:
-- each with its handle and its server, and what an Accept names.
SELECT f.id, f.public_id, f.actor_id, f.follow_iri, f.created_at, a.iri, a.handle, a.host
FROM followers AS f JOIN remote_actors AS a ON a.id = f.actor_id
WHERE f.blog_id = sqlc.arg(blog_id) AND f.id > sqlc.arg(after)
ORDER BY f.id LIMIT sqlc.arg(max);

-- name: FollowersOfBlogPage :many
-- FollowersOfBlogPage returns a page of the followers of the blog blog_id,
-- in the order they followed, skipping the first skip of them, at most
-- limit: each with its handle and its server, for the writer's page, which
-- is named by a page number.
SELECT f.public_id, a.handle, a.host
FROM followers AS f JOIN remote_actors AS a ON a.id = f.actor_id
WHERE f.blog_id = sqlc.arg(blog_id)
ORDER BY f.id LIMIT sqlc.arg(max) OFFSET sqlc.arg(skip);

-- name: FollowerOfBlogByPublicID :one
-- FollowerOfBlogByPublicID returns the follower whose public ID is
-- public_id of the blog blog_id, with the account's row, its address and
-- its handle, and what a Reject of its follow names: no row for a follower
-- of another blog, or none.
SELECT f.id, f.actor_id, f.follow_iri, a.iri, a.handle, a.host
FROM followers AS f JOIN remote_actors AS a ON a.id = f.actor_id
WHERE f.public_id = sqlc.arg(public_id) AND f.blog_id = sqlc.arg(blog_id);

-- name: DeleteFollowerOfBlog :one
-- DeleteFollowerOfBlog deletes the follower whose public ID is public_id
-- from the blog blog_id, and returns what a Reject of its follow names: no
-- row for a follower of another blog, or none.
DELETE FROM followers WHERE public_id = sqlc.arg(public_id) AND blog_id = sqlc.arg(blog_id)
RETURNING actor_id, follow_iri;

-- name: DeleteFollowerOfBlogByActor :one
-- DeleteFollowerOfBlogByActor deletes the follow of the blog blog_id by the
-- account actor_id, and returns its follow, or no row when it did not follow.
DELETE FROM followers WHERE blog_id = ? AND actor_id = ? RETURNING follow_iri;

-- name: DeleteFollowersOfDomain :execrows
-- DeleteFollowersOfDomain deletes at most limit follows of the accounts of a
-- domain and its subdomains, and returns how many it deleted: a blocked
-- domain loses its followers. key_from and key_to are as for
-- RemoteActorIDsOfDomain.
DELETE FROM followers WHERE id IN (
    SELECT f.id FROM remote_actors AS a JOIN followers AS f ON f.actor_id = a.id
    WHERE a.host_key >= sqlc.arg(key_from) AND a.host_key < sqlc.arg(key_to) LIMIT sqlc.arg(max)
);

-- name: DeleteFollowersOfHost :execrows
-- DeleteFollowersOfHost deletes at most limit follows of the accounts of the
-- one server host, and returns how many it deleted: a dead server loses its
-- followers.
DELETE FROM followers WHERE id IN (
    SELECT f.id FROM remote_actors AS a JOIN followers AS f ON f.actor_id = a.id WHERE a.host = sqlc.arg(host) LIMIT sqlc.arg(max)
);

-- name: CountFollowersOfHost :one
-- CountFollowersOfHost returns how many follows the accounts of the server
-- host hold, over all blogs.
SELECT count(*) FROM remote_actors AS a JOIN followers AS f ON f.actor_id = a.id WHERE a.host = ?;

-- name: BlockOfBlog :one
-- BlockOfBlog returns the block of the account whose address is actor_iri
-- by the blog blog_id, and no row when it is not blocked.
SELECT id, public_id, blog_id, actor_iri, handle, created_at FROM blog_blocks WHERE blog_id = ? AND actor_iri = ?;

-- name: InsertBlogBlock :execrows
-- InsertBlogBlock blocks the account whose address is actor_iri for the
-- blog blog_id, and returns 1, or 0 when it was blocked already.
INSERT INTO blog_blocks (public_id, blog_id, actor_iri, handle, created_at) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (blog_id, actor_iri) DO NOTHING;

-- name: BlocksOfBlog :many
-- BlocksOfBlog returns the accounts the blog blog_id blocked, in the order
-- they were blocked, after the block after, at most limit of them.
SELECT id, public_id, actor_iri, handle, created_at FROM blog_blocks
WHERE blog_id = sqlc.arg(blog_id) AND id > sqlc.arg(after) ORDER BY id LIMIT sqlc.arg(max);

-- name: BlockOfBlogByPublicID :one
-- BlockOfBlogByPublicID returns the block whose public ID is public_id of
-- the blog blog_id, and no row for a block of another blog, or none.
SELECT id, public_id, actor_iri, handle FROM blog_blocks WHERE public_id = ? AND blog_id = ?;

-- name: CountBlocksOfBlog :one
-- CountBlocksOfBlog returns how many accounts the blog blog_id blocks.
SELECT count(*) FROM blog_blocks WHERE blog_id = ?;

-- name: DeleteBlogBlock :execrows
-- DeleteBlogBlock lifts the block whose public ID is public_id from the blog
-- blog_id, and returns 1, or 0 when the blog has no such block.
DELETE FROM blog_blocks WHERE public_id = ? AND blog_id = ?;

-- name: InsertReaction :execrows
-- InsertReaction stores that the account actor_id liked or boosted, by
-- kind, the object numbered number of the post post_id, by the activity
-- activity_iri, and returns 1, or 0 when it had.
INSERT INTO reactions (post_id, number, kind, actor_id, activity_iri, created_at) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (post_id, number, kind, actor_id) DO NOTHING;

-- name: ReactionByActivity :one
-- ReactionByActivity returns the reaction of the account actor_id that the
-- activity activity_iri made, which an Undo names, and no row when there is
-- none.
SELECT post_id, number, kind, actor_id, activity_iri, created_at FROM reactions WHERE activity_iri = ? AND actor_id = ?;

-- name: DeleteReactionByActivity :one
-- DeleteReactionByActivity deletes the reaction of the account actor_id that
-- the activity activity_iri made, and returns which it was, or no row when
-- there is none.
DELETE FROM reactions WHERE activity_iri = ? AND actor_id = ? RETURNING post_id, number, kind;

-- name: ReactionCounts :many
-- ReactionCounts returns how many accounts liked and how many boosted the
-- object numbered number of the post post_id: a row for each kind that has
-- any.
SELECT kind, count(*) AS total FROM reactions WHERE post_id = ? AND number = ? GROUP BY kind;

-- name: ReactionsFull :one
-- ReactionsFull reports whether the object numbered number of the post
-- post_id holds at least max reactions of one kind, 1 or 0, reading no more
-- than that many, so that a full object is told without counting it.
SELECT CAST(EXISTS (
    SELECT 1 FROM reactions
    WHERE post_id = sqlc.arg(post_id) AND number = sqlc.arg(number) AND kind = sqlc.arg(kind)
    LIMIT 1 OFFSET CAST(sqlc.arg(max) AS INTEGER) - 1
) AS INTEGER) AS reached;

-- name: DeleteReactionsOfActorInBlog :execrows
-- DeleteReactionsOfActorInBlog deletes the likes and boosts of the account
-- whose address is actor_iri on the posts of the blog blog_id, as a block of
-- it does, and returns how many it deleted.
DELETE FROM reactions
WHERE actor_id = (SELECT a.id FROM remote_actors AS a WHERE a.iri = sqlc.arg(actor_iri))
    AND post_id IN (SELECT p.id FROM posts AS p WHERE p.blog_id = sqlc.arg(blog_id));

-- name: SetCountsChangedOfActorReactionsInBlog :execrows
-- SetCountsChangedOfActorReactionsInBlog records that the counts of every
-- post of the blog blog_id that the account whose address is actor_iri liked
-- or boosted changed at changed_at, never moving that back, as a block of
-- it removes them, and returns how many posts it changed.
UPDATE posts SET counts_changed_at = max(counts_changed_at, CAST(sqlc.arg(changed_at) AS INTEGER))
WHERE blog_id = sqlc.arg(blog_id) AND id IN (
    SELECT r.post_id FROM remote_actors AS a JOIN reactions AS r ON r.actor_id = a.id WHERE a.iri = sqlc.arg(actor_iri)
);

-- name: DeleteReactionsOfDomain :execrows
-- DeleteReactionsOfDomain deletes at most limit likes and boosts of the
-- accounts of a domain and its subdomains, and returns how many it deleted.
-- key_from and key_to are as for RemoteActorIDsOfDomain.
DELETE FROM reactions WHERE (post_id, number, kind, actor_id) IN (
    SELECT r.post_id, r.number, r.kind, r.actor_id FROM remote_actors AS a JOIN reactions AS r ON r.actor_id = a.id
    WHERE a.host_key >= sqlc.arg(key_from) AND a.host_key < sqlc.arg(key_to) LIMIT sqlc.arg(max)
);

-- name: PostMentions :many
-- PostMentions returns the mentions found in the post post_id, by the text
-- the writer wrote.
SELECT written, actor_id, blog_id, link, resolved_at FROM post_mentions WHERE post_id = ? ORDER BY written;

-- name: UpsertPostMention :exec
-- UpsertPostMention stores the mention written of the post post_id: the
-- remote account actor_id or the blog blog_id, one of them NULL, and the
-- address its link points to.
INSERT INTO post_mentions (post_id, written, actor_id, blog_id, link, resolved_at) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (post_id, written) DO UPDATE SET actor_id = excluded.actor_id, blog_id = excluded.blog_id,
    link = excluded.link, resolved_at = excluded.resolved_at;

-- name: DeletePostMentions :execrows
-- DeletePostMentions deletes the mentions of the post post_id, and returns
-- how many it deleted.
DELETE FROM post_mentions WHERE post_id = ?;

-- name: DeleteFollowerByFollow :execrows
-- DeleteFollowerByFollow deletes the follow follow_iri of the account
-- actor_id, whichever blog it follows, as an Undo that names the follow by
-- its ID alone does, and returns 1, or 0 when the account has no such
-- follow: no account removes another's follow.
DELETE FROM followers WHERE actor_id = ? AND follow_iri = ?;

-- name: DeleteReactionOfObject :execrows
-- DeleteReactionOfObject deletes the like or boost, by kind, of the account
-- actor_id of the object numbered number of the post post_id, as an Undo
-- whose undone activity has no ID does, and returns 1, or 0 when it had
-- none.
DELETE FROM reactions WHERE post_id = ? AND number = ? AND kind = ? AND actor_id = ?;

-- name: SetCountsChangedOfActorReactions :execrows
-- SetCountsChangedOfActorReactions records that the counts of every post
-- the account whose address is actor_iri liked or boosted changed at
-- changed_at, never moving that back, as its deletion removes them, and
-- returns how many posts it changed.
UPDATE posts SET counts_changed_at = max(counts_changed_at, CAST(sqlc.arg(changed_at) AS INTEGER))
WHERE id IN (
    SELECT r.post_id FROM remote_actors AS a JOIN reactions AS r ON r.actor_id = a.id WHERE a.iri = sqlc.arg(actor_iri)
);

-- name: PostFederationState :one
-- PostFederationState returns what federation knows of the post id at one
-- moment: its kind, its state, its slug and the number of its object; its
-- blog, with what decides whether the blog is on the fediverse, the blog's
-- visibility and the state of the account that writes it; and the ID of
-- its public revision, 0 for none. No row for a post that is gone.
SELECT p.id, p.public_id, p.kind, p.state, p.slug, p.object_number, b.id AS blog_id, b.public_id AS blog_public_id,
    b.visibility, u.state AS writer_state,
    CAST(coalesce((SELECT r.id FROM revisions AS r WHERE r.post_id = p.id AND r.role = 'public'), 0) AS INTEGER)
        AS public_revision
FROM posts AS p JOIN blogs AS b ON b.id = p.blog_id JOIN users AS u ON u.id = b.user_id
WHERE p.id = ?;

-- name: DeleteReactionsOfPostUpTo :execrows
-- DeleteReactionsOfPostUpTo deletes the likes and boosts of the objects of
-- the post post_id numbered number or less, as the post stops being one of
-- them, and returns how many it deleted.
DELETE FROM reactions WHERE post_id = ? AND number <= ?;

-- name: RemoteActorIDsOfBlog :many
-- RemoteActorIDsOfBlog returns the accounts of other servers that the blog
-- blog_id names: those that follow it, that liked or boosted one of its
-- posts, or that one of its posts mentions, each once.
SELECT f.actor_id AS id FROM followers AS f WHERE f.blog_id = sqlc.arg(blog_id)
UNION
SELECT r.actor_id FROM posts AS p JOIN reactions AS r ON r.post_id = p.id WHERE p.blog_id = sqlc.arg(blog_id)
UNION
SELECT m.actor_id FROM posts AS p JOIN post_mentions AS m ON m.post_id = p.id
WHERE p.blog_id = sqlc.arg(blog_id) AND m.actor_id IS NOT NULL;

-- name: RemoteActorIDsOfUser :many
-- RemoteActorIDsOfUser returns the accounts of other servers that the blogs
-- of the account user_id name, as RemoteActorIDsOfBlog does of one blog.
SELECT f.actor_id AS id FROM blogs AS b JOIN followers AS f ON f.blog_id = b.id WHERE b.user_id = sqlc.arg(user_id)
UNION
SELECT r.actor_id FROM blogs AS b JOIN posts AS p ON p.blog_id = b.id JOIN reactions AS r ON r.post_id = p.id
WHERE b.user_id = sqlc.arg(user_id)
UNION
SELECT m.actor_id FROM blogs AS b JOIN posts AS p ON p.blog_id = b.id JOIN post_mentions AS m ON m.post_id = p.id
WHERE b.user_id = sqlc.arg(user_id) AND m.actor_id IS NOT NULL;

-- name: DeleteUnreferencedRemoteActors :execrows
-- DeleteUnreferencedRemoteActors deletes those of the accounts ids that no
-- follow, like, boost or mention names, however recently they were used,
-- and returns how many it deleted: what a deletion of a blog or an
-- account leaves of the accounts only it named.
DELETE FROM remote_actors WHERE remote_actors.id IN (sqlc.slice(ids))
    AND NOT EXISTS (SELECT 1 FROM followers AS f WHERE f.actor_id = remote_actors.id)
    AND NOT EXISTS (SELECT 1 FROM reactions AS r WHERE r.actor_id = remote_actors.id)
    AND NOT EXISTS (SELECT 1 FROM post_mentions AS m WHERE m.actor_id = remote_actors.id);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
