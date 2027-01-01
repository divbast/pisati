// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package maths_test

import (
	"testing"

	"github.com/pisati-platform/pisati/internal/maths"
)

func TestRestyle(t *testing.T) {
	tests := map[string]struct{ in, want string }{
		"colour":            {`<mi style="color:#ff0000;">x</mi>`, `<mi mathcolor="#ff0000">x</mi>`},
		"colour, short hex": {`<mi style="color:#0a0;">x</mi>`, `<mi mathcolor="#0a0">x</mi>`},
		"colour replaces":   {`<mi mathcolor="red" style="color:#00f">x</mi>`, `<mi mathcolor="#00f">x</mi>`},
		"colour undefined":  {`<mi style="color:undefined;">x</mi>`, `<mi>x</mi>`},
		"colour by name":    {`<mi style="color:red;">x</mi>`, `<mi>x</mi>`},
		"math-depth 0":      {`<mo style="math-depth:0;">→</mo>`, `<mo scriptlevel="0">→</mo>`},
		"math-depth 2":      {`<mfrac style="math-depth:2;"></mfrac>`, `<mfrac scriptlevel="2"></mfrac>`},
		"math-depth junk":   {`<mfrac style="math-depth:auto;"></mfrac>`, `<mfrac></mfrac>`},
		"display block math": {
			`<math display="block" class="tml-display" style="display:block math;"></math>`,
			`<math display="block" class="tml-display"></math>`,
		},
		"bold":         {`<mo style="font-weight:bold">+</mo>`, `<mo class="m-bold">+</mo>`},
		"bold, joined": {`<mi class="mathcal" style="font-weight:bold;">x</mi>`, `<mi class="mathcal m-bold">x</mi>`},
		"thin negative space": {
			`<mspace style="margin-left:-0.1667em;"></mspace>`, `<mspace class="m-neg-thin"></mspace>`,
		},
		"medium negative space": {
			`<mspace style="margin-left:-0.2222em;"></mspace>`, `<mspace class="m-neg-med"></mspace>`,
		},
		"thick negative space": {
			`<mspace style="margin-left:-0.2778em;"></mspace>`, `<mspace class="m-neg-thick"></mspace>`,
		},
		"other negative space": {`<mrow style="margin-left:-10000em;"></mrow>`, `<mrow></mrow>`},
		"cell padding 0": {
			`<mtd style="padding-left:0em;padding-right:0pt;"></mtd>`, `<mtd class="m-ps-0 m-pe-0"></mtd>`,
		},
		"cell padding 0, bare": {
			`<mtd style="padding-left:0;padding-right:0;"></mtd>`, `<mtd class="m-ps-0 m-pe-0"></mtd>`,
		},
		"cell padding of an array": {
			`<mtd style="padding-left:0.1389em;padding-right:0.1389em;"></mtd>`, `<mtd class="m-ps-arr m-pe-arr"></mtd>`,
		},
		"cell padding 1em": {
			`<mtd style="padding-left:1em;padding-right:1em;"></mtd>`, `<mtd class="m-ps-1em m-pe-1em"></mtd>`,
		},
		"cell padding of cases": {
			`<mtd style="padding-left:5.9776pt;padding-right:5.9776pt;"></mtd>`, `<mtd class="m-ps-cases m-pe-cases"></mtd>`,
		},
		"cell padding of another size": {
			`<mtd style="padding-left:0.25em;padding-right:0.4em;"></mtd>`, `<mtd></mtd>`,
		},
		"padding away from a cell": {`<mrow style="padding-left:1em;"></mrow>`, `<mrow></mrow>`},
		"rule at the end": {
			`<mtd style="padding-left:0pt;padding-right:5.9776pt;border-right:0.06em solid;"></mtd>`,
			`<mtd class="m-ps-0 m-pe-cases m-rule-end"></mtd>`,
		},
		"rule below": {
			`<mtd style="border-bottom:0.06em solid;padding-left:5.9776pt;padding-right:0pt;"></mtd>`,
			`<mtd class="m-ps-cases m-pe-0 m-rule-bottom"></mtd>`,
		},
		"full width table":     {`<mtable style="width:100%;"></mtable>`, `<mtable class="m-full"></mtable>`},
		"full width elsewhere": {`<mrow style="width:100%;"></mrow>`, `<mrow></mrow>`},
		"tag cell": {
			`<mtd style="padding:0;width:50%;padding-left:1em;padding-right:0em;"></mtd>`,
			`<mtd class="m-tag-cell m-ps-1em m-pe-0"></mtd>`,
		},
		"boxed": {
			`<mrow scriptlevel="0" style="padding:3pt;border:1px solid;"></mrow>`,
			`<mrow scriptlevel="0" class="m-boxed"></mrow>`,
		},
		"colorbox": {
			`<mrow mathbackground="yellow" style="padding:0.3em;"></mrow>`,
			`<mrow mathbackground="yellow" class="m-colorbox"></mrow>`,
		},
		"fcolorbox": {
			`<mrow style="padding:0.3em;border:0.0667em solid #ff0000;"></mrow>`, `<mrow class="m-fcolorbox"></mrow>`,
		},
		"cancelto line": {
			`<mrow style="color:undefined;left:0.1em;width:90%;"></mrow>`, `<mrow class="m-cancelto-line"></mrow>`,
		},
		"cancelto padding": {`<mrow style="padding:0.5ex 0.1em 0 0;"></mrow>`, `<mrow class="m-cancelto-pad"></mrow>`},
		"lap":              {`<mi style="position:absolute;right:0;bottom:0;">x</mi>`, `<mi class="m-lap">x</mi>`},
		"relative": {
			`<mpadded width="0.1px" style="position:relative;"></mpadded>`, `<mpadded width="0.1px" class="m-rel"></mpadded>`,
		},
		"flex": {
			`<mpadded style="display:flex;justify-content:center;"></mpadded>`, `<mpadded class="m-flex"></mpadded>`,
		},
		"the width pseudo-unit": {
			`<mpadded lspace="-1width" width="0.1px"></mpadded>`, `<mpadded width="0.1px"></mpadded>`,
		},
		"an lspace that is a length": {`<mpadded lspace="0.5em"></mpadded>`, `<mpadded lspace="0.5em"></mpadded>`},
		"mathvariant monospace":      {`<mtext mathvariant="monospace">a</mtext>`, `<mtext>a</mtext>`},
		"mathvariant italic":         {`<mo mathvariant="italic">x</mo>`, `<mo>x</mo>`},
		"mathvariant normal":         {`<mi mathvariant="normal">x</mi>`, `<mi mathvariant="normal">x</mi>`},
		"a negative height and a signed depth": {
			`<mpadded height="-0.2155em" depth="+0.2155em" voffset="-0.2155em"></mpadded>`,
			`<mpadded depth="0.2155em" voffset="-0.2155em"></mpadded>`,
		},
		"a negative depth": {`<mpadded height="1em" depth="-1em"></mpadded>`, `<mpadded height="1em"></mpadded>`},
		"anything else":    {`<mi style="transform:scaleX(-1);height:1em;font-size:9em">x</mi>`, `<mi>x</mi>`},
		"an empty style":   {`<mi style="">x</mi>`, `<mi>x</mi>`},
		"a declaration with no colon": {
			`<mi style="color;font-weight:bold">x</mi>`, `<mi class="m-bold">x</mi>`,
		},
		"a value with a line break and a tab": {
			`<mspace width="a&#xA;&#x9;b"></mspace>`, `<mspace width="a&#xA;&#x9;b"></mspace>`,
		},
		"case and spaces": {`<mi style=" Font-Weight : bold ; ">x</mi>`, `<mi class="m-bold">x</mi>`},
		"nested": {
			`<mrow style="color:#111"><mi style="color:#222">x</mi></mrow>`,
			`<mrow mathcolor="#111"><mi mathcolor="#222">x</mi></mrow>`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := maths.Restyle("<math>" + tt.in + "</math>")
			if err != nil {
				t.Fatal(err)
			}
			if want := "<math>" + tt.want + "</math>"; got != want {
				t.Errorf("\n got %s\nwant %s", got, want)
			}
		})
	}
	if _, err := maths.Restyle("<math><mi>"); err == nil {
		t.Error("MathML that is not well-formed restyled without an error")
	}
}
