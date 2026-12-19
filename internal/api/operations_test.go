// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package api_test

import (
	"reflect"
	"slices"
	"testing"

	apidoc "github.com/divbast/pisati/api"
	"github.com/divbast/pisati/internal/api"
	"github.com/divbast/pisati/internal/api/apigen"
	"github.com/divbast/pisati/internal/core/apitoken"
)

// neededScopes returns the scopes act needs, as apitoken.May decides: a
// scope is needed when a grant of every other scope is refused.
func neededScopes(t *testing.T, act apitoken.Action) []string {
	t.Helper()
	var need []string
	for _, s := range []apitoken.Scope{apitoken.ScopeRead, apitoken.ScopeCreate, apitoken.ScopeUpdate, apitoken.ScopeDelete} {
		var others []apitoken.Scope
		for _, o := range []apitoken.Scope{apitoken.ScopeRead, apitoken.ScopeCreate, apitoken.ScopeUpdate, apitoken.ScopeDelete} {
			if o != s {
				others = append(others, o)
			}
		}
		set, err := apitoken.NewScopes(others...)
		if err != nil {
			t.Fatal(err)
		}
		g := apitoken.Grant{Scopes: set, Reach: apitoken.AllBlogs()}
		if apitoken.May(g, act, apitoken.AnyBlog{}) == apitoken.NoScope {
			need = append(need, s.String())
		}
	}
	return need
}

// TestDocumentScopesEqualTheRule holds each operation's scopes in the
// document equal to the scope the core rule needs for its action, and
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
		act, ok := api.ActionOf(op)
		if !ok {
			t.Errorf("operation %s is not in the table of operations", op)
			continue
		}
		got := apigen.GetRolesForBearerAuth(op)
		want := neededScopes(t, act)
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
