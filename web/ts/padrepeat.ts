// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// How often the pad's script sends its offline copy again while it waits.

/** A call every so often, while something waits for it. */
export class Repeat {
  private readonly call: () => void;
  private readonly every: number;
  private timer: ReturnType<typeof setInterval> | undefined;

  /** Calls call every every ms, from start until stop. */
  constructor(call: () => void, every: number) {
    this.call = call;
    this.every = every;
  }

  /** Starts the calls, unless they have started already. */
  start(): void {
    this.timer ??= setInterval(this.call, this.every);
  }

  stop(): void {
    clearInterval(this.timer);
    this.timer = undefined;
  }
}
