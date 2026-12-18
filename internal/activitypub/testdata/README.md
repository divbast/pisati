<!--
SPDX-License-Identifier: AGPL-3.0-only
SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
-->

# Test documents

Every sample here was written for these tests from the source of the
software it stands for, at the release named; none is a capture of a
running server. Hosts are `*.example`, and the public keys were made for
the samples alone.

- `mastodon/`: Mastodon 5.0.0, from its serializers in
  <https://github.com/mastodon/mastodon/tree/v5.0.0/app/serializers/activitypub>:
  `actor_serializer.rb` (`person.json`), `create_note_serializer.rb` and
  `note_serializer.rb` (`create-note.json`), `like_serializer.rb`,
  `announce_note_serializer.rb`, `undo_follow_serializer.rb` with
  `follow_serializer.rb`, `delete_actor_serializer.rb` (`delete-self.json`),
  `update_actor_serializer.rb` (`update-self.json`), `flag_serializer.rb`
  and `quote_request_serializer.rb`; the `@context` from
  <https://github.com/mastodon/mastodon/blob/v5.0.0/app/helpers/context_helper.rb>.
- `gotosocial/`: GoToSocial 0.22.3, from
  <https://codeberg.org/superseriousbusiness/gotosocial/src/tag/v0.22.3/docs/federation/actors.md>
  (`person.json`, its example moved to https) and
  <https://codeberg.org/superseriousbusiness/gotosocial/src/tag/v0.22.3/internal/typeutils/internaltoas.go>:
  `AccountToASMinimal` (`main-key.json`, the stub actor served at a key's
  address), `FollowToAS` (`follow.json`, also embedded in `undo.json`),
  `FaveToAS` (`like.json`) and `ReportToASFlag` (`flag.json`, sent by the
  server's own actor, whose username is its host, as
  `TestReportToAS` in `internaltoas_test.go` beside it shows).
- `shapes/`: documents written for this package's rules. `emoji-react.json`
  follows the `EmojiReact` of Misskey and Pleroma (FEP-c0e0); the rest are
  refusals and edge cases named in the tests.
- `fedify/quirks.json`: the documents Fedify's compatibility tests feed its
  workarounds, with Fedify's reason for each, from
  <https://github.com/fedify-dev/fedify/tree/dec9ee0644bf3220624b3c98e0336ab1f01f761e/packages/fedify/src/compat>
  (MIT; see `quirks.json.license`).
- `golden/`: what `Encode` writes, indented, rewritten by `go test -update`.
  Golden files end in `.json.golden`, and the two shapes that are not valid
  JSON in `.raw`, so that the formatter leaves their bytes alone.
- `fuzz/`: inputs Go's fuzzer found.
