// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/mailkit"
	"github.com/pisati-platform/pisati/internal/relay"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// NewsletterLife is how long after its hold ends a newsletter may still
// go out: what is left unsent then is dropped, as late mail about a post
// is worse than none.
const NewsletterLife = 24 * time.Hour

// newsletterCutoff returns the cut-off of a newsletter due at due, in
// Unix milliseconds: NewsletterLife after it. A newsletter still waiting
// is cut off then, whatever its row's cutoff_at holds; starting it stores
// it there.
func newsletterCutoff(due int64) int64 {
	return time.UnixMilli(due).Add(NewsletterLife).UnixMilli()
}

// cutoffGrace is how long past a mailing's cut-off the sweep leaves it,
// so that a message its chunk began just before the cut-off has had its
// time with the relay (relay.DefaultMessageTimeout) and been settled: the
// sweep then never counts dropped a recipient whose message went.
const cutoffGrace = 5 * time.Minute

// mailingKindAdmin is the kind of a mailing's row that is an admin
// message, as the database spells it.
const mailingKindAdmin = "admin"

// NewsletterChunk is how many recipients one chunk of a mailing holds:
// one connection to the relay, about a minute at the default rate.
const NewsletterChunk = 50

// recipientBatch is how many subscribers a snapshot reads at a time.
const recipientBatch = 500

// chunkBudget is how long after its start a chunk may begin a message:
// then it closes its connection and pauses for chunkPause, so that at a
// low rate it never meets the jobs' time limit, as sendMargin says.
const (
	chunkBudget = 150 * time.Second
	chunkPause  = time.Second
)

// mailOffPause is how long a chunk waits with mail off before it looks
// again. Mail goes on only as pisati serve starts, so it is also the
// longest a newsletter waits after that.
const mailOffPause = 10 * time.Minute

// sendMargin is what a run that sends mail, the dispatcher's or a
// chunk's, keeps before the jobs' time limit. A run begins no connection
// and no message after its budget, so the last one, which begins before
// it ends, may take relay.DefaultMessageTimeout, and the run still has
// sendMargin left to record it and close its connection.
// So budget + relay.DefaultMessageTimeout + sendMargin must stay under
// jobs.DefaultJobTimeout, for each budget. The constants below fail to
// compile when it does not: a constant below zero has no uint.
const sendMargin = 20 * time.Second

const (
	_ = uint(jobs.DefaultJobTimeout - (chunkBudget + relay.DefaultMessageTimeout + sendMargin) - 1)
	_ = uint(jobs.DefaultJobTimeout - (dispatchBudget + relay.DefaultMessageTimeout + sendMargin) - 1)
)

// errBudgetSpent is what a run comes to when its budget ends before the
// message in hand began: the message is left, with no try counted.
var errBudgetSpent = errors.New("the run's time to send has passed")

// openRelay opens a connection to r, within relay.DefaultMessageTimeout, so
// that a slow relay cannot use up the job's time.
func openRelay(ctx context.Context, r Relay) (RelayConn, error) {
	ctx, cancel := context.WithTimeout(ctx, relay.DefaultMessageTimeout)
	defer cancel()
	return r.Open(ctx)
}

// takeTurn waits for pc to let one message of priority p go, and spends its
// budget. It returns errBudgetSpent when the message cannot begin before
// sendBy, by clock.
func takeTurn(ctx context.Context, pc *Pacer, p Priority, clock func() time.Time, sendBy time.Time) error {
	turn, cancel := context.WithTimeout(ctx, sendBy.Sub(clock()))
	defer cancel()
	if err := pc.Take(turn, p); err != nil {
		if ctx.Err() == nil && turn.Err() != nil {
			return errBudgetSpent
		}
		return err
	}
	if !clock().Before(sendBy) {
		return errBudgetSpent
	}
	return nil
}

// unsubscribePath is the path of a newsletter's unsubscribe link,
// followed by its token.
const unsubscribePath = "/_/unsubscribe/"

// What the operator's log is told of a newsletter that did not go to
// everyone, and of a subscriber removed after its refusals.
const (
	newsletterNotSentMsg = "a newsletter was not sent"
	subscriberRemovedMsg = "a subscriber was removed after refusals on 3 different days"
)

// MailingArgs are the arguments of the job that takes a mailing's
// snapshot when it is due, on the bulk mail queue: the mailing, by its
// row's ID; and, for an admin message to one account, that account, by its
// row's ID, 0 for every account that receives it. It is queued once while
// one of it waits.
type MailingArgs struct {
	Mailing int64 `json:"mailing"`
	Account int64 `json:"account,omitempty"`
}

// Kind returns mailing, the kind River runs MailingWorker for.
func (MailingArgs) Kind() string { return "mailing" }

// InsertOpts puts the job on the bulk mail queue.
func (MailingArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: jobs.QueueBulk}
}

// WaitingOnce marks the job as queued once while one of it waits.
func (MailingArgs) WaitingOnce() {}

// ChunkArgs are the arguments of the job that sends one chunk of a
// mailing, on the bulk mail queue: the mailing, by its row's ID, and the
// chunk's number. It is queued once while one of it waits.
type ChunkArgs struct {
	Mailing int64 `json:"mailing"`
	Chunk   int   `json:"chunk"`
}

// Kind returns mailing-chunk, the kind River runs ChunkWorker for.
func (ChunkArgs) Kind() string { return "mailing-chunk" }

// InsertOpts puts the job on the bulk mail queue.
func (ChunkArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: jobs.QueueBulk}
}

// WaitingOnce marks the job as queued once while one of it waits.
func (ChunkArgs) WaitingOnce() {}

// mailingState is a mailing's state, as the database spells it.
type mailingState string

// The states of a mailing.
const (
	mailingWaiting mailingState = "waiting"
	mailingSending mailingState = "sending"
	mailingSent    mailingState = "sent"
	mailingPartly  mailingState = "partly"
	mailingDropped mailingState = "dropped"
)

// NewsletterMail are the values a newsletter shows, which MailText's
// Newsletter writes once for every subscriber.
type NewsletterMail struct {
	// Title is the post's title, or "" for a post with none.
	Title string
	// Blog is the blog's title, and BlogURL its address.
	Blog, BlogURL string
	// PostURL is the post's address.
	PostURL string
	// Body is the post's mail form (mail.Content), or its excerpt
	// (mail.Excerpt).
	Body string
	// Excerpt: Body is an excerpt, which a link to the post follows.
	Excerpt bool
	// Postal is the blog's postal address, or "".
	Postal string
	// Palette is the blog's colours, for HTML.
	Palette mail.Palette
	// Lang and Dir are the post's language and direction, or "".
	Lang, Dir string
	// Unique is 16 bytes from crypto/rand, read for this mailing alone,
	// from which its unsubscribe placeholder is made.
	Unique [16]byte
}

// Snapshot is a newsletter written once for every subscriber: its
// subject, its HTML ("" for a blog that sends text alone) and its text
// before it is flowed, each holding Placeholder where a subscriber's
// unsubscribe link goes.
type Snapshot struct {
	Subject, HTML, Text, Placeholder string
}

// For returns the parts of s for the subscriber whose unsubscribe link
// is unsubscribeURL: every Placeholder, and nothing else, replaced with
// it, escaped in the HTML, then the text flowed. A Snapshot with no
// placeholder gives its parts with nothing replaced. For one copy of
// many, Prepare s once.
func (s Snapshot) For(unsubscribeURL string) MailParts {
	return s.Prepare().For(unsubscribeURL)
}

// PreparedSnapshot is a Snapshot whose text is laid out as format=flowed
// once for every subscriber: each line that holds no placeholder is laid
// out already, and only the lines that hold one are laid out for each
// subscriber, as their link's length changes where they break.
type PreparedSnapshot struct {
	subject, html, placeholder string
	// lines are the text's runs of lines, in order, each laid out or, when
	// its raw is set, a line that holds the placeholder, not laid out.
	lines []preparedLine
}

// preparedLine is a run of a prepared text's lines.
type preparedLine struct {
	text string
	raw  bool
}

// Prepare lays out s's text once for every subscriber.
func (s Snapshot) Prepare() PreparedSnapshot {
	p := PreparedSnapshot{subject: s.Subject, html: s.HTML, placeholder: s.Placeholder}
	if s.Placeholder == "" {
		p.lines = []preparedLine{{text: mailkit.EncodeFlowed(s.Text, mailkit.FlowedWidth)}}
		return p
	}
	// EncodeFlowed lays out each line on its own, so a run of lines laid
	// out together reads as each laid out alone.
	var run []string
	flush := func() {
		if run != nil {
			p.lines = append(p.lines, preparedLine{text: mailkit.EncodeFlowed(strings.Join(run, "\n"), mailkit.FlowedWidth)})
			run = nil
		}
	}
	for line := range strings.SplitSeq(s.Text, "\n") {
		if strings.Contains(line, s.Placeholder) {
			flush()
			p.lines = append(p.lines, preparedLine{text: line, raw: true})
			continue
		}
		run = append(run, line)
	}
	flush()
	return p
}

// For returns the parts of p for the subscriber whose unsubscribe link
// is unsubscribeURL, as Snapshot.For does.
func (p PreparedSnapshot) For(unsubscribeURL string) MailParts {
	doc := p.html
	if p.placeholder != "" {
		doc = strings.ReplaceAll(doc, p.placeholder, html.EscapeString(unsubscribeURL))
	}
	var b strings.Builder
	for i, l := range p.lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		if l.raw {
			b.WriteString(mailkit.EncodeFlowed(strings.ReplaceAll(l.text, p.placeholder, unsubscribeURL), mailkit.FlowedWidth))
			continue
		}
		b.WriteString(l.text)
	}
	return MailParts{Subject: p.subject, Flowed: b.String(), HTML: doc}
}

// dropRank is how much a reason for drops weighs when a mailing names one
// reason for all of them: the relay failing, or mail off, at the cut-off
// first, the one that came first kept, then the newsletter stopped while
// it sent, as its blog, post or writer changed, or addresses the relay
// could not take, then subscribers by address a members-only site leaves
// out, or a site switched off while it sent. None weighs nothing.
func dropRank(r mail.DropReason) int {
	switch r {
	case mail.DropRelayFailing, mail.DropMailOff:
		return 3
	case mail.DropNoSMTPUTF8, mail.DropBlogOff, mail.DropNotPublic, mail.DropWriterOff, mail.DropSkipped:
		return 2
	case mail.DropSiteOff:
		return 1
	}
	return 0
}

// worseDrop returns whichever of a and b weighs more by dropRank, a when
// they weigh the same.
func worseDrop(a, b mail.DropReason) mail.DropReason {
	if dropRank(b) > dropRank(a) {
		return b
	}
	return a
}

// finalState returns the state a mailing ends in, with its reason: sent
// when nothing was dropped; partly when some went and some were dropped;
// dropped when none went. reason is the weightiest reason of its drops.
func finalState(sent, dropped int64, reason mail.DropReason) (mailingState, mail.DropReason) {
	switch {
	case dropped == 0:
		return mailingSent, 0
	case sent > 0:
		return mailingPartly, reason
	default:
		return mailingDropped, reason
	}
}

// dropIn counts, through q, n more recipients of the mailing m dropped
// for reason, 0 for a drop that gives none, keeping the weightiest
// reason as the mailing's.
func dropIn(ctx context.Context, q *storedb.Queries, m int64, n int64, reason mail.DropReason) error {
	if n == 0 {
		return nil
	}
	row, err := q.Mailing(ctx, m)
	if err != nil {
		return fmt.Errorf("a mailing cannot be read from the database: %w", err)
	}
	had, _ := mail.ParseDropReason(row.Reason)
	if err := q.AddMailingDropped(ctx, storedb.AddMailingDroppedParams{
		ID: m, N: n, Reason: worseDrop(had, reason).String(),
	}); err != nil {
		return fmt.Errorf("a mailing's drops cannot be counted in the database: %w", err)
	}
	return nil
}

// mailingEnd is how a mailing ended, for the operator's log: the public
// ID of its post, or that it was an admin message, its state and its
// reason. The zero mailingEnd is a
// mailing that has not ended.
type mailingEnd struct {
	post   string
	admin  bool
	state  mailingState
	reason mail.DropReason
}

// endMailing ends, through q, the mailing m at now in state, for reason,
// and returns how it ended; the zero mailingEnd when it had ended before.
// An admin message's text is deleted with it, whichever way it ends.
func endMailing(ctx context.Context, q *storedb.Queries, m storedb.Mailing, state mailingState,
	reason mail.DropReason, now time.Time,
) (mailingEnd, error) {
	n, err := q.FinishMailing(ctx, storedb.FinishMailingParams{
		ID: m.ID, State: string(state), Reason: reason.String(), FinishedAt: sql.NullInt64{Int64: now.UnixMilli(), Valid: true},
	})
	if err != nil {
		return mailingEnd{}, fmt.Errorf("a mailing cannot be ended in the database: %w", err)
	}
	if n == 0 {
		return mailingEnd{}, nil
	}
	end := mailingEnd{state: state, reason: reason}
	if m.MessageID.Valid {
		if err := q.ClearAdminMessage(ctx, m.MessageID.Int64); err != nil {
			return mailingEnd{}, fmt.Errorf("an admin message's text cannot be deleted from the database: %w", err)
		}
		end.admin = true
	}
	if m.PostID.Valid {
		p, err := q.NewsletterPost(ctx, m.PostID.Int64)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return mailingEnd{}, fmt.Errorf("a newsletter's post cannot be read from the database: %w", err)
		}
		end.post = p.PublicID
	}
	return end, nil
}

// endIfSettled ends, through q, the mailing id at now once none of its
// recipients is left, in its final state (finalState), and returns how it
// ended; the zero mailingEnd while some are left, or once it had ended.
func endIfSettled(ctx context.Context, q *storedb.Queries, id int64, now time.Time) (mailingEnd, error) {
	left, err := q.MailingRecipientsLeft(ctx, id)
	if err != nil {
		return mailingEnd{}, fmt.Errorf("a mailing's recipients cannot be read from the database: %w", err)
	}
	if left {
		return mailingEnd{}, nil
	}
	m, err := q.Mailing(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return mailingEnd{}, nil
	}
	if err != nil {
		return mailingEnd{}, fmt.Errorf("a mailing cannot be read from the database: %w", err)
	}
	if m.FinishedAt.Valid {
		return mailingEnd{}, nil
	}
	had, _ := mail.ParseDropReason(m.Reason)
	state, reason := finalState(m.Sent, m.Dropped, had)
	return endMailing(ctx, q, m, state, reason, now)
}

// dropPastCutoff ends, through q, the mailing id, which the sweep found
// cutoffGrace past its cut-off, and returns how it ended, and how many
// recipients it deleted. cut is why what is left goes: mailSwitch.cut. One
// still waiting, whose job never managed to start it, ends dropped for
// cut. Of one sending, every recipient left is deleted, counted dropped
// for cut, and it ends in its final state.
func dropPastCutoff(ctx context.Context, q *storedb.Queries, id int64, cut mail.DropReason, now time.Time,
) (mailingEnd, int64, error) {
	m, err := q.Mailing(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return mailingEnd{}, 0, nil
	}
	if err != nil {
		return mailingEnd{}, 0, fmt.Errorf("a mailing cannot be read from the database: %w", err)
	}
	if m.FinishedAt.Valid {
		return mailingEnd{}, 0, nil
	}
	if m.State == string(mailingWaiting) {
		end, err := endMailing(ctx, q, m, mailingDropped, cut, now)
		return end, 0, err
	}
	n, err := q.DeleteMailingRecipients(ctx, id)
	if err != nil {
		return mailingEnd{}, 0, fmt.Errorf("a mailing's recipients cannot be deleted from the database: %w", err)
	}
	if err := dropIn(ctx, q, id, n, cut); err != nil {
		return mailingEnd{}, 0, err
	}
	end, err := endIfSettled(ctx, q, id, now)
	return end, n, err
}

// mailSwitch is whether the site's mail is on.
type mailSwitch bool

// cut returns why what is left of a mailing at its cut-off is dropped:
// mail being off, when it is; else the relay failing, the nearest reason
// for anything else that kept it from going, a newsletter that could not
// be built among them.
func (on mailSwitch) cut() mail.DropReason {
	if on {
		return mail.DropRelayFailing
	}
	return mail.DropMailOff
}

// logEnd tells log of a newsletter that ended without going to everyone:
// one that ended dropped or partly. An admin message is told of when it
// is queued alone.
func logEnd(ctx context.Context, log *slog.Logger, end mailingEnd) {
	if end.admin {
		return
	}
	if end.state == mailingDropped || end.state == mailingPartly {
		log.InfoContext(ctx, newsletterNotSentMsg, "post", end.post, "reason", end.reason.String())
	}
}

// newsletterFacts are a post and its blog as a newsletter reads them at
// one moment: the post and its public revision, the blog, its newsletter
// settings, the state of its owner's account, and its standing.
type newsletterFacts struct {
	post     storedb.NewsletterPostRow
	blog     storedb.Blog
	settings mail.Settings
	vis      blog.Visibility
	writer   account.State
	standing blog.Standing
}

// readNewsletterFacts reads, through q, the post id and its blog as its
// newsletter reads them, and true; or false when the post, its blog or
// its owner is gone.
func readNewsletterFacts(ctx context.Context, q *storedb.Queries, id int64) (newsletterFacts, bool, error) {
	p, err := q.NewsletterPost(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return newsletterFacts{}, false, nil
	}
	if err != nil {
		return newsletterFacts{}, false, fmt.Errorf("a newsletter's post cannot be read from the database: %w", err)
	}
	r, ok, err := blogOwner(ctx, q, p.BlogID)
	if err != nil || !ok {
		return newsletterFacts{}, false, err
	}
	settings, err := mailSettingsOf(r.blog)
	if err != nil {
		return newsletterFacts{}, false, err
	}
	vis, ok := blog.ParseVisibility(r.blog.Visibility)
	if !ok {
		return newsletterFacts{}, false, errors.New("a blog in the database has a visibility that is not one, " + bug)
	}
	standing, err := standingIn(r.blog.Standing)
	if err != nil {
		return newsletterFacts{}, false, err
	}
	return newsletterFacts{post: p, blog: r.blog, settings: settings, vis: vis, writer: r.state, standing: standing}, true, nil
}

// gate returns what decides, under set, the site's settings, and with
// mail on or off, whether f's newsletter goes.
func (f newsletterFacts) gate(set site.Settings, on bool) mail.Gate {
	return mail.Gate{
		Relay: on, Site: set.Subscriptions, MembersOnly: set.MembersOnly == site.On, Blog: f.settings,
		Visibility: f.vis, Writer: f.writer, Standing: f.standing,
	}
}

// postFacts returns what the newsletter rules read of f's post now: it is
// public when it is a published post with a public revision.
func (f newsletterFacts) postFacts() mail.PostFacts {
	kind, _ := post.ParseKind(f.post.Kind)
	return mail.PostFacts{
		Kind:   kind,
		Public: kind == post.KindPost && f.post.State == post.StateName(post.Published{}) && f.post.HTML.Valid,
		Skip:   f.post.MailSkip == 1,
	}
}

// newsletterBuilder writes a post's newsletter: with Text, under the
// site's address base and mode, reading the placeholder's bytes from
// rand.
type newsletterBuilder struct {
	text MailText
	base config.BaseURL
	mode site.Mode
	rand io.Reader
}

// snapshot returns the newsletter of f's post, as the blog's settings
// ask: the post in mail form, whole or its excerpt, with a placeholder
// made for it alone. It returns an unbuildable error for a post or blog
// the database holds that is not one, and for a newsletter the text
// cannot write.
func (b newsletterBuilder) snapshot(f newsletterFacts) (Snapshot, error) {
	if !f.post.HTML.Valid {
		return Snapshot{}, unbuildablef("a newsletter's post has no public revision, %s", bug)
	}
	name, err := blog.ParseName(f.blog.Name)
	if err != nil {
		return Snapshot{}, unbuildablef("a blog in the database has a name that is not one: %w", err)
	}
	slug, err := post.ParseSlug(f.post.Slug)
	if err != nil {
		return Snapshot{}, unbuildablef("a post in the database has a slug that is not one: %w", err)
	}
	hue, err := blog.ParseAccentHue(strconv.FormatInt(f.blog.AccentHue, 10))
	if err != nil {
		return Snapshot{}, unbuildablef("a blog in the database has an accent hue that is not one: %w", err)
	}
	site := strings.TrimSuffix(b.base.String(), "/")
	postURL := site + address.Path(b.mode, address.Post{Blog: name, Slug: slug})
	page, err := url.Parse(postURL)
	if err != nil {
		return Snapshot{}, unbuildablef("a post's address cannot be read back: %w", err)
	}
	body, err := mail.Content(f.post.HTML.String, page)
	if err != nil {
		return Snapshot{}, unbuildablef("a post's mail form cannot be made: %w", err)
	}
	v := NewsletterMail{
		Title: f.post.Title.String, Blog: f.blog.Title, BlogURL: site + address.Path(b.mode, address.BlogHome{Blog: name}),
		PostURL: postURL, Body: body, Postal: f.settings.Postal.String(), Palette: mail.PaletteFor(hue),
		Lang: f.post.Lang.String, Dir: f.post.Dir.String,
	}
	if f.settings.Length == mail.LengthExcerpt {
		var stored string
		if f.post.ExcerptHTML.Valid && strings.TrimSpace(f.post.ExcerptHTML.String) != "" {
			if stored, err = mail.Content(f.post.ExcerptHTML.String, page); err != nil {
				return Snapshot{}, unbuildablef("a post's excerpt in mail form cannot be made: %w", err)
			}
		}
		if v.Body, err = mail.Excerpt(body, stored, mail.ExcerptWords); err != nil {
			return Snapshot{}, unbuildablef("a post's excerpt cannot be made: %w", err)
		}
		v.Excerpt = true
	}
	if _, err := io.ReadFull(b.rand, v.Unique[:]); err != nil {
		return Snapshot{}, fmt.Errorf("the random bytes of a newsletter's placeholder cannot be read: %w", err)
	}
	s, err := b.text.Newsletter(f.settings.Format, v)
	if err != nil {
		return Snapshot{}, unbuildablef("a newsletter cannot be written, %s: %w", bug, err)
	}
	return s, nil
}
