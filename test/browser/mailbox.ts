// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Mailpit's API, as a browser test reads the mail Pisati sent: what it
// holds, one message in full, the link a message carries, and the HTML
// of a message as Mailpit shows it.

/** One message Mailpit holds, as its list gives it. */
export interface Message {
  readonly id: string;
  /** The addresses it was sent to, lower case. */
  readonly to: readonly string[];
  readonly subject: string;
}

/** A message in full, as Mailpit's message call gives it. */
export interface Opened extends Message {
  readonly text: string;
  readonly html: string;
  /** The header's values, by its name in lower case. */
  readonly headers: Readonly<Record<string, readonly string[]>>;
}

/** The relay a test's Pisati sends through. */
export interface Mail {
  /** The settings that make Pisati send through it, as environment variables. */
  readonly environment: Readonly<Record<string, string>>;
  /** Every message it holds, oldest first. */
  readonly messages: () => Promise<readonly Message[]>;
  /**
   * The newest message to address whose subject matches subject, once one
   * has arrived: Pisati sends from a queue, in the background. It fails
   * with what the relay held when none comes in time.
   */
  readonly arrives: (address: string, subject: RegExp | string) => Promise<Opened>;
  /** A message in full, which message names. */
  readonly open: (message: Message) => Promise<Opened>;
  /**
   * The address of the first link in text that starts with prefix, as a
   * mail's body gives it.
   */
  readonly link: (text: string, prefix: string) => string;
  /** The HTML part of message as Mailpit shows it, which a test sets as a page. */
  readonly rendered: (message: Message) => Promise<string>;
}

/** How long a message has to arrive, in milliseconds. */
const arriveWithin = 20_000;

/** Whether value is an object with the key name. */
function has<K extends string>(value: unknown, name: K): value is Record<K, unknown> {
  return typeof value === "object" && value !== null && name in value;
}

/** The addresses of a list of Mailpit's address objects, in lower case. */
function addressesOf(list: unknown): string[] {
  if (!Array.isArray(list)) {
    return [];
  }
  return list.flatMap((each: unknown) =>
    has(each, "Address") && typeof each.Address === "string" ? [each.Address.toLowerCase()] : [],
  );
}

/** The message that item, one of Mailpit's list, is. */
function messageOf(item: unknown): Message {
  if (has(item, "ID") && typeof item.ID === "string" && has(item, "Subject")) {
    return {
      id: item.ID,
      to: addressesOf(has(item, "To") ? item.To : []),
      subject: typeof item.Subject === "string" ? item.Subject : "",
    };
  }
  throw new Error(`Mailpit gave ${JSON.stringify(item)}, which is no message`);
}

/** The JSON that url answers, which must be a success. */
async function getJSON(url: string): Promise<unknown> {
  const response = await fetch(url, { signal: AbortSignal.timeout(5000) });
  if (!response.ok) {
    throw new Error(`GET ${url} answered ${response.status}`);
  }
  return response.json();
}

/** Resolves once delay milliseconds have passed. */
export async function sleep(delay: number): Promise<void> {
  await new Promise((resolve) => {
    setTimeout(resolve, delay);
  });
}

/** The header values of headers, Mailpit's answer, by lower case name. */
function headersOf(headers: unknown): Readonly<Record<string, readonly string[]>> {
  if (typeof headers !== "object" || headers === null) {
    return {};
  }
  return Object.fromEntries(
    Object.entries(headers).map(
      ([key, value]: readonly [string, unknown]): [string, readonly string[]] => [
        key.toLowerCase(),
        Array.isArray(value) ? value.filter((each: unknown) => typeof each === "string") : [],
      ],
    ),
  );
}

/** Whether message went to address with a subject that matches subject. */
function matches(address: string, subject: RegExp | string): (message: Message) => boolean {
  return (message) =>
    message.to.includes(address.toLowerCase()) &&
    (typeof subject === "string"
      ? message.subject.includes(subject)
      : subject.test(message.subject));
}

/** The relay whose API is at base, which Pisati is given environment to reach. */
export function mailbox(base: string, environment: Readonly<Record<string, string>>): Mail {
  const messages = async (): Promise<readonly Message[]> => {
    const list = await getJSON(`${base}/api/v1/messages?limit=500`);
    if (!has(list, "messages") || !Array.isArray(list.messages)) {
      throw new Error("Mailpit's list has no messages");
    }
    // Mailpit lists the newest first.
    return list.messages.map((item: unknown) => messageOf(item)).toReversed();
  };
  const open = async (message: Message): Promise<Opened> => {
    const [body, headers] = await Promise.all([
      getJSON(`${base}/api/v1/message/${message.id}`),
      getJSON(`${base}/api/v1/message/${message.id}/headers`),
    ]);
    if (
      !has(body, "Text") ||
      !has(body, "HTML") ||
      typeof body.Text !== "string" ||
      typeof body.HTML !== "string"
    ) {
      throw new Error(`Mailpit's message ${message.id} has no text and HTML`);
    }
    return { ...message, text: body.Text, html: body.HTML, headers: headersOf(headers) };
  };
  const arrives = async (address: string, subject: RegExp | string): Promise<Opened> =>
    open(await found(messages, address, subject, Date.now() + arriveWithin));
  return {
    environment,
    messages,
    open,
    arrives,
    link,
    rendered: (message) => rendered(base, message),
  };
}

/**
 * The newest message to address whose subject matches subject, once it
 * is in what messages lists, or, past deadline, an error that says what
 * was held.
 */
async function found(
  messages: () => Promise<readonly Message[]>,
  address: string,
  subject: RegExp | string,
  deadline: number,
): Promise<Message> {
  const held = await messages();
  const message = held.findLast(matches(address, subject));
  if (message !== undefined) {
    return message;
  }
  if (Date.now() > deadline) {
    const lines = held.map((each) => `${each.to.join(",")}: ${each.subject}`);
    throw new Error(
      `no message to ${address} with a subject like ${String(subject)} came in ${arriveWithin} ms; the relay holds ${JSON.stringify(lines)}`,
    );
  }
  await sleep(100);
  return found(messages, address, subject, deadline);
}

/** The first word of text that starts with prefix. */
function link(text: string, prefix: string): string {
  const word = text.split(/\s+/u).find((each) => each.startsWith(prefix));
  if (word === undefined) {
    throw new Error(`no link to ${prefix} in ${JSON.stringify(text)}`);
  }
  return word;
}

/** The HTML of message, as the relay at base shows it. */
async function rendered(base: string, message: Message): Promise<string> {
  const response = await fetch(`${base}/view/${message.id}.html`, {
    signal: AbortSignal.timeout(5000),
  });
  if (!response.ok) {
    throw new Error(`GET /view/${message.id}.html answered ${response.status}`);
  }
  return response.text();
}
