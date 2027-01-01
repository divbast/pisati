// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"bytes"
	"flag"
	"image/color"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/boombuler/barcode/qr"
	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/web"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// updateGolden rewrites the golden files from what the code draws now:
// go test ./internal/web -run TestQRSVG -args -update-golden.
var updateGolden = flag.Bool("update-golden", false, "rewrite the golden files from what the code draws now")

// qrGolden is the golden file of the QR code of fixedURI.
const qrGolden = "testdata/qr-otpauth.svg"

// quietZone is the light border, in modules, every QR code needs around
// it for a reader to find it.
const quietZone = 4

// fixedURI returns an otpauth URI that is the same on every run: of a
// key of fixed bytes, for alice at blog.example.org.
func fixedURI(t testing.TB) string {
	t.Helper()
	var b [20]byte
	for i := range b {
		b[i] = byte(7*i + 1)
	}
	k, err := auth.NewTOTPKey(b)
	if err != nil {
		t.Fatal(err)
	}
	return auth.OTPAuthURI(k, "blog.example.org", "alice")
}

// drawn returns what qrSVG draws for content, rendered, failing the test
// on an error.
func drawn(t testing.TB, content string) []byte {
	t.Helper()
	c, err := web.QRSVG(msg.English, content)
	if err != nil {
		t.Fatalf("qrSVG: %v", err)
	}
	var b bytes.Buffer
	if err := c(t.Context(), &b); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return b.Bytes()
}

// module is one module of a QR code, by its column and row.
type module struct{ x, y int }

// darkModules returns the dark modules of qr.Encode's code for content at
// level M, each moved by the quiet zone, as the drawing places them, and
// the side of the drawing, the code's and the zone's together.
func darkModules(t testing.TB, content string) (map[module]bool, int) {
	t.Helper()
	code, err := qr.Encode(content, qr.M, qr.Auto)
	if err != nil {
		t.Fatalf("qr.Encode: %v", err)
	}
	b := code.Bounds()
	if b.Dx() != b.Dy() || b.Min.X != 0 || b.Min.Y != 0 {
		t.Fatalf("qr.Encode's code has the bounds %v, not a square from 0, 0", b)
	}
	dark := map[module]bool{}
	for y := range b.Dy() {
		for x := range b.Dx() {
			if gray, ok := color.GrayModel.Convert(code.At(x, y)).(color.Gray); !ok || gray.Y < 128 {
				dark[module{x + quietZone, y + quietZone}] = true
			}
		}
	}
	return dark, b.Dx() + 2*quietZone
}

// runPath is one run of dark modules as the path draws it: from its
// left, on its row, as wide as the run, one module high.
var runPath = regexp.MustCompile(`M(\d+) (\d+)h(\d+)v1h-(\d+)z`)

// svgOf returns the one svg element of rendered, parsed as a browser
// parses a page, failing the test unless rendered is that element alone,
// holding a rect and a path and nothing else.
func svgOf(t testing.TB, rendered []byte) (svg, rect, path *html.Node) {
	t.Helper()
	doc, err := html.Parse(bytes.NewReader(rendered))
	if err != nil {
		t.Fatalf("html.Parse: %v", err)
	}
	svgs := all(doc, "svg")
	if len(svgs) != 1 {
		t.Fatalf("%d svg elements, want 1:\n%s", len(svgs), rendered)
	}
	svg = svgs[0]
	var children []*html.Node
	for c := range svg.ChildNodes() {
		if c.Type == html.ElementNode {
			children = append(children, c)
		}
	}
	if len(children) != 2 || children[0].Data != "rect" || children[1].Data != "path" {
		t.Fatalf("the svg holds %d elements, want a rect and then a path:\n%s", len(children), rendered)
	}
	return svg, children[0], children[1]
}

// paintedModules returns the modules d paints, and fails the test unless
// d is runs of dark modules alone, none painted twice.
func paintedModules(t testing.TB, d string) map[module]bool {
	t.Helper()
	if rest := runPath.ReplaceAllString(d, ""); rest != "" {
		t.Fatalf("the path holds %q beside its runs", rest)
	}
	painted := map[module]bool{}
	for _, m := range runPath.FindAllStringSubmatch(d, -1) {
		x, y, width := number(t, m[1]), number(t, m[2]), number(t, m[3])
		if back := number(t, m[4]); back != width || width < 1 {
			t.Fatalf("the run %q is not one module high and %d wide", m[0], width)
		}
		for i := range width {
			if painted[module{x + i, y}] {
				t.Fatalf("the module %d, %d is painted twice", x+i, y)
			}
			painted[module{x + i, y}] = true
		}
	}
	return painted
}

// number returns the number s spells, failing the test unless it is one.
func number(t testing.TB, s string) int {
	t.Helper()
	n, err := strconv.Atoi(s)
	if err != nil {
		t.Fatalf("the path holds %q, which is no number: %v", s, err)
	}
	return n
}

// wantGrid fails the test unless rendered draws exactly content's dark
// modules, at level M, inside a quiet zone of 4 modules, on a light
// square the drawing's side.
func wantGrid(t testing.TB, content string, rendered []byte) {
	t.Helper()
	dark, side := darkModules(t, content)
	svg, rect, path := svgOf(t, rendered)
	s := strconv.Itoa(side)
	for _, want := range []struct {
		n         *html.Node
		key, want string
	}{
		{svg, "viewBox", "0 0 " + s + " " + s},
		{rect, "width", s},
		{rect, "height", s},
		{rect, "fill", "#fff"},
		{path, "fill", "#000"},
	} {
		if got, _ := attr(want.n, want.key); got != want.want {
			t.Errorf("%s's %s = %q, want %q", want.n.Data, want.key, got, want.want)
		}
	}
	d, _ := attr(path, "d")
	painted := paintedModules(t, d)
	for m := range dark {
		if !painted[m] {
			t.Errorf("the dark module %d, %d is not painted", m.x, m.y)
		}
	}
	for m := range painted {
		if !dark[m] {
			t.Errorf("the module %d, %d is painted, and qr.Encode's is light", m.x, m.y)
		}
	}
}

func TestQRSVG(t *testing.T) {
	t.Parallel()
	uri := fixedURI(t)
	got := drawn(t, uri)
	if *updateGolden {
		if err := os.WriteFile(qrGolden, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(qrGolden)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("qrSVG draws, for the fixed URI:\n%s\nwant %s:\n%s", got, qrGolden, want)
	}
	wantGrid(t, uri, got)

	svg, rect, path := svgOf(t, got)
	for name, want := range map[string]string{"role": "img", "aria-label": "QR code for your authenticator app"} {
		if v, _ := attr(svg, name); v != want {
			t.Errorf("svg's %s = %q, want %q", name, v, want)
		}
	}
	// It is drawn with presentation attributes alone: no style, which the
	// page's policy refuses, no script, and nothing it loads from
	// anywhere.
	for _, n := range []*html.Node{svg, rect, path} {
		for _, a := range n.Attr {
			external := strings.Contains(a.Val, "//") && a.Key != "xmlns"
			if a.Key == "style" || strings.HasPrefix(a.Key, "on") || strings.Contains(a.Key, "href") ||
				strings.Contains(a.Val, "url(") || external {
				t.Errorf("%s has the attribute %s=%q", n.Data, a.Key, a.Val)
			}
		}
	}
	for _, tag := range []string{"script", "style", "image", "use", "foreignObject", "a"} {
		if found := all(svg, tag); len(found) > 0 {
			t.Errorf("the drawing holds a %s element", tag)
		}
	}
}

// TestQRSVGRefusesWhatNoQRCodeHolds: content past what a QR code holds at
// level M is an error, which never repeats the content: an otpauth URI
// holds the key.
func TestQRSVGRefusesWhatNoQRCodeHolds(t *testing.T) {
	t.Parallel()
	content := "otpauth://totp/x?secret=" + strings.Repeat("A", 4000)
	c, err := web.QRSVG(msg.English, content)
	if err == nil || c != nil {
		t.Fatalf("qrSVG of %d bytes = a drawing (%t), %v; want no drawing and an error", len(content), c != nil, err)
	}
	if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "AAAA") {
		t.Errorf("qrSVG's error repeats the content: %v", err)
	}
}

// FuzzQRSVG: whatever the content, qrSVG draws exactly the dark modules
// of qr.Encode's code at level M, or refuses it as qr.Encode does.
func FuzzQRSVG(f *testing.F) {
	f.Add(fixedURI(f))
	f.Add("")
	f.Add("12345")
	f.Add("HELLO WORLD")
	f.Add("otpauth://totp/blog.example.org:%C3%A9?secret=ABC")
	f.Fuzz(func(t *testing.T, content string) {
		c, err := web.QRSVG(msg.English, content)
		if _, encErr := qr.Encode(content, qr.M, qr.Auto); (err == nil) != (encErr == nil) {
			t.Fatalf("qrSVG's error %v, qr.Encode's %v: want both or neither", err, encErr)
		}
		if err != nil {
			return
		}
		var b bytes.Buffer
		if err := c(t.Context(), &b); err != nil {
			t.Fatalf("Render: %v", err)
		}
		wantGrid(t, content, b.Bytes())
	})
}
