// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

module example.com/root/test/acceptance

go 1.27.0

require (
	github.com/pisati-platform/ci v0.0.0-00010101000000-000000000000
	example.com/extra v1.0.0
	example.com/more v1.2.0
	go.uber.org/goleak v1.3.0
)

replace github.com/pisati-platform/ci => ../../.ci
