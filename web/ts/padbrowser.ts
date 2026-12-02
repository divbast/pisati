// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// What the pad's script needs of the browser, and the browser's own parts
// that give it. The tests give parts of their own.

/** What a tab tells the others once its save of a post is confirmed. */
export interface PadMessage {
  readonly post: string;
  readonly version: number;
}

/** The channel the tabs of one browser tell each other on. */
export interface Channel {
  readonly send: (message: PadMessage) => void;
  readonly listen: (on: (message: unknown) => void) => void;
}

/** The browser's storage, as the offline copy uses it. */
export interface Store {
  readonly get: (key: string) => string | null;
  readonly set: (key: string, value: string) => void;
  readonly remove: (key: string) => void;
}

/**
 * Asks for the lock name, as navigator.locks.request does: held is called
 * with whether it was granted, and keeps the lock until the promise it
 * returns settles. With ifAvailable, it is called at once, granted or not;
 * without, once the lock is free.
 */
export type RequestLock = (
  name: string,
  options: Readonly<{ ifAvailable?: boolean }>,
  held: (granted: boolean) => Promise<void>,
) => Promise<unknown>;

/**
 * What the pad needs of the browser: how a save is posted, its body a
 * URL-encoded form, as the server reads one, ending with an error when no
 * answer comes within timeout ms; its storage, and an ID of this tab's
 * own, which no other tab has; whether it is online, and to be told when
 * it comes back; how the address shown is replaced; its locks; and the
 * channel between its tabs.
 */
export interface PadBrowser {
  readonly post: (url: string, body: string, timeout: number) => Promise<Response>;
  readonly store: Store;
  readonly tab: string;
  readonly online: () => boolean;
  readonly onOnline: (listener: () => void) => void;
  readonly replaceURL: (path: string) => void;
  readonly requestLock: RequestLock;
  readonly channel: Channel;
}

/**
 * The browser's localStorage. Storage refused, as a private window or a
 * full disk may refuse it, keeps nothing, and the save goes as ever: the
 * text is still in the pad.
 */
function browserStore(): Store {
  return {
    get: (key) => {
      try {
        return localStorage.getItem(key);
      } catch {
        return null;
      }
    },
    set: (key, value) => {
      try {
        localStorage.setItem(key, value);
      } catch {
        // Nothing can be kept.
      }
    },
    remove: (key) => {
      try {
        localStorage.removeItem(key);
      } catch {
        // Nothing was kept.
      }
    },
  };
}

/** The browser's channel between the tabs of this site, pisati-pad. */
function browserChannel(): Channel {
  const channel = new BroadcastChannel("pisati-pad");
  // A BroadcastChannel reaches this origin's tabs alone, and so takes no
  // target origin, as a window's postMessage does.
  const post = channel.postMessage.bind(channel);
  return {
    send: (message) => {
      post(message);
    },
    listen: (on) => {
      // Only the message's data is read.
      channel.addEventListener("message", (event: Readonly<{ data: unknown }>) => {
        on(event.data);
      });
    },
  };
}

/** The browser's own parts the pad needs. */
export function browserPad(): PadBrowser {
  return {
    // A session that has ended is sent to sign in: that redirect is no
    // save, so it is not followed.
    post: (url, body, timeout) =>
      fetch(url, {
        method: "POST",
        body,
        headers: { "Content-Type": "application/x-www-form-urlencoded" },
        redirect: "manual",
        credentials: "same-origin",
        signal: AbortSignal.timeout(timeout),
      }),
    store: browserStore(),
    tab: crypto.randomUUID(),
    online: () => navigator.onLine,
    onOnline: (listener) => {
      globalThis.addEventListener("online", listener);
    },
    replaceURL: (path) => {
      history.replaceState(history.state, "", path);
    },
    requestLock: (name, options, held) =>
      navigator.locks.request(name, options, (lock: Readonly<Lock> | null) => held(lock !== null)),
    channel: browserChannel(),
  };
}
