// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package federation_test

import (
	"slices"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/federation"
)

func TestPostChangeTable(t *testing.T) {
	t.Parallel()

	a, b := pid(t, 1), pid(t, 50)
	one, two := number(t, 1), number(t, 2)
	// state is a post in blog in, federating or not, public or not, at
	// number n, revision rev and slug.
	state := func(in account.PublicID, fed, public bool, n federation.ObjectNumber, rev int64, slug string) federation.PostState {
		return federation.PostState{Federating: fed, Public: public, Blog: in, Number: n, Revision: rev, Slug: slug}
	}
	const fed, quiet, pub, draft = true, false, true, false
	for _, tc := range []struct {
		name          string
		before, after federation.PostState
		want          []federation.Send
	}{
		{"zero to zero", federation.PostState{}, federation.PostState{}, nil},
		{"draft stays a draft", state(a, fed, draft, one, 1, "s"), state(a, fed, draft, one, 2, "t"), nil},
		{
			"published, federating",
			federation.PostState{},
			state(a, fed, pub, one, 1, "s"),
			[]federation.Send{federation.SendCreate{Blog: a, Number: one}},
		},
		{
			"draft published, federating", state(a, fed, draft, one, 1, "s"), state(a, fed, pub, two, 1, "s"),
			[]federation.Send{federation.SendCreate{Blog: a, Number: two}},
		},
		{"published, not federating", state(a, quiet, draft, one, 1, "s"), state(a, quiet, pub, two, 1, "s"), nil},
		{
			"draft moved and published", state(a, fed, draft, one, 1, "s"), state(b, fed, pub, two, 1, "s"),
			[]federation.Send{federation.SendCreate{Blog: b, Number: two}},
		},
		{"public, nothing changed", state(a, fed, pub, one, 1, "s"), state(a, fed, pub, one, 1, "s"), nil},
		{
			"revision changed", state(a, fed, pub, one, 1, "s"), state(a, fed, pub, one, 2, "s"),
			[]federation.Send{federation.SendUpdate{Blog: a, Number: one}},
		},
		{
			"slug changed", state(a, fed, pub, one, 1, "s"), state(a, fed, pub, one, 1, "t"),
			[]federation.Send{federation.SendUpdate{Blog: a, Number: one}},
		},
		{
			"revision and slug changed", state(a, fed, pub, one, 1, "s"), state(a, fed, pub, one, 2, "t"),
			[]federation.Send{federation.SendUpdate{Blog: a, Number: one}},
		},
		{"edited, not federating", state(a, quiet, pub, one, 1, "s"), state(a, quiet, pub, one, 2, "t"), nil},
		{"blog federates again, nothing changed", state(a, quiet, pub, one, 1, "s"), state(a, fed, pub, one, 1, "s"), nil},
		{
			"blog federates again, edited", state(a, quiet, pub, one, 1, "s"), state(a, fed, pub, one, 2, "s"),
			[]federation.Send{federation.SendUpdate{Blog: a, Number: one}},
		},
		{"edited as the blog stops federating", state(a, fed, pub, one, 1, "s"), state(a, quiet, pub, one, 2, "s"), nil},
		{
			"unpublished, federating", state(a, fed, pub, one, 1, "s"), state(a, fed, draft, one, 1, "s"),
			[]federation.Send{federation.SendDelete{Blog: a, Number: one}},
		},
		{
			"deleted, federating", state(a, fed, pub, one, 1, "s"),
			federation.PostState{},
			[]federation.Send{federation.SendDelete{Blog: a, Number: one}},
		},
		{"unpublished, not federating", state(a, quiet, pub, one, 1, "s"), state(a, quiet, draft, one, 1, "s"), nil},
		{
			"unpublished, the old state federating", state(a, fed, pub, one, 1, "s"), state(a, quiet, draft, one, 1, "s"),
			[]federation.Send{federation.SendDelete{Blog: a, Number: one}},
		},
		{"unpublished, only the new state federating", state(a, quiet, pub, one, 1, "s"), state(a, fed, draft, one, 1, "s"), nil},
		{
			"moved, both federating", state(a, fed, pub, one, 1, "s"), state(b, fed, pub, two, 1, "s"),
			[]federation.Send{federation.SendDelete{Blog: a, Number: one}, federation.SendCreate{Blog: b, Number: two}},
		},
		{
			"moved and edited, both federating", state(a, fed, pub, one, 1, "s"), state(b, fed, pub, two, 2, "t"),
			[]federation.Send{federation.SendDelete{Blog: a, Number: one}, federation.SendCreate{Blog: b, Number: two}},
		},
		{
			"moved, only the old blog federating", state(a, fed, pub, one, 1, "s"), state(b, quiet, pub, two, 1, "s"),
			[]federation.Send{federation.SendDelete{Blog: a, Number: one}},
		},
		{
			"moved, only the new blog federating", state(a, quiet, pub, one, 1, "s"), state(b, fed, pub, two, 1, "s"),
			[]federation.Send{federation.SendCreate{Blog: b, Number: two}},
		},
		{"moved, neither federating", state(a, quiet, pub, one, 1, "s"), state(b, quiet, pub, two, 1, "s"), nil},
		{
			"moved and unpublished", state(a, fed, pub, one, 1, "s"), state(b, fed, draft, one, 1, "s"),
			[]federation.Send{federation.SendDelete{Blog: a, Number: one}},
		},
	} {
		if got := federation.PostChange(tc.before, tc.after); !slices.Equal(got, tc.want) {
			t.Errorf("%s: PostChange = %#v, want %#v", tc.name, got, tc.want)
		}
	}
}
