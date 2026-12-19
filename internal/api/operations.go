// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package api

import (
	"github.com/divbast/pisati/internal/api/apigen"
	"github.com/divbast/pisati/internal/core/apitoken"
)

// actionOf returns the Action a call of the operation is, and true; or
// false for a name that is not one of the document's operations. It is
// the one table of what each operation asks of the token, and a test
// holds the document's scopes equal to what apitoken.May needs for it.
func actionOf(op apigen.OperationName) (apitoken.Action, bool) {
	switch op {
	case apigen.GetTokenOperation:
		return apitoken.ActSelf, true
	case apigen.ListBlogsOperation, apigen.GetBlogOperation,
		apigen.ListPostsOperation, apigen.GetPostOperation:
		return apitoken.ActRead, true
	case apigen.CreatePostOperation:
		return apitoken.ActCreate, true
	case apigen.SavePostOperation:
		return apitoken.ActUpdate, true
	case apigen.DeletePostOperation:
		return apitoken.ActDelete, true
	}
	return 0, false
}
