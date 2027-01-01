// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/micropub"
)

const noContent = "The post has no title and no text"

func first(p micropub.Properties, k string) string {
	if len(p[k]) == 0 {
		return ""
	}
	var s string
	switch v := p[k][0].(type) {
	case micropub.Text:
		s = string(v)
	case micropub.HTML:
		s = string(v)
	}
	if k == "content" {
		// A form sends CR LF line breaks, which would hide a last line of
		// hashtags until the post is stored.
		return post.LineFeeds(s)
	}
	return s
}

func categories(p micropub.Properties) []string {
	var out []string
	for _, v := range p["category"] {
		if t, ok := v.(micropub.Text); ok {
			out = append(out, string(t))
		}
	}
	return out
}

func (c mpCall) tags(text string, font render.Font) ([]string, error) {
	tags, err := c.d.Tags(text, font, c.blog.Maths)
	if errors.Is(err, render.ErrTextTooLong) {
		return nil, &app.InvalidError{Field: app.FieldText, Reason: app.TooLong}
	}
	if errors.Is(err, render.ErrTooDeep) {
		return nil, fmt.Errorf("%w: %w", &app.InvalidError{Field: app.FieldText, Reason: app.Malformed}, err)
	}
	if err != nil {
		return nil, err
	}
	out := make([]string, len(tags))
	for i, t := range tags {
		out[i] = t.Written()
	}
	return out, nil
}

// time.Parse also accepts one-digit hours, comma fractions and offsets
// such as +24:00 or +01:60. Check the wire form before parsing the instant.
var zonedDate = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}[Tt][0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?([Zz]|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)

func setDate(e *app.Edit, value string) error {
	if zonedDate.MatchString(value) {
		at, err := time.Parse(time.RFC3339, strings.ToUpper(value))
		if err != nil {
			return &app.InvalidError{Field: app.FieldDate, Reason: app.Malformed}
		}

		e.Date = post.NewAt(at)
		return nil
	}
	if len(value) == len(time.DateOnly) {
		value += "T00:00"
	}
	date, err := app.FormDate(value)
	if err == nil {
		e.Date = date
	}
	return err
}

func empty(e app.Edit) bool {
	return strings.TrimSpace(e.Title) == "" && strings.TrimSpace(e.Text) == ""
}

func (c mpCall) create(ctx context.Context, w http.ResponseWriter, op micropub.Create) error {
	dropUnsupported(op.Props)
	if op.Type != "h-entry" {
		return invalid("Only h-entry posts can be made")
	}
	h := app.HowPublish
	if first(op.Props, "post-status") == "draft" || !c.may(apitoken.ActCreate) {
		h = app.HowSave
	}
	if !c.may(h.CreateAction()) {
		return &app.ForbiddenError{}
	}
	e := app.Edit{Title: first(op.Props, "name"), Text: first(op.Props, "content"), Font: render.FontSerif, Lang: c.blog.Lang, Dir: c.blog.Dir, Kind: post.KindPost}
	if empty(e) {
		return invalid(noContent)
	}
	if slugs := op.Commands["mp-slug"]; len(slugs) > 0 {
		e.Slug = slugs[0]
	}
	if err := setDate(&e, first(op.Props, "published")); err != nil {
		return err
	}
	text, _, err := render.AddLineTags(e.Text, e.Font, categories(op.Props), c.tags)
	if err != nil {
		return err
	}
	e.Text = text
	made, err := c.d.Posts.Create(ctx, c.caller, c.blog.PublicID, app.CreateKey{}, e, h)
	if err != nil {
		return err
	}
	// The post is stored. An error now would have the app send it again,
	// so a failed read answers the address that always names the post.
	at := c.d.Base.String() + c.draftPrefix() + made.ID.String()
	if v, err := c.read(ctx, made.ID, h.CreateAction()); err != nil {
		id, _ := httpx.RequestIDFrom(ctx)
		c.d.Log.ErrorContext(ctx, "a post made by a writing app cannot be read back", "request_id", id, "error", err)
	} else {
		at = c.location(v)
	}
	w.Header().Set("Location", at)
	w.WriteHeader(http.StatusCreated)
	return nil
}
