// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/site"
)

// wantValues checks the settings now hold each of want.
func wantValues(t *testing.T, h *historyWorld, want map[string]string, when string) {
	t.Helper()
	got, err := h.settings.Values(t.Context())
	if err != nil {
		t.Fatalf("%s: Values: %v", when, err)
	}
	for name, v := range want {
		if got[name] != v {
			t.Errorf("%s: %s is %q, want %q", when, name, got[name], v)
		}
	}
}

// refusedNames returns the settings whose values err refuses, each in
// the *app.SettingRefusedError it joins, in order.
func refusedNames(err error) []string {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var names []string
		for _, e := range joined.Unwrap() {
			names = append(names, refusedNames(e)...)
		}
		return names
	}
	if r, ok := errors.AsType[*app.SettingRefusedError](err); ok {
		return []string{r.Name}
	}
	return nil
}

// TestApplyAtomic: a set of changes with a value its setting refuses, and
// one that breaks a rule of the site, changes nothing, even the changes
// that are fine, leaves no entry, and names every refusal.
func TestApplyAtomic(t *testing.T) {
	t.Parallel()
	h := newHistoryWorld(t)
	before, err := h.settings.Values(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	mark := lastEntry(t, h.world)
	_, err = h.settings.Apply(t.Context(), app.ByOperator{}, []app.SettingChange{
		{Name: "signup-mode", Value: "open"},
		{Name: "invites", Value: "nobody"},
		{Name: "blogs-per-account", Value: "many"},
		{Name: "chorus", Value: "on"},
	})
	if err == nil {
		t.Fatal("Apply with refused values returned no error")
	}
	if refused := refusedNames(err); !slices.Equal(refused, []string{"invites", "blogs-per-account"}) {
		t.Errorf("Apply refused the values of %v, want invites and blogs-per-account: %v", refused, err)
	}
	if !errors.Is(err, site.ErrChorusNeedsReader) {
		t.Errorf("Apply = %v, want it to say Chorus needs the reader", err)
	}
	after, err := h.settings.Values(t.Context())
	if err != nil || !maps.Equal(before, after) {
		t.Errorf("a refused Apply changed the settings, from %v to %v (%v)", before, after, err)
	}
	wantNoEntry(t, h.world, mark, "a refused Apply")
}

// TestApplyRecordsOldAndNew: Apply returns each setting it changed, with
// its old and new value, and leaves one entry for it by the command line;
// a setting set to the value it has is no change and has no entry.
func TestApplyRecordsOldAndNew(t *testing.T) {
	t.Parallel()
	h := newHistoryWorld(t)
	mark := lastEntry(t, h.world)
	before, err := h.settings.Values(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got, err := h.settings.Apply(t.Context(), app.ByOperator{}, []app.SettingChange{
		{Name: "signup-mode", Value: "approval"},
		{Name: "invites", Value: "admins"},
		{Name: "site-name", Value: "Blue"},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantChanged := []app.Changed{
		{Name: "signup-mode", Old: "closed", New: "approval", Opens: true},
		{Name: "site-name", Old: before["site-name"], New: "Blue"},
	}
	if !slices.Equal(got, wantChanged) {
		t.Errorf("Apply changed %+v, want %+v", got, wantChanged)
	}
	entries, _ := entriesAfter(t, h.world, mark)
	want := []entryRow{
		{byKind: "operator-cli", kind: "setting-changed", targetKind: "setting", targetName: "signup-mode", old: "closed", new: "approval"},
		{byKind: "operator-cli", kind: "setting-changed", targetKind: "setting", targetName: "site-name", old: before["site-name"], new: "Blue"},
	}
	if !slices.Equal(entries, want) {
		t.Errorf("the history holds %+v, want %+v", entries, want)
	}
	wantValues(t, h, map[string]string{"signup-mode": "approval", "invites": "admins", "site-name": "Blue"}, "after Apply")
}

// TestApplyFederationWithMembersOnly: federation and members-only reading
// refuse each other, but may turn on and off together, in either order of
// the changes.
func TestApplyFederationWithMembersOnly(t *testing.T) {
	t.Parallel()
	h := newHistoryWorld(t)
	if _, err := h.settings.Apply(t.Context(), app.ByOperator{}, []app.SettingChange{
		{Name: "members-only", Value: "on"},
	}); err != nil {
		t.Fatal(err)
	}
	for _, step := range [][]app.SettingChange{
		{{Name: "federation", Value: "on"}, {Name: "members-only", Value: "off"}},
		{{Name: "members-only", Value: "on"}, {Name: "federation", Value: "off"}},
	} {
		if _, err := h.settings.Apply(t.Context(), app.ByOperator{}, step); err != nil {
			t.Fatalf("Apply(%v): %v", step, err)
		}
		wantValues(t, h, map[string]string{step[0].Name: step[0].Value, step[1].Name: step[1].Value}, "after Apply")
	}
}
