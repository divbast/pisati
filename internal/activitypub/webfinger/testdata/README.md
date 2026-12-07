<!--
SPDX-License-Identifier: AGPL-3.0-only
SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
-->

# Test descriptors

Each sample was written for these tests from the source of the software it
stands for, at the release named; none is a capture of a running server.
Hosts are `*.example`.

- `mastodon/alice.json`: Mastodon 5.0.0, from
  <https://github.com/mastodon/mastodon/blob/v5.0.0/app/serializers/webfinger_serializer.rb>
  (`subject`, `aliases`, and the five links it always gives, with the
  avatar link it adds when the account has an avatar).
- `gotosocial/bob.json`: GoToSocial 0.22.3, from `WebfingerGet` in
  <https://codeberg.org/superseriousbusiness/gotosocial/src/tag/v0.22.3/internal/processing/fedi/wellknown.go>
  (`subject`, `aliases`, the profile-page link and the `self` link).
- `shapes/*.raw`: descriptors written for this package's rules, each of
  which `Decode` must refuse. `.raw` and `.json.golden` keep the JSON
  formatter away from them.
- `golden/*.json.golden`: what `Encode` writes for the values in
  `encode_test.go`; `go test -update` rewrites them.
