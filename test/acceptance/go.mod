// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

module github.com/pisati-platform/pisati/test/acceptance

go 1.27.4

require (
	github.com/ncruces/go-sqlite3 v0.39.1
	github.com/pisati-platform/ci v0.0.0-00010101000000-000000000000
	github.com/pisati-platform/pisati v0.0.0-00010101000000-000000000000
	go.uber.org/goleak v1.3.0
)

require (
	github.com/dunglas/httpsfv v1.1.2 // indirect
	github.com/emersion/go-sasl v0.0.0-20241020182733-b788ff22d5a6 // indirect
	github.com/emersion/go-smtp v0.26.0 // indirect
	github.com/ncruces/go-sqlite3-wasm/v6 v6.9.35500 // indirect
	github.com/ncruces/julianday v1.0.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
)

// The harness and the contract suite, from the checkout of pisati-platform/ci that
// just setup makes at the commit the workflows pin
replace github.com/pisati-platform/ci => ../../.ci

replace github.com/pisati-platform/pisati => ../..
