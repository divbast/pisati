// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The script of the pages that set a password, an entry of its own beside
// main.ts, so that only those pages load its dictionaries. It shares no
// module with main.ts, so the build gives it a file of its own that loads
// nothing else, which the page checks by its integrity. Every page works
// without it.

import { enhanceStrengthLines, zxcvbnScorer } from "./strength.ts";

enhanceStrengthLines(document, zxcvbnScorer());
