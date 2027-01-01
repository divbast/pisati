// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/gophersite"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/gopher"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// mathsField is the settings form's box that has the blog draw maths,
// and gopherField the one that offers it over Gopher: each sent as boxOn
// when ticked, as a browser sends a ticked box with no value, and absent
// when not.
const (
	mathsField  app.Field = "maths"
	gopherField app.Field = "gopher"
)

// boxOn is the value a ticked box sends.
const boxOn = "on"

// settingsFields returns the settings form's fields, which readForm may
// name as malformed.
func settingsFields() []app.Field {
	return []app.Field{
		app.FieldTitle, app.FieldDescription, app.FieldVisibility, app.FieldBlogPassword, app.FieldFormat,
		app.FieldLang, app.FieldDir, app.FieldZone, mathsField, app.FieldSignature, app.FieldAccent, app.FieldWidth,
		app.FieldScheme, app.FieldVerification, app.FieldFeed, gopherField,
	}
}

// settingsValues are the settings form's fields as the page shows them:
// the blog's, or what a refused form sent. The blog's password is never
// among them.
type settingsValues struct {
	title, description, visibility, format, lang, dir, zone string
	maths                                                   bool
	signature, accent, width, scheme, verification          string
	feed                                                    string
	gopher                                                  bool
}

// valuesOf returns s as the settings form shows it.
func valuesOf(s blog.Settings) settingsValues {
	link, _ := s.Verification.URL()
	return settingsValues{
		title: s.Title.String(), description: s.Description.String(), visibility: s.Visibility.String(),
		format: s.Format.String(), lang: s.Lang.String(), dir: s.Dir.String(), zone: s.Zone.Name(),
		maths: s.Maths == render.MathsOn, signature: s.Signature.String(), accent: s.Look.Accent.String(),
		width: s.Look.Width.String(), scheme: s.Look.Scheme.String(), verification: link, feed: s.Feed.String(),
		gopher: s.Gopher == blog.GopherOn,
	}
}

// valuesFrom returns the settings form as form sent it.
func valuesFrom(form url.Values) settingsValues {
	get := func(f app.Field) string { return form.Get(string(f)) }
	return settingsValues{
		title: get(app.FieldTitle), description: get(app.FieldDescription), visibility: get(app.FieldVisibility),
		format: get(app.FieldFormat), lang: get(app.FieldLang), dir: get(app.FieldDir), zone: get(app.FieldZone),
		maths: get(mathsField) == boxOn, signature: get(app.FieldSignature), accent: get(app.FieldAccent),
		width: get(app.FieldWidth), scheme: get(app.FieldScheme), verification: get(app.FieldVerification),
		feed: get(app.FieldFeed), gopher: get(gopherField) == boxOn,
	}
}

// settingsView is what a blog's settings page shows: its heading's title,
// the form's values, the custom CSS and its hint by the writer's trust,
// whether a password is set, what was wrong with each field, and whether
// the page answers a save.
type settingsView struct {
	id          account.PublicID
	heading     string
	values      settingsValues
	css         string
	cssTrust    render.Trust
	passwordSet bool
	problems    map[app.Field]string
	saved       bool
	// fediverse is the blog's lines about the fediverse.
	fediverse fediverseView
	// mail is whether the site sends mail, and so offers the newsletter page.
	mail bool
	// gopher is the blog's line about Gopher: its address, or why it has
	// none.
	gopher string
	// suspended is whether the blog is suspended, whose settings say so and
	// have no button that saves.
	suspended bool
}

// fediverseView is a blog's settings about the fediverse: what it says of
// whether the blog is on it, and why not; that it keeps its followers, when
// it is not on it and has some; and the link to its followers page,
// followersText "" for none.
type fediverseView struct {
	line, kept                   string
	followersText, followersHref string
}

// fediverseOf returns what the settings page of the blog b says of the
// fediverse, in l.
func (s *Site) fediverseOf(l msg.Lang, b app.BlogView) fediverseView {
	var v fediverseView
	switch b.Fediverse {
	case app.FediverseOn:
		v.line = msg.FediverseAddress(l, s.fed.Handle(b.Blog.Name))
	case app.FediverseOffSite:
		v.line = msg.FediverseOffSite(l)
	case app.FediverseOffVisibility:
		v.line = msg.FediverseOffVisibility(l)
	case app.FediverseOffSuspended:
		v.line = msg.BlogSuspended(l)
	}
	if b.Fediverse != app.FediverseOn && b.Followers > 0 {
		v.kept = msg.FediverseHidden(l)
	}
	if b.Fediverse == app.FediverseOn || b.Followers > 0 {
		v.followersText, v.followersHref = msg.FollowersLink(l, b.Followers), blogHref(b.Blog.PublicID, "/followers")
	}
	return v
}

// gopherLine returns what the settings page of the blog b says of
// Gopher, in l: that the site has not set Gopher up; that Gopher does not
// serve the blog, as the read rule would not let it with the switch on;
// or the blog's gopher:// address, the switch on or off.
func (s *Site) gopherLine(l msg.Lang, b app.BlogView) string {
	switch {
	case s.gopher == (gophersite.Origin{}):
		return msg.GopherNotSetUp(l)
	case b.Gopher != app.GopherOpen:
		return msg.GopherNotServed(l)
	}
	home := gophersite.Web{Address: address.BlogHome{Blog: b.Blog.Name}}
	return msg.GopherAddress(l, s.gopher.URL(gopher.TypeMenu, gophersite.Selector(s.mode, home)))
}

// problem returns what was wrong with the field f, "" for nothing.
func (v settingsView) problem(f app.Field) string { return v.problems[f] }

// cssHint returns the custom CSS's hint for the writer's trust.
func (v settingsView) cssHint(l msg.Lang) string {
	switch v.cssTrust {
	case render.TrustRich:
		return msg.CSSHintRich(l)
	case render.TrustSafe:
	}
	return msg.CSSHintSafe(l)
}

// settingsOf returns the settings page of b, its form showing b's values.
func settingsOf(id account.PublicID, b app.BlogView) settingsView {
	return settingsView{
		id: id, heading: b.Blog.Settings.Title.String(), values: valuesOf(b.Blog.Settings), css: b.CSS,
		cssTrust: b.CSSTrust, passwordSet: b.PasswordSet,
	}
}

// blogSettingsPage serves the settings of the blog the path names, the
// account's own.
func (s *Site) blogSettingsPage(w http.ResponseWriter, r *http.Request) {
	s.showSettings(w, r, func(v *settingsView) {})
}

// showSettings answers with the settings page of the blog the path names,
// read afresh, as change changes it: the site's 404 page for a blog of
// another account, and for none.
func (s *Site) showSettings(w http.ResponseWriter, r *http.Request, change func(*settingsView)) {
	id, ok := s.blogOf(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	b, err := s.blogs.Get(r.Context(), sess, id)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	l := msg.English
	v := settingsOf(id, b)
	v.mail = s.mail
	v.fediverse = s.fediverseOf(l, b)
	v.gopher = s.gopherLine(l, b)
	v.suspended = b.Standing == blog.StandingSuspended
	change(&v)
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, http.StatusOK, msg.BlogSettingsTitle(l, v.heading), settingsContent(l, v))
}

// saveBlogSettings answers the settings form: every field goes to
// app.Blogs.SaveSettings with the session. Saved, the page shows the
// settings again, saying so. Refused, it shows the form as it was sent,
// the password aside, with each refusal beside its field. A refusal the
// page has no words for, as of a choice no page offers, is the site's 400
// page, as WriteError answers it.
func (s *Site) saveBlogSettings(w http.ResponseWriter, r *http.Request) {
	id, ok := s.blogOf(w, r)
	if !ok {
		return
	}
	form, ok := s.readForm(w, r, settingsFields()...)
	if !ok {
		return
	}
	maths := render.MathsOff
	if form.Has(string(mathsField)) {
		if form.Get(string(mathsField)) != boxOn {
			s.WriteError(w, r, &app.InvalidError{Field: mathsField, Reason: app.Malformed})
			return
		}
		maths = render.MathsOn
	}
	gopherOn := blog.GopherOff
	if form.Has(string(gopherField)) {
		if form.Get(string(gopherField)) != boxOn {
			s.WriteError(w, r, &app.InvalidError{Field: gopherField, Reason: app.Malformed})
			return
		}
		gopherOn = blog.GopherOn
	}
	get := func(f app.Field) string { return form.Get(string(f)) }
	sess, _ := SessionFrom(r.Context())
	err := s.blogs.SaveSettings(r.Context(), sess, id, app.SettingsForm{
		Title: get(app.FieldTitle), Description: get(app.FieldDescription), Visibility: get(app.FieldVisibility),
		Password: get(app.FieldBlogPassword), Format: get(app.FieldFormat), Lang: get(app.FieldLang),
		Dir: get(app.FieldDir), Zone: get(app.FieldZone), Maths: maths, Signature: get(app.FieldSignature),
		Accent: get(app.FieldAccent), Width: get(app.FieldWidth), Scheme: get(app.FieldScheme),
		Verification: get(app.FieldVerification), Feed: get(app.FieldFeed), Gopher: gopherOn,
	})
	if err == nil {
		s.showSettings(w, r, func(v *settingsView) { v.saved = true })
		return
	}
	problems, ok := s.settingsProblems(w, r, err)
	if !ok {
		return
	}
	s.showSettings(w, r, func(v *settingsView) {
		v.values, v.problems = valuesFrom(form), problems
	})
}

// settingsProblems returns what the settings page says beside each field
// err refuses, an error SaveSettings returns, or false once it has
// answered: as WriteError does for an error that refuses no field, and
// for a refusal the page has no words for.
func (s *Site) settingsProblems(w http.ResponseWriter, r *http.Request, err error) (map[app.Field]string, bool) {
	refusals := invalidsOf(err)
	if len(refusals) == 0 {
		s.WriteError(w, r, err)
		return nil, false
	}
	l := msg.English
	problems := make(map[app.Field]string, len(refusals))
	for _, inv := range refusals {
		problem, ok := settingsProblem(l, inv)
		if !ok {
			s.WriteError(w, r, inv)
			return nil, false
		}
		problems[inv.Field] = problem
	}
	return problems, true
}

// joinedError is an error that wraps several, as errors.Join and a
// fmt.Errorf with more than one %w make.
type joinedError interface {
	error
	Unwrap() []error
}

// invalidsOf returns each *app.InvalidError that err holds, however app
// joined and wrapped its refusals: one for each refusal, or none when err
// holds none, or holds anything but refusals, as a database's error
// joined beside one, which its caller then answers as an error. Below the
// first join on err's chain, each error it joins is walked so in turn. An
// *app.InvalidError wrapped with its cause, as app writes a refusal, is one.
func invalidsOf(err error) []*app.InvalidError {
	joined, ok := errors.AsType[joinedError](err)
	if !ok {
		if inv, ok := errors.AsType[*app.InvalidError](err); ok {
			return []*app.InvalidError{inv}
		}
		return nil
	}
	parts := joined.Unwrap()
	if inv, ok := refusalWithCause(joined, parts); ok {
		return []*app.InvalidError{inv}
	}
	var out []*app.InvalidError
	for _, inner := range parts {
		found := invalidsOf(inner)
		if len(found) == 0 {
			return nil
		}
		out = append(out, found...)
	}
	return out
}

// refusalWithCause returns the *app.InvalidError of joined, whose wrapped
// errors are parts, when it is one refusal as app writes it,
// fmt.Errorf("%w: %w", invalid, cause): two parts, the first the refusal,
// and the message theirs joined by ": ", as errors.Join never writes one.
func refusalWithCause(joined joinedError, parts []error) (*app.InvalidError, bool) {
	if len(parts) != 2 {
		return nil, false
	}
	inv, ok := errors.AsType[*app.InvalidError](parts[0])
	if !ok || joined.Error() != parts[0].Error()+": "+parts[1].Error() {
		return nil, false
	}
	return inv, true
}

// refusal is a field and the rule it breaks, as an *app.InvalidError names
// them.
type refusal struct {
	field  app.Field
	reason app.Reason
}

// settingsProblem returns what the settings page says beside the field
// inv refuses, by its reason, and false for a refusal the approved text
// has no line for: a choice no page offers, and a password that is not
// UTF-8.
func settingsProblem(l msg.Lang, inv *app.InvalidError) (string, bool) {
	line, ok := map[refusal]func(msg.Lang) string{
		{app.FieldTitle, app.Required}:         msg.BlogTitleLength,
		{app.FieldTitle, app.TooLong}:          msg.BlogTitleLength,
		{app.FieldTitle, app.Malformed}:        msg.BlogTitleForm,
		{app.FieldDescription, app.TooLong}:    msg.DescriptionTooLong,
		{app.FieldSignature, app.TooLong}:      msg.SignatureTooLong,
		{app.FieldBlogPassword, app.Required}:  msg.BlogPasswordRequired,
		{app.FieldBlogPassword, app.TooShort}:  msg.PasswordTooShort,
		{app.FieldBlogPassword, app.TooLong}:   msg.PasswordTooLong,
		{app.FieldLang, app.Malformed}:         msg.LanguageMalformed,
		{app.FieldZone, app.Malformed}:         msg.TimeZoneUnknown,
		{app.FieldAccent, app.Malformed}:       msg.AccentOutOfRange,
		{app.FieldVerification, app.Malformed}: msg.VerificationMalformed,
	}[refusal{inv.Field, inv.Reason}]
	if !ok {
		return "", false
	}
	return line(l), true
}

// saveBlogCSS answers the custom CSS form: the CSS goes to
// app.Blogs.SaveCSS with the session. Saved, the settings page shows it,
// saying so. Refused, as too long or as CSS that can't be read, the page
// shows it as it was sent, saying why beside it, and the line it can't be
// read at.
func (s *Site) saveBlogCSS(w http.ResponseWriter, r *http.Request) {
	id, ok := s.blogOf(w, r)
	if !ok {
		return
	}
	form, ok := s.readForm(w, r, app.FieldCSS)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	src := form.Get(string(app.FieldCSS))
	err := s.blogs.SaveCSS(r.Context(), sess, id, src)
	if err == nil {
		s.showSettings(w, r, func(v *settingsView) { v.saved = true })
		return
	}
	l := msg.English
	inv, ok := errors.AsType[*app.InvalidError](err)
	var problem string
	switch {
	case !ok || inv.Field != app.FieldCSS:
	case inv.Reason == app.TooLong:
		problem = msg.CSSTooLong(l)
	case inv.Reason == app.Malformed && inv.Line > 0:
		problem = msg.CSSUnreadable(l, inv.Line)
	}
	if problem == "" {
		s.WriteError(w, r, err)
		return
	}
	s.showSettings(w, r, func(v *settingsView) {
		v.css, v.problems = src, map[app.Field]string{app.FieldCSS: problem}
	})
}
