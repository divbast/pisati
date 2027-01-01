// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/core/closed"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The paths of the sign-in with the OIDC provider.
const (
	// oidcStartPath begins a sign-in with the provider.
	oidcStartPath = "/oidc/start"
	// oidcCallbackPath is the redirect URI the provider sends its answer
	// back to.
	oidcCallbackPath = app.CallbackPath
	// oidcUsernamePath is where a first sign-in chooses a username.
	oidcUsernamePath = "/oidc/username"
	// accountLinkPath links the provider's account, and
	// accountUnlinkPath unlinks it.
	accountLinkPath   = "/account/oidc/link"
	accountUnlinkPath = "/account/oidc/unlink"
	// confirmOIDCPath begins a step-up through the provider.
	confirmOIDCPath = confirmPath + "/oidc"
	// oidcAnswerPath shows what a callback came to, when that is a page:
	// the callback sends the browser on to it, so that its address, which
	// holds the provider's answer, stays in no history and is never sent
	// again by a refresh.
	oidcAnswerPath = "/oidc/answer"
)

// shown is what the answer page shows, as its query's shown names it.
type shown string

// The answers.
const (
	shownPasskey     shown = "passkey"
	shownRefused     shown = "sign-up-closed"
	shownWaiting     shown = "waiting"
	shownInUse       shown = "in-use"
	shownFailed      shown = "failed"
	shownUnreachable shown = "unreachable"
	shownStartOver   shown = "start-over"
	shownTooMany     shown = "too-many"
)

// The answer page's query: what it shows, the purpose of the flow the
// callback ended, the next the flow carried, and, for an account the
// limit of new accounts held back, how many whole seconds to wait.
const (
	shownField   = "shown"
	purposeField = "purpose"
	waitField    = "wait"
)

// toAnswer sends the browser on from the callback to the answer page,
// showing what, for a flow of purpose p, carrying next.
func toAnswer(w http.ResponseWriter, what shown, p app.ProviderPurpose, next nextPage) {
	q := url.Values{shownField: {string(what)}, purposeField: {p.String()}}
	if next.carried {
		q.Set(string(nextField), next.path.String())
	}
	redirectTo(w, oidcAnswerPath+"?"+q.Encode())
}

// longestNewAccountWait is the longest the limit of new accounts ever
// asks a browser to wait, in whole seconds: the time a client's empty
// bucket takes to get one token back, as httpx.NewAccountLimiterOptions
// sets it. An IPv6 network's bucket refills faster, so its waits are
// shorter.
func longestNewAccountWait() int64 {
	return int64(math.Ceil(1 / float64(httpx.NewAccountLimiterOptions().Rate)))
}

// toTooMany sends the browser on from the callback to the answer page,
// showing that the limit of new accounts held back the account a first
// sign-in would make, for limited's wait: at least a second, so that the
// page always has one to give, and at most longestNewAccountWait.
func toTooMany(w http.ResponseWriter, limited *app.RateLimitedError) {
	wait := min(max(limited.RetryAfterSeconds(), 1), longestNewAccountWait())
	q := url.Values{
		shownField: {string(shownTooMany)}, purposeField: {app.PurposeSignIn.String()},
		waitField: {strconv.FormatInt(wait, 10)},
	}
	redirectTo(w, oidcAnswerPath+"?"+q.Encode())
}

// oidcAnswerPage shows what the callback that sent the browser here came
// to, as its query names it: a passkey to prove, sign-up closed, an
// application that waits, a provider account in use, the provider's
// failure, or that it cannot be reached, each on the page the flow began
// on, that the flow must start again, or that the limit of new accounts
// held the account back, 429 with its wait as Retry-After, never more than
// longestNewAccountWait. A query that
// names none of them, or no purpose, or a wait that is not a whole number
// of seconds above 0, is the 404 page; so is every query on a site that
// offers no provider, whose callback sends no browser here.
func (s *Site) oidcAnswerPage(w http.ResponseWriter, r *http.Request) {
	l := msg.English
	if !s.oidc.Offered() {
		s.WriteError(w, r, &app.NotFoundError{})
		return
	}
	q := r.URL.Query()
	p, ok := closed.Parse(q.Get(purposeField), app.PurposeSignIn)
	if !ok {
		s.WriteError(w, r, &app.NotFoundError{})
		return
	}
	next := nextIn(q)
	switch shown(q.Get(shownField)) {
	case shownPasskey:
		//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
		s.renderWithPasskey(w, r, http.StatusOK, s.page(r, msg.ProveTitle(l)),
			provePasskey(l, signInPasskey(l, next.field())))
	case shownRefused:
		s.problem(w, r, http.StatusForbidden, msg.SignupTitle(l), msg.SignupClosed(l))
	case shownWaiting:
		pg := s.page(r, msg.WaitingTitle(l))
		pg.signedIn = false
		s.renderPage(w, r, http.StatusOK, pg, waitingContent(l))
	case shownInUse:
		s.showAccount(w, r, http.StatusOK, msg.ProviderInUse(l, s.oidc.Name()))
	case shownFailed:
		s.providerProblem(w, r, p, next, msg.ProviderFailed(l, s.oidc.Name()))
	case shownUnreachable:
		s.providerProblem(w, r, p, next, msg.ProviderUnreachable(l, s.oidc.Name()))
	case shownStartOver:
		s.render(w, r, http.StatusOK, msg.StartOverTitle(l), startOver(l))
	case shownTooMany:
		wait, err := strconv.ParseInt(q.Get(waitField), 10, 64)
		if err != nil || wait < 1 {
			s.WriteError(w, r, &app.NotFoundError{})
			return
		}
		// The query is the browser's to change: it never asks for longer
		// than the limit ever makes anyone wait.
		w.Header().Set("Retry-After", strconv.FormatInt(min(wait, longestNewAccountWait()), 10))
		s.problem(w, r, http.StatusTooManyRequests, msg.TooManyTitle(l), msg.TooManyBody(l))
	default:
		s.WriteError(w, r, &app.NotFoundError{})
	}
}

// The fields of the provider's forms, beside nextField and the
// username's and the note's.
const (
	// viaField, set to viaProvider, is an invite's form that signs in with
	// the provider in place of choosing a username.
	viaField app.Field = "via"
	// viaProvider is viaField's one value.
	viaProvider string = "provider"
)

// toProvider answers res, what a start of a flow with the provider of
// purpose p came to: for *GoToProvider, the flow's cookie and a page of
// its own, 200, which no cache stores and which sends no Referer on,
// that sends the browser to the provider at once, with a meta refresh,
// and holds a plain link there too, for a browser that does not follow
// the refresh. A meta refresh is a navigation of the page's own, so the
// form's POST stays same-origin and form-action 'self' holds. For
// *ProviderUnreachable, the page the start was made from, saying so.
func (s *Site) toProvider(w http.ResponseWriter, r *http.Request, res app.Result, p app.ProviderPurpose, next nextPage) {
	l := msg.English
	switch res := res.(type) {
	case *app.GoToProvider:
		http.SetCookie(w, &res.Flow)
		w.Header().Set("Referrer-Policy", "no-referrer")
		text := msg.ProviderSignInButton(l, s.oidc.Name())
		pg := s.page(r, text)
		pg.refresh = res.URL
		s.renderPage(w, r, http.StatusOK, pg, providerRedirect(text, res.URL))
	case *app.ProviderUnreachable:
		s.providerProblem(w, r, p, next, msg.ProviderUnreachable(l, s.oidc.Name()))
	case *app.SignedIn, *app.NeedSecondFactor, *app.NeedPasskey, *app.WrongCredentials, *app.WrongCode, *app.StartOver,
		*app.AlreadyDone, *app.Throttled, *app.Continue, *app.Waiting, *app.SignInNext, *app.ProviderFailed,
		*app.ProviderInUse, *app.ChooseUsername, *app.SignupRefused, *app.Linked,
		*app.SetUpInRecovery:
		s.serverError(w, r, fmt.Errorf("app.OIDC.Start gave %T, which it never gives, which is a bug in Pisati", res))
	default:
		s.serverError(w, r, fmt.Errorf("app.OIDC.Start gave %T, which web does not know, which is a bug in Pisati", res))
	}
}

// providerProblem answers a flow with the provider of purpose p that came
// to problem with the page it began on, saying so: the sign-in page,
// carrying next; the confirm page, carrying next; or the account's page.
func (s *Site) providerProblem(w http.ResponseWriter, r *http.Request, p app.ProviderPurpose, next nextPage, problem string) {
	switch p {
	case app.PurposeLink:
		s.showAccount(w, r, http.StatusOK, problem)
	case app.PurposeStepUp:
		sess, ok := SessionFrom(r.Context())
		if !ok {
			s.WriteError(w, r, &app.UnauthenticatedError{})
			return
		}
		v := s.confirmViewOf(sess, next.field(), "")
		v.problem = problem
		s.showConfirm(w, r, http.StatusOK, v)
	case app.PurposeSignIn:
		s.showSignIn(w, r, http.StatusOK, signInView{next: next.field(), problem: problem})
	default:
		s.serverError(w, r, fmt.Errorf("a flow with the provider has the purpose %d, which web does not know, which is a "+
			"bug in Pisati", p))
	}
}

// oidcStart answers the sign-in page's provider button: a sign-in with the
// provider begins, replacing the browser's flow, carrying the next the
// form carries, as toProvider answers it.
func (s *Site) oidcStart(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, nextField)
	if !ok {
		return
	}
	s.startProvider(w, r, app.ProviderRequest{Purpose: app.PurposeSignIn}, nextIn(form))
}

// startProvider begins the flow with the provider that req asks for, from
// r's browser, carrying next, as toProvider answers it; an error as
// WriteError answers it.
func (s *Site) startProvider(w http.ResponseWriter, r *http.Request, req app.ProviderRequest, next nextPage) {
	flow, _ := flowToken(r, s.flows)
	req.Session, _ = SessionFrom(r.Context())
	req.Agent, req.Flow, req.Next = auth.ReadAgent(r.UserAgent()), flow, next.field()
	res, err := s.oidc.Start(r.Context(), req)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.toProvider(w, r, res, req.Purpose, next)
}

// confirmOIDC answers the confirm page's provider button: a step-up
// through the provider begins, carrying the next the form carries.
func (s *Site) confirmOIDC(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, nextField)
	if !ok {
		return
	}
	s.startProvider(w, r, app.ProviderRequest{Purpose: app.PurposeStepUp}, nextIn(form))
}

// linkOIDC answers the security page's Link button: a link of the
// provider's account begins, which needs a fresh step-up, as WriteError
// answers its lack, and the account's current credential, as a change of
// a passkey does, which passkeyRefused answers the refusal of.
func (s *Site) linkOIDC(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, currentFields(app.FieldPasskey)...)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	flow, _ := flowToken(r, s.flows)
	current := s.currentPasskeyOf(r, form, sess)
	req := app.ProviderRequest{
		Purpose: app.PurposeLink, Session: sess, Agent: auth.ReadAgent(r.UserAgent()), Flow: flow,
		Current: current, Device: deviceCookie(r, s.throttle),
	}
	res, err := s.oidc.Start(r.Context(), req)
	if s.passkeyRefused(w, r, refusedOn(linkProviderForm, sess, current), err) {
		return
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.toProvider(w, r, res, req.Purpose, nextPage{})
}

// unlinkOIDC answers the security page's Unlink button: the provider's
// account is unlinked, as app.OIDC.Unlink says, after the account's
// current credential, and answered as a change of a passkey is.
func (s *Site) unlinkOIDC(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, currentFields(app.FieldPasskey)...)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	current := s.currentPasskeyOf(r, form, sess)
	c, err := s.oidc.Unlink(r.Context(), sess, current, deviceCookie(r, s.throttle))
	if s.passkeyRefused(w, r, refusedOn(unlinkProviderForm, sess, current), err) {
		return
	}
	s.changed(w, &c)
}

// oidcCallback answers the provider's answer, which the browser brings
// back to the redirect URI: app.OIDC.Callback, with the browser's flow
// cookie, the query, its device cookie and its session, and then, by what
// it comes to, the end of a sign-in or a step-up, the next page, a second
// step, a passkey to prove, the page that chooses a username, the
// account's page after a link, or the page the flow began on, saying why
// not; an account the limit of new accounts holds back, the answer page
// saying so, so that even that refusal is never a page at the callback's
// address. Each answer to a sign-in's step is counted, as the password's
// is.
func (s *Site) oidcCallback(w http.ResponseWriter, r *http.Request) {
	flow, _ := flowToken(r, s.flows)
	sess, _ := SessionFrom(r.Context())
	out, err := s.oidc.Callback(r.Context(), app.ProviderCallback{
		Flow: flow, Query: r.URL.Query(), Agent: auth.ReadAgent(r.UserAgent()), Device: deviceCookie(r, s.throttle),
		Session: sess,
		// An account the callback makes passes the limit of new accounts,
		// as the sign-up form does.
		NewAccount: func() (time.Duration, bool) { return s.newAccounts.Admit(r, s.ip) },
	})
	if limited, held := errors.AsType[*app.RateLimitedError](err); held {
		toTooMany(w, limited)
		return
	}
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	next := nextPage{}
	if p, ok := parseLocalPath(out.Next); ok {
		next = nextPage{path: p, carried: true}
	}
	s.afterProvider(w, r, out.Result, out.Purpose, next, "app.OIDC.Callback")
}

// afterProvider answers res, what a flow with the provider of purpose p
// came to, as by, the use case that gave it, says, carrying next: always
// with a redirect, to the next page, a step of the sign-in, or the answer
// page, so that the callback's address never stays as the page's.
func (s *Site) afterProvider(w http.ResponseWriter, r *http.Request, res app.Result, p app.ProviderPurpose, next nextPage,
	by string,
) {
	if err := s.countProviderSignIn(r, res, p); err != nil {
		s.serverError(w, r, err)
		return
	}
	switch res := res.(type) {
	case *app.SignedIn:
		s.finishSignIn(w, r, res, next)
	case *app.NeedSecondFactor:
		http.SetCookie(w, &res.Flow)
		redirectTo(w, next.on(codePath))
	case *app.NeedPasskey:
		s.clearFlow(w, r)
		toAnswer(w, shownPasskey, p, next)
	case *app.ChooseUsername:
		http.SetCookie(w, &res.Flow)
		redirectTo(w, next.on(oidcUsernamePath))
	case *app.SignupRefused:
		s.clearFlow(w, r)
		toAnswer(w, shownRefused, p, next)
	case *app.Waiting:
		s.afterProviderWaiting(w, r, res, p, next)
	case *app.Linked:
		s.afterProviderLinked(w, r, res)
	case *app.ProviderInUse:
		s.clearFlow(w, r)
		toAnswer(w, shownInUse, p, next)
	case *app.ProviderFailed:
		s.clearFlow(w, r)
		toAnswer(w, shownFailed, p, next)
	case *app.ProviderUnreachable:
		s.clearFlow(w, r)
		toAnswer(w, shownUnreachable, p, next)
	case *app.StartOver:
		s.clearFlow(w, r)
		toAnswer(w, shownStartOver, p, next)
	case *app.WrongCredentials, *app.WrongCode, *app.AlreadyDone, *app.Throttled, *app.Continue, *app.SignInNext,
		*app.GoToProvider, *app.SetUpInRecovery:
		s.serverError(w, r, fmt.Errorf("%s gave %T, which it never gives, which is a bug in Pisati", by, res))
	default:
		s.serverError(w, r, fmt.Errorf("%s gave %T, which web does not know, which is a bug in Pisati", by, res))
	}
}

// countProviderSignIn counts res, what a flow with the provider of purpose
// p came to: a sign-in is counted as any sign-in is, and a step-up done as
// any step-up is, signed in. A link, and a step-up refused or started
// over, are counted nowhere: no one typed anything.
func (s *Site) countProviderSignIn(r *http.Request, res app.Result, p app.ProviderPurpose) error {
	_, steppedUp := res.(*app.SignedIn)
	if p == app.PurposeSignIn || (p == app.PurposeStepUp && steppedUp) {
		return s.countSignIn(r, res)
	}
	return nil
}

// afterProviderWaiting answers a sign-in with the provider that waits for
// an approval: it sets the session, and the device cookie when there is
// one, and sends the browser to the answer page.
func (s *Site) afterProviderWaiting(w http.ResponseWriter, r *http.Request, res *app.Waiting, p app.ProviderPurpose,
	next nextPage,
) {
	replaceCookie(w.Header(), &res.Session)
	if res.Device.Name != "" {
		http.SetCookie(w, &res.Device)
	}
	s.clearFlow(w, r)
	toAnswer(w, shownWaiting, p, next)
}

// afterProviderLinked answers a link to the provider: to the account's
// page, or with the session it changed to, when it changed one.
func (s *Site) afterProviderLinked(w http.ResponseWriter, r *http.Request, res *app.Linked) {
	s.clearFlow(w, r)
	if res.Session.Name == "" {
		redirectTo(w, accountPath)
		return
	}
	s.changed(w, &res.Session)
}

// chooseView is what the page where a first sign-in chooses a username
// shows: whether it asks for an application's note, as the site's
// sign-up mode says, the provider's name, the next its form carries, and
// the two fields, each with what was wrong with it.
type chooseView struct {
	note       bool
	name, next string
	username   usernameView
	noteField  noteView
}

// oidcUsernamePage serves the page where a first sign-in with the
// provider chooses a username, when the browser's flow cookie names one
// that is live: its field filled with the username the provider
// suggested, if any. Any other browser is sent to sign in.
func (s *Site) oidcUsernamePage(w http.ResponseWriter, r *http.Request) {
	next := nextIn(r.URL.Query())
	flow, _ := flowToken(r, s.flows)
	choice, live, err := s.oidc.Choice(r.Context(), flow)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	if !live {
		redirectTo(w, next.on(signInPath))
		return
	}
	v := chooseView{note: choice.Note, name: s.oidc.Name(), next: next.field()}
	if choice.Suggested.String() != "" {
		v.username.value = choice.Suggested.String()
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.showChoose(w, r, http.StatusOK, v)
}

// showChoose answers with status and the page v describes.
func (s *Site) showChoose(w http.ResponseWriter, r *http.Request, status int, v chooseView) {
	l := msg.English
	title := msg.ChooseUsernameTitle(l)
	if v.note {
		title = msg.SignupTitle(l)
	}
	s.render(w, r, status, title, chooseContent(l, v))
}

// oidcUsernamePost answers the page's form: the username and the note,
// each trimmed of the space around it, go to app.OIDC.ChooseUsername,
// with the browser's flow cookie, device cookie and session. A name or a
// note refused gets the page again, saying so beside each field; what
// else it comes to is answered as a callback's is.
func (s *Site) oidcUsernamePost(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, usernameField, noteField, nextField)
	if !ok {
		return
	}
	next := nextIn(form)
	typed, note := form.Get(string(usernameField)), strings.ReplaceAll(form.Get(string(noteField)), "\r\n", "\n")
	flow, _ := flowToken(r, s.flows)
	sess, _ := SessionFrom(r.Context())
	res, err := s.oidc.ChooseUsername(r.Context(), app.ProviderUsername{
		Flow: flow, Username: strings.TrimSpace(typed), Note: strings.TrimSpace(note),
		Agent: auth.ReadAgent(r.UserAgent()), Device: deviceCookie(r, s.throttle), Session: sess,
	})
	if err != nil {
		l := msg.English
		v, ours := signupProblems(l, err)
		if !ours {
			s.WriteError(w, r, err)
			return
		}
		choice, live, cerr := s.oidc.Choice(r.Context(), flow)
		if cerr != nil || !live {
			s.WriteError(w, r, errors.Join(err, cerr))
			return
		}
		//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
		s.showChoose(w, r, http.StatusOK, chooseView{
			note: choice.Note, name: s.oidc.Name(), next: next.field(),
			username:  usernameView{value: typed, problem: v.username.problem},
			noteField: noteView{value: note, problem: v.note.problem},
		})
		return
	}
	s.afterProvider(w, r, res, app.PurposeSignIn, next, "app.OIDC.ChooseUsername")
}
