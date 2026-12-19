// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/apitoken"
	"github.com/divbast/pisati/internal/core/post"
	"github.com/divbast/pisati/internal/core/render"
	"github.com/divbast/pisati/internal/micropub"
)

func (c mpCall) update(ctx context.Context, w http.ResponseWriter, op micropub.Update) error {
	id, err := c.resolve(ctx, op.URL, apitoken.ActUpdate)
	if err != nil {
		return err
	}
	for _, props := range []micropub.Properties{op.Add, op.Replace, op.Delete} {
		dropUnsupported(props)
	}
	for range 2 {
		v, err := c.read(ctx, id, apitoken.ActUpdate)
		if err != nil {
			return err
		}
		edit, h, err := c.apply(v, op)
		if err != nil {
			return err
		}
		if h == 0 {
			w.WriteHeader(http.StatusNoContent)
			return nil
		}
		result, err := c.d.Posts.Save(ctx, c.caller, id, v.Copy.Version, edit, h)
		if err != nil {
			return err
		}
		switch result.(type) {
		case *app.Stale:
			continue
		case *app.Saved:
			return c.written(ctx, w, id, apitoken.ActUpdate, c.location(v))
		}
		panic("unknown post save result")
	}
	return &app.ConflictError{}
}

func how(v app.PostView, status string) app.How {
	switch status {
	case "draft":
		return app.HowUnpublish
	case "published":
		return app.HowPublish
	}
	if _, draft := v.Post.State.(post.Draft); draft {
		return app.HowSave
	}
	return app.HowPublish
}

func (c mpCall) apply(v app.PostView, op micropub.Update) (app.Edit, app.How, error) {
	e := v.Copy.Edit
	// A destination in the edit would request a move.
	e.Blog = account.PublicID{}
	changed := false
	for _, key := range []string{"content", "name", "mp-slug", "published", "post-status"} {
		if len(op.Add[key]) != 0 {
			return e, 0, invalid("This property takes one value, so it can't be added to")
		}
		if _, ok := op.Replace[key]; ok {
			changed = true
		}
	}
	for k, dst := range map[string]*string{"content": &e.Text, "name": &e.Title, "mp-slug": &e.Slug} {
		if _, ok := op.Replace[k]; ok {
			*dst = first(op.Replace, k)
		}
	}
	if _, ok := op.Replace["published"]; ok {
		if err := setDate(&e, first(op.Replace, "published")); err != nil {
			return e, 0, err
		}
	}
	if slices.Contains(op.DeleteAll, "name") || slices.ContainsFunc(op.Delete["name"], func(val micropub.Value) bool { return val.Text == e.Title }) {
		e.Title = ""
		changed = true
	}
	modified, err := c.changeTags(&e, op)
	if err != nil {
		return e, 0, err
	}
	if !changed && !modified {
		return e, 0, nil
	}
	if empty(e) {
		return e, 0, invalid(noContent)
	}
	return e, how(v, first(op.Replace, "post-status")), nil
}

func (c mpCall) changeTags(e *app.Edit, op micropub.Update) (bool, error) {
	_, replace := op.Replace["category"]
	dropAll := slices.Contains(op.DeleteAll, "category")
	add, drop := categories(op.Add), categories(op.Delete)
	if !replace && !dropAll && len(add)+len(drop) == 0 {
		return false, nil
	}
	// Keep successive additions on one final line, so a later deletion
	// can still reach them. DropTags alone decides whether the last line
	// belongs to the categories or to the prose.
	held, err := c.tags(e.Text, e.Font)
	if err != nil {
		return false, err
	}
	base, err := render.DropTags(e.Text, e.Font, held, c.tags)
	if err != nil {
		return false, err
	}
	var words []string
	if !replace && base != e.Text {
		words = strings.Fields(strings.TrimPrefix(e.Text, base))
	}
	if dropAll {
		e.Text = base
		return true, nil
	}
	words = append(words, categories(op.Replace)...)
	words = append(words, add...)
	e.Text, _, err = render.AddTags(base, e.Font, words, c.tags)
	if err != nil {
		return false, err
	}
	if len(drop) > 0 {
		e.Text, err = render.DropTags(e.Text, e.Font, drop, c.tags)
	}
	return true, err
}

// Only content accepts HTML. Leave a deliberately empty replacement
// intact while dropping one whose values were all unsupported.
func dropUnsupported(props micropub.Properties) {
	for key, list := range props {
		if key == "content" || len(list) == 0 {
			continue
		}
		plain := slices.DeleteFunc(list, func(v micropub.Value) bool { return v.IsHTML })
		if len(plain) == 0 {
			delete(props, key)
		} else {
			props[key] = plain
		}
	}
}
