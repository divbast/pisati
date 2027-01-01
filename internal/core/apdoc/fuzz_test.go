// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package apdoc_test

import (
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/pisati-platform/pisati/internal/core/apdoc"
)

// FuzzContent checks that Content never panics, that it refuses only
// HTML nested too deep, that what it returns is valid UTF-8 holding only the kept elements, each with only its kept
// attributes, and that Content changes nothing in its own output.
func FuzzContent(f *testing.F) {
	for _, c := range contentCases() {
		f.Add(c.in)
	}
	f.Fuzz(func(t *testing.T, in string) {
		out, err := apdoc.Content(in)
		if err != nil {
			if !errors.Is(err, apdoc.ErrTooDeep) || out != "" {
				t.Fatalf("Content = %q, %v", out, err)
			}
			return
		}
		if !utf8.ValidString(out) {
			t.Fatalf("Content(%q) = %q, not UTF-8", in, out)
		}
		nodes, err := html.ParseFragment(strings.NewReader(out), &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body})
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range nodes {
			allowed(t, out, n)
		}
		again, err := apdoc.Content(out)
		if err != nil {
			t.Fatalf("Content of its own output: %v", err)
		}
		if again != out {
			t.Fatalf("Content(%q)\n     = %q\nagain = %q", in, out, again)
		}
	})
}

// allowed fails the test on an element or an attribute in n's tree that
// Content does not keep.
func allowed(t *testing.T, out string, n *html.Node) {
	t.Helper()
	switch n.Type {
	case html.TextNode:
	case html.ElementNode:
		if n.Namespace != "" || !slices.Contains(strings.Fields(apdoc.KeptElements), n.Data) {
			t.Fatalf("%q holds <%s %s>", out, n.Namespace, n.Data)
		}
		for _, a := range n.Attr {
			if !attrAllowed(n.Data, a) {
				t.Fatalf("%q holds <%s %s=%q>", out, n.Data, a.Key, a.Val)
			}
		}
	case html.ErrorNode, html.DocumentNode, html.CommentNode, html.DoctypeNode, html.RawNode:
		t.Fatalf("%q holds a node of type %d", out, n.Type)
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		allowed(t, out, c)
	}
}

// attrAllowed is the plan's attribute list.
func attrAllowed(el string, a html.Attribute) bool {
	if a.Namespace != "" {
		return false
	}
	switch {
	case el == "a" && a.Key == "href":
		u, err := url.Parse(a.Val)
		return err == nil && ((u.Scheme == "https" || u.Scheme == "http") && u.Host != "" || u.Scheme == "mailto")
	case el == "a" && a.Key == "class":
		for c := range strings.FieldsSeq(a.Val) {
			if !slices.Contains(strings.Fields(apdoc.LinkClasses), c) {
				return false
			}
		}
		return true
	case el == "span" && a.Key == "class":
		return true
	case el == "ol" && a.Key == "start":
		_, err := strconv.Atoi(a.Val)
		return err == nil
	}
	return false
}
