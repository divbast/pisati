// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package api

import (
	"github.com/pisati-platform/pisati/internal/api/apigen"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
)

// actionsOf lists the actions an operation can ask for, or none for
// an unknown operation. The document must name every scope that allows
// one of them.
func actionsOf(op apigen.OperationName) []apitoken.Action {
	switch op {
	case apigen.GetTokenOperation:
		return []apitoken.Action{apitoken.ActSelf}
	case apigen.ListBlogsOperation, apigen.GetBlogOperation,
		apigen.ListPostsOperation, apigen.GetPostOperation:
		return []apitoken.Action{apitoken.ActRead}
	case apigen.CreatePostOperation:
		return []apitoken.Action{apitoken.ActCreate, apitoken.ActDraft}
	case apigen.SavePostOperation:
		return []apitoken.Action{apitoken.ActUpdate}
	case apigen.DeletePostOperation:
		return []apitoken.Action{apitoken.ActDelete}
	}
	return nil
}
