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

// exportFile is one file of an export's blogs: its path in the zip and
// its contents.
type exportFile struct {
	name    string
	content []byte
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
}

// gatherBlogs reads, through q, the blogs of the account user, and
// returns their files for its export, in the zip's order: for each blog,
// oldest first, blog.json, style.css when it has CSS, and a file for each
// of its posts and pages, in every state, in the order they were made.
// Each name in a path is checked to be one this Pisati writes, so that no
// path leaves its folder. A row this Pisati never writes is an error,
// which names no blog and no post.
func gatherBlogs(ctx context.Context, q *storedb.Queries, user auth.UserID) ([]exportFile, error) {
	blogs, err := q.ExportBlogsOfUser(ctx, storedb.ExportBlogsOfUserParams{UserID: int64(user), Most: blog.MaxPerAccount})
	if err != nil {
		return nil, fmt.Errorf("the account's blogs cannot be read from the database: %w", err)
	}
	var files []exportFile
	for _, b := range blogs {
		name, err := blog.ParseName(b.Name)
		if err != nil || name.String() != b.Name || !pathPart(b.Name) {
			return nil, errors.New("a blog in the database has a name this Pisati never writes, so its export cannot " +
				"name its folder")
		}
		dir := exportBlogsDir + b.Name + "/"
		settings, err := blogDocument(b)
		if err != nil {
			return nil, err
		}
		files = append(files, exportFile{name: dir + exportBlogName, content: settings})
		if b.Css != "" {
			files = append(files, exportFile{name: dir + exportCSSName, content: []byte(b.Css)})
		}
		posts, err := q.ExportPostsOfBlog(ctx, storedb.ExportPostsOfBlogParams{BlogID: b.ID, Most: post.MaxPosts})
		if err != nil {
			return nil, fmt.Errorf("a blog's posts cannot be read from the database: %w", err)
		}
		for _, p := range posts {
			tags, err := q.TagsOfPost(ctx, p.ID)
			if err != nil {
				return nil, fmt.Errorf("a post's tags cannot be read from the database: %w", err)
			}
			written := make([]string, 0, len(tags))
			for _, t := range tags {
				written = append(written, t.Written)
			}
			f, err := postFile(dir, p, written)
			if err != nil {
				return nil, err
			}
			files = append(files, f)
		}
	}
	return files, nil
}

// pathPart reports whether s may name a file or folder of an export: not
// empty, and with no slash, backslash or "..", so that it never leaves
// the folder it is in.
func pathPart(s string) bool {
	return s != "" && s != "." && !strings.ContainsAny(s, `/\`) && !strings.Contains(s, "..")
}

// blogDocument returns the blog b's blog.json.
func blogDocument(b storedb.ExportBlogsOfUserRow) ([]byte, error) {
	var maths string
	switch b.Maths {
	case 0:
		maths = "off"
	case 1:
		maths = "on"
	default:
		return nil, errors.New("a blog in the database has a maths switch this Pisati never writes")
	}
	doc := exportBlog{
		Name: b.Name, PublicID: b.PublicID, Title: b.Title, Description: b.Description, Visibility: b.Visibility,
		Format: b.Format, Lang: b.Lang, Dir: b.Dir, TimeZone: b.TimeZone, Maths: maths, Signature: b.Signature,
		Accent: b.AccentHue, Width: b.Width, Scheme: b.Scheme, Verification: b.VerificationUrl.String,
		Created: time.UnixMilli(b.CreatedAt).UTC(),
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("a blog's settings cannot be written as JSON: %w", err)
	}
	return buf.Bytes(), nil
}

// postFile returns the file, in the blog folder dir, of the post p, whose
// tags, by key, are written as tags: in posts or pages by its kind, named
// by its slug; its front matter between
// two --- lines, one key a line, each value written as JSON in a form
// YAML 1.2 reads alike; then a blank line and its working copy's text.
func postFile(dir string, p storedb.ExportPostsOfBlogRow, tags []string) (exportFile, error) {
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
		{"title", p.Title},
		{"slug", p.Slug},
		{"kind", p.Kind},
		{"state", p.State},
		{"date", exportTime(p.WriterDate)},
		{"published", exportTime(p.FirstPublicAt)},
		{"tags", tags},
		{"lang", p.Lang},
		{"dir", p.Dir},
		{"font", p.Font},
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
	b.WriteString(p.Body)
	return exportFile{name: dir + folder + p.Slug + ".md", content: b.Bytes()}, nil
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
