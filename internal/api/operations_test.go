// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package api_test

import (
	"reflect"
	"slices"
	"testing"

	apidoc "github.com/pisati-platform/pisati/api"
	"github.com/pisati-platform/pisati/internal/api"
	"github.com/pisati-platform/pisati/internal/api/apigen"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
)

// neededScopes returns the scopes that each suffice for at least one
// action of the operation. An action open to an empty grant needs none.
func neededScopes(t *testing.T, acts []apitoken.Action) []string {
	t.Helper()
	var need []string
	for _, s := range []apitoken.Scope{
		apitoken.ScopeRead, apitoken.ScopeCreate, apitoken.ScopeUpdate, apitoken.ScopeDelete, apitoken.ScopeDraft,
	} {
		set, err := apitoken.NewScopes(s)
		if err != nil {
			t.Fatal(err)
		}
		empty := apitoken.Grant{Reach: apitoken.AllBlogs()}
		g := apitoken.Grant{Scopes: set, Reach: apitoken.AllBlogs()}
		for _, act := range acts {
			if apitoken.May(empty, act, apitoken.AnyBlog{}) == apitoken.NoScope &&
				apitoken.May(g, act, apitoken.AnyBlog{}) == apitoken.Allowed {
				need = append(need, s.String())
				break
			}
		}
	}
	return need
}

// TestDocumentScopesEqualTheRule holds each operation's scopes in the
// document equal to the scopes the core rule allows for its actions, and
// fails for an operation the table does not name.
func TestDocumentScopesEqualTheRule(t *testing.T) {
	handler := reflect.TypeFor[apigen.Handler]()
	seen := 0
	for method := range handler.Methods() {
		op := method.Name
		if op == "NewError" {
			continue
		}
		seen++
		acts := api.ActionsOf(op)
		if len(acts) == 0 {
			t.Errorf("operation %s is not in the table of operations", op)
			continue
		}
		got := apigen.GetRolesForBearerAuth(op)
		want := neededScopes(t, acts)
		if !slices.Equal(got, want) {
			t.Errorf("operation %s: the document names scopes %v, the rule needs %v", op, got, want)
		}
	}
	if seen == 0 {
		t.Fatal("the handler has no operations")
	}
	if len(apidoc.Document()) == 0 {
		t.Error("the document is empty")
	}
}
