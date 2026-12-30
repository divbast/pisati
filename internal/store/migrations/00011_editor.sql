-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

-- +goose Up

ALTER TABLE users ADD COLUMN editor TEXT NOT NULL DEFAULT 'pad' CHECK (editor IN ('pad', 'rich'));
ALTER TABLE posts ADD COLUMN rich INTEGER NOT NULL DEFAULT 0 CHECK (rich IN (0, 1));
