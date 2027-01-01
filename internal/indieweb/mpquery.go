// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/micropub"
)

func (c mpCall) query(w http.ResponseWriter, r *http.Request) error {
	q, err := micropub.ParseQuery(r.URL.Query())
	if err != nil {
		return err
	}
	var data []byte
	switch q := q.(type) {
	case micropub.ConfigQuery:
		data, err = (micropub.Config{Queries: []string{"config", "source", "syndicate-to"}, PostTypes: []micropub.PostType{{Type: "h-entry", Name: "Post"}}}).JSON()
	case micropub.SyndicateToQuery:
		data = micropub.SyndicateToJSON()
	case micropub.SourceQuery:
		data, err = c.source(r.Context(), q)
	default:
		panic("unknown Micropub query")
	}
	if err != nil {
		return err
	}
	var escaped bytes.Buffer
	json.HTMLEscape(&escaped, data)
	answer(w, http.StatusOK, escaped.Bytes())
	return nil
}

func (c mpCall) source(ctx context.Context, q micropub.SourceQuery) ([]byte, error) {
	act := apitoken.ActRead
	if !c.may(act) {
		act = apitoken.ActUpdate
	}
	id, err := c.resolve(ctx, q.URL, act)
	if err != nil {
		return nil, err
	}
	v, err := c.read(ctx, id, act)
	if err != nil {
		return nil, err
	}
	// The final line of hashtags is the categories alone, so that an app
	// sending back the text does not bring back one it removed.
	text, words, err := render.SplitTags(v.Copy.Text, v.Copy.Font, c.tags)
	if err != nil {
		return nil, err
	}
	tags := make([]string, 0, len(words))
	for _, word := range words {
		tags = append(tags, strings.TrimPrefix(word, "#"))
	}
	status := "published"
	if _, draft := v.Post.State.(post.Draft); draft {
		status = "draft"
	}
	props := map[string][]string{"content": {text}, "category": tags, "mp-slug": {v.Copy.Slug}, "post-status": {status}}
	if v.Copy.Title != "" {
		props["name"] = []string{v.Copy.Title}
	}
	date, ok := v.Post.Date.Time()
	if !ok {
		date, ok = v.Post.FirstPublic.Time()
	}
	if ok {
		props["published"] = []string{date.UTC().Format(time.RFC3339)}
	}
	for k := range props {
		if len(q.Properties) > 0 && !slices.Contains(q.Properties, k) {
			delete(props, k)
		}
	}
	return (micropub.Source{Type: "h-entry", Props: props}).JSON()
}
