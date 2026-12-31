// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { browser } from "./rich/browser.ts";
import { mountOn } from "./rich/mount.ts";
import { enhanceRich } from "./rich/page.ts";

enhanceRich(document, browser, mountOn);
