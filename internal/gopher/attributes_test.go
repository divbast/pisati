// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gopher_test

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/divbast/pisati/internal/gopher"
)

// admin is a valid +ADMIN block's contents, changed at 10:15 UTC.
func admin() gopher.Admin {
	return gopher.Admin{
		Email:    "me@example.org",
		Modified: time.Date(2026, 12, 14, 21, 15, 0, 0, time.FixedZone("AEDT", 11*3600)),
	}
}

func TestEncodeAttributes(t *testing.T) {
	post := item(t, gopher.TypeText, "The Lighthouse Keeper", "/mia/lh")
	menu := item(t, gopher.TypeMenu, "Tags", "/mia/tags")
	full := gopher.Attributes{
		Item:     post,
		Admin:    admin(),
		Views:    []gopher.View{{Type: "Text/plain", Lang: "En_AU", Size: 700}},
		Abstract: "A keeper writes letters.\n\nTo nobody.",
	}
	named := admin()
	named.Name = "Mia Operator"
	tests := []struct {
		name string
		a    gopher.AttributeList
		ask  gopher.Ask
		want string
	}{
		{
			"every block",
			gopher.AttributeList{Of: []gopher.Attributes{full}},
			gopher.ItemAttributes{},
			"+INFO: 0The Lighthouse Keeper\t/mia/lh\texample.org\t70\t+\r\n" +
				"+ADMIN:\r\n" +
				" Admin: <me@example.org>\r\n" +
				" Mod-Date: <20261214101500>\r\n" +
				"+VIEWS:\r\n" +
				" Text/plain En_AU: <1k>\r\n" +
				"+ABSTRACT:\r\n" +
				" A keeper writes letters.\r\n" +
				" \r\n" +
				" To nobody.\r\n",
		},
		{
			"a menu, an admin's name, a view without a size, no abstract",
			gopher.AttributeList{Of: []gopher.Attributes{{
				Item: menu, Admin: named, Views: []gopher.View{{Type: "application/gopher-menu"}},
			}}},
			gopher.AllAttributes{},
			"+INFO: 1Tags\t/mia/tags\texample.org\t70\t+\r\n" +
				"+ADMIN:\r\n" +
				" Admin: Mia Operator <me@example.org>\r\n" +
				" Mod-Date: <20261214101500>\r\n" +
				"+VIEWS:\r\n" +
				" application/gopher-menu: \r\n",
		},
		{
			"named blocks: +INFO first, an unknown name ignored",
			gopher.AttributeList{Of: []gopher.Attributes{full}, Blocks: []string{"+ABSTRACT", "+SMELL"}},
			gopher.ItemAttributes{Blocks: []string{"+ABSTRACT", "+SMELL"}},
			"+INFO: 0The Lighthouse Keeper\t/mia/lh\texample.org\t70\t+\r\n" +
				"+ABSTRACT:\r\n" +
				" A keeper writes letters.\r\n" +
				" \r\n" +
				" To nobody.\r\n",
		},
		{
			"a size of 1025 bytes is 2k, a view of no language",
			gopher.AttributeList{Of: []gopher.Attributes{{
				Item: post, Admin: admin(), Views: []gopher.View{{Type: "Text/plain", Size: 1025}},
			}}, Blocks: []string{"+VIEWS"}},
			gopher.ItemAttributes{},
			"+INFO: 0The Lighthouse Keeper\t/mia/lh\texample.org\t70\t+\r\n" +
				"+VIEWS:\r\n" +
				" Text/plain: <2k>\r\n",
		},
		{
			"+ADMIN by name, for $",
			gopher.AttributeList{Of: []gopher.Attributes{full}, Blocks: []string{"+ADMIN"}},
			gopher.AllAttributes{Blocks: []string{"+ADMIN"}},
			"+INFO: 0The Lighthouse Keeper\t/mia/lh\texample.org\t70\t+\r\n" +
				"+ADMIN:\r\n Admin: <me@example.org>\r\n Mod-Date: <20261214101500>\r\n",
		},
		{
			"two items for $",
			gopher.AttributeList{Of: []gopher.Attributes{{Item: post, Admin: admin()}, {Item: menu, Admin: admin()}}},
			gopher.AllAttributes{},
			"+INFO: 0The Lighthouse Keeper\t/mia/lh\texample.org\t70\t+\r\n" +
				"+ADMIN:\r\n Admin: <me@example.org>\r\n Mod-Date: <20261214101500>\r\n" +
				"+INFO: 1Tags\t/mia/tags\texample.org\t70\t+\r\n" +
				"+ADMIN:\r\n Admin: <me@example.org>\r\n Mod-Date: <20261214101500>\r\n",
		},
		{"an empty menu's $", gopher.AttributeList{}, gopher.AllAttributes{}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := "+" + strconv.Itoa(len(tt.want)) + "\r\n" + tt.want
			if got := encode(t, tt.a, tt.ask); got != want {
				t.Errorf("Encode =\n%q\nwant\n%q", got, want)
			}
		})
	}
}

func TestEncodeAttributesRefuses(t *testing.T) {
	post := item(t, gopher.TypeText, "A", "/a")
	with := func(change func(*gopher.Attributes)) gopher.AttributeList {
		a := gopher.Attributes{Item: post, Admin: admin()}
		change(&a)
		return gopher.AttributeList{Of: []gopher.Attributes{a}}
	}
	tests := []struct {
		name string
		a    gopher.AttributeList
	}{
		{"zero item", with(func(a *gopher.Attributes) { a.Item = gopher.Item{} })},
		{"no email", with(func(a *gopher.Attributes) { a.Admin.Email = "" })},
		{"email with a bracket", with(func(a *gopher.Attributes) { a.Admin.Email = "a>b" })},
		{"email with a control", with(func(a *gopher.Attributes) { a.Admin.Email = "a\x1bb" })},
		{"name with a bracket", with(func(a *gopher.Attributes) { a.Admin.Name = "<a>" })},
		{"name with a line break", with(func(a *gopher.Attributes) { a.Admin.Name = "a\nb" })},
		{"no date", with(func(a *gopher.Attributes) { a.Admin.Modified = time.Time{} })},
		{"date past 9999", with(func(a *gopher.Attributes) { a.Admin.Modified = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC) })},
		{"view of no type", with(func(a *gopher.Attributes) { a.Views = []gopher.View{{}} })},
		{"view type with a space", with(func(a *gopher.Attributes) { a.Views = []gopher.View{{Type: "Text plain"}} })},
		{"view type with a colon", with(func(a *gopher.Attributes) { a.Views = []gopher.View{{Type: "Text:plain"}} })},
		{"language with a bracket", with(func(a *gopher.Attributes) { a.Views = []gopher.View{{Type: "Text/plain", Lang: "<En"}} })},
		{"negative size", with(func(a *gopher.Attributes) { a.Views = []gopher.View{{Type: "Text/plain", Size: -1}} })},
		{"abstract with a tab", with(func(a *gopher.Attributes) { a.Abstract = "a\tb" })},
		{"abstract with an escape", with(func(a *gopher.Attributes) { a.Abstract = "a\x1b" })},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if b, err := gopher.Encode(tt.a, gopher.ItemAttributes{}); !errors.Is(err, gopher.ErrAnswer) {
				t.Errorf("Encode = %q, %v, want ErrAnswer", b, err)
			}
		})
	}
}
