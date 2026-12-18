// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package api

import (
	"context"
	"errors"

	"github.com/divbast/pisati/internal/api/apigen"
	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/apitoken"
	"github.com/divbast/pisati/internal/core/post"
)

// GetToken answers what the call's token is and may do.
func (s *service) GetToken(ctx context.Context) (*apigen.TokenInfo, error) {
	c, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	return tokenOf(s.d.Tokens.Info(c)), nil
}

// ListBlogs answers a page of the blogs the token reaches.
func (s *service) ListBlogs(ctx context.Context, params apigen.ListBlogsParams) (*apigen.BlogList, error) {
	c, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	page, err := s.d.Blogs.ListFor(ctx, c, params.Cursor.Or(""), params.Limit.Or(app.ListDefault))
	if err != nil {
		return nil, err
	}
	out := &apigen.BlogList{Items: make([]apigen.Blog, 0, len(page.Items)), Next: next(page.Next)}
	for _, v := range page.Items {
		b, err := s.blogOf(v)
		if err != nil {
			return nil, err
		}
		out.Items = append(out.Items, b)
	}
	return out, nil
}

// GetBlog answers one blog the token reaches.
func (s *service) GetBlog(ctx context.Context, params apigen.GetBlogParams) (*apigen.Blog, error) {
	c, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := idOf(params.Blog)
	if err != nil {
		return nil, err
	}
	v, err := s.d.Blogs.Get(ctx, c, id)
	if err != nil {
		return nil, err
	}
	b, err := s.blogOf(v)
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// ListPosts answers a page of a blog's posts and pages.
func (s *service) ListPosts(ctx context.Context, params apigen.ListPostsParams) (*apigen.PostList, error) {
	c, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := idOf(params.Blog)
	if err != nil {
		return nil, err
	}
	f, err := filterOf(params.Kind, params.State)
	if err != nil {
		return nil, err
	}
	page, err := s.d.Posts.ListFor(ctx, c, id, f, params.Cursor.Or(""), params.Limit.Or(app.ListDefault))
	if err != nil {
		return nil, err
	}
	out := &apigen.PostList{Items: make([]apigen.Post, 0, len(page.Items)), Next: next(page.Next)}
	for _, v := range page.Items {
		p, err := s.postOf(v)
		if err != nil {
			return nil, err
		}
		out.Items = append(out.Items, *p)
	}
	return out, nil
}

// GetPost answers one post or page.
func (s *service) GetPost(ctx context.Context, params apigen.GetPostParams) (*apigen.Post, error) {
	c, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := idOf(params.Post)
	if err != nil {
		return nil, err
	}
	v, err := s.d.Posts.Get(ctx, c, id)
	if err != nil {
		return nil, err
	}
	return s.postOf(v)
}

// CreatePost makes a post: 201, with its address, for a post made; 200,
// with the post as it is, for a key a post was made under before, whatever
// the body says.
func (s *service) CreatePost(ctx context.Context, req *apigen.PostCreate, params apigen.CreatePostParams) (
	apigen.CreatePostRes, error,
) {
	c, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	blogID, err := idOf(params.Blog)
	if err != nil {
		return nil, err
	}
	e, err := createFields(req).edit()
	if err != nil {
		return nil, err
	}
	how, err := createHow(req.Action.Or(apigen.PostCreateActionSave))
	if err != nil {
		return nil, err
	}
	var key app.CreateKey
	if k, ok := params.IdempotencyKey.Get(); ok {
		key = app.CreateKeyOf(k)
	}
	made, err := s.d.Posts.Create(ctx, c, blogID, key, e, how)
	if err != nil {
		return nil, err
	}
	v, err := s.d.Posts.GetAfter(ctx, c, apitoken.ActCreate, made.ID)
	if err != nil {
		return nil, err
	}
	p, err := s.postOf(v)
	if err != nil {
		return nil, err
	}
	if _, stale := made.Result.(*app.Stale); made.Again || stale {
		return p, nil
	}
	return &apigen.PostHeaders{Location: Prefix + "/posts/" + made.ID.String(), Response: *p}, nil
}

// SavePost saves a post on the version the call names, and publishes,
// schedules or unpublishes it as its action says: the post as saved, or
// 409 with the version it is at when that is another.
func (s *service) SavePost(ctx context.Context, req *apigen.PostSave, params apigen.SavePostParams) (
	*apigen.Post, error,
) {
	c, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := idOf(params.Post)
	if err != nil {
		return nil, err
	}
	e, err := saveFields(req).edit()
	if err != nil {
		return nil, err
	}
	how, err := saveHow(req.Action)
	if err != nil {
		return nil, err
	}
	if req.Version < 1 {
		return nil, errNotOurs
	}
	res, err := s.d.Posts.Save(ctx, c, id, post.Version(req.Version), e, how)
	if err != nil {
		return nil, err
	}
	switch res := res.(type) {
	case *app.Stale:
		return nil, stale(res.Theirs.Version)
	case *app.Saved:
	default:
		return nil, errors.New("a save answered no result")
	}
	v, err := s.d.Posts.GetAfter(ctx, c, apitoken.ActUpdate, id)
	if err != nil {
		return nil, err
	}
	return s.postOf(v)
}

// DeletePost deletes a post or page.
func (s *service) DeletePost(ctx context.Context, params apigen.DeletePostParams) error {
	c, err := callerOf(ctx)
	if err != nil {
		return err
	}
	id, err := idOf(params.Post)
	if err != nil {
		return err
	}
	return s.d.Posts.Delete(ctx, c, id)
}
