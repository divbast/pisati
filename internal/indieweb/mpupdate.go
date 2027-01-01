// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/micropub"
)

// errUnpublished refuses an edit of a post whose working copy holds changes
// its readers don't see: saving the edit would make them public too.
var errUnpublished = errors.New("the post has changes that are not public")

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
		if v.Changed && h != app.HowUnpublish {
			return fmt.Errorf("%w: %w", &app.ConflictError{}, errUnpublished)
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
	_, draft := v.Post.State.(post.Draft)
	if status == "draft" && !draft {
		return app.HowUnpublish
	}
	if draft && status != "published" {
		return app.HowSave
	}
	return app.HowPublish
}

// settles reports whether op replaces a property that holds one value. It
// refuses adding to such a property, and deleting one a post always has.
func settles(op micropub.Update) (bool, error) {
	replaced := false
	for _, key := range []string{"content", "name", "mp-slug", "published", "post-status"} {
		if len(op.Add[key]) != 0 {
			return false, invalid("This property takes one value, so it can't be added to")
		}
		if _, ok := op.Delete[key]; key != "name" && (ok || slices.Contains(op.DeleteAll, key)) {
			return false, invalid("This property can't be deleted")
		}
		if _, ok := op.Replace[key]; ok {
			replaced = true
		}
	}
	return replaced, nil
}

func (c mpCall) apply(v app.PostView, op micropub.Update) (app.Edit, app.How, error) {
	e := v.Copy.Edit
	// A destination in the edit would request a move.
	e.Blog = account.PublicID{}
	changed, err := settles(op)
	if err != nil {
		return e, 0, err
	}
	for k, dst := range map[string]*string{"name": &e.Title, "mp-slug": &e.Slug} {
		if _, ok := op.Replace[k]; ok {
			*dst = first(op.Replace, k)
		}
	}
	if _, ok := op.Replace["published"]; ok {
		if err := setDate(&e, first(op.Replace, "published")); err != nil {
			return e, 0, err
		}
	}
	if slices.Contains(op.DeleteAll, "name") || slices.Contains(op.Delete["name"], micropub.Value(micropub.Text(e.Title))) {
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
	_, content := op.Replace["content"]
	if !content && !replace && !dropAll && len(add)+len(drop) == 0 {
		return false, nil
	}
	// The post's categories are its final line of hashtags, which source
	// leaves out of the text: a new text keeps them, after its own.
	text, words, err := render.SplitTags(e.Text, e.Font, c.tags)
	if err != nil {
		return false, err
	}
	if content {
		was := text
		text = first(op.Replace, "content")
		// As on creation, categories alone cannot supply the post. One
		// that is its hashtags alone already reads as no text in source,
		// and an app sends that back.
		if strings.TrimSpace(was) != "" && empty(app.Edit{Title: e.Title, Text: text}) {
			return false, invalid(noContent)
		}
	}
	if replace {
		words = categories(op.Replace)
	}
	if dropAll {
		words = nil
	}
	e.Text, _, err = render.AddLineTags(text, e.Font, append(words, add...), c.tags)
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
		plain := slices.DeleteFunc(list, func(v micropub.Value) bool {
			_, html := v.(micropub.HTML)
			return html
		})
		if len(plain) == 0 {
			delete(props, key)
		} else {
			props[key] = plain
		}
	}
}
