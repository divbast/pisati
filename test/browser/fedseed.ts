// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// What other servers write, which no page of the suite can make, as no
// fake server runs here, written into the database of the test's Pisati
// beside it, as users.ts finishes the accounts: the accounts of other
// servers, who follows the blog, who it blocks, and who liked and boosted
// its posts. Every server is under .example, which no one owns.

import { randomBytes } from "node:crypto";
import { DatabaseSync, type StatementSync } from "node:sqlite";

import type { Pisati } from "./pisati.ts";
import { publicID } from "./users.ts";

/** The servers the seeded accounts are on. */
const servers = ["mastodon.example", "pixel.example", "social.example", "fedi.example"] as const;

/** A post's likes and boosts, as the seed writes them. */
export interface Counts {
  readonly likes: number;
  readonly boosts: number;
}

/** The most accounts that react to one post: the seed makes this many. */
const reactors = 12;

/** The values a statement is given. */
type Values = readonly (string | number | null)[];

/** What a seed writes with: statements, each prepared once, run or read. */
interface Sql {
  /** Runs sql with values. */
  readonly run: (sql: string, values: Values) => void;
  /** Runs sql with values, and returns the one row it gives, if it gives one. */
  readonly one: (sql: string, values: Values) => Readonly<Record<string, unknown>> | undefined;
}

/** A new public ID, spelt as Pisati spells one. */
function fresh(): string {
  return publicID([...randomBytes(16)]);
}

/** The labels of host in reverse order, each followed by a dot, as remote_actors.host_key spells them. */
function hostKey(host: string): string {
  return `${host.split(".").toReversed().join(".")}.`;
}

/** The seeded account number n, on server number n modulo the servers, as its name and server. */
function account(prefix: string, n: number): Readonly<{ name: string; host: string }> {
  return { name: `${prefix}${n}`, host: servers[n % servers.length] ?? "mastodon.example" };
}

/**
 * Runs write on the database of pisati, in one transaction, which waits
 * for Pisati's own writes as Pisati's connections do.
 */
function inDatabase(pisati: Pisati, write: (sql: Sql) => void): void {
  const db = new DatabaseSync(pisati.database);
  const prepared = new Map<string, StatementSync>();
  const statement = (sql: string): StatementSync => {
    const known = prepared.get(sql) ?? db.prepare(sql);
    prepared.set(sql, known);
    return known;
  };
  try {
    db.exec("PRAGMA busy_timeout = 5000");
    db.exec("BEGIN IMMEDIATE");
    try {
      write({
        run: (sql, values) => {
          statement(sql).run(...values);
        },
        one: (sql, values) => statement(sql).get(...values),
      });
      db.exec("COMMIT");
    } catch (error) {
      db.exec("ROLLBACK");
      throw error;
    }
  } finally {
    db.close();
  }
}

/** The database ID of the blog whose public ID is blog. */
function blogID(sql: Sql, blog: string): number {
  const row = sql.one("SELECT id FROM blogs WHERE public_id = ?", [blog]);
  if (row === undefined) {
    throw new Error(`the database has no blog ${blog}`);
  }
  return Number(row["id"]);
}

/** Writes the account of another server, named name at host, and returns its ID. */
function remoteActor(sql: Sql, name: string, host: string, now: number): number {
  const iri = `https://${host}/users/${name}`;
  const row = sql.one(
    `INSERT INTO remote_actors (iri, host, host_key, handle, inbox, shared_inbox, key_id, public_key, fetched_at, used_at)
     VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (iri) DO UPDATE SET used_at = excluded.used_at RETURNING id`,
    [
      iri,
      host,
      hostKey(host),
      `${name}@${host}`,
      `${iri}/inbox`,
      `https://${host}/inbox`,
      `${iri}#main-key`,
      "-----BEGIN PUBLIC KEY-----\nseeded\n-----END PUBLIC KEY-----\n",
      now,
      now,
    ],
  );
  return Number(row?.["id"]);
}

/**
 * Makes the blog's followers number count in all: the accounts follower0
 * to follower(count-1), each on one of the servers, who followed an hour
 * apart, the last an hour before now. The one numbered 2 has a handle as
 * long as a page may have to hold; any already there stay.
 */
export function addFollowers(pisati: Pisati, blog: string, count: number): void {
  inDatabase(pisati, (sql) => {
    const id = blogID(sql, blog);
    const now = Date.now();
    for (let n = 0; n < count; n += 1) {
      const { name, host } =
        n === 2
          ? {
              name: `a_very_long_account_name_that_goes_on_and_on_${"x".repeat(20)}`,
              host: "mastodon.example",
            }
          : account("follower", n);
      const actor = remoteActor(sql, name, host, now);
      sql.run(
        `INSERT OR IGNORE INTO followers (public_id, blog_id, actor_id, follow_iri, created_at) VALUES (?, ?, ?, ?, ?)`,
        [fresh(), id, actor, `https://${host}/follows/${n}`, now - (count - n) * 3_600_000],
      );
    }
  });
}

/** Makes the blog block count accounts that were never followers: blocked0 to blocked(count-1). */
export function addBlocks(pisati: Pisati, blog: string, count: number): void {
  inDatabase(pisati, (sql) => {
    const id = blogID(sql, blog);
    const now = Date.now();
    for (let n = 0; n < count; n += 1) {
      const { name, host } = account("blocked", n);
      sql.run(
        `INSERT OR IGNORE INTO blog_blocks (public_id, blog_id, actor_iri, handle, created_at) VALUES (?, ?, ?, ?, ?)`,
        [fresh(), id, `https://${host}/users/${name}`, `${name}@${host}`, now - n * 1000],
      );
    }
  });
}

/**
 * Gives the posts of the blog, each by its title, the likes and boosts
 * counts say: every post named has its first object, and the accounts
 * that reacted to it, as many as counts say, from the same few.
 */
export function addReactions(
  pisati: Pisati,
  blog: string,
  counts: Readonly<Record<string, Counts>>,
): void {
  inDatabase(pisati, (sql) => {
    const id = blogID(sql, blog);
    const now = Date.now();
    const accounts = Array.from({ length: reactors }, (_, n) => {
      const { name, host } = account("fan", n);
      return remoteActor(sql, name, host, now);
    });
    for (const [title, { likes, boosts }] of Object.entries(counts)) {
      const post = sql.one(
        `UPDATE posts SET object_number = max(object_number, 1), object_published_at = coalesce(object_published_at, ?),
           counts_changed_at = ? WHERE blog_id = ? AND title = ? RETURNING id, object_number`,
        [now, now, id, title],
      );
      if (post === undefined) {
        throw new Error(`the blog has no post titled ${title}`);
      }
      const [postID, number] = [Number(post["id"]), Number(post["object_number"])];
      for (const [kind, total] of [
        ["like", likes],
        ["boost", boosts],
      ] as const) {
        for (let n = 0; n < total; n += 1) {
          sql.run(
            `INSERT OR IGNORE INTO reactions (post_id, number, kind, actor_id, activity_iri, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
            [
              postID,
              number,
              kind,
              accounts[n] ?? 0,
              `https://fedi.example/activities/${kind}/${postID}/${n}`,
              now,
            ],
          );
        }
      }
    }
  });
}
