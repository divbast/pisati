// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/post"
)

func (c mpCall) draftPrefix() string {
	return address.Path(c.d.Mode, address.BlogHome{Blog: c.blog.Name}) + "_post/"
}

func (c mpCall) location(v app.PostView) string {
	if _, published := v.Post.State.(post.Published); published {
		return c.d.Base.String() + address.Path(c.d.Mode, address.Post{Blog: v.BlogName, Slug: v.Post.Slug})
	}
	return c.d.Base.String() + c.draftPrefix() + v.Post.PublicID.String()
}

func (c mpCall) resolve(ctx context.Context, raw string, act apitoken.Action) (account.PublicID, error) {
	var none account.PublicID
	if !c.may(act) {
		return none, &app.ForbiddenError{}
	}
	base, err := url.Parse(c.d.Base.String())
	if err != nil {
		return none, err
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Scheme != base.Scheme || !strings.EqualFold(u.Host, base.Host) || u.RawQuery != "" || u.Fragment != "" {
		return none, &app.NotFoundError{}
	}
	path := u.EscapedPath()
	if s, ok := strings.CutPrefix(path, c.draftPrefix()); ok {
		id, valid := account.ParsePublicID(s)
		if !valid {
			return none, &app.NotFoundError{}
		}
		return id, nil
	}
	a, _ := address.Parse(c.d.Mode, c.blog.Name, path)
	p, ok := a.(address.Post)
	if !ok {
		return none, &app.NotFoundError{}
	}
	return c.d.Posts.IDAt(ctx, c.caller, act, p.Blog, p.Slug)
}

func (c mpCall) read(ctx context.Context, id account.PublicID, act apitoken.Action) (app.PostView, error) {
	if act == apitoken.ActRead {
		return c.d.Posts.Get(ctx, c.caller, id)
	}
	return c.d.Posts.GetAfter(ctx, c.caller, act, id)
}

func (c mpCall) remove(ctx context.Context, w http.ResponseWriter, raw string) error {
	id, err := c.resolve(ctx, raw, apitoken.ActDelete)
	if err != nil {
		return err
	}
	if err = c.d.Posts.Delete(ctx, c.caller, id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (c mpCall) written(ctx context.Context, w http.ResponseWriter, id account.PublicID, act apitoken.Action, before string) error {
	v, err := c.read(ctx, id, act)
	if err != nil {
		return err
	}
	loc := c.location(v)
	if loc == before {
		w.WriteHeader(http.StatusNoContent)
	} else {
		w.Header().Set("Location", loc)
		w.WriteHeader(http.StatusCreated)
	}
	return nil
}
