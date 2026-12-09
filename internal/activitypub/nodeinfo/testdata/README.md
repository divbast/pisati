<!--
SPDX-License-Identifier: AGPL-3.0-only
SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
-->

# Test documents

`golden/*.json.golden` hold what `Encode` and `Discovery` write for the
values in `nodeinfo_test.go`; `go test -update` rewrites them. The
members and their shapes follow the NodeInfo 2.1 schema at
<https://github.com/jhass/nodeinfo/blob/main/schemas/2.1/schema.json>,
and `TestEncodeFollowsSchema` checks the required ones.
