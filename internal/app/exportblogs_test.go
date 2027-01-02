// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// exportedBlog is blog.json as the tests read it, strictly.
type exportedBlog struct {
	Name         string    `json:"name"`
	PublicID     string    `json:"public_id"`
	Title        string    `json:"title"`
	Description  string    `json:"description"`
	Visibility   string    `json:"visibility"`
	Format       string    `json:"format"`
	Lang         string    `json:"lang"`
	Dir          string    `json:"dir"`
	TimeZone     string    `json:"time_zone"`
	Maths        string    `json:"maths"`
	Signature    string    `json:"signature"`
	Accent       int       `json:"accent"`
	Width        string    `json:"width"`
	Scheme       string    `json:"scheme"`
	Verification string    `json:"verification"`
	Created      time.Time `json:"created"`
	Feed         string    `json:"feed_content"`
	// Gopher is what Gopher adds: the writer's switch, on or off.
	Gopher string `json:"gopher"`
	// Handle, Followers and Blocked are what federation adds: the blog's
	// address on the fediverse, "" for a blog not on it, and the handles
	// of the accounts that follow it and of those it blocked.
	Handle    string   `json:"fediverse_handle"`
	Followers []string `json:"followers"`
	Blocked   []string `json:"blocked"`
	// Newsletter is what mail adds: the blog's newsletter settings.
	Newsletter exportedNewsletter `json:"newsletter"`
}

// blogOfZip returns the blog.json at name in u, decoded strictly.
func (u unzipped) blogOfZip(t *testing.T, name string) exportedBlog {
	t.Helper()
	d := json.NewDecoder(bytes.NewReader(u.files[name]))
	d.DisallowUnknownFields()
	var b exportedBlog
	if err := d.Decode(&b); err != nil {
		t.Fatalf("%s does not decode strictly: %v\n%s", name, err, u.files[name])
	}
	if d.More() {
		t.Fatalf("%s holds more than one document", name)
	}
	return b
}

// frontMatterKeys are the keys of a post file's front matter, in order.
var frontMatterKeys = []string{
	"title", "slug", "kind", "state", "date", "published", "tags", "lang", "dir", "font", "likes", "boosts",
}

// postFile is a post's file of an export as the tests read it: its front
// matter's values by key, each read as YAML 1.2 and as JSON alike, and
// the text after it.
type postFile struct {
	values map[string]any
	text   string
}

// readPostFile reads the post file name of u: a block between two ---
// lines, one key a line in frontMatterKeys' order, each value read both
// with a minimal YAML 1.2 reader of the forms JSON writes and as a JSON
// value, the two failing the test unless they agree; then a blank line
// and the text.
func readPostFile(t *testing.T, u unzipped, name string) postFile {
	t.Helper()
	raw := string(u.files[name])
	rest, ok := strings.CutPrefix(raw, "---\n")
	if !ok {
		t.Fatalf("%s does not start with a --- line:\n%s", name, raw)
	}
	block, text, ok := strings.Cut(rest, "\n---\n\n")
	if !ok {
		t.Fatalf("%s has no --- line and blank line after its front matter:\n%s", name, raw)
	}
	lines := strings.Split(block, "\n")
	f := postFile{values: map[string]any{}, text: text}
	keys := make([]string, 0, len(lines))
	for _, line := range lines {
		key, value, ok := strings.Cut(line, ": ")
		if !ok || key == "" || strings.Trim(key, "abcdefghijklmnopqrstuvwxyz") != "" {
			t.Fatalf("%s: the front matter's line %q is not a key and a value", name, line)
		}
		var fromJSON any
		if err := json.Unmarshal([]byte(value), &fromJSON); err != nil {
			t.Fatalf("%s: %s's value %q is not a JSON value: %v", name, key, value, err)
		}
		fromYAML, err := yamlValue(value)
		if err != nil {
			t.Fatalf("%s: %s's value %q is not read as YAML 1.2: %v", name, key, value, err)
		}
		if again, err := json.Marshal(fromJSON); err != nil || !bytes.Equal(again, fromYAML) {
			t.Fatalf("%s: %s reads as %s in YAML and %s in JSON (%v)", name, key, fromYAML, again, err)
		}
		keys = append(keys, key)
		f.values[key] = fromJSON
	}
	if !slices.Equal(keys, frontMatterKeys) {
		t.Fatalf("%s: the front matter's keys are %q, want %q", name, keys, frontMatterKeys)
	}
	return f
}

// yamlError is a value the minimal YAML reader refuses.
type yamlError string

func (e yamlError) Error() string { return string(e) }

// yamlValue reads s as a YAML 1.2 flow value of the forms a JSON writer
// makes: null, a double-quoted scalar, or a flow sequence of them, and
// returns what it read written again as JSON, so that it compares with
// what a JSON reader reads. It refuses any other form, and any character
// YAML does not allow unescaped.
func yamlValue(s string) ([]byte, error) {
	for _, r := range s {
		if !yamlPrintable(r) {
			return nil, yamlError("the value holds " + strconv.QuoteRune(r) + ", which YAML needs escaped")
		}
	}
	switch {
	case s == "null":
		return []byte("null"), nil
	case yamlInteger(s):
		return []byte(s), nil
	case strings.HasPrefix(s, `"`):
		v, rest, err := yamlQuoted(s)
		if err == nil && rest != "" {
			err = yamlError("something follows the quoted scalar")
		}
		if err != nil {
			return nil, err
		}
		return json.Marshal(v)
	case strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]"):
		inner := strings.TrimSpace(s[1 : len(s)-1])
		out := []string{}
		for inner != "" {
			v, rest, err := yamlQuoted(inner)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
			rest = strings.TrimLeft(rest, " ")
			if rest == "" {
				break
			}
			after, ok := strings.CutPrefix(rest, ",")
			if !ok {
				return nil, yamlError("the sequence's items are not separated by commas")
			}
			inner = strings.TrimLeft(after, " ")
			if inner == "" {
				return nil, yamlError("the sequence ends in a comma")
			}
		}
		return json.Marshal(out)
	}
	return nil, yamlError("not a form a JSON writer makes")
}

// yamlInteger reports whether s is a YAML 1.2 integer in the form JSON
// writes: digits, with no sign, no leading zero and no point.
func yamlInteger(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == "" && (s == "0" || s[0] != '0')
}

// yamlPrintable reports whether YAML 1.2 allows r unescaped (its
// c-printable).
func yamlPrintable(r rune) bool {
	return r == '\t' || r == '\n' || r == '\r' || (r >= 0x20 && r <= 0x7E) || r == 0x85 ||
		(r >= 0xA0 && r <= 0xD7FF) || (r >= 0xE000 && r <= 0xFFFD) || (r >= 0x10000 && r <= 0x10FFFF)
}

// yamlEscapes are YAML 1.2's one-character escapes in a double-quoted
// scalar.
var yamlEscapes = map[byte]rune{
	'0': 0, 'a': '\a', 'b': '\b', 't': '\t', '\t': '\t', 'n': '\n', 'v': '\v', 'f': '\f', 'r': '\r', 'e': 0x1B,
	' ': ' ', '"': '"', '/': '/', '\\': '\\', 'N': 0x85, '_': 0xA0, 'L': 0x2028, 'P': 0x2029,
}

// yamlQuoted reads the double-quoted scalar s starts with, by YAML 1.2's
// rules, and returns it and what follows it.
func yamlQuoted(s string) (string, string, error) {
	if !strings.HasPrefix(s, `"`) {
		return "", "", yamlError("not a double-quoted scalar")
	}
	var b strings.Builder
	for i := 1; i < len(s); {
		c := s[i]
		switch c {
		case '"':
			return b.String(), s[i+1:], nil
		case '\\':
			if i+1 >= len(s) {
				return "", "", yamlError("an escape at the end")
			}
			e := s[i+1]
			if r, ok := yamlEscapes[e]; ok {
				b.WriteRune(r)
				i += 2
				continue
			}
			// YAML's \xXX, \uXXXX and \UXXXXXXXX each name a character
			// by its code point, as Go's \u00XX, \uXXXX and \UXXXXXXXX do.
			digits := map[byte]int{'x': 2, 'u': 4, 'U': 8}[e]
			if digits == 0 || i+2+digits > len(s) {
				return "", "", yamlError("an escape YAML does not have")
			}
			hexDigits := s[i+2 : i+2+digits]
			goEscape := map[byte]string{'x': `\u00`, 'u': `\u`, 'U': `\U`}[e] + hexDigits
			r, err := strconv.Unquote(`"` + goEscape + `"`)
			if err != nil || strings.ContainsAny(hexDigits, `"\`) {
				return "", "", yamlError("an escape that is not a character")
			}
			b.WriteString(r)
			i += 2 + digits
		default:
			b.WriteByte(c)
			i++
		}
	}
	return "", "", yamlError("a quoted scalar never closed")
}

// withPhrase returns f with raw typed as the password a password blog's
// readers type.
func withPhrase(f app.SettingsForm, raw string) app.SettingsForm {
	f.Password = raw
	return f
}

// TestExportZipHoldsBlogs: the export holds, beside account.json and
// README.md, the folder blogs, with a folder for each of the account's
// blogs: blog.json, its settings without its password, decoding strictly;
// style.css, its CSS as written, for a blog that has any; and a Markdown
// file in posts or pages for every post and page in every state, named by
// its slug, starting with its front matter, which reads alike as YAML
// 1.2 and as JSON values, a title of quotes, a colon, a hash, an emoji
// and Persian text kept whole, then a blank line and the working copy's
// text. Nothing of the blog's password, the share link, an older
// revision or another account is in the zip's bytes.
func TestExportZipHoldsBlogs(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newShareWorld(t)
	w.perAccount(t, "2")
	alice := w.writer(t, "alice", account.RoleUser)
	notes, err := w.blogs.Make(t.Context(), w.sess(t, alice), "notes")
	if err != nil {
		t.Fatalf("Make: %v", err)
	}
	const readersPhrase = "the readers' long passphrase"
	settings := validForm()
	settings.Title = `Notes: "mine" #1 🙂 یادداشت` + "\u200c" + `ها`
	settings.Visibility = "password"
	settings = withPhrase(settings, readersPhrase)
	if err := w.blogs.SaveSettings(t.Context(), w.sess(t, alice), notes.PublicID, settings); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	const css = "p { color: red }\n/* the notes' own look */\n"
	if err := w.blogs.SaveCSS(t.Context(), w.sess(t, alice), notes.PublicID, css); err != nil {
		t.Fatalf("SaveCSS: %v", err)
	}

	// Newsletter settings that are not the defaults, so that the export is
	// proved to carry the blog's own.
	exec(t, w.s, `UPDATE blogs SET mail_on = 1, mail_format = 'text', mail_length = 'excerpt', mail_hold_minutes = 30,
		mail_postal = '1 Example Road, Town' WHERE id = ?`, int64(notes.ID))

	// A draft whose saved revision is not its working copy, with a share
	// link.
	const title = `He said "hi": #1 🙂 سلام <b>&</b>` + "\uFFFE"
	older := "an older revision " + rand.Text()
	oldTag := "Old" + rand.Text()
	draft := w.create(t, alice, titled(title, older+" #"+oldTag), app.HowSave)
	// The working copy's tags, not the saved revision's, are the ones its
	// file gives, as its text holds them: #Garden, and #Moss, written
	// twice, once.
	working := "The working copy #Garden\n\nwith a second line, 🙂 and سلام. #Moss and #moss\n"
	w.saved(t, alice, draft, 1, titled(title, working), app.HowAutosave)
	issued := w.share(t, alice, draft)
	// A published post, with a date its writer gave and two tags.
	dated := titled("Published", "Out now #Go #birds")
	dated.Date = formDate("2026-01-02T03:04")
	published := w.create(t, alice, dated, app.HowPublish)
	// A post scheduled for later.
	later := titled("Later", "Not yet")
	later.Date = formDate("2099-01-01T00:00")
	scheduled := w.create(t, alice, later, app.HowPublish)
	// A page.
	about := titled("About", "About me")
	about.Kind, about.Menu = post.KindPage, "1"
	page := w.create(t, alice, about, app.HowPublish)
	inNotes, res, err := created(w.posts.Create(t.Context(), w.sess(t, alice), notes.PublicID, newKey(t),
		titled("In notes", "A note"), app.HowSave))
	if err != nil {
		t.Fatalf("Create in notes: %v", err)
	}
	wantSaved(t, "Create in notes", res, 1)

	bob := w.writer(t, "bob", account.RoleUser)
	bobs := "bob's own words " + rand.Text()
	w.create(t, bob, text(bobs), app.HowSave)

	e, err := w.accounts.Export(t.Context(), w.sess(t, alice))
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	u := unzip(t, e)
	slug := func(id account.PublicID) string { return w.row(t, id).slug }
	if got := slug(published); got != "published" {
		t.Fatalf("the published post's slug is %q, want published", got)
	}
	want := []string{
		"account.json", "README.md", "blogs/",
		"blogs/alice/blog.json",
		"blogs/alice/posts/" + slug(draft) + ".md",
		"blogs/alice/posts/published.md",
		"blogs/alice/posts/" + slug(scheduled) + ".md",
		"blogs/alice/pages/" + slug(page) + ".md",
		"blogs/notes/blog.json",
		"blogs/notes/style.css",
		"blogs/notes/posts/" + slug(inNotes) + ".md",
	}
	if !slices.Equal(u.names, want) {
		t.Fatalf("the zip holds\n%q\nwant\n%q", u.names, want)
	}

	if got := string(u.files["blogs/notes/style.css"]); got != css {
		t.Errorf("style.css holds %q, want the CSS as written, %q", got, css)
	}
	nb := u.blogOfZip(t, "blogs/notes/blog.json")
	var madeAt int64
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT created_at FROM blogs WHERE id = ?`, int64(notes.ID)).
		Scan(&madeAt); err != nil {
		t.Fatal(err)
	}
	made := time.UnixMilli(madeAt).UTC()
	wantNotes := exportedBlog{
		Name: "notes", PublicID: notes.PublicID.String(), Title: settings.Title, Description: "A *short* line",
		Visibility: "password", Format: "novel", Lang: "fa", Dir: "rtl", TimeZone: "Europe/Zagreb", Maths: "off",
		Signature: "With **love**", Accent: 120, Width: "wide", Scheme: "dark",
		Verification: "https://mastodon.example/@alice", Created: made, Feed: "full", Gopher: "on",
		Followers: []string{}, Blocked: []string{},
		Newsletter: exportedNewsletter{
			On: true, Format: "text", Content: "excerpt", HoldMinutes: 30, Postal: "1 Example Road, Town",
		},
	}
	wantExportedNotes(t, nb, wantNotes)
	if ab := u.blogOfZip(t, "blogs/alice/blog.json"); ab.Name != "alice" || ab.PublicID != alice.blog.PublicID.String() ||
		ab.Verification != "" || ab.Maths != "off" || ab.Accent != 250 {
		t.Errorf("alice's blog.json is %+v, want her own blog's, with no verification link", ab)
	}

	f := readPostFile(t, u, "blogs/alice/posts/"+slug(draft)+".md")
	wantValues := map[string]any{
		"title": title, "slug": slug(draft), "kind": "post", "state": "draft", "date": nil, "published": nil,
		"tags": []any{"Garden", "Moss"}, "lang": "en", "dir": "auto", "font": "serif", "likes": float64(0), "boosts": float64(0),
	}
	if !reflect.DeepEqual(f.values, wantValues) || f.text != working {
		t.Errorf("the draft's file is %#v with text %q, want %#v with the working copy %q", f.values, f.text, wantValues,
			working)
	}
	// The front matter is written with no HTML escaped, so that a tool
	// that reads it as text sees the title as written.
	if raw := u.files["blogs/alice/posts/"+slug(draft)+".md"]; !bytes.Contains(raw, []byte(`<b>&</b>`)) {
		t.Errorf("the draft's file holds its title with HTML escaped:\n%s", raw)
	}
	f = readPostFile(t, u, "blogs/alice/posts/published.md")
	first := w.now().UTC().Format(time.RFC3339Nano)
	if want := (map[string]any{
		"title": "Published", "slug": "published", "kind": "post", "state": "published", "date": "2026-01-02T03:04:00Z",
		"published": first, "tags": []any{"Go", "birds"}, "lang": "en", "dir": "auto", "font": "serif", "likes": float64(0), "boosts": float64(0),
	}); !reflect.DeepEqual(f.values, want) || f.text != "Out now #Go #birds" {
		t.Errorf("the published post's file is %#v, %q; want %#v", f.values, f.text, want)
	}
	f = readPostFile(t, u, "blogs/alice/posts/"+slug(scheduled)+".md")
	if f.values["state"] != "scheduled" || f.values["date"] != "2099-01-01T00:00:00Z" || f.values["published"] != nil {
		t.Errorf("the scheduled post's front matter is %#v", f.values)
	}
	f = readPostFile(t, u, "blogs/alice/pages/"+slug(page)+".md")
	if f.values["kind"] != "page" || f.values["state"] != "published" || f.text != "About me" {
		t.Errorf("the page's file is %#v, %q", f.values, f.text)
	}
	f = readPostFile(t, u, "blogs/notes/posts/"+slug(inNotes)+".md")
	if f.values["title"] != "In notes" || f.values["state"] != "draft" || f.text != "A note" {
		t.Errorf("the note's file is %#v, %q", f.values, f.text)
	}

	var hash string
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT password_hash FROM blogs WHERE id = ?`, int64(notes.ID)).
		Scan(&hash); err != nil {
		t.Fatal(err)
	}
	digest := issued.Token.Digest()
	secrets := [][]byte{
		[]byte(readersPhrase), []byte(hash), []byte(issued.Token.Reveal()), []byte(older), []byte(oldTag), []byte(bobs),
		[]byte(bob.acct.PublicID.String()), []byte(bob.blog.PublicID.String()),
	}
	secrets = append(secrets, encodings(digest[:])...)
	wantExportKeepsSecrets(t, u, hash, secrets)
}

// wantExportedNotes fails t unless the notes blog's blog.json, nb, was
// made at want's time, in UTC, and is otherwise want.
func wantExportedNotes(t *testing.T, nb, want exportedBlog) {
	t.Helper()
	made := want.Created
	if !nb.Created.Equal(made) || nb.Created.Location() != time.UTC {
		t.Errorf("notes was made at %v, want %v in UTC", nb.Created, made)
	}
	nb.Created = made
	if !reflect.DeepEqual(nb, want) {
		t.Errorf("notes' blog.json is\n%+v\nwant\n%+v", nb, want)
	}
}

// wantExportKeepsSecrets fails t when the zip u holds any of secrets, or
// the salt or digest of the PHC string hash, each alone.
func wantExportKeepsSecrets(t *testing.T, u unzipped, hash string, secrets [][]byte) {
	t.Helper()
	// The hash's salt and digest, each alone.
	if parts := strings.Split(hash, "$"); len(parts) == 6 {
		secrets = append(secrets, []byte(parts[4]), []byte(parts[5]))
	} else {
		t.Fatalf("the blog's password hash has %d parts, want a PHC string's 6", len(parts))
	}
	for i, secret := range secrets {
		if len(secret) == 0 {
			t.Fatalf("secret number %d is empty, which proves nothing", i+1)
		}
		if bytes.Contains(u.raw, secret) {
			t.Errorf("the zip holds secret number %d of %d", i+1, len(secrets))
		}
	}
}

// TestExportRefusesAPathOutOfItsFolder: a slug or blog name changed in the
// database, outside Pisati, to one that would name a path outside its
// folder stops the zip's writing, with an error that does not repeat it,
// before any file is named by it: no file of the zip ever leaves its
// folder.
func TestExportRefusesAPathOutOfItsFolder(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	for _, c := range []struct {
		name, query, value string
	}{
		{"a slug that climbs", `UPDATE posts SET slug = ?`, "../evil"},
		{"a slug that is a climb alone", `UPDATE posts SET slug = ?`, ".."},
		{"a slug with a slash", `UPDATE posts SET slug = ?`, "evil/x"},
		{"a slug with a backslash", `UPDATE posts SET slug = ?`, `evil\x`},
		{"an empty slug", `UPDATE posts SET slug = ?`, ""},
		{"a blog name that climbs", `UPDATE blogs SET name = ?`, "../evil"},
		{"a blog name with a slash", `UPDATE blogs SET name = ?`, "evil/x"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newPostWorld(t)
			alice := w.writer(t, "alice", account.RoleUser)
			w.create(t, alice, titled("A post", "Its text"), app.HowSave)
			exec(t, w.s, c.query, c.value)
			e, err := w.accounts.Export(t.Context(), w.sess(t, alice))
			if err != nil {
				t.Fatalf("Export: %v", err)
			}
			var b bytes.Buffer
			err = e.WriteZip(t.Context(), &b, exportReadme)
			if err == nil {
				t.Fatal("WriteZip gave no error")
			}
			if c.value != "" && strings.Contains(err.Error(), c.value) {
				t.Errorf("the error %q repeats the path", err)
			}
			if bytes.Contains(b.Bytes(), []byte("evil")) || bytes.Contains(b.Bytes(), []byte("posts/.md")) {
				t.Error("the zip names the path")
			}
		})
	}
}

// heldWriter is a writer that, from its first write on, holds every write
// until release is closed, after telling held once.
type heldWriter struct {
	buf      bytes.Buffer
	held     chan struct{}
	release  chan struct{}
	heldOnce sync.Once
}

func (h *heldWriter) Write(p []byte) (int, error) {
	h.heldOnce.Do(func() { close(h.held) })
	<-h.release
	return h.buf.Write(p)
}

// TestExportStreamsBesideASave: while an export's zip is being written,
// held by a browser that reads slowly, a writer's save goes through at
// once, as the export reads its blogs in a read of its own that blocks
// no writer; and the export, once let go, holds the posts as they were
// when it began to read them.
func TestExportStreamsBesideASave(t *testing.T) {
	testtier.Slow(t)
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	// Enough text that the zip writes to the browser while it reads the
	// posts, past its buffer.
	long := strings.Repeat("A line of some length, so that the zip fills its buffer.\n", 200)
	var ids []account.PublicID
	for i := range 4 {
		ids = append(ids, w.create(t, alice, titled(fmt.Sprintf("Post %d", i), long), app.HowSave))
	}
	e, err := w.accounts.Export(t.Context(), w.sess(t, alice))
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	hw := &heldWriter{held: make(chan struct{}), release: make(chan struct{})}
	written := make(chan error, 1)
	go func() { written <- e.WriteZip(t.Context(), hw, exportReadme) }()
	select {
	case <-hw.held:
	case <-time.After(gateWait):
		t.Fatal("the export never wrote to the browser")
	}

	saved := make(chan error, 1)
	go func() {
		_, err := w.posts.Save(t.Context(), w.sess(t, alice), ids[3], 1, titled("Post 3", "Changed meanwhile"),
			app.HowAutosave)
		saved <- err
	}()
	waited := false
	select {
	case err := <-saved:
		if err != nil {
			t.Errorf("the save beside the export: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Error("the save beside the export waited for it")
		waited = true
	}
	close(hw.release)
	if err := <-written; err != nil {
		t.Fatalf("WriteZip: %v", err)
	}
	if waited {
		if err := <-saved; err != nil {
			t.Errorf("the save beside the export, once the export ended: %v", err)
		}
	}
	z, err := zip.NewReader(bytes.NewReader(hw.buf.Bytes()), int64(hw.buf.Len()))
	if err != nil {
		t.Fatalf("the export is not a zip: %v", err)
	}
	for _, f := range z.File {
		if !strings.HasSuffix(f.Name, "/post-3.md") {
			continue
		}
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(string(b), long) {
			t.Errorf("post-3.md holds %q, want its text as it was when the export began to read", b)
		}
		return
	}
	t.Error("the zip holds no post-3.md")
}

// TestExportKeepsThePublishedText: a post whose working copy differs from
// its public or its scheduled text also has that text in a second file,
// <slug>.published.md or <slug>.scheduled.md, whose front matter is that
// text's, in that state; a post whose working copy is its public text
// has no second file.
func TestExportKeepsThePublishedText(t *testing.T) {
	t.Parallel()
	w := newShareWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)

	changed := w.create(t, alice, titled("Out", "Out now #Go"), app.HowPublish)
	w.saved(t, alice, changed, 1, app.Edit{Date: post.NoDate{}, Title: "Out, edited", Text: "Edited since #Moss", Lang: "fa", Dir: render.DirRTL},
		app.HowAutosave)
	later := titled("Later", "Not yet #Soon")
	later.Date = formDate("2099-01-01T00:00")
	scheduled := w.create(t, alice, later, app.HowPublish)
	w.saved(t, alice, scheduled, 1, titled("Later", "Changed since"), app.HowAutosave)
	same := w.create(t, alice, titled("Same", "As published"), app.HowPublish)

	e, err := w.accounts.Export(t.Context(), w.sess(t, alice))
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	u := unzip(t, e)
	dir := "blogs/alice/posts/"
	slug := func(id account.PublicID) string { return w.row(t, id).slug }
	for _, name := range []string{
		slug(changed) + ".md", slug(changed) + ".published.md", slug(scheduled) + ".md",
		slug(scheduled) + ".scheduled.md", slug(same) + ".md",
	} {
		if _, ok := u.files[dir+name]; !ok {
			t.Errorf("the zip holds no %s; it holds %q", name, u.names)
		}
	}
	for _, name := range []string{slug(same) + ".published.md", slug(changed) + ".scheduled.md"} {
		if _, ok := u.files[dir+name]; ok {
			t.Errorf("the zip holds %s, whose text is the working copy's or none", name)
		}
	}

	pub := readPostFile(t, u, dir+slug(changed)+".published.md")
	if pub.text != "Out now #Go" || pub.values["title"] != "Out" || pub.values["state"] != "published" ||
		pub.values["lang"] != "en" || pub.values["dir"] != "auto" || !reflect.DeepEqual(pub.values["tags"], []any{"Go"}) {
		t.Errorf("the published file: %v, %q; want the public text, its title, language, direction and tags", pub.values,
			pub.text)
	}
	if work := readPostFile(t, u, dir+slug(changed)+".md"); work.text != "Edited since #Moss" ||
		!reflect.DeepEqual(work.values["tags"], []any{"Moss"}) {
		t.Errorf("the working copy's file: %v, %q", work.values, work.text)
	}
	sch := readPostFile(t, u, dir+slug(scheduled)+".scheduled.md")
	if sch.text != "Not yet #Soon" || sch.values["state"] != "scheduled" || sch.values["date"] != "2099-01-01T00:00:00Z" {
		t.Errorf("the scheduled file: %v, %q; want the scheduled text, scheduled for 2099-01-01", sch.values, sch.text)
	}
}

// TestExportNamesNoReservedWindowsFile: a slug Windows reserves as a
// device name (con, prn, aux, nul, com1 to com9, lpt1 to lpt9, with any
// extension) names its files with a hyphen after it, so the export
// unpacks on Windows; no other slug ends with a hyphen, so the names stay
// apart.
func TestExportNamesNoReservedWindowsFile(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newShareWorld(t)
	w.perAccount(t, "2")
	alice := w.writer(t, "alice", account.RoleUser)
	if _, err := w.blogs.Make(t.Context(), w.sess(t, alice), "lpt1"); err != nil {
		t.Fatalf("Make: %v", err)
	}
	for _, title := range []string{"Con", "nul", "COM1", "lpt9", "aux", "prn", "com10", "console"} {
		w.create(t, alice, titled(title, "Text of "+title), app.HowSave)
	}
	pub := w.create(t, alice, titled("Nul", "Public"), app.HowPublish)
	w.saved(t, alice, pub, 1, titled("Nul", "Changed"), app.HowAutosave)
	about := titled("Aux", "A page")
	about.Kind, about.Menu = post.KindPage, "1"
	w.create(t, alice, about, app.HowSave)

	e, err := w.accounts.Export(t.Context(), w.sess(t, alice))
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	u := unzip(t, e)
	dir := "blogs/alice/"
	for _, name := range []string{
		"posts/con-.md", "posts/nul-.md", "posts/com1-.md", "posts/lpt9-.md", "posts/aux-.md", "posts/prn-.md",
		"posts/com10.md", "posts/console.md", "posts/nul-2.md", "posts/nul-2.published.md", "pages/aux-2.md",
	} {
		if _, ok := u.files[dir+name]; !ok {
			t.Errorf("the zip holds no %s; it holds %q", name, u.names)
		}
	}
	if _, ok := u.files["blogs/lpt1-/blog.json"]; !ok {
		t.Errorf("the blog lpt1's folder is not lpt1-; the zip holds %q", u.names)
	}
	if f := readPostFile(t, u, dir+"posts/con-.md"); f.values["slug"] != "con" {
		t.Errorf("con-.md gives the slug %v, want con, the post's own", f.values["slug"])
	}
}

// TestExportHoldsFeedContent: each blog's blog.json says what its feeds
// hold, as its settings say.
func TestExportHoldsFeedContent(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	f := validForm()
	f.Feed = "excerpt"
	if err := w.blogs.SaveSettings(t.Context(), w.sess(t, alice), alice.blog.PublicID, f); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	e, err := w.accounts.Export(t.Context(), w.sess(t, alice))
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if got := unzip(t, e).blogOfZip(t, "blogs/alice/blog.json").Feed; got != "excerpt" {
		t.Errorf("blog.json's feed_content is %q, want excerpt", got)
	}
}

// TestExportHoldsGopher: blog.json holds the writer's Gopher switch, on
// for a new blog and off once they turn it off.
func TestExportHoldsGopher(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	w.perAccount(t, "2")
	alice := w.writer(t, "alice", account.RoleUser)
	if _, err := w.blogs.Make(t.Context(), w.sess(t, alice), "notes"); err != nil {
		t.Fatalf("Make: %v", err)
	}
	f := validForm()
	f.Gopher = blog.GopherOff
	if err := w.blogs.SaveSettings(t.Context(), w.sess(t, alice), alice.blog.PublicID, f); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	e, err := w.accounts.Export(t.Context(), w.sess(t, alice))
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	u := unzip(t, e)
	for name, want := range map[string]string{"blogs/alice/blog.json": "off", "blogs/notes/blog.json": "on"} {
		if got := u.blogOfZip(t, name).Gopher; got != want {
			t.Errorf("%s's gopher is %q, want %s", name, got, want)
		}
	}
}

// stage3Stores are the tables stage 3's migration made, and why the
// export holds none of them: a table that a later migration makes must
// be named here, or in the export, so that none is forgotten.
var stage3Stores = map[string]string{
	"blog_unlocks":     "a reader's unlock of a password blog, held as a digest of a token in the reader's browser",
	"search_docs":      "the plain text of each post, made from the post, which the export holds",
	"search_words":     "an index over search_docs, made from it, holding no text of its own",
	"search_trigram":   "an index over search_docs, made from it, holding no text of its own",
	"search_state":     "the versions the indexes were made with, which belong to the site",
	"site_settings":    "the site's own name, description and switches, which are no account's",
	"blogs":            "a blog's feed_content, which the export holds in blog.json",
	"posts":            "a post's ordering column, made from its dates",
	"revisions":        "when a render was drawn again, which the export does not hold",
	"post_tags":        "an index over a tag's posts, which the export holds in each post's file",
	"goose_db_version": "the schema's versions",
}

// stage4Stores are the tables stage 4's migration made, with the same
// duty as stage3Stores: each is named, so that none is forgotten. This
// test holds that the export names none of them as it stands, and a table
// the export comes to hold leaves the list.
var stage4Stores = map[string]string{
	"federation_domains": "the operator's lists of servers, which are the site's and no account's",
	"local_actors":       "the key pair an account's blog signs with, which the export never holds",
	"remote_actors":      "the accounts of other servers the site has heard of, which are no account's",
	"remote_hosts":       "the servers the site sends to, with whether they answer, which are the site's",
	"followers":          "who follows a blog, which the export is to hold as handles when it holds federation",
	"blog_blocks":        "the accounts a blog blocked, which the export is to hold when it holds federation",
	"reactions":          "who liked or boosted a post, which the export holds as counts alone, when it holds federation",
	"post_mentions":      "the mentions found in a post, made from its text, which the export holds",
	"outbox":             "the activities waiting to be sent, which are in flight and no part of an export",
	"outbox_inboxes":     "the inboxes an activity is still to reach, which are in flight and no part of an export",
}

// stage5Stores are the tables stage 5's migration made or made again,
// with the same duty as stage3Stores: each is named, so that none is
// forgotten, and a table the export comes to hold leaves the list.
var stage5Stores = map[string]string{
	"mail_key":           "the key mail's lookups and unsubscribe links are made under, which the export never holds",
	"account_addresses":  "an account's address, which the export holds as its email",
	"address_changes":    "a change of an account's address in flight, which is no part of an export",
	"reset_tokens":       "a digest of a reset link's token, which the export never holds",
	"subscribers":        "a blog's subscribers, whose confirmed ones the export holds as subscribers.csv",
	"blog_reply_to":      "a blog's reply-to address, which the export holds in blog.json when confirmed",
	"mail_windows":       "the windows that limit mail, under keyed hashes, which are the site's",
	"admin_messages":     "the site's admin messages, which are no account's",
	"mailings":           "a newsletter's state and counts, which are in flight and no part of an export",
	"mailing_recipients": "who a mailing is still to reach, which is in flight and no part of an export",
	"mail_outbox":        "the account mail waiting to be sent, which is in flight and no part of an export",
	"security_events":    "the security log, made again with mail's kinds, which the export holds as it did",
	"notices":            "the notices, made again with mail's kind, which the export holds as it did",
	"notice_dismissals":  "which sessions dismissed a notice, made again beside notices, which the export holds as it did",
}

// stage7aStores are the tables the admin panel's migration made or made
// again, with the same duty as stage3Stores.
var stage7aStores = map[string]string{
	"fed_reports":      "the reports other servers sent of a blog, which are the site's moderation and no part of an export",
	"fed_report_posts": "the posts a report names, which go with the report",
	"admin_history":    "the record of the changes the site's admins made, which is the site's and no account's",
	"site_pages":       "the site's About and Privacy pages, which are no account's",
	"security_events":  "the security log, made again with the panel's kind and actor, which the export holds as it did",
	"mail_outbox":      "the account mail waiting to be sent, made again with the panel's kinds, which is in flight",
}

// stage7bStores are the tables the API's migration made or made again,
// with the same duty as stage3Stores.
var stage7bStores = map[string]string{
	"api_tokens":      "an account's personal tokens, which the export is to list by name, scopes, blogs and dates, and never by digest",
	"api_token_blogs": "the blogs a token is limited to, which the export is to list with the token",
	"security_events": "the security log, made again with the tokens' kinds, which the export holds as it did",
	"mail_outbox":     "the account mail waiting to be sent, made again with the tokens' kind, which is in flight",
}

// TestExportHoldsEverythingStage3Stores: the export's blogs carry their
// feed content; nothing else stage 3 stores is the writer's, so that the
// export holds no unlock, no search document and none of the site's own
// settings. stage3Stores names each table, so that a later migration's
// table makes this test fail until it says whether it is exported.
func TestExportHoldsEverythingStage3Stores(t *testing.T) {
	t.Parallel()
	w := newSearchWorld(t)
	alice := w.blogOf(t, "alice", "blog")
	w.settle(t, alice, func(f *app.SettingsForm) { f.Feed = "excerpt" })
	id, _ := w.publish(t, alice, titled("A post", "Notes on a topic"))
	w.indexed(t, id)
	exec(t, w.s, `INSERT INTO blog_unlocks (token_hash, blog_id, created_at, expires_at)
		VALUES (randomblob(32), ?, 1, 2)`, alice.blog.ID)
	const siteName, siteDescription = "Marker site name", "Marker site description"
	exec(t, w.s, `UPDATE site_settings SET site_name = '`+siteName+`', site_description = '`+siteDescription+`'`)

	// Every table is named, or a later migration made one. The editor
	// migration adds only columns: account.json holds users.editor and
	// posts.rich only tracks whether a post's working copy had a rich save.
	// The one after it makes the security log's table again, and adds
	// users.log_acknowledged, a mark on the log's head.
	if got := count(t, w.s, `SELECT max(version_id) FROM goose_db_version`); got != 12 {
		t.Fatalf("the schema is at version %d, and this test knows the schema 12: name each table of the later "+
			"migrations in stage3Stores, with why the export holds it or not", got)
	}
	for name := range stage3Stores {
		if n := count(t, w.s, `SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name = ?`, name); n != 1 {
			t.Errorf("stage3Stores names %s, which is no table", name)
		}
	}
	for name := range stage4Stores {
		if n := count(t, w.s, `SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name = ?`, name); n != 1 {
			t.Errorf("stage4Stores names %s, which is no table", name)
		}
	}
	for name := range stage5Stores {
		if n := count(t, w.s, `SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name = ?`, name); n != 1 {
			t.Errorf("stage5Stores names %s, which is no table", name)
		}
	}
	// App approval codes are temporary credentials and belong in no export.
	if n := count(t, w.s, `SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name = 'app_codes'`); n != 1 {
		t.Fatal("no app_codes table")
	}
	for name := range stage7bStores {
		if n := count(t, w.s, `SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name = ?`, name); n != 1 {
			t.Errorf("stage7bStores names %s, which is no table", name)
		}
	}
	for name := range stage7aStores {
		if n := count(t, w.s, `SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name = ?`, name); n != 1 {
			t.Errorf("stage7aStores names %s, which is no table", name)
		}
	}

	e, err := w.accounts.Export(t.Context(), w.sess(t, alice))
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	u := unzip(t, e)
	if got := u.blogOfZip(t, "blogs/alice/blog.json").Feed; got != "excerpt" {
		t.Errorf("blog.json's feed_content is %q, want excerpt", got)
	}
	var hash []byte
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT token_hash FROM blog_unlocks`).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	for what, marker := range map[string][]byte{
		"the unlock's digest": hash, "its hex": fmt.Appendf(nil, "%x", hash),
		"the site's name": []byte(siteName), "the site's description": []byte(siteDescription),
	} {
		if bytes.Contains(u.raw, marker) {
			t.Errorf("the export holds %s", what)
		}
	}
	for _, name := range u.names {
		if strings.Contains(name, "search") || strings.Contains(name, "unlock") {
			t.Errorf("the export holds the file %s", name)
		}
	}
}
