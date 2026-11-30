// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package maths_test

import (
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/divbast/pisati/internal/maths"
)

func TestAllowListRefusesForeignMarkup(t *testing.T) {
	tests := map[string]struct {
		mathml string
		// names is what the error must name.
		names string
	}{
		"script":                  {`<math><script/></math>`, `"script"`},
		"an event handler":        {`<math><mi onclick="x">a</mi></math>`, `"onclick"`},
		"a style":                 {`<math><mi style="x">a</mi></math>`, `"style"`},
		"a link":                  {`<math><a href="x">a</a></math>`, `"a"`},
		"annotation-xml":          {`<math><annotation-xml encoding="text/html"><img/></annotation-xml></math>`, `"annotation-xml"`},
		"svg":                     {`<svg/>`, `"svg"`},
		"an image in text":        {`<math><mtext><img src="x"/></mtext></math>`, `"img"`},
		"xlink":                   {`<math><mi xlink:href="x">a</mi></math>`, `"href"`},
		"a span of another class": {`<math><mtext><span class="x">a</span></mtext></math>`, `"span"`},
		"a display that is a url": {`<math display="javascript:">x</math>`, `"display"`},
		"a span outside mtext":    {`<math><mrow><span class="tml-eqn"></span></mrow></math>`, `"span"`},
		"a span with text":        {`<math><mtext><span class="tml-eqn">a</span></mtext></math>`, `"span"`},
		"a span with a child":     {`<math><mtext><span class="tml-eqn"><mi>a</mi></span></mtext></math>`, `"span"`},
		"a span with an id":       {`<math><mtext><span class="tml-eqn" id="x"></span></mtext></math>`, `"span"`},
		"a span inside a span": {
			`<math><mtext><span class="tml-eqn"><span class="tml-eqn"></span></span></mtext></math>`, `"span"`,
		},
		"an html annotation":         {`<math><semantics><mi>a</mi><annotation encoding="text/html">x</annotation></semantics></math>`, `"encoding"`},
		"an annotation, no encoding": {`<math><semantics><mi>a</mi><annotation>x</annotation></semantics></math>`, `"annotation"`},
		"an annotation with markup": {
			`<math><semantics><mi>a</mi><annotation encoding="application/x-tex"><mi>x</mi></annotation></semantics></math>`, `"annotation"`,
		},
		"an annotation outside semantics":    {`<math><annotation encoding="application/x-tex">x</annotation></math>`, `"annotation"`},
		"math in math":                       {`<math><mrow><math></math></mrow></math>`, `"math"`},
		"a root that is not math":            {`<mrow></mrow>`, `"mrow"`},
		"two roots":                          {`<math></math><math></math>`, `"math"`},
		"text after the root":                {`<math></math>x`, `text`},
		"text before the root":               {`x<math></math>`, `text`},
		"nothing":                            {``, `math`},
		"a comment":                          {`<math><!-- x --></math>`, `comment`},
		"a processing instruction":           {`<?xml version="1.0"?><math></math>`, `instruction`},
		"a doctype":                          {`<!DOCTYPE math><math></math>`, `directive`},
		"an html entity":                     {`<math><mtext>&nbsp;</mtext></math>`, ``},
		"unclosed":                           {`<math><mi>`, ``},
		"mismatched":                         {`<math><mi></mo></math>`, ``},
		"a namespace":                        {`<math xmlns="http://www.w3.org/1998/Math/MathML"></math>`, `namespace`},
		"a prefixed element":                 {`<m:math></m:math>`, `"math"`},
		"a repeated attribute":               {`<math><mi mathvariant="normal" mathvariant="normal">a</mi></math>`, `"mathvariant"`},
		"an attribute on the wrong element":  {`<math><mi linethickness="1px">a</mi></math>`, `"linethickness"`},
		"a mathvariant other than normal":    {`<math><mi mathvariant="bold">a</mi></math>`, `"mathvariant"`},
		"a negative width":                   {`<math><mspace width="-1em"></mspace></math>`, `"width"`},
		"a width with a url":                 {`<math><mspace width="url(x)"></mspace></math>`, `"width"`},
		"a colour with a quote":              {`<math><mi mathcolor="red;x">a</mi></math>`, `"mathcolor"`},
		"a colour too long":                  {`<math><mi mathcolor="#123456789">a</mi></math>`, `"mathcolor"`},
		"a boolean that is not one":          {`<math><mo stretchy="yes">a</mo></math>`, `"stretchy"`},
		"a dir that is not one":              {`<math dir="auto"></math>`, `"dir"`},
		"a form that is not one":             {`<math><mo form="x">a</mo></math>`, `"form"`},
		"a notation that is not Temml's":     {`<math><menclose notation="box x"></menclose></math>`, `"notation"`},
		"an empty notation":                  {`<math><menclose notation=""></menclose></math>`, `"notation"`},
		"a scriptlevel that is not a number": {`<math><mi scriptlevel="x">a</mi></math>`, `"scriptlevel"`},
		"a span of zero columns":             {`<math><mtable><mtr><mtd columnspan="0"></mtd></mtr></mtable></math>`, `"columnspan"`},
		"maction":                            {`<math><maction actiontype="toggle"></maction></math>`, `"maction"`},
		"an id":                              {`<math><mtr id="x"></mtr></math>`, `"id"`},
		"a voffset above 20em":               {`<math><mpadded voffset="20.5em"></mpadded></math>`, `"voffset"`},
		"a voffset below -20em":              {`<math><mpadded voffset="-100000em"></mpadded></math>`, `"voffset"`},
		"a voffset below -200pt":             {`<math><mpadded voffset="-99626.401pt"></mpadded></math>`, `"voffset"`},
		"a voffset above 200pt":              {`<math><mspace voffset="200.01pt"></mspace></math>`, `"voffset"`},
		"a voffset in ex":                    {`<math><mpadded voffset="1ex"></mpadded></math>`, `"voffset"`},
		"a voffset in percent":               {`<math><mpadded voffset="-50000%"></mpadded></math>`, `"voffset"`},
		"a voffset with no unit":             {`<math><mpadded voffset="-100000"></mpadded></math>`, `"voffset"`},
		"nested voffsets past 20em": {
			`<math><mpadded voffset="-10em"><mrow><mpadded voffset="10.001em"></mpadded></mrow></mpadded></math>`, `"voffset"`,
		},
		"nested voffsets past 200pt": {
			`<math><mpadded voffset="100pt"><mpadded voffset="-100.01pt"></mpadded></mpadded></math>`, `"voffset"`,
		},
		"nested voffsets past the cap in em and pt": {
			`<math><mpadded voffset="-10em"><mspace voffset="100.1pt"></mspace></mpadded></math>`, `"voffset"`,
		},
		"a voffset past the cap in a larger font": {
			`<math><mstyle mathsize="2em"><mpadded voffset="-10.5em"></mpadded></mstyle></math>`, `"voffset"`,
		},
		"a mathsize above 20em":   {`<math><mstyle mathsize="20.5em"></mstyle></math>`, `"mathsize"`},
		"a mathsize above 200pt":  {`<math><mstyle mathsize="201pt"></mstyle></math>`, `"mathsize"`},
		"a mathsize above 2000%":  {`<math><mstyle mathsize="2001%"></mstyle></math>`, `"mathsize"`},
		"a mathsize in px":        {`<math><mstyle mathsize="16px"></mstyle></math>`, `"mathsize"`},
		"a mathsize with no unit": {`<math><mstyle mathsize="100"></mstyle></math>`, `"mathsize"`},
		"nested mathsizes past 20 times": {
			`<math><mstyle mathsize="5em"><mstyle mathsize="5em"></mstyle></mstyle></math>`, `"mathsize"`,
		},
		"a negative scriptlevel": {`<math><mstyle scriptlevel="-100"></mstyle></math>`, `"scriptlevel"`},
		"an href on mrow":        {`<math><mrow href="javascript:x"></mrow></math>`, `"href"`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := maths.Check(tt.mathml)
			if !errors.Is(err, maths.ErrUnchecked) || got != "" {
				t.Fatalf("got (%q, %v), want ErrUnchecked", got, err)
			}
			if !strings.Contains(err.Error(), tt.names) {
				t.Errorf("%q does not name %s", err, tt.names)
			}
		})
	}
}

func TestAllowListNeverNamesText(t *testing.T) {
	_, err := maths.Check(`<math><mtext>secret words</mtext><img/></math>`)
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("got %v", err)
	}
	_, err = maths.Check(`<math><mi mathcolor="secret words">a</mi></math>`)
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("got %v", err)
	}
}

func TestAllowListCutsLongNames(t *testing.T) {
	_, err := maths.Check("<math><" + strings.Repeat("a", 100) + "/></math>")
	if !errors.Is(err, maths.ErrUnchecked) || !strings.Contains(err.Error(), `"`+strings.Repeat("a", 64)+`…"`) {
		t.Errorf("got %v, want the name cut to 64 bytes", err)
	}
}

func TestAllowListAcceptsCorpus(t *testing.T) {
	for _, l := range corpus(t) {
		if refusedInCorpus(l.span.TeX) {
			continue
		}
		g := golden(t, l.n)
		got, err := maths.Check(g)
		if err != nil || got != g {
			t.Errorf("%d %q: got (%q, %v), want it unchanged", l.n, l.span.TeX, got, err)
		}
	}
}

func TestAllowListKeeps(t *testing.T) {
	tests := map[string]struct{ in, want string }{
		"an equation number": {
			`<math><mtext><span class="tml-eqn"></span></mtext></math>`,
			`<math><mtext><span class="tml-eqn"></span></mtext></math>`,
		},
		"a self-closed element is written open": {`<math><mspace width="1em"/></math>`, `<math><mspace width="1em"></mspace></math>`},
		"classes not Temml's are dropped": {
			`<math><mi class="x tml-prime  y m-bold">a</mi></math>`, `<math><mi class="tml-prime m-bold">a</mi></math>`,
		},
		"a class of none of them is dropped": {`<math><mi class="x">a</mi></math>`, `<math><mi>a</mi></math>`},
		"text is escaped":                    {`<math><mtext>&lt;a&gt; &amp; "'</mtext></math>`, `<math><mtext>&lt;a&gt; &amp; &#34;&#39;</mtext></math>`},
		"text and CDATA join":                {`<math><mtext>a<![CDATA[b]]>c</mtext></math>`, `<math><mtext>abc</mtext></math>`},
		"CDATA is text":                      {`<math><mtext><![CDATA[<b>]]></mtext></math>`, `<math><mtext>&lt;b&gt;</mtext></math>`},
		"every attribute kind": {
			`<math display="inline" dir="rtl"><mstyle displaystyle="true" scriptlevel="+1" mathsize="100%" mathbackground="#FFF">` +
				`<mo fence="true" form="infix" largeop="false" lspace=".5em" rspace="0" maxsize="2em" minsize="1em" movablelimits="false" separator="false" stretchy="true" symmetric="false" accent="true">x</mo>` +
				`<munderover accent="true" accentunder="false"></munderover><mfrac linethickness="0px"></mfrac>` +
				`<mpadded width="1em" height="1ex" depth="2pt" lspace="3px" voffset="-0.5em"></mpadded>` +
				`<mpadded voffset="-20em"></mpadded><mpadded voffset="20em"></mpadded><mspace voffset="-200pt"></mspace>` +
				`<mspace voffset="200pt"></mspace><mpadded voffset="0em"></mpadded>` +
				`<mpadded voffset="-10em"><mrow><mpadded voffset="10em"></mpadded></mrow></mpadded>` +
				`<mpadded voffset="-100pt"><mpadded voffset="-10em"></mpadded></mpadded>` +
				`<mpadded voffset="-19em"><mpadded voffset="5pt"><mpadded voffset="5pt"></mpadded></mpadded></mpadded>` +
				`<mstyle mathsize="2em"><mpadded voffset="-10em"></mpadded><mstyle mathsize="50%"><mpadded voffset="20em"></mpadded></mstyle></mstyle>` +
				`<mstyle mathsize="20em"></mstyle><mstyle mathsize="200pt"></mstyle><mstyle mathsize="2000%"></mstyle>` +
				`<mstyle mathsize="4em"><mstyle mathsize="500%"></mstyle></mstyle><mstyle scriptlevel="2"></mstyle>` +
				`<mtable><mtr><mtd columnspan="2" rowspan="3"></mtd></mtr></mtable>` +
				`<menclose notation="updiagonalstrike downdiagonalstrike"></menclose>` +
				`<semantics><mi mathvariant="normal" mathcolor="Red">a</mi><annotation encoding="application/x-tex">a</annotation></semantics>` +
				`</mstyle></math>`, "",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			want := tt.want
			if want == "" {
				want = tt.in
			}
			got, err := maths.Check(tt.in)
			if err != nil || got != want {
				t.Errorf("got (%q, %v), want %q", got, err, want)
			}
		})
	}
}

// attributes returns every attribute in mathml, which must be
// well-formed.
func attributes(t *testing.T, mathml string) []xml.Attr {
	t.Helper()
	d := xml.NewDecoder(strings.NewReader(mathml))
	var attrs []xml.Attr
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return attrs
		}
		if err != nil {
			t.Fatalf("%q is not well-formed: %v", mathml, err)
		}
		if se, ok := tok.(xml.StartElement); ok {
			attrs = append(attrs, se.Attr...)
		}
	}
}

func FuzzCheck(f *testing.F) {
	for _, l := range corpus(f) {
		if !refusedInCorpus(l.span.TeX) {
			f.Add(golden(f, l.n))
		}
	}
	for _, s := range []string{
		`<math><script/></math>`, `<math><mi onclick="x">a</mi></math>`, `<math><mtext><span class="tml-eqn"></span></mtext></math>`,
		`<math><mi mathcolor="red">&lt;script&gt;</mi></math>`, `<math><mtext><![CDATA[</math><script>]]></mtext></math>`,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, in string) {
		out, err := maths.Check(in)
		if err != nil {
			if !errors.Is(err, maths.ErrUnchecked) || out != "" {
				t.Fatalf("got (%q, %v)", out, err)
			}
			return
		}
		again, err := maths.Check(out)
		if err != nil || again != out {
			t.Fatalf("%q checks as %q, which checks as (%q, %v)", in, out, again, err)
		}
		if strings.Contains(out, "<script") {
			t.Fatalf("%q holds <script", out)
		}
		for _, a := range attributes(t, out) {
			if strings.HasPrefix(strings.ToLower(a.Name.Local), "on") || a.Name.Local == "style" ||
				strings.Contains(strings.ToLower(a.Value), "javascript:") {
				t.Fatalf("%q holds the attribute %s=%q", out, a.Name.Local, a.Value)
			}
		}
	})
}
