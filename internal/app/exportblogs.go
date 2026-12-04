// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/core/blog"
	"github.com/divbast/pisati/internal/core/post"
	"github.com/divbast/pisati/internal/core/render"
	"github.com/divbast/pisati/internal/store/storedb"
)

// The names of the blogs' part of an export.
const (
	// exportBlogsDir is the folder of an export that holds a folder for
	// each of the account's blogs, named by the blog's name.
	exportBlogsDir = "blogs/"
	// exportBlogName is a blog's settings, in its folder.
	exportBlogName = "blog.json"
	// exportCSSName is a blog's CSS as its writer wrote it, in its folder,
	// for a blog that has any.
	exportCSSName = "style.css"
	// exportPostsDir and exportPagesDir are the folders, in a blog's
	// folder, of its posts' files and its pages', each named by its slug
	// and ".md".
	exportPostsDir = "posts/"
	exportPagesDir = "pages/"
)

// exportFile is one file of an export: its path in the zip, its contents,
// and what an error calls it, label, or, for a blog's file, whose path
// holds its writer's words, "file of a blog".
type exportFile struct {
	name    string
	content []byte
	label   string
}

// called returns what an error calls f.
func (f exportFile) called() string {
	if f.label == "" {
		return "file of a blog"
	}
	return f.label
}

// postText is one text of a post as its export writes it: the working
// copy, or its public or scheduled revision; the state its front matter
// gives, the name its file's name ends with, its date, and its tags as
// found in its text.
type postText struct {
	title, body, font, lang, dir string
	state, ending                string
	date                         sql.NullInt64
	tags                         []string
}

// textTags returns the tags of the text body, in font font, in a blog
// whose maths switch is sw, as r finds them in its text: each once, as
// first written, in that order, so that the file's tags agree with its
// text, and hold nothing of another revision.
func textTags(r *render.Renderer, body, fontName string, sw render.MathsSwitch) ([]string, error) {
	font, ok := render.ParseFont(fontName)
	if !ok {
		return nil, errors.New("a post in the database has a font this Pisati never writes")
	}
	tags, err := r.Tags(body, font, sw)
	if err != nil {
		return nil, fmt.Errorf("a post's tags cannot be found in its text: %w", err)
	}
	written := make([]string, 0, len(tags))
	for _, t := range tags {
		written = append(written, t.Written())
	}
	return written, nil
}

// exportBlog is a blog's blog.json, its settings as its writer wrote
// them: its name and public ID, title, description, visibility, format,
// language, direction, time zone, whether it shows maths (on or off),
// signature, accent hue, width, scheme, verification link, "" for none,
// and when it was made, in UTC. It holds no password, nor its hash, and
// no render.
type exportBlog struct {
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
	Accent       int64     `json:"accent"`
	Width        string    `json:"width"`
	Scheme       string    `json:"scheme"`
	Verification string    `json:"verification"`
	Created      time.Time `json:"created"`
	// Feed is what the blog's feeds hold: full or excerpt.
	Feed string `json:"feed_content"`
}

// streamBlogs reads, through q, the blogs of the account user, and puts
// their files in the export, in the zip's order: for each blog, oldest
// first, blog.json, style.css when it has CSS, and a file for each of its
// posts and pages, in every state, in the order they were made, each read
// and put before the next is read, with the tags r finds in its text. Each name in
// a path is checked to be one this Pisati writes, so that no path leaves
// its folder. A row this Pisati never writes is an error, which names no
// blog and no post.
func streamBlogs(ctx context.Context, q *storedb.Queries, user auth.UserID, r *render.Renderer,
	put func(exportFile) error,
) error {
	blogs, err := q.ExportBlogsOfUser(ctx, storedb.ExportBlogsOfUserParams{UserID: int64(user), Most: blog.MaxPerAccount})
	if err != nil {
		return fmt.Errorf("the account's blogs cannot be read from the database: %w", err)
	}
	for _, b := range blogs {
		name, err := blog.ParseName(b.Name)
		if err != nil || name.String() != b.Name || !pathPart(b.Name) {
			return errors.New("a blog in the database has a name this Pisati never writes, so its export cannot " +
				"name its folder")
		}
		dir := exportBlogsDir + windowsSafe(b.Name) + "/"
		settings, maths, err := blogDocument(b)
		if err != nil {
			return err
		}
		if err := put(exportFile{name: dir + exportBlogName, content: settings}); err != nil {
			return err
		}
		if b.Css != "" {
			if err := put(exportFile{name: dir + exportCSSName, content: []byte(b.Css)}); err != nil {
				return err
			}
		}
		for after := int64(0); ; {
			p, err := q.ExportPostOfBlogAfter(ctx, storedb.ExportPostOfBlogAfterParams{BlogID: b.ID, After: after})
			if errors.Is(err, sql.ErrNoRows) {
				break
			}
			if err != nil {
				return fmt.Errorf("a blog's post cannot be read from the database: %w", err)
			}
			after = p.ID
			texts, err := textsOf(ctx, q, r, p, maths)
			if err != nil {
				return err
			}
			for _, text := range texts {
				f, err := postFile(dir, p, text)
				if err != nil {
					return err
				}
				if err := put(f); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// The endings of the names of a post's files, before ".md": none for its
// working copy, and these for its public and its scheduled text when
// either differs from it.
const (
	publishedEnding = ".published"
	scheduledEnding = ".scheduled"
)

// textsOf returns the texts of the post p to export, through q, with the
// tags r finds in each, in a blog whose maths switch is sw: its working
// copy, then its public text and its scheduled text, each when the post
// has it and its title, text, font, language or direction differ from
// the working copy's.
func textsOf(ctx context.Context, q *storedb.Queries, r *render.Renderer, p storedb.ExportPostOfBlogAfterRow,
	sw render.MathsSwitch,
) ([]postText, error) {
	tags, err := textTags(r, p.Body, p.Font, sw)
	if err != nil {
		return nil, err
	}
	working := postText{
		title: p.Title, body: p.Body, font: p.Font, lang: p.Lang, dir: p.Dir, state: p.State, date: p.WriterDate,
		tags: tags,
	}
	texts := []postText{working}
	revs, err := q.ExportTextsOfPost(ctx, p.ID)
	if err != nil {
		return nil, fmt.Errorf("a post's public and scheduled texts cannot be read from the database: %w", err)
	}
	// The public text first, then the scheduled one, whatever order the
	// rows come in.
	slices.SortFunc(revs, func(a, b storedb.ExportTextsOfPostRow) int { return strings.Compare(a.Role, b.Role) })
	for _, rev := range revs {
		if rev.Title == p.Title && rev.Body == p.Body && rev.Font == p.Font && rev.Lang == p.Lang && rev.Dir == p.Dir {
			continue
		}
		text := postText{title: rev.Title, body: rev.Body, font: rev.Font, lang: rev.Lang, dir: rev.Dir}
		switch role, _ := post.ParseRevisionRole(rev.Role); role {
		case post.RolePublic:
			text.state, text.ending, text.date = post.StateName(post.Published{}), publishedEnding, p.WriterDate
		case post.RoleScheduled:
			text.state, text.ending, text.date = post.StateName(post.Scheduled{}), scheduledEnding, p.ScheduledAt
		case post.RoleSaved:
			return nil, fmt.Errorf("the export read a saved revision as a public or scheduled one, %s", bug)
		}
		if text.tags, err = textTags(r, rev.Body, rev.Font, sw); err != nil {
			return nil, err
		}
		texts = append(texts, text)
	}
	return texts, nil
}

// windowsSafe returns name, the first part of a file or folder name of an
// export, with a hyphen after it when Windows reserves it as a device
// name, whatever the extension after it: con, prn, aux, nul, com1 to com9
// and lpt1 to lpt9, in any case. Slugs and blog names never end with a
// hyphen, so such a name is never another's.
func windowsSafe(name string) string {
	switch l := strings.ToLower(name); {
	case l == "con", l == "prn", l == "aux", l == "nul":
	case len(l) == 4 && (strings.HasPrefix(l, "com") || strings.HasPrefix(l, "lpt")) && l[3] >= '1' && l[3] <= '9':
	default:
		return name
	}
	return name + "-"
}

// pathPart reports whether s may name a file or folder of an export: not
// empty, and with no slash, backslash or "..", so that it never leaves
// the folder it is in.
func pathPart(s string) bool {
	return s != "" && s != "." && !strings.ContainsAny(s, `/\`) && !strings.Contains(s, "..")
}

// blogDocument returns the blog b's blog.json, and its maths switch.
func blogDocument(b storedb.ExportBlogsOfUserRow) ([]byte, render.MathsSwitch, error) {
	var maths string
	var sw render.MathsSwitch
	switch b.Maths {
	case 0:
		maths, sw = "off", render.MathsOff
	case 1:
		maths, sw = "on", render.MathsOn
	default:
		return nil, sw, errors.New("a blog in the database has a maths switch this Pisati never writes")
	}
	doc := exportBlog{
		Name: b.Name, PublicID: b.PublicID, Title: b.Title, Description: b.Description, Visibility: b.Visibility,
		Format: b.Format, Lang: b.Lang, Dir: b.Dir, TimeZone: b.TimeZone, Maths: maths, Signature: b.Signature,
		Accent: b.AccentHue, Width: b.Width, Scheme: b.Scheme, Verification: b.VerificationUrl.String,
		Created: time.UnixMilli(b.CreatedAt).UTC(), Feed: b.FeedContent,
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return nil, sw, fmt.Errorf("a blog's settings cannot be written as JSON: %w", err)
	}
	return buf.Bytes(), sw, nil
}

// postFile returns the file, in the blog folder dir, of the text text of
// the post p: in posts or pages by its kind, named by its slug and the
// text's ending; its front matter between two --- lines, one key a line,
// each value written as JSON in a form YAML 1.2 reads alike; then a blank
// line and the text.
func postFile(dir string, p storedb.ExportPostOfBlogAfterRow, text postText) (exportFile, error) {
	var folder string
	switch k, _ := post.ParseKind(p.Kind); {
	case k.String() != p.Kind:
		return exportFile{}, errors.New("a post in the database has a kind this Pisati never writes")
	case k == post.KindPage:
		folder = exportPagesDir
	default:
		folder = exportPostsDir
	}
	if render.Slugify(p.Slug, post.MaxSlugRunes) != p.Slug || !pathPart(p.Slug) {
		return exportFile{}, errors.New("a post in the database has a slug this Pisati never writes, so its export " +
			"cannot name its file")
	}
	var b bytes.Buffer
	b.WriteString("---\n")
	for _, kv := range []struct {
		key   string
		value any
	}{
		{"title", text.title},
		{"slug", p.Slug},
		{"kind", p.Kind},
		{"state", text.state},
		{"date", exportTime(text.date)},
		{"published", exportTime(p.FirstPublicAt)},
		{"tags", text.tags},
		{"lang", text.lang},
		{"dir", text.dir},
		{"font", text.font},
	} {
		v, err := frontMatterValue(kv.value)
		if err != nil {
			return exportFile{}, err
		}
		b.WriteString(kv.key + ": ")
		b.Write(v)
		b.WriteByte('\n')
	}
	b.WriteString("---\n\n")
	b.WriteString(text.body)
	return exportFile{name: dir + folder + windowsSafe(p.Slug) + text.ending + ".md", content: b.Bytes()}, nil
}

// exportTime returns the time at, in Unix milliseconds, in UTC, and nil
// for none, which JSON writes as null.
func exportTime(at sql.NullInt64) *time.Time {
	if !at.Valid {
		return nil
	}
	t := time.UnixMilli(at.Int64).UTC()
	return &t
}

// frontMatterValue returns v written as JSON, with no HTML escaped, and
// each character YAML 1.2 does not allow unescaped in a double-quoted
// scalar escaped as \uXXXX, which JSON and YAML read alike. JSON's own
// escapes, of the control characters below U+0020 among them, are YAML's
// too.
func frontMatterValue(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("a post's front matter cannot be written as JSON: %w", err)
	}
	raw := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	out := make([]byte, 0, len(raw))
	for len(raw) > 0 {
		r, n := utf8.DecodeRune(raw)
		if yamlEscaped(r) {
			out = fmt.Appendf(out, `\u%04X`, r)
		} else {
			out = append(out, raw[:n]...)
		}
		raw = raw[n:]
	}
	return out, nil
}

// yamlEscaped reports whether r, which JSON writes as it is, must be
// escaped for YAML 1.2: DEL and the C1 controls, NEL among them, and the
// noncharacters U+FFFE and U+FFFF. JSON escapes those below U+0020, and
// U+2028 and U+2029, itself.
func yamlEscaped(r rune) bool {
	return (r >= 0x7F && r <= 0x9F) || r == 0xFFFE || r == 0xFFFF
}
