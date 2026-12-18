// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package api serves the /api/v1 interface: its handlers, and the checks
// each call goes through. The server itself is generated from
// api/openapi.yaml, into internal/api/apigen, and nothing is written by
// hand there.
package api
