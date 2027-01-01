// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package importfile

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"
	"go.yaml.in/yaml/v4/plugin/loaderlimits"

	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
)

var (
	errAlias        = errors.New("front matter holds an alias")
	errNotText      = errors.New("it is not text")
	errUnknownValue = errors.New("it is not one of the values the editor offers")
	errDateForm     = errors.New("it is not a date in a form an import reads")
)

// split returns the front matter block at the top of text and the text
// after it. The block opens with a --- line, the first of text, and
// closes with the next --- or ... line; spaces and tabs may end either.
// One blank line after the closing line is not part of the text. opened
// is false for a text that does not start with a --- line, and closed is
// false for a block that never closes.
func split(text string) (block, body string, opened, closed bool) {
	first, _, _ := strings.Cut(text, "\n")
	if !isFence(first, "---") {
		return "", "", false, false
	}
	start := len(first) + 1
	for i := start; i < len(text); {
		line, next := text[i:], len(text)
		if end := strings.IndexByte(line, '\n'); end >= 0 {
			line, next = line[:end], i+end+1
		}
		if isFence(line, "---") || isFence(line, "...") {
			return text[start:i], strings.TrimPrefix(text[next:], "\n"), true, true
		}
		i = next
	}
	return "", "", true, false
}

// isFence reports whether line is fence, followed by spaces and tabs at
// most.
func isFence(line, fence string) bool {
	return strings.TrimRight(line, " \t") == fence
}

// parse returns the keys of the front matter block, as the file spelt
// them, with their values, and false for a block that is not front
// matter Read reads: one of more than MaxFrontMatter bytes, one that does
// not parse within the limits, one that is not a mapping, and one with a
// key that is not text, a key that repeats, in any case, or an alias. A
// block of white space alone holds no keys.
func parse(block string) (map[string]*yaml.Node, bool) {
	if len(block) > MaxFrontMatter {
		return nil, false
	}
	if strings.TrimSpace(block) == "" {
		return map[string]*yaml.Node{}, true
	}
	// The block is loaded as nodes, never into a Go map: yaml's own check
	// that a map's keys differ compares every pair of keys, so its cost
	// grows with the square of their count. The keys are checked here in
	// one pass instead.
	var doc yaml.Node
	limits := loaderlimits.New(loaderlimits.DepthValue(MaxDepth), loaderlimits.AliasFunc(noAlias))
	if err := yaml.Load([]byte(block), &doc, yaml.WithPlugin(limits)); err != nil || len(doc.Content) != 1 {
		return nil, false
	}
	m := doc.Content[0]
	if m.Kind != yaml.MappingNode || len(m.Content)%2 != 0 {
		return nil, false
	}
	keys := make(map[string]*yaml.Node, len(m.Content)/2)
	seen := make(map[string]bool, len(m.Content)/2)
	for i := 0; i < len(m.Content); i += 2 {
		k, v := m.Content[i], m.Content[i+1]
		// A key that is an alias, or a merge key, is no text key. Nodes
		// hold aliases unexpanded, so the limits' alias rule, which
		// judges expansions, never sees one: each value is walked for
		// them here, a walk the depth limit bounds.
		lower := strings.ToLower(k.Value)
		if k.Kind != yaml.ScalarNode || k.ShortTag() != "!!str" || seen[lower] || hasAlias(v) {
			return nil, false
		}
		seen[lower] = true
		keys[k.Value] = v
	}
	return keys, true
}

// noAlias refuses the first alias the parser expands. Loading into nodes
// expands none, so parse's own walk is what refuses an alias; this rule
// holds should the parser ever expand one.
func noAlias(aliasCount, _ int) error {
	if aliasCount > 0 {
		return errAlias
	}
	return nil
}

// hasAlias reports whether n or a node in it is an alias.
func hasAlias(n *yaml.Node) bool {
	return n.Kind == yaml.AliasNode || slices.ContainsFunc(n.Content, hasAlias)
}

// apply returns d with the values keys gives it, and what the writer is
// told: the keys nothing reads and the tags left out. A value its key
// does not take is a *RefusedError.
func apply(d Draft, keys map[string]*yaml.Node, tagsIn func(string, render.Font) ([]string, error)) (Draft, []Note, error) {
	r := reading{d: d}
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		if err := r.key(k, keys[k]); err != nil {
			return Draft{}, nil, err
		}
	}
	var leftOut []string
	if r.tags != nil {
		text, out, ok, err := addTags(r.d.Text, r.d.Font, r.tags, tagsIn)
		if err != nil {
			return Draft{}, nil, err
		}
		if !ok {
			r.unused = append(r.unused, r.tagsKey)
			slices.Sort(r.unused)
		}
		r.d.Text, leftOut = text, out
	}
	var notes []Note
	if len(r.unused) > 0 {
		notes = append(notes, KeysNotUsed{Keys: r.unused})
	}
	if len(leftOut) > 0 {
		notes = append(notes, TagsLeftOut{Tags: leftOut})
	}
	return r.d, notes, nil
}

// reading is a draft as its front matter's keys are read: the keys
// nothing reads, as the file spelt them, and the tags' value and key.
type reading struct {
	d       Draft
	unused  []string
	tags    *yaml.Node
	tagsKey string
}

// key reads the key k, in any case, and its value n.
func (r *reading) key(k string, n *yaml.Node) error {
	var err error
	switch key := strings.ToLower(k); key {
	case "title":
		r.d.Title, err = textValue(key, n)
	case "slug":
		var slug string
		if slug, err = textValue(key, n); slug != "" {
			r.d.Slug, r.d.SlugGiven = slug, true
		}
	case "lang":
		r.d.Lang, err = textValue(key, n)
	case "dir":
		r.d.Dir, err = closedValue(key, n, render.ParseDir)
	case "font":
		r.d.Font, err = closedValue(key, n, render.ParseFont)
	case "kind":
		r.d.Kind, err = closedValue(key, n, post.ParseKind)
	case "date":
		r.d.Date, err = dateValue(key, n)
	case "tags":
		r.tags, r.tagsKey = n, k
	case "state", "published", "likes", "boosts":
	default:
		r.unused = append(r.unused, k)
	}
	return err
}

// scalarText returns the text of n, a scalar as it was written, "" for
// a null, and false for any other node.
func scalarText(n *yaml.Node) (string, bool) {
	switch {
	case n.Kind != yaml.ScalarNode:
		return "", false
	case n.ShortTag() == "!!null":
		return "", true
	}
	return n.Value, true
}

// textValue returns the text of key's value n, refusing one that is not
// a scalar.
func textValue(key string, n *yaml.Node) (string, error) {
	s, ok := scalarText(n)
	if !ok {
		return "", &RefusedError{Why: RefusedValue, Key: key, Err: errNotText}
	}
	return s, nil
}

// closedValue returns the value of key that parse reads from n's text,
// the zero value for none, refusing text parse does not take.
func closedValue[T any](key string, n *yaml.Node, parse func(string) (T, bool)) (T, error) {
	var zero T
	s, err := textValue(key, n)
	if err != nil || s == "" {
		return zero, err
	}
	v, ok := parse(s)
	if !ok {
		return zero, &RefusedError{Why: RefusedValue, Key: key, Err: errUnknownValue}
	}
	return v, nil
}

// dateValue returns the date key's value n gives: post.NoDate for none,
// and otherwise a YAML timestamp, or text in RFC 3339, as 2006-01-02,
// 2006-01-02 15:04 or 2006-01-02 15:04:05, read as UTC, or as Jekyll
// writes it, 2006-01-02 15:04:05 -0700, as a post.At.
func dateValue(key string, n *yaml.Node) (post.DateGiven, error) {
	s, err := textValue(key, n)
	if err != nil || s == "" {
		return post.NoDate{}, err
	}
	if n.ShortTag() == "!!timestamp" {
		var t time.Time
		if n.Load(&t) == nil {
			return post.NewAt(t), nil
		}
	}
	for _, layout := range [...]string{
		time.RFC3339, time.DateOnly, "2006-01-02 15:04", time.DateTime, "2006-01-02 15:04:05 -0700",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return post.NewAt(t), nil
		}
	}
	return post.NoDate{}, &RefusedError{Why: RefusedValue, Key: key, Err: errDateForm}
}
