// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// When the pad's script saves as the writer types: a pause of delay ms
// after the last key, or cap ms after the first key not yet saved,
// whichever comes first; and the pad's other timings.

/** How long after the last key a save goes. */
export const autosaveDelay = 2000;
/** The longest a save waits while typing goes on. */
export const autosaveCap = 20_000;
/** How often a copy kept in the browser goes again. */
export const resendEvery = 30_000;
/**
 * The longest a save waits for its answer: one the server never answers
 * then is kept in the browser, as offline, and sent again.
 */
export const saveTimeout = 15_000;

/** The timers of one pad's saves. */
export class SaveTimer {
  private readonly save: () => void;
  private readonly delay: number;
  private readonly cap: number;
  private paused: ReturnType<typeof setTimeout> | undefined;
  private capped: ReturnType<typeof setTimeout> | undefined;

  /** Calls save delay ms after the last key, or cap ms after the first. */
  constructor(save: () => void, delay: number, cap: number) {
    this.save = save;
    this.delay = delay;
    this.cap = cap;
  }

  /** A key was typed. */
  key(): void {
    clearTimeout(this.paused);
    this.paused = setTimeout(this.save, this.delay);
    this.capped ??= setTimeout(this.save, this.cap);
  }

  /** A save is going: nothing typed waits for one. */
  clear(): void {
    clearTimeout(this.paused);
    clearTimeout(this.capped);
    this.paused = undefined;
    this.capped = undefined;
  }
}
