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
	"io"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/store/storedb"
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
	// exportSubscribersName is a blog's confirmed subscribers as CSV, in
	// its folder, for a blog that has any.
	exportSubscribersName = "subscribers.csv"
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
	// write, when set, writes the file's contents to the zip as it makes
	// them, in place of content, so that a long file is never held whole.
	write func(io.Writer) error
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
	// Gopher is the writer's Gopher switch: on or off.
	Gopher string `json:"gopher"`
	// Handle is the blog's address on the fediverse as user@host, "" for
	// a blog that is not on it; Followers and Blocked are the handles of
	// the accounts that follow the blog, in the order they followed, and
	// of those it blocked, in the order it blocked them, in the same
	// form. They hold no key, address, inbox or activity.
	Handle    string   `json:"fediverse_handle"`
	Followers []string `json:"followers"`
	Blocked   []string `json:"blocked"`
	// Newsletter is the blog's newsletter settings.
	Newsletter exportNewsletter `json:"newsletter"`
}

// exportNewsletter is a blog's newsletter settings as its blog.json holds
// them: whether it is on, its format, html or text, whether each post is
// sent whole (full) or as its excerpt, how many minutes a post is held
// before it is sent, the confirmed reply-to address, "" for none, and the
// postal address its footer shows, "" for none. An address that waits for
// its confirmation is not held.
type exportNewsletter struct {
	On          bool   `json:"on"`
	Format      string `json:"format"`
	Content     string `json:"content"`
	HoldMinutes int64  `json:"hold_minutes"`
	ReplyTo     string `json:"reply_to"`
	Postal      string `json:"postal"`
}

// streamBlogs reads, through q, the blogs of the account user, whose
// handles end with host, "" for a site whose host is not known, and puts
// their files in the export, in the zip's order: for each blog, oldest
// first, blog.json, style.css when it has CSS, and a file for each of its
// posts and pages, in every state, in the order they were made, each read
// and put before the next is read, with the tags r finds in its text. Each name in
// a path is checked to be one this Pisati writes, so that no path leaves
// its folder. A row this Pisati never writes is an error, which names no
// blog and no post.
func streamBlogs(ctx context.Context, q *storedb.Queries, user auth.UserID, r *render.Renderer, keys *crypto.Keyring, host string,
	put func(exportFile) error,
) error {
	blogs, err := q.ExportBlogsOfUser(ctx, storedb.ExportBlogsOfUserParams{UserID: int64(user), Most: blog.MaxPerAccount})
	if err != nil {
		return fmt.Errorf("the account's blogs cannot be read from the database: %w", err)
	}
	for _, b := range blogs {
		if err := streamBlog(ctx, q, b, r, keys, host, put); err != nil {
			return err
		}
	}
	return nil
}

// streamBlog puts the files of the blog b in the export, as streamBlogs
// does for each blog.
func streamBlog(ctx context.Context, q *storedb.Queries, b storedb.ExportBlogsOfUserRow, r *render.Renderer,
	keys *crypto.Keyring, host string, put func(exportFile) error,
) error {
	name, err := blog.ParseName(b.Name)
	if err != nil || name.String() != b.Name || !pathPart(b.Name) {
		return errors.New("a blog in the database has a name this Pisati never writes, so its export cannot " +
			"name its folder")
	}
	dir := exportBlogsDir + windowsSafe(b.Name) + "/"
	fed, err := federationOfBlog(ctx, q, b, host)
	if err != nil {
		return err
	}
	news, err := newsletterOf(ctx, q, keys, b)
	if err != nil {
		return err
	}
	settings, maths, err := blogDocument(b, fed, news)
	if err != nil {
		return err
	}
	if err := put(exportFile{name: dir + exportBlogName, content: settings}); err != nil {
		return err
	}
	if err := putSubscribers(ctx, q, keys, b.ID, dir, put); err != nil {
		return err
	}
	if b.CSS != "" {
		if err := put(exportFile{name: dir + exportCSSName, content: []byte(b.CSS)}); err != nil {
			return err
		}
	}
	return streamBlogPosts(ctx, q, r, b.ID, dir, maths, put)
}

// streamBlogPosts puts a file in the export, in the blog folder dir, for
// each post and page of the blog blogID, in the order they were made,
// each read, through q, and put before the next is read, drawn with the
// maths switch maths.
func streamBlogPosts(ctx context.Context, q *storedb.Queries, r *render.Renderer, blogID int64, dir string,
	maths render.MathsSwitch, put func(exportFile) error,
) error {
	for after := int64(0); ; {
		p, err := q.ExportPostOfBlogAfter(ctx, storedb.ExportPostOfBlogAfterParams{BlogID: blogID, After: after})
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("a blog's post cannot be read from the database: %w", err)
		}
		after = p.ID
		texts, err := textsOf(ctx, q, r, p, maths)
		if err != nil {
			return err
		}
		counts, err := reactionsOfObject(ctx, q, p.ID, p.ObjectNumber)
		if err != nil {
			return err
		}
		for _, text := range texts {
			f, err := postFile(dir, p, text, counts)
			if err != nil {
				return err
			}
			if err := put(f); err != nil {
				return err
			}
		}
	}
}

// newsletterOf returns the newsletter settings of the blog b for its
// export, through q, with the confirmed reply-to address opened with keys.
func newsletterOf(ctx context.Context, q *storedb.Queries, keys *crypto.Keyring, b storedb.ExportBlogsOfUserRow,
) (exportNewsletter, error) {
	news := exportNewsletter{
		On: b.MailOn == 1, Format: b.MailFormat, Content: b.MailLength, HoldMinutes: b.MailHoldMinutes, Postal: b.MailPostal,
	}
	rt, err := q.BlogReplyTo(ctx, b.ID)
	switch {
	case errors.Is(err, sql.ErrNoRows) || err == nil && !rt.ConfirmedAt.Valid:
		return news, nil
	case err != nil:
		return exportNewsletter{}, fmt.Errorf("a blog's reply-to address cannot be read from the database: %w", err)
	}
	if news.ReplyTo, err = openForExport(keys, rt.Address, ReplyToField().Assoc(b.ID)); err != nil {
		return exportNewsletter{}, err
	}
	return news, nil
}

// putSubscribers puts in the export, in the blog folder dir, the file
// subscribers.csv of the blog blogID, when it has a confirmed subscriber,
// written as it is read, in the format of the owner's own export.
func putSubscribers(ctx context.Context, q *storedb.Queries, keys *crypto.Keyring, blogID int64, dir string,
	put func(exportFile) error,
) error {
	first, err := q.NewestSubscribers(ctx, storedb.NewestSubscribersParams{BlogID: blogID, Limit: 1})
	if err != nil {
		return fmt.Errorf("a blog's subscribers cannot be read from the database: %w", err)
	}
	if len(first) == 0 {
		return nil
	}
	return put(exportFile{name: dir + exportSubscribersName, write: func(w io.Writer) error {
		return writeSubscribersCSV(ctx, q, keys, blogID, w)
	}})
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

// exportFederation is what federation stores of a blog that its export
// holds: its handle, "" when it is not on the fediverse, and the handles
// of its followers and of the accounts it blocked, never nil.
type exportFederation struct {
	handle             string
	followers, blocked []string
}

// exportHandle returns the handle h, as the database holds it, as user@host
// in its folded form: without a leading @, in lower case.
func exportHandle(h string) string {
	return strings.ToLower(strings.TrimPrefix(h, "@"))
}

// federationOfBlog reads, through q, what federation stores of the blog b
// for its export: the blog's handle on a site whose host is host, when
// federation's rule has the blog on the fediverse now, and the handles of
// its followers and of the accounts it blocked, whether or not it is.
func federationOfBlog(ctx context.Context, q *storedb.Queries, b storedb.ExportBlogsOfUserRow, host string,
) (exportFederation, error) {
	out := exportFederation{followers: []string{}, blocked: []string{}}
	if host != "" {
		row, err := q.FederationBlogByID(ctx, b.ID)
		if err != nil {
			return exportFederation{}, fmt.Errorf("a blog's place on the fediverse cannot be read from the database: %w", err)
		}
		on, err := federatesIn(ctx, q, row.Visibility, row.State, row.Standing)
		if err != nil {
			return exportFederation{}, err
		}
		if on {
			out.handle = b.Name + "@" + host
		}
	}
	for after := int64(0); ; {
		page, err := q.FollowersOfBlog(ctx, storedb.FollowersOfBlogParams{BlogID: b.ID, After: after, Max: removeBatch})
		if err != nil {
			return exportFederation{}, fmt.Errorf("a blog's followers cannot be read from the database: %w", err)
		}
		for _, f := range page {
			out.followers = append(out.followers, exportHandle(f.Handle))
			after = f.ID
		}
		if len(page) < removeBatch {
			break
		}
	}
	// One page holds them all: a blog cannot block more than MaxBlocks.
	blocks, err := q.BlocksOfBlog(ctx, storedb.BlocksOfBlogParams{BlogID: b.ID, Max: MaxBlocks})
	if err != nil {
		return exportFederation{}, fmt.Errorf("a blog's blocks cannot be read from the database: %w", err)
	}
	for _, k := range blocks {
		out.blocked = append(out.blocked, exportHandle(k.Handle))
	}
	return out, nil
}

// reactions is how many accounts liked and how many boosted a post's
// object.
type reactions struct {
	likes, boosts int64
}

// reactionsOfObject returns, through q, how many accounts liked and how
// many boosted the object numbered number of the post id: the count of
// the object now, and none of an earlier one.
func reactionsOfObject(ctx context.Context, q *storedb.Queries, id, number int64) (reactions, error) {
	rows, err := q.ReactionCounts(ctx, storedb.ReactionCountsParams{PostID: id, Number: number})
	if err != nil {
		return reactions{}, fmt.Errorf("a post's likes and boosts cannot be counted in the database: %w", err)
	}
	var out reactions
	for _, r := range rows {
		switch r.Kind {
		case "like":
			out.likes = r.Total
		case "boost":
			out.boosts = r.Total
		default:
			return reactions{}, errors.New("a reaction in the database is of a kind this Pisati never writes")
		}
	}
	return out, nil
}

// blogDocument returns the blog b's blog.json, with what federation
// stores of it, fed, and its maths switch.
func blogDocument(b storedb.ExportBlogsOfUserRow, fed exportFederation, news exportNewsletter) ([]byte, render.MathsSwitch, error) {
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
	var gopher blog.GopherSwitch
	switch b.GopherOn {
	case 0:
		gopher = blog.GopherOff
	case 1:
		gopher = blog.GopherOn
	default:
		return nil, sw, errors.New("a blog in the database has a Gopher switch this Pisati never writes")
	}
	doc := exportBlog{
		Name: b.Name, PublicID: b.PublicID, Title: b.Title, Description: b.Description, Visibility: b.Visibility,
		Format: b.Format, Lang: b.Lang, Dir: b.Dir, TimeZone: b.TimeZone, Maths: maths, Signature: b.Signature,
		Accent: b.AccentHue, Width: b.Width, Scheme: b.Scheme, Verification: b.VerificationURL.String,
		Created: time.UnixMilli(b.CreatedAt).UTC(), Feed: b.FeedContent, Gopher: gopher.String(),
		Handle: fed.handle, Followers: fed.followers, Blocked: fed.blocked, Newsletter: news,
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
// line and the text. Its front matter ends with how many accounts liked
// and boosted the post's current object.
func postFile(dir string, p storedb.ExportPostOfBlogAfterRow, text postText, counts reactions) (exportFile, error) {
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
		{"likes", counts.likes},
		{"boosts", counts.boosts},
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
