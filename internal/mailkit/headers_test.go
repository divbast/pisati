// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mailkit_test

import (
	"mime"
	"net/mail"
	"net/url"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/mailkit"
)

// TestListHeaders checks List-Id, List-Unsubscribe and the one-click
// form, and that a mail reader takes each List-Id back apart into the
// title and the list's id.
func TestListHeaders(t *testing.T) {
	cases := []struct{ name, want string }{
		{"My Blog", `"My Blog" <abc.list.blog.example>`},
		{`Say "hi" \ bye`, `"Say \"hi\" \\ bye" <abc.list.blog.example>`},
		{"", `<abc.list.blog.example>`},
		{"Café", `=?utf-8?q?Caf=C3=A9?= <abc.list.blog.example>`},
		{"日本語のブログ", `=?utf-8?q?=E6=97=A5=E6=9C=AC=E8=AA=9E=E3=81=AE=E3=83=96=E3=83=AD=E3=82=B0?= <abc.list.blog.example>`},
		{"Café <x>, \"y\"", `=?utf-8?q?Caf=C3=A9_=3Cx=3E=2C_=22y=22?= <abc.list.blog.example>`},
		{"tab\there", `=?utf-8?q?tab=09here?= <abc.list.blog.example>`},
		{"=?utf-8?q?x?=", `=?utf-8?q?=3D=3Futf-8=3Fq=3Fx=3F=3D?= <abc.list.blog.example>`},
		{"line\r\nBcc: x", `=?utf-8?q?line=0D=0ABcc=3A_x?= <abc.list.blog.example>`},
	}
	for _, c := range cases {
		got := mailkit.ListID(c.name, "abc", "blog.example")
		if got != c.want {
			t.Errorf("ListID(%q) = %s, want %s", c.name, got, c.want)
		}
		if strings.ContainsAny(got, "\r\n") {
			t.Errorf("ListID(%q) = %q holds a line break", c.name, got)
		}
	}

	// A mail reader decodes the phrase back to the title. List-Id shares
	// its phrase syntax with an address, so net/mail reads it once the
	// list's id, which ends the value, is given an @.
	const listID = " <abc.list.blog.example>"
	for _, title := range []string{
		"My Blog", `Say "hi" \ bye`, "Café", "日本語のブログ", "Café <x>, \"y\"",
		strings.Repeat("Ünïcödé ", 20) + "end", strings.Repeat("長", 60),
	} {
		got := mailkit.ListID(title, "abc", "blog.example")
		phrase, ok := strings.CutSuffix(got, listID)
		if !ok {
			t.Errorf("ListID(%q) = %s does not end in%s", title, got, listID)
			continue
		}
		addr, err := (&mail.AddressParser{WordDecoder: &mime.WordDecoder{}}).Parse(phrase + " <abc@list.blog.example>")
		if err != nil {
			t.Errorf("ListID(%q) = %s does not parse: %v", title, got, err)
			continue
		}
		if addr.Name != title {
			t.Errorf("ListID(%q) = %s reads back as %q", title, got, addr.Name)
		}
		for word := range strings.FieldsSeq(got) {
			if len(word) > 75 {
				t.Errorf("ListID(%q) holds the word %q of %d bytes, over 75", title, word, len(word))
			}
		}
	}

	if got, want := mailkit.ListUnsubscribe("https://blog.example/_/unsubscribe/tok"), "<https://blog.example/_/unsubscribe/tok>"; got != want {
		t.Errorf("ListUnsubscribe = %s, want %s", got, want)
	}
	if mailkit.OneClickPost != "List-Unsubscribe=One-Click" {
		t.Errorf("OneClickPost = %q", mailkit.OneClickPost)
	}

	oneClick := []struct {
		form string
		want bool
	}{
		{mailkit.OneClickPost, true},
		{"List-Unsubscribe=One-Click&other=1", true},
		{"", false},
		{"List-Unsubscribe=one-click", false},
		{"list-unsubscribe=One-Click", false},
		{"List-Unsubscribe=", false},
		{"List-Unsubscribe=One-Click+", false},
		{"Unsubscribe=One-Click", false},
		{mailkit.OneClickPost + "\r\n", true},
		{mailkit.OneClickPost + "\n", true},
		{mailkit.OneClickPost + "\r\n\r\n", false},
		{mailkit.OneClickPost + "\n\n", false},
		{mailkit.OneClickPost + "\r", false},
		{mailkit.OneClickPost + "\n\r", false},
		{"List-Unsubscribe=+One-Click", false},
		{mailkit.OneClickPost + "&" + mailkit.OneClickPost, false},
		{"List-Unsubscribe=Other&" + mailkit.OneClickPost, false},
	}
	for _, c := range oneClick {
		values, err := url.ParseQuery(c.form)
		if err != nil {
			t.Fatal(err)
		}
		if got := mailkit.IsOneClick(values); got != c.want {
			t.Errorf("IsOneClick(%q) = %v, want %v", c.form, got, c.want)
		}
	}
	if mailkit.IsOneClick(nil) {
		t.Error("IsOneClick(nil) = true, want false")
	}
}

// TestMessageID checks that a Message-ID writes its 16 bytes in base32
// and that a mail reader takes it as one.
func TestMessageID(t *testing.T) {
	var random [16]byte
	for i := range random {
		random[i] = byte(i * 17)
	}
	got := mailkit.MessageID(random, "blog.example")
	if want := "<AAISEM2EKVTHPCEZVK54ZXPO74@blog.example>"; got != want {
		t.Errorf("MessageID = %s, want %s", got, want)
	}
	h := mail.Header{"Message-Id": {got}}
	ids, err := h.AddressList("Message-Id")
	if err != nil || len(ids) != 1 || ids[0].Address != got[1:len(got)-1] {
		t.Errorf("MessageID %s does not read back as one msg-id: %v, %v", got, ids, err)
	}
	if other := mailkit.MessageID([16]byte{}, "blog.example"); other == got {
		t.Errorf("MessageID gives %s for two different inputs", got)
	}
}
