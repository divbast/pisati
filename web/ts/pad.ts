// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The pad's script, an entry of its own beside main.ts, so that only the
// pad loads it. It shares no module with main.ts, so the build gives it a
// file of its own that loads nothing else, which the page checks by its
// integrity. The pad works without it: it saves when a button is pressed.

import { browserPad } from "./padbrowser.ts";
import { enhancePad } from "./padpage.ts";

enhancePad(document, browserPad());
