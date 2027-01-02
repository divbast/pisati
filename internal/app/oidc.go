// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/outbound"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// CallbackPath is the path of the redirect URI Pisati gives the
// provider: <base URL>/oidc/callback, exactly.
const CallbackPath = "/oidc/callback"

// AuthTimeSkew is how much earlier than its step-up began a provider's
// auth_time may be, and still prove a fresh sign-in there: 60 s, for the
// clocks of Pisati and the provider.
const AuthTimeSkew = 60 * time.Second

// maxSubject bounds a provider's subject, as OpenID Connect Core 1.0
// §2 bounds sub: 255 ASCII characters.
const maxSubject = 255

// randomBytes is how many random bytes each of a provider flow's state,
// nonce and PKCE verifier is drawn from: 32, written in base64url
// without padding as 43 characters, which RFC 7636 §4.1 takes as a
// verifier's least length.
const randomBytes = 32

// ProviderPurpose is what a flow with the OIDC provider is for. String
// spells each as a flow's state holds it. The zero ProviderPurpose is
// none, which no flow has.
type ProviderPurpose uint8

// The purposes of a flow with the provider.
const (
	// PurposeSignIn is a sign-in, by a browser that names no account: the
	// provider's account says which, or a new one is made, as the site's
	// sign-up mode says.
	PurposeSignIn ProviderPurpose = iota + 1
	// PurposeLink links the provider's account to the account of the
	// session that asked.
	PurposeLink
	// PurposeStepUp is a fresh sign-in at the provider, by the session
	// that asked, as a step-up.
	PurposeStepUp
)

// String returns p as a flow's state spells it, as in sign-in; "" for
// the zero ProviderPurpose and any value that is not one of the
// constants.
func (p ProviderPurpose) String() string {
	switch p {
	case PurposeSignIn:
		return "sign-in"
	case PurposeLink:
		return "link"
	case PurposeStepUp:
		return "step-up"
	}
	return ""
}

// ProviderRequest is a flow with the provider asked for: its Purpose; the
// Session the request came with, which a link and a step-up are of, the
// zero Session for none; the Invite a sign-in began on, the zero Token
// for none; the Agent the request came from; Flow, the token of the
// browser's flow cookie, which the new flow replaces, the zero Token for
// none; and Next, the page the browser goes to once the flow is done, ""
// for none, which Callback gives back as it is.
type ProviderRequest struct {
	Purpose ProviderPurpose
	Session Session
	Invite  auth.Token
	Agent   auth.Agent
	Flow    auth.Token
	Next    string
	// Current is the account's current credential, which a link alone
	// takes, and needs; Device is the browser's device cookie, which its
	// check goes through.
	Current Current
	Device  DeviceCookie
}

// ProviderCallback is the provider's answer, as the browser brought it
// back to the redirect URI: Flow, the token of its flow cookie; Query,
// the callback's query; and, as for a PasswordAttempt, Agent, Device and
// Session.
type ProviderCallback struct {
	Flow    auth.Token
	Query   url.Values
	Agent   auth.Agent
	Device  DeviceCookie
	Session Session
	// NewAccount admits, or holds back, an account the callback would
	// make, as the per-IP limit of new accounts judges the request: how
	// long to wait, and whether it may. A callback that makes an account
	// with none is a bug, and an error.
	NewAccount func() (time.Duration, bool)
}

// ProviderOutcome is what a callback came to: its Result, the Purpose its
// flow had, PurposeSignIn when the callback names no flow, and the Next
// that flow carried, "" for none.
type ProviderOutcome struct {
	Result  Result
	Purpose ProviderPurpose
	Next    string
}

// ProviderUsername is a first sign-in's username chosen, as the form
// sent it: Flow, the token of the browser's flow cookie; Username and
// Note as they were typed, with the space around each trimmed; and, as
// for a PasswordAttempt, Agent, Device and Session.
type ProviderUsername struct {
	Flow           auth.Token
	Username, Note string
	Agent          auth.Agent
	Device         DeviceCookie
	Session        Session
}

// ProviderChoice is what the page where a first sign-in chooses a
// username shows: the username the provider suggested, the zero Username
// for none, and whether the form asks for an application's note, as the
// site's sign-up mode says.
type ProviderChoice struct {
	Suggested account.Username
	Note      bool
}

// OIDCDeps is what NewOIDC builds OIDC from, each required: Config, the
// provider's settings, with an issuer; Secret, the client secret, as main
// read it; Base, the site's base URL, which the redirect URI is on;
// Client, the HTTP client every request to the provider goes through,
// outbound's, with the issuer's host exempt; the store and the use cases
// a sign-in reads and writes; Logger, the operator's log; Clock; Rand,
// which the state, the nonce and the verifier are drawn from, safe for
// concurrent use; and Mode, the site's mode, config.Site.Mode, whose zero
// value is multi: in single mode no one signs up through the provider,
// with an invite or without.
type OIDCDeps struct {
	Config   config.OIDC
	Secret   config.Secret
	Base     config.BaseURL
	Client   *http.Client
	Store    *store.Store
	Accounts *Accounts
	Flows    *Flows
	Sessions *Sessions
	Log      *SecurityLog
	SignIn   *SignIn
	// Passkeys checks the current credential a link and an unlink ask
	// for, a passkey among them.
	Passkeys *Passkeys
	Logger   *slog.Logger
	Clock    func() time.Time
	Rand     io.Reader
	Mode     site.Mode
}

// OIDC signs visitors in with the site's one OpenID Connect provider,
// links a provider's account to an account and unlinks it, and steps a
// session up through the provider, by the authorization code flow alone,
// as RFC 9700 and OWASP's OAuth 2.0 cheat sheet ask:
//   - PKCE with S256, a state and a nonce, each of 32 random bytes, a new
//     set for every flow, kept sealed in the browser's flow, and each used
//     once, as the flow is spent by the first callback that names it;
//   - the redirect URI exactly <base URL>/oidc/callback;
//   - RFC 9207's iss, checked whenever the provider's answer has one, and
//     required whenever its discovery document says it sends one;
//   - the ID token checked by go-oidc, its signature, issuer, audience
//     and expiry, and its nonce and authorized party here.
//
// It keeps no token of the provider's: of the token response it reads
// the ID token's subject, preferred_username, auth_time, amr and acr, once
// checked, and drops the access and refresh tokens at once. An account is
// keyed by the issuer and the subject alone, never by an email or a
// username. The discovery document is fetched at the first flow, and kept
// once it is fetched, so that Pisati starts while the provider is down.
//
// Its methods are safe for concurrent use. A nil *OIDC is a site with no
// provider: Offered is false, and every other method is *NotFoundError.
type OIDC struct {
	issuer, name, redirect string
	clientID               string
	secret                 config.Secret
	scopes                 []string
	mfaAMR, mfaACR         []string
	local                  bool
	client                 *http.Client
	store                  *store.Store
	accounts               *Accounts
	flows                  *Flows
	sessions               *Sessions
	log                    *SecurityLog
	signIn                 *SignIn
	passkeys               *Passkeys
	logger                 *slog.Logger
	clock                  func() time.Time
	rnd                    io.Reader
	mode                   site.Mode

	// keys is the context the provider's key set is fetched under, as
	// long as Pisati serves, which no request's end stops.
	keys context.Context //nolint:containedctx // go-oidc's key set keeps the context it is made with for every later fetch of the keys, which outlive the request that first needs them; NewOIDC's caller gives the one that lasts as long as Pisati serves, so the fetches stop with it and carry no request's values
	// slot, a channel of one, is held by the flow that fetches the
	// discovery document, so that one fetch runs at a time; a flow that
	// waits for it leaves when its own request ends. It guards found, the
	// provider as its discovery document gave it, nil until a fetch
	// succeeds.
	slot  chan struct{}
	found *discovered

	// oldLinksDropped is whether dropOldLinks has done its work.
	oldLinksDropped atomic.Bool
}

// discovered is what the provider's discovery document said, as a flow
// uses it.
type discovered struct {
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
	// iss is whether the provider sends RFC 9207's iss.
	iss bool
}

// NewOIDC returns the OIDC d describes, or an error naming each of d's
// fields that is missing: a Config with no issuer, client ID or name, no
// Secret, the zero Base, no Client, a store Open did not return, a use
// case its constructor did not make, no Logger, Clock or Rand. It
// reaches nothing: the provider is first asked for its discovery
// document by the first flow. The provider's keys are fetched under ctx,
// which lasts as long as Pisati serves, and no request's.
func NewOIDC(ctx context.Context, d OIDCDeps) (*OIDC, error) {
	issuer, _ := d.Config.Issuer.Get()
	if err := oidcDepsMissing(d); err != nil {
		return nil, err
	}
	scopes := slices.Clone(d.Config.Scopes)
	if !slices.Contains(scopes, oidc.ScopeOpenID) {
		scopes = append([]string{oidc.ScopeOpenID}, scopes...)
	}
	return &OIDC{
		issuer: issuer.String(), name: d.Config.Name, redirect: d.Base.String() + CallbackPath,
		clientID: d.Config.ClientID, secret: d.Secret, scopes: scopes,
		mfaAMR: slices.Clone(d.Config.MFAAMR), mfaACR: slices.Clone(d.Config.MFAACR),
		local:  issuer.Scheme == "http",
		client: d.Client, store: d.Store, accounts: d.Accounts, flows: d.Flows, sessions: d.Sessions, log: d.Log,
		signIn: d.SignIn, passkeys: d.Passkeys, logger: d.Logger, clock: d.Clock, rnd: d.Rand,
		mode: d.Mode, keys: ctx, slot: make(chan struct{}, 1),
	}, nil
}

// oidcDepsMissing returns an error naming each of d's fields that
// NewOIDC needs and d lacks, in the order of OIDCDeps; nil when d has
// them all.
func oidcDepsMissing(d OIDCDeps) error {
	_, issuerSet := d.Config.Issuer.Get()
	return missingDeps("app.NewOIDC", "OIDCDeps",
		depNeed{"Config.Issuer", "the provider's issuer", !issuerSet},
		depNeed{"Config.ClientID", "the client ID", d.Config.ClientID == ""},
		depNeed{"Config.Name", "the provider's name", d.Config.Name == ""},
		depNeed{"Secret", "the client secret", len(d.Secret.Reveal()) == 0},
		depNeed{"Base", "the site's base URL (the zero BaseURL)", d.Base == (config.BaseURL{})},
		depNeed{"Client", "the HTTP client the provider is reached through", d.Client == nil},
		depNeed{"Store", "a store that store.Open returned", d.Store.DB() == nil},
		depNeed{"Accounts", "Accounts that NewAccounts made", d.Accounts.Made() != nil},
		depNeed{"Flows", "Flows that NewFlows made", d.Flows.Made() != nil},
		depNeed{"Sessions", "Sessions that NewSessions made", d.Sessions.Made() != nil},
		depNeed{"Log", "a SecurityLog that NewSecurityLog made", d.Log.Made() != nil},
		depNeed{"SignIn", "a SignIn that NewSignIn made", d.SignIn.Made() != nil},
		depNeed{"Passkeys", "Passkeys that NewPasskeys made", d.Passkeys.Made() != nil},
		depNeed{"Logger", "the operator's log", d.Logger == nil},
		depNeed{"Clock", "a clock", d.Clock == nil},
		depNeed{"Rand", "a random source", d.Rand == nil},
		depNeed{"Mode", "one of the site's modes", d.Mode.String() == ""},
	)
}

// Offered reports whether the site has a provider to sign in with: false
// for a nil OIDC and for the zero OIDC, which a site with none is given.
func (o *OIDC) Offered() bool {
	return o != nil && o.store != nil
}

// Name returns what the site calls its provider, as the sign-in button
// shows it; "" for the zero OIDC, which serve gives a site with none, and
// for a nil one.
func (o *OIDC) Name() string {
	if !o.Offered() {
		return ""
	}
	return o.name
}

// ready returns *NotFoundError for a site with no provider.
func (o *OIDC) ready() error {
	if !o.Offered() {
		return &NotFoundError{}
	}
	return nil
}

// The operator's log's records of the provider. None ever holds a code, a
// state, a nonce, a token or a claim's value.
const (
	providerUnreachable = "the OIDC provider could not be reached, so no one can sign in with it until it can"
	providerRefused     = "sign-in with the OIDC provider refused, and its visitor told to try again"
	providerAccountMade = "account made by a first sign-in with the OIDC provider"
)

// issuerSetting names the setting a record about the provider points to.
const issuerSetting = "oidc.issuer (PISATI_OIDC_ISSUER)"

// unreachable logs why the provider could not be reached, in the words of
// a reason that names no URL, and returns *ProviderUnreachable.
func (o *OIDC) unreachable(ctx context.Context, step string, err error) Result {
	reason, fix := "Pisati could not connect to the provider, or the provider did not answer in time",
		"check that this machine can reach the provider, and that "+issuerSetting+" names it"
	switch _, mismatch := errors.AsType[*oidc.IssuerMismatchError](err); {
	case mismatch:
		reason, fix = "the provider's discovery document names another issuer than "+issuerSetting+" does",
			"set "+issuerSetting+" to the issuer the provider's discovery document names, exactly"
	case errors.Is(err, outbound.ErrAddressRefused):
		reason, fix = "the provider's discovery document names an endpoint on a host other than the issuer's, at a "+
			"private or reserved address, which Pisati does not connect to",
			"serve the provider's endpoints from the issuer's own host and port"
	case errors.Is(err, errDiscovery):
		reason, fix = err.Error(), "check the provider's settings, and that "+issuerSetting+" names it"
	}
	o.logger.WarnContext(ctx, providerUnreachable, "step", step, "reason", reason, "fix", fix)
	return &ProviderUnreachable{}
}

// errDiscovery is a discovery document Pisati cannot use. Its text is a
// reason the operator's log gives.
var errDiscovery = errors.New("the provider's discovery document cannot be used")

// discovery returns the provider as its discovery document gave it,
// fetching the document the first time, and again after a fetch that
// failed; a document fetched is kept. While another flow fetches it, it
// waits until that fetch ends, or returns ctx's error once ctx ends.
func (o *OIDC) discovery(ctx context.Context) (*discovered, error) {
	select {
	case o.slot <- struct{}{}:
	case <-ctx.Done():
		return nil, fmt.Errorf("the request ended while it waited for the provider's discovery document: %w", ctx.Err())
	}
	defer func() { <-o.slot }()
	if o.found != nil {
		return o.found, nil
	}
	ctx = oidc.ClientContext(ctx, o.client)
	p, err := oidc.NewProvider(ctx, o.issuer)
	if err != nil {
		return nil, err
	}
	var meta struct {
		ISS         bool     `json:"authorization_response_iss_parameter_supported"`
		AuthMethods []string `json:"token_endpoint_auth_methods_supported"`
		JWKS        string   `json:"jwks_uri"`
	}
	if err := p.Claims(&meta); err != nil {
		return nil, fmt.Errorf("%w: it does not read as a discovery document", errDiscovery)
	}
	ep := p.Endpoint()
	for _, raw := range []string{ep.AuthURL, ep.TokenURL, meta.JWKS} {
		if !o.endpointOK(raw) {
			return nil, fmt.Errorf("%w: it names no authorization, token or keys endpoint, or one that is not https. "+
				"Plain http is allowed only for an endpoint on this machine, and only when the issuer uses http too",
				errDiscovery)
		}
	}
	// client_secret_basic, unless the provider names only client_secret_post:
	// OpenID Connect's default when it names none.
	ep.AuthStyle = oauth2.AuthStyleInHeader
	if len(meta.AuthMethods) > 0 && !slices.Contains(meta.AuthMethods, "client_secret_basic") &&
		slices.Contains(meta.AuthMethods, "client_secret_post") {
		ep.AuthStyle = oauth2.AuthStyleInParams
	}
	o.found = &discovered{
		oauth: oauth2.Config{
			ClientID: o.clientID, ClientSecret: string(o.secret.Reveal()), Endpoint: ep, RedirectURL: o.redirect,
			Scopes: slices.Clone(o.scopes),
		},
		// The key set's fetches outlive the request that first asks for
		// them, as go-oidc keeps the keys it fetched.
		//nolint:contextcheck // the key set keeps this context for every later fetch, so it is o.keys, which lasts as long as Pisati serves, never the request's that first asks
		verifier: p.VerifierContext(oidc.ClientContext(o.keys, o.client),
			&oidc.Config{ClientID: o.clientID, Now: o.clock}),
		iss: meta.ISS,
	}
	return o.found, nil
}

// endpointOK reports whether raw is an endpoint a flow may use: an https
// URL, or an http one on this machine, localhost, 127.0.0.1 or ::1, when
// the issuer itself is on plain http, as only one on this machine may be.
func (o *OIDC) endpointOK(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	switch host := u.Hostname(); u.Scheme {
	case "https":
		return true
	case "http":
		return o.local && (host == "localhost" || host == "127.0.0.1" || host == "::1")
	default:
		return false
	}
}

// draw returns randomBytes from o's random source, written in base64url
// without padding.
func (o *OIDC) draw(what string) (string, error) {
	b := make([]byte, randomBytes)
	if _, err := io.ReadFull(o.rnd, b); err != nil {
		return "", fmt.Errorf("the %d random bytes of %s cannot be read: %w", randomBytes, what, err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// Start begins a flow with the provider, for r: a new state, nonce and
// PKCE verifier, drawn in that order, held in a new flow that replaces the
// browser's, r.Flow, and the authorize request's URL, for the browser to
// go to. It returns *GoToProvider with that URL and the flow's cookie, or
// *ProviderUnreachable when the provider's discovery document cannot be
// fetched, which starts no flow. The request asks for the code alone,
// with the scopes, the exact redirect URI, the state, the nonce and the
// S256 challenge; a step-up adds prompt=login and max_age=0, so that the
// provider signs its user in again.
//
// A link needs a session that may make a sensitive change, as one of
// account.ScopeFull that stepped up within auth.StepUpWindow: else
// *UnauthenticatedError, *ForbiddenError or *StepUpRequiredError; and
// r.Current, the account's current credential, as Asks says it asks for
// one, checked as Passkeys checks a change's, through r.Device: a wrong one
// is *InvalidError of its field with Wrong, counted, and starts nothing.
// The flow it starts is marked as begun after it, and the callback links
// nothing for a flow that is not. The same form sent again by r.Session,
// once the first submit has begun its link, as Flows.begunBy finds it,
// begins none and checks no credential, so the code the first took counts
// no failure: it returns *GoToProvider with the first's URL and the zero
// http.Cookie, so the browser keeps the cookie the first gave it. The
// throttle still judges a code first: one it holds back is a
// *RateLimitedError.
//
// A step-up needs a session of account.ScopeFull, of an account linked to
// the provider: else *UnauthenticatedError or *ForbiddenError. A sign-in
// needs nothing; only it takes an invite. A purpose that is none is a bug,
// and an error; so is a random source that fails.
func (o *OIDC) Start(ctx context.Context, r ProviderRequest) (Result, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	switch r.Purpose {
	case PurposeSignIn:
		return o.authorize(ctx, r, ForNoUser(), nil)
	case PurposeLink:
		return o.startLink(ctx, r)
	case PurposeStepUp:
		user, ok := r.Session.User()
		switch {
		case !ok:
			return nil, &UnauthenticatedError{}
		case r.Session.Scope() != account.ScopeFull:
			return nil, &ForbiddenError{}
		}
		linked, err := o.Linked(ctx, user)
		if err != nil {
			return nil, err
		}
		if !linked {
			return nil, &ForbiddenError{}
		}
		return o.authorize(ctx, r, ForUser(user), nil)
	}
	return nil, fmt.Errorf("app.OIDC.Start was given the purpose %d, which is none, %s", r.Purpose, bug)
}

// startLink is Start for PurposeLink: once r's session is sensitive
// enough and its current credential checks, it asks the provider to link
// the account, in the flow r's form began, as changeOnce allows.
func (o *OIDC) startLink(ctx context.Context, r ProviderRequest) (Result, error) {
	if err := sensitive(r.Session, o.clock()); err != nil {
		return nil, err
	}
	pr, err := o.passkeys.proofOf(ctx, r.Session, r.Current, r.Device)
	if err != nil {
		return nil, err
	}
	user, _ := r.Session.User()
	return o.authorize(ctx, r, ForUser(user), func(ctx context.Context, st *ProviderState) (http.Cookie, error) {
		st.CredentialChecked = true
		// The link the same form began from the browser's flow, as its
		// first submit did: the provider is asked again as that one
		// asked, with its state, nonce and verifier.
		begun := func(q *storedb.Queries) (bool, error) {
			found, ok, err := o.flows.begunBy(ctx, q, r.Session, r.Flow, FlowProvider, func(st FlowState) bool {
				link, isLink := st.(*ProviderState)
				return isLink && link != nil && link.Purpose == PurposeLink && link.CredentialChecked
			})
			if link, isLink := found.(*ProviderState); ok && isLink {
				*st = *link
			}
			return ok, err
		}
		var c http.Cookie
		err := changeOnce(ctx, o.store, o.signIn, r.Session, pr, r.Device, nil, begun,
			func(q *storedb.Queries, ops *opLog, _ account.Account) error {
				var err error
				c, err = o.flows.startBy(ctx, q, ops, r.Flow, FlowProvider, r.Session, r.Agent, st)
				return err
			})
		return c, err
	})
}

// authorize ends Start for r, a flow for who: it fetches the provider's
// discovery document, draws the flow's state, nonce and PKCE verifier,
// starts the flow, through begin when it is not nil, as a link's starts
// inside the transaction that holds its current credential, and returns
// where the browser goes to the provider.
func (o *OIDC) authorize(ctx context.Context, r ProviderRequest, who FlowFor,
	begin func(context.Context, *ProviderState) (http.Cookie, error),
) (Result, error) {
	found, err := o.discovery(ctx)
	switch {
	case err != nil && ctx.Err() != nil:
		return nil, err
	case err != nil:
		return o.unreachable(ctx, "discovery", err), nil
	}
	st := &ProviderState{Purpose: r.Purpose, Started: o.clock(), Next: r.Next}
	if r.Purpose == PurposeSignIn {
		st.Invite = r.Invite
	}
	for _, v := range []struct {
		into *string
		what string
	}{{&st.State, "a provider flow's state"}, {&st.Nonce, "its nonce"}, {&st.Verifier, "its PKCE verifier"}} {
		if *v.into, err = o.draw(v.what); err != nil {
			return nil, err
		}
	}
	var c http.Cookie
	if begin != nil {
		c, err = begin(ctx, st)
	} else {
		c, err = o.flows.Start(ctx, r.Flow, FlowProvider, who, r.Agent, st)
	}
	if errors.Is(err, ErrAccountGone) {
		return nil, &UnauthenticatedError{}
	}
	if err != nil {
		return nil, err
	}
	opts := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(st.Verifier), oidc.Nonce(st.Nonce)}
	if r.Purpose == PurposeStepUp {
		opts = append(opts, oauth2.SetAuthURLParam("prompt", "login"), oauth2.SetAuthURLParam("max_age", "0"))
	}
	return &GoToProvider{URL: found.oauth.AuthCodeURL(st.State, opts...), Flow: c}, nil
}

// Linked reports whether the account user is linked to the site's
// provider: an account of the provider's, at its issuer, is the
// account's. A site with no provider is *NotFoundError.
func (o *OIDC) Linked(ctx context.Context, user auth.UserID) (bool, error) {
	if err := o.ready(); err != nil {
		return false, err
	}
	n, err := o.store.Queries().ProviderLinked(ctx, storedb.ProviderLinkedParams{UserID: int64(user), Issuer: o.issuer})
	if err != nil {
		return false, fmt.Errorf("whether the account is linked to the provider cannot be read from the database: %w", err)
	}
	return n > 0, nil
}

// refusal is a class of callback or flow that a provider sign-in is
// refused for, as the operator's log names it.
type refusal string

// The classes of refusal, each with the reason the operator's log gives.
const (
	refusedState     refusal = "state"
	refusedProvider  refusal = "provider-error"
	refusedIssuer    refusal = "issuer"
	refusedCode      refusal = "code"
	refusedExchange  refusal = "exchange"
	refusedToken     refusal = "token"
	refusedNonce     refusal = "nonce"
	refusedAuthTime  refusal = "auth-time"
	refusedAccount   refusal = "account"
	refusedInvite    refusal = "invite"
	refusedMFA       refusal = "mfa"
	refusedUnchecked refusal = "unchecked"
)

// reason returns what the operator's log says of r, in words that name
// no value the answer held.
func (r refusal) reason() string {
	switch r {
	case refusedState:
		return "the answer is not to a sign-in this browser began, or it came back a second time"
	case refusedProvider:
		return "the provider answered with an error, as when its user cancels"
	case refusedIssuer:
		return "the answer names another issuer than " + issuerSetting + ", or none where the provider says it names one"
	case refusedCode:
		return "the answer holds no code, or more than one"
	case refusedExchange:
		return "the provider refused to exchange the answer's code for a token"
	case refusedToken:
		return "the provider's ID token failed a check: its signature, issuer, audience, expiry or claims"
	case refusedNonce:
		return "the provider's ID token is not for the sign-in this browser began"
	case refusedAuthTime:
		return "the provider did not sign its user in again, as a step-up asks"
	case refusedAccount:
		return "the provider's account is not one this sign-in may use, or its account here may not sign in"
	case refusedInvite:
		return "the invite the sign-in began with no longer works"
	case refusedUnchecked:
		return "the link began without the account's current password, code or passkey, as no link Pisati begins does"
	case refusedMFA:
		return "a step-up through the provider needs its word that it asked for a second factor, or a code of the " +
			"account's own"
	}
	return string(r)
}

// refuse logs a refusal of class r, of a flow of purpose p, at warn level,
// naming the account at names when it is known, and returns
// *ProviderFailed: every refusal is answered alike.
func (o *OIDC) refuse(ctx context.Context, p ProviderPurpose, r refusal, at *attempt) Result {
	attrs := []any{"purpose", p.String(), "class", string(r), "reason", r.reason()}
	if at != nil && at.known {
		attrs = append(attrs, "account", at.account.String())
	}
	o.logger.WarnContext(ctx, providerRefused, attrs...)
	return &ProviderFailed{}
}

// proven is what a checked ID token proved: the provider's account,
// subject; the username it suggests, "" for none; when its user last
// signed in there, when it says; and whether it asserts a second factor.
type proven struct {
	subject   string
	preferred string
	authTime  time.Time
	timed     bool
	mfa       account.ProviderMFA
}

// idClaims are the claims of an ID token Pisati reads, and no other.
type idClaims struct {
	Subject   string   `json:"sub"`
	Preferred *string  `json:"preferred_username"`
	AuthTime  *float64 `json:"auth_time"`
	AMR       []string `json:"amr"`
	ACR       *string  `json:"acr"`
	AZP       *string  `json:"azp"`
}

// Callback ends the flow c.Flow names with the provider's answer,
// c.Query, and returns what it comes to, with the flow's purpose and the
// Next it carried. It claims the flow first, so that its state, its nonce
// and its verifier are used once: a second callback of the same flow is
// refused. Then, in this order, it checks the answer's state against the
// flow's, in constant time; the error the provider may send; RFC 9207's
// iss; that there is one code; the exchange of the code with the
// verifier; the ID token, with go-oidc; its nonce, in constant time; its
// authorized party; and its claims. The access and refresh tokens are
// dropped as soon as the response is read. Any of them refused is
// *ProviderFailed, a warning in the operator's log naming its class and
// nothing the answer held; a provider that cannot be reached is
// *ProviderUnreachable. Then, by the flow's purpose:
//   - a sign-in of a provider account linked to an active account signs
//     it in, as the account's rule asks once the provider has, by
//     account.Account.AfterProvider: *SignedIn, setting the browser's
//     device cookie and consulting no counter of the throttle's;
//     *NeedSecondFactor, a second step after the provider; or
//     *NeedPasskey. One linked to an account that is not active is
//     refused exactly as a failed check is;
//   - a sign-in of a provider account linked to none is a first sign-in,
//     which the site's sign-up mode decides, as account.EntryFor says:
//     *SignupRefused while sign-up is closed and the flow holds no invite;
//     an account made at once, when the provider's preferred_username is
//     a username no account has or had, and sign-up needs no
//     application's note, signed in as above; and otherwise
//     *ChooseUsername, whose flow ChooseUsername ends;
//   - a link, of the session that began it, which may still make a
//     sensitive change, links the provider's account to it: *Linked,
//     with the session's new cookie, raising NoticeMethodChanged; or
//     *ProviderInUse for a provider account linked to another account;
//   - a step-up, of the session that began it, needs an auth_time no
//     earlier than AuthTimeSkew before the flow began, and the provider
//     account linked to the session's account. With the provider's word
//     that it asked for a second factor, the session gets a new ID,
//     stepped up now: *SignedIn. Without it, the account's own factor
//     follows, as a sign-in's does, *NeedSecondFactor or *NeedPasskey,
//     whose sign-in starts a new session.
//
// The first answer that passes its checks also deletes the links to any
// provider the site had before, as dropOldLinks says.
//
// A site with no provider is *NotFoundError; a link of a session that may no
// longer make a sensitive change is its *StepUpRequiredError.
func (o *OIDC) Callback(ctx context.Context, c ProviderCallback) (ProviderOutcome, error) {
	if err := o.ready(); err != nil {
		return ProviderOutcome{}, err
	}
	out := ProviderOutcome{Purpose: PurposeSignIn}
	// A flow spent loads too, so that even a second callback goes back to
	// the page its flow began on.
	f, live, err := o.flows.Load(ctx, c.Flow, FlowProvider)
	if err != nil {
		return ProviderOutcome{}, err
	}
	if st, ok := f.State.(*ProviderState); live && ok && st != nil {
		out.Purpose, out.Next = st.Purpose, st.Next
	}
	st, who, err := o.claim(ctx, c.Flow)
	if err != nil {
		return ProviderOutcome{}, err
	}
	if st == nil {
		out.Result = o.refuse(ctx, out.Purpose, refusedState, nil)
		return out, nil
	}
	out.Purpose, out.Next = st.Purpose, st.Next
	pr, r, err := o.check(ctx, st, c.Query)
	switch {
	case err != nil:
		return ProviderOutcome{}, err
	case r != nil:
		out.Result = r
		return out, nil
	}
	o.dropOldLinks(ctx)
	switch st.Purpose {
	case PurposeSignIn:
		out.Result, err = o.signInWith(ctx, c, st, pr)
	case PurposeLink:
		out.Result, err = o.linkWith(ctx, c, who, st, pr)
	case PurposeStepUp:
		out.Result, err = o.stepUpWith(ctx, c, who, st, pr)
	default:
		err = fmt.Errorf("a provider flow has the purpose %d, which is none, %s", st.Purpose, bug)
	}
	if err != nil {
		return ProviderOutcome{}, err
	}
	return out, nil
}

// The operator's records of the links to the site's old provider, deleted
// or not.
const (
	oldLinksDeleted = "links to the site's old sign-in provider deleted"
	oldLinksKept    = "links to the site's old sign-in provider could not be deleted: Pisati tries again at the next " +
		"sign-in with the provider"
)

// dropOldLinks deletes every link to a provider other than the site's,
// once in the life of the process, rowBatch of them in each transaction,
// and records provider-replaced, as the operator's doing, in the log of
// the account each was of. Such a link signs no one in, yet holds a
// person's ID there. Callback calls it once the provider's answer has
// passed its checks, which proves the issuer, the client ID and the secret
// that the operator gave: a mistake in them, which even an issuer that
// answers may be, deletes nothing. A failure is the operator's to hear of,
// and never the sign-in's: the next answer tries again.
func (o *OIDC) dropOldLinks(ctx context.Context) {
	if o.oldLinksDropped.Load() {
		return
	}
	n, err := sweepInBatches(ctx, o.store, func(ctx context.Context, q *storedb.Queries, ops *opLog) (int64, error) {
		users, err := q.DeleteOtherIdentities(ctx, storedb.DeleteOtherIdentitiesParams{Issuer: o.issuer, Most: rowBatch})
		if err != nil {
			return 0, err
		}
		log := o.log.in(q, ops)
		for _, user := range users {
			if err := log.record(ctx, auth.UserID(user), Event{Kind: EventProviderReplaced, Actor: ActorOperatorCLI}); err != nil {
				return 0, err
			}
		}
		return int64(len(users)), nil
	})
	if n > 0 {
		o.logger.InfoContext(ctx, oldLinksDeleted, "links", n)
	}
	if err != nil {
		o.logger.WarnContext(ctx, oldLinksKept, "error", err)
		return
	}
	o.oldLinksDropped.Store(true)
}

// claim claims the provider flow t names, and returns its state and whom
// it is for; a nil state when t names no live, unspent provider flow.
// The flow stays spent: its answer is used once, whatever it comes to.
func (o *OIDC) claim(ctx context.Context, t auth.Token) (*ProviderState, FlowFor, error) {
	var st *ProviderState
	var who FlowFor
	err := o.store.InTx(ctx, func(q *storedb.Queries) error {
		claim, won, err := o.flows.Claim(ctx, q, t, FlowProvider)
		if err != nil || !won {
			return err
		}
		sf, ok, err := o.flows.read(ctx, q, t.Digest(), FlowProvider)
		if err != nil || !ok {
			return err
		}
		s, isProvider := sf.flow.State.(*ProviderState)
		if !isProvider || s == nil {
			return fmt.Errorf("a provider flow holds no provider flow's state, %s", bug)
		}
		st, who = s, sf.flow.who
		return o.flows.Spend(ctx, q, claim)
	})
	if err != nil {
		return nil, FlowFor{}, err
	}
	return st, who, nil
}

// one returns the one value q holds for key, or false when it holds none
// or more than one.
func one(q url.Values, key string) (string, bool) {
	v := q[key]
	if len(v) != 1 {
		return "", false
	}
	return v[0], true
}

// same reports whether a and b are the same, in constant time.
func same(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// check checks the provider's answer q to the flow st, as Callback says,
// and returns what the ID token proved; or the Result of a refusal or of
// a provider that cannot be reached.
func (o *OIDC) check(ctx context.Context, st *ProviderState, q url.Values) (proven, Result, error) {
	fail := func(r refusal) (proven, Result, error) { return proven{}, o.refuse(ctx, st.Purpose, r, nil), nil }
	if state, ok := one(q, "state"); !ok || !same(state, st.State) {
		return fail(refusedState)
	}
	if q.Has("error") {
		return fail(refusedProvider)
	}
	found, err := o.discovery(ctx)
	switch {
	case err != nil && ctx.Err() != nil:
		return proven{}, nil, err
	case err != nil:
		return proven{}, o.unreachable(ctx, "discovery", err), nil
	}
	if o.issuerRefused(q, found) {
		return fail(refusedIssuer)
	}
	code, ok := one(q, "code")
	if !ok || code == "" {
		return fail(refusedCode)
	}
	tok, err := found.oauth.Exchange(oidc.ClientContext(ctx, o.client), code, oauth2.VerifierOption(st.Verifier))
	if _, refused := errors.AsType[*oauth2.RetrieveError](err); refused {
		return fail(refusedExchange)
	}
	if err != nil {
		return proven{}, o.unreachable(ctx, "token", err), nil
	}
	pr, r, ok := o.checkIDToken(ctx, found, st, tok)
	if !ok {
		return fail(r)
	}
	return pr, nil, nil
}

// issuerRefused reports whether q, the callback's query, names the wrong
// issuer: an iss that is not the provider's, one that is not one value,
// or none from a provider whose discovery, found, says it sends one.
func (o *OIDC) issuerRefused(q url.Values, found *discovered) bool {
	iss, ok := one(q, "iss")
	return ok && !same(iss, o.issuer) || !ok && q.Has("iss") || !ok && found.iss
}

// checkIDToken returns what the ID token in tok, the provider's answer to
// the code exchange, proves, or false and the refusal it earns: one that
// is missing, that found's verifier refuses, whose nonce is not st's, or
// whose claims prove nothing. It clears tok's access and refresh tokens.
func (o *OIDC) checkIDToken(ctx context.Context, found *discovered, st *ProviderState, tok *oauth2.Token) (proven,
	refusal, bool,
) {
	raw, isText := tok.Extra("id_token").(string)
	// Pisati keeps no token of the provider's, and calls none of its APIs.
	tok.AccessToken, tok.RefreshToken = "", ""
	if !isText || raw == "" {
		return proven{}, refusedToken, false
	}
	id, err := found.verifier.Verify(ctx, raw)
	if err != nil {
		return proven{}, refusedToken, false
	}
	if !same(id.Nonce, st.Nonce) {
		return proven{}, refusedNonce, false
	}
	var claims idClaims
	if err := id.Claims(&claims); err != nil {
		return proven{}, refusedToken, false
	}
	pr, ok := o.proven(claims, len(id.Audience))
	if !ok {
		return proven{}, refusedToken, false
	}
	return pr, "", true
}

// proven returns what c, the claims of an ID token with audiences
// audiences, prove, or false when they break OpenID Connect Core's
// rules: a subject that is empty, longer than maxSubject or not printable
// ASCII; an authorized party that is not Pisati's client ID, or none
// beside more than one audience.
func (o *OIDC) proven(c idClaims, audiences int) (proven, bool) {
	switch {
	case len(c.Subject) > maxSubject, !printable(c.Subject):
		return proven{}, false
	case c.AZP != nil && !same(*c.AZP, o.clientID), c.AZP == nil && audiences > 1:
		return proven{}, false
	}
	pr := proven{subject: c.Subject}
	if c.Preferred != nil {
		pr.preferred = *c.Preferred
	}
	if c.AuthTime != nil {
		// A time from 1970 to the year 5138, as JSON's numbers may hold
		// any other.
		if s := *c.AuthTime; s >= 0 && s < 1e11 && !math.IsNaN(s) {
			pr.authTime, pr.timed = time.Unix(int64(s), 0).UTC(), true
		}
	}
	trusted := slices.ContainsFunc(c.AMR, func(v string) bool { return slices.Contains(o.mfaAMR, v) }) ||
		(c.ACR != nil && slices.Contains(o.mfaACR, *c.ACR))
	if trusted {
		pr.mfa = account.ProviderMFAAsserted
	}
	return pr, true
}

// printable reports whether s is not empty and printable ASCII, as a
// provider's subject is.
func printable(s string) bool {
	if s == "" || !utf8.ValidString(s) {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return r < 0x21 || r > 0x7e })
}

// stepProvider is a sign-in with the provider, as the operator's log
// names its step.
const stepProvider signInStep = "provider"

// errInviteDead is an invite that no longer works by the time the account
// it was to make is made: it rolls the transaction back, and the sign-in
// is refused.
var errInviteDead = errors.New("the invite no longer works")

// owner returns the account the provider account subject, at the site's
// issuer, is linked to, through q, or false when it is linked to none.
func (o *OIDC) owner(ctx context.Context, q *storedb.Queries, subject string) (auth.UserID, bool, error) {
	user, err := q.IdentityOwner(ctx, storedb.IdentityOwnerParams{Issuer: o.issuer, Subject: subject})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("the account a provider's account is linked to cannot be read from the database: %w", err)
	}
	return auth.UserID(user), true, nil
}

// link links the provider account subject, at the site's issuer, to the
// account user, through q.
func (o *OIDC) link(ctx context.Context, q *storedb.Queries, user auth.UserID, subject string) error {
	if err := q.InsertIdentity(ctx, storedb.InsertIdentityParams{
		UserID: int64(user), Issuer: o.issuer, Subject: subject, CreatedAt: o.clock().UnixMilli(),
	}); err != nil {
		return fmt.Errorf("the provider's account cannot be linked in the database: %w", err)
	}
	return nil
}

// signInWith ends a sign-in's callback, which proved pr, as Callback
// says, in one write transaction.
func (o *OIDC) signInWith(ctx context.Context, c ProviderCallback, st *ProviderState, pr proven) (Result, error) {
	at := &attempt{step: stepProvider}
	var r Result
	refused := refusal("")
	err := o.store.InTx(ctx, func(q *storedb.Queries) error {
		user, found, err := o.owner(ctx, q, pr.subject)
		if err != nil {
			return err
		}
		if !found {
			r, err = o.firstSignIn(ctx, q, at, c, st, pr)
			return err
		}
		acct, ok, err := accountIn(ctx, q, o.accounts.ways, user)
		switch {
		case err != nil:
			return err
		case !ok:
			refused = refusedAccount
			return nil
		}
		at.account, at.known = acct.PublicID, true
		if acct.Admission() != account.AdmitActive {
			// As a failed check is answered: nothing tells its state.
			refused = refusedAccount
			return nil
		}
		if r, err = o.signInAs(ctx, q, at, acct, pr.mfa, c); err != nil {
			return err
		}
		return withdrawnBy(ctx, q, r, c.Flow, acct.ID)
	})
	switch {
	case errors.Is(err, errInviteDead):
		return o.refuse(ctx, PurposeSignIn, refusedInvite, at), nil
	case err != nil:
		return nil, err
	}
	at.ops.write(ctx)
	if refused != "" {
		return o.refuse(ctx, PurposeSignIn, refused, at), nil
	}
	return r, nil
}

// signInAs signs acct, an active account the provider has proved, in, as
// what acct's rule asks once the provider has, with mfa, through q: the
// end of the sign-in, a second step, or a passkey to prove.
func (o *OIDC) signInAs(ctx context.Context, q *storedb.Queries, at *attempt, acct account.Account,
	mfa account.ProviderMFA, c ProviderCallback,
) (Result, error) {
	switch next, m := acct.AfterProvider(mfa); next {
	case account.NextSignIn:
		r, err := o.signIn.signedIn(ctx, q, at, acct, m, StepUpNow, c.Agent, c.Session, c.Device)
		if err != nil {
			return nil, err
		}
		return r, o.flows.endSetUp(ctx, q, c.Flow)
	case account.NextSecondFactor:
		flow, err := o.flows.start(ctx, q, &at.ops, c.Flow, FlowSecondStep, ForUser(acct.ID), c.Agent,
			&SecondStepState{First: FirstProvider})
		if err != nil {
			return nil, err
		}
		return &NeedSecondFactor{Flow: flow}, nil
	case account.NextPasskey:
		return &NeedPasskey{}, nil
	default:
		return nil, fmt.Errorf("account.Account.AfterProvider gave %d, which app.OIDC does not know, %s", next, bug)
	}
}

// entryOf returns how a first sign-in with invite, the zero Token for
// none, starts under the settings set: refused in single mode, as
// site.SignUpOpen closes sign-up there and an invite opens nothing.
func (o *OIDC) entryOf(set account.Settings, invite auth.Token) account.Entry {
	via := account.ViaProvider
	if invite.Digest() != (auth.Digest{}) && o.mode != site.ModeSingle {
		via = account.ViaInvite
	}
	return account.EntryFor(site.SignUpOpen(o.mode, set.Signup), via)
}

// firstSignIn ends the callback of a sign-in whose provider account is
// linked to none, inside the transaction q runs in, as Callback says.
func (o *OIDC) firstSignIn(ctx context.Context, q *storedb.Queries, at *attempt, c ProviderCallback, st *ProviderState,
	pr proven,
) (Result, error) {
	set, err := settingsIn(ctx, q)
	if err != nil {
		return nil, err
	}
	suggested, err := account.ParseUsername(pr.preferred)
	if err != nil {
		suggested = account.Username{}
	}
	entry := o.entryOf(set, st.Invite)
	switch entry {
	case account.EntryRefused:
		return &SignupRefused{}, nil
	case account.EntryActive:
		free, err := usernameFree(ctx, q, suggested)
		if err != nil {
			return nil, err
		}
		if free {
			// An account made here passes the limit of new accounts, as
			// the sign-up form's and the username page's do.
			if c.NewAccount == nil {
				return nil, fmt.Errorf("app.OIDC.Callback was given no NewAccount to admit the account it makes, %s", bug)
			}
			if wait, ok := c.NewAccount(); !ok {
				return nil, &RateLimitedError{RetryAfter: wait}
			}
			return o.create(ctx, q, at, set, newProviderAccount{
				username: suggested, state: account.StateActive, invite: st.Invite, subject: pr.subject, mfa: pr.mfa,
			}, c)
		}
	case account.EntryPending:
	default:
		return nil, fmt.Errorf("account.EntryFor gave the entry %d, which app.OIDC does not know, %s", entry, bug)
	}
	flow, err := o.flows.start(ctx, q, &at.ops, c.Flow, FlowProviderAccount, ForNoUser(), c.Agent, &ProviderAccountState{
		Issuer: o.issuer, Subject: pr.subject, MFA: pr.mfa, Invite: st.Invite, Suggested: suggested, Next: st.Next,
	})
	if err != nil {
		return nil, err
	}
	return &ChooseUsername{Flow: flow}, nil
}

// usernameFree reports whether u is a username no account or blog has
// or had, through q; false for the zero Username.
func usernameFree(ctx context.Context, q *storedb.Queries, u account.Username) (bool, error) {
	return nameFree(ctx, q, blog.NameOf(u))
}

// newProviderAccount is an account a first sign-in with the provider
// makes: its username, its state, active or pending, its application's
// note, the invite it uses, the zero Token for none, and the provider
// account it is linked to, with whether its token asserted a second
// factor.
type newProviderAccount struct {
	username account.Username
	state    account.State
	note     account.Note
	invite   auth.Token
	subject  string
	mfa      account.ProviderMFA
}

// create makes the account n, under the settings set, through q, and
// signs its browser in, as c came: one use of its invite taken, the
// account made, the provider's account linked, and, when the provider
// asserted a second factor, the account marked as set up, as it needs
// nothing more; then an active account is signed in as signedIn does, and
// a pending one, with nothing more to set up, ends at the waiting page,
// *Waiting, or else gets the session that sets up its second factor,
// whose last step ends there. A name taken is an *InvalidError of
// FieldUsername with Taken, and an invite that no longer works
// errInviteDead, each of which rolls the transaction back.
func (o *OIDC) create(ctx context.Context, q *storedb.Queries, at *attempt, set account.Settings, n newProviderAccount,
	c ProviderCallback,
) (Result, error) {
	made := NewAccount{Username: n.username, Role: account.RoleUser, State: n.state, Origin: OriginProvider, Note: n.note}
	var used takenInvite
	if n.invite.Digest() != (auth.Digest{}) {
		var ok bool
		var err error
		if used, ok, err = takeInviteUse(ctx, q, n.invite, o.clock(), set); err != nil {
			return nil, err
		}
		if !ok {
			return nil, errInviteDead
		}
		made.Origin, made.invite = OriginInvite, used.row
	}
	log := o.log.in(q, &at.ops)
	a, err := o.accounts.create(ctx, log, ActorAccount, made)
	if err != nil {
		return nil, err
	}
	if err := o.link(ctx, q, a.ID, n.subject); err != nil {
		return nil, err
	}
	if err := log.record(ctx, a.ID, Event{Kind: EventProviderLinked, Actor: ActorAccount, Agent: c.Agent}); err != nil {
		return nil, err
	}
	if err := o.createSetUp(ctx, q, a, n.mfa); err != nil {
		return nil, err
	}
	acct, ok, err := accountIn(ctx, q, o.accounts.ways, a.ID)
	switch {
	case err != nil:
		return nil, err
	case !ok:
		return nil, fmt.Errorf("the account %d made a moment ago is not in the database, %s", a.ID, bug)
	}
	at.account, at.known = acct.PublicID, true
	attrs := []any{"account", acct.PublicID.String(), "origin", made.Origin.String(), "state", made.State.String()}
	if used.row > 0 {
		attrs = append(attrs, "invite", used.public.String())
	}
	at.ops.add(func(ctx context.Context) { o.logger.InfoContext(ctx, providerAccountMade, attrs...) })
	if acct.Admission() == account.AdmitActive {
		return o.signInAs(ctx, q, at, acct, n.mfa, c)
	}
	return o.createdPending(ctx, q, at, acct, n.mfa, c)
}

// createSetUp marks a, the account create made, as set up, and gives it
// its first blog, through q, when mfa says that the provider asserted a
// second factor; it changes nothing when the provider asserted none.
func (o *OIDC) createSetUp(ctx context.Context, q *storedb.Queries, a account.Account, mfa account.ProviderMFA) error {
	if mfa != account.ProviderMFAAsserted {
		return nil
	}
	now := o.clock()
	if _, err := q.MarkEnrolled(ctx, storedb.MarkEnrolledParams{Now: now.UnixMilli(), ID: int64(a.ID)}); err != nil {
		return fmt.Errorf("the account cannot be marked as set up in the database: %w", err)
	}
	// Active and set up at once: its first blog comes with it.
	return giveFirstBlog(ctx, q, o.rnd, a, now)
}

// createdPending ends c's session for acct, an account create made that
// waits for an admin's approval, through q: one set up already, as mfa
// says, is *Waiting; one still to set up gets a session that may enrol.
func (o *OIDC) createdPending(ctx context.Context, q *storedb.Queries, at *attempt, acct account.Account,
	mfa account.ProviderMFA, c ProviderCallback,
) (Result, error) {
	if err := o.sessions.destroyIn(ctx, q, &at.ops, c.Session, endSignedInAgain); err != nil {
		return nil, err
	}
	if mfa == account.ProviderMFAAsserted {
		fresh, _, err := o.signIn.throttle.succeed(ctx, q, acct.ID, c.Device)
		if err != nil {
			return nil, err
		}
		return &Waiting{Session: o.sessions.Clear(), Device: fresh}, nil
	}
	cookie, err := o.sessions.renew(ctx, q, &at.ops, acct.ID, auth.MethodProvider, StepUpNow, c.Agent, startSignIn)
	if err != nil {
		return nil, err
	}
	return &SignedIn{Session: cookie, Scope: acct.Scope(auth.MethodProvider)}, nil
}

// Choice returns what the page where the first sign-in that flow names
// chooses a username shows, and false when flow names no such sign-in
// that is live and unspent. A site with no provider is *NotFoundError.
func (o *OIDC) Choice(ctx context.Context, flow auth.Token) (ProviderChoice, bool, error) {
	if err := o.ready(); err != nil {
		return ProviderChoice{}, false, err
	}
	f, live, err := o.flows.Load(ctx, flow, FlowProviderAccount)
	if err != nil || !live || f.Spent {
		return ProviderChoice{}, false, err
	}
	st, ok := f.State.(*ProviderAccountState)
	if !ok || st == nil {
		return ProviderChoice{}, false, fmt.Errorf("a provider account's flow holds no such flow's state, %s", bug)
	}
	set, err := settingsIn(ctx, o.store.Queries())
	if err != nil {
		return ProviderChoice{}, false, err
	}
	return ProviderChoice{Suggested: st.Suggested, Note: o.entryOf(set, st.Invite) == account.EntryPending}, true, nil
}

// ChooseUsername ends the first sign-in that u.Flow names with the
// username, and for an application the note, u gives, in one write
// transaction that claims the flow first: the account is made, as
// Callback makes one, and signed in, or, pending, sent on as Callback
// says. It returns *StartOver when u.Flow names no such sign-in, live and
// unspent; *SignupRefused when sign-up has closed since; and
// *ProviderFailed, as Callback refuses one, when the provider's account
// has been linked meanwhile, the site's issuer has changed, or the invite
// no longer works. A username refused, as Signups.Begin refuses one, and
// an application's note refused, are joined, and change nothing, so that
// the page asks again. A site with no provider is *NotFoundError.
func (o *OIDC) ChooseUsername(ctx context.Context, u ProviderUsername) (Result, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	at := &attempt{step: stepProvider}
	var r Result
	refused := refusal("")
	err := o.store.InTx(ctx, func(q *storedb.Queries) error {
		claim, st, ok, err := o.claimProviderAccount(ctx, q, u.Flow)
		if err != nil {
			return err
		}
		if !ok {
			r = &StartOver{}
			return nil
		}
		if _, linked, err := o.owner(ctx, q, st.Subject); err != nil {
			return err
		} else if linked || st.Issuer != o.issuer {
			refused = refusedAccount
			return o.flows.Spend(ctx, q, claim)
		}
		set, err := settingsIn(ctx, q)
		if err != nil {
			return err
		}
		n, entered, err := o.chosenProviderAccount(set, st, u)
		if err != nil {
			return err
		}
		if !entered {
			r = &SignupRefused{}
			return o.flows.Spend(ctx, q, claim)
		}
		c := ProviderCallback{Flow: u.Flow, Agent: u.Agent, Device: u.Device, Session: u.Session}
		if r, err = o.create(ctx, q, at, set, n, c); err != nil {
			return err
		}
		return o.flows.Spend(ctx, q, claim)
	})
	switch {
	case errors.Is(err, errInviteDead):
		return o.refuse(ctx, PurposeSignIn, refusedInvite, at), nil
	case err != nil:
		return nil, err
	}
	at.ops.write(ctx)
	if refused != "" {
		return o.refuse(ctx, PurposeSignIn, refused, at), nil
	}
	return r, nil
}

// claimProviderAccount claims, through q, the flow that flow names, in
// which a provider's account waits for its username, and returns the
// claim and its state; false when flow names no live, unspent flow of
// that kind, or one that holds no such state.
func (o *OIDC) claimProviderAccount(ctx context.Context, q *storedb.Queries, flow auth.Token) (Claimed,
	*ProviderAccountState, bool, error,
) {
	claim, won, err := o.flows.Claim(ctx, q, flow, FlowProviderAccount)
	if err != nil || !won {
		return Claimed{}, nil, false, err
	}
	sf, ok, err := o.flows.read(ctx, q, flow.Digest(), FlowProviderAccount)
	if err != nil {
		return Claimed{}, nil, false, err
	}
	st, isState := sf.flow.State.(*ProviderAccountState)
	if !ok || !isState || st == nil {
		return Claimed{}, nil, false, nil
	}
	return claim, st, true, nil
}

// chosenProviderAccount returns the account that u's form asks for, as
// st's provider account, on a site whose settings are set: active, or
// pending with u's note, as the site's entry says, under u's username;
// false when the entry refuses a new account. A note or username the
// rules refuse is each an error, joined.
func (o *OIDC) chosenProviderAccount(set account.Settings, st *ProviderAccountState, u ProviderUsername) (
	newProviderAccount, bool, error,
) {
	n := newProviderAccount{state: account.StateActive, invite: st.Invite, subject: st.Subject, mfa: st.MFA}
	var errs []error
	var err error
	switch entry := o.entryOf(set, st.Invite); entry {
	case account.EntryRefused:
		return newProviderAccount{}, false, nil
	case account.EntryPending:
		n.state = account.StatePending
		if n.note, err = account.ParseNote(u.Note); err != nil {
			errs = append(errs, noteRefused(err))
		}
	case account.EntryActive:
	default:
		return newProviderAccount{}, false, fmt.Errorf("account.EntryFor gave the entry %d, which app.OIDC does not "+
			"know, %s", entry, bug)
	}
	if n.username, err = account.ParseUsername(u.Username); err != nil {
		errs = append(errs, usernameRefused(err))
	}
	if err := errors.Join(errs...); err != nil {
		return newProviderAccount{}, false, err
	}
	return n, true, nil
}

// signedInAs returns the session c came with, and true, when it is a
// session of the account who names.
func signedInAs(c ProviderCallback, who FlowFor) (Session, bool) {
	user, ok := who.User()
	sessUser, signedIn := c.Session.User()
	return c.Session, ok && signedIn && user == sessUser
}

// linkWith ends a link's callback, which proved pr, for the account who
// names, begun as st says, as Callback says, in one write transaction. A
// link that did not begin after the account's current credential, as
// Start begins every one, links nothing.
func (o *OIDC) linkWith(ctx context.Context, c ProviderCallback, who FlowFor, st *ProviderState, pr proven) (Result,
	error,
) {
	at := &attempt{step: stepProvider}
	sess, ok := signedInAs(c, who)
	if !ok {
		return o.refuse(ctx, PurposeLink, refusedAccount, nil), nil
	}
	at.account, at.known = sess.Account().PublicID, true
	if !st.CredentialChecked {
		return o.refuse(ctx, PurposeLink, refusedUnchecked, at), nil
	}
	if err := sensitive(sess, o.clock()); err != nil {
		return nil, err
	}
	user, _ := sess.User()
	var r Result
	err := inTx(ctx, o.store, func(q *storedb.Queries, ops *opLog) error {
		owner, found, err := o.owner(ctx, q, pr.subject)
		switch {
		case err != nil:
			return err
		case found && owner != user:
			r = &ProviderInUse{}
			return nil
		case found:
			// Linked already, by another of its sessions: nothing changes.
			r = &Linked{}
			return nil
		}
		n, err := q.ProviderLinked(ctx, storedb.ProviderLinkedParams{UserID: int64(user), Issuer: o.issuer})
		if err != nil {
			return fmt.Errorf("whether the account is linked to the provider cannot be read from the database: %w", err)
		}
		if n > 0 {
			// Another account of the provider's is linked to it already:
			// the page offers no link then.
			return fmt.Errorf("%w: the account is linked to another account of the provider's already", &ConflictError{})
		}
		if err := o.link(ctx, q, user, pr.subject); err != nil {
			return err
		}
		if err := o.log.in(q, ops).record(ctx, user, Event{
			Kind: EventProviderLinked, Actor: ActorAccount, Agent: sess.Agent(),
		}); err != nil {
			return err
		}
		cookie, err := o.sessions.rotate(ctx, q, ops, sess, sess.Method(), StepUpKept)
		if errors.Is(err, ErrSessionGone) {
			return &UnauthenticatedError{}
		}
		if err != nil {
			return err
		}
		r = &Linked{Session: cookie}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return r, nil
}

// stepUpWith ends a step-up's callback, which proved pr, for the account
// who names, begun as st says, as Callback says, in one write
// transaction.
func (o *OIDC) stepUpWith(ctx context.Context, c ProviderCallback, who FlowFor, st *ProviderState, pr proven) (Result,
	error,
) {
	at := &attempt{step: stepProvider}
	sess, ok := signedInAs(c, who)
	if !ok || sess.Scope() != account.ScopeFull {
		return o.refuse(ctx, PurposeStepUp, refusedAccount, nil), nil
	}
	at.account, at.known = sess.Account().PublicID, true
	// auth_time counts whole seconds, so the flow's start is read so too.
	if !pr.timed || pr.authTime.Before(st.Started.Truncate(time.Second).Add(-AuthTimeSkew)) {
		return o.refuse(ctx, PurposeStepUp, refusedAuthTime, at), nil
	}
	user, _ := sess.User()
	var r Result
	refused := refusal("")
	err := o.store.InTx(ctx, func(q *storedb.Queries) error {
		owner, found, err := o.owner(ctx, q, pr.subject)
		if err != nil {
			return err
		}
		acct, ok, err := accountIn(ctx, q, o.accounts.ways, user)
		switch {
		case err != nil:
			return err
		case !found || owner != user || !ok || acct.Admission() != account.AdmitActive:
			refused = refusedAccount
			return nil
		}
		if pr.mfa != account.ProviderMFAAsserted {
			if next, _ := acct.AfterProvider(pr.mfa); next == account.NextSignIn {
				refused = refusedMFA
				return nil
			}
			r, err = o.signInAs(ctx, q, at, acct, pr.mfa, c)
			return err
		}
		r, err = o.stepUpRotate(ctx, q, at, sess, acct, c)
		return err
	})
	if err != nil {
		return nil, err
	}
	at.ops.write(ctx)
	if refused != "" {
		return o.refuse(ctx, PurposeStepUp, refused, at), nil
	}
	return r, nil
}

// stepUpRotate signs sess, the session of acct that the provider has just
// stepped up with a second factor, in again, through q: the browser's
// failures are forgiven, the session rotates to a step-up now, and the
// set-up flow c names ends. A session gone meanwhile is
// *UnauthenticatedError.
func (o *OIDC) stepUpRotate(ctx context.Context, q *storedb.Queries, at *attempt, sess Session, acct account.Account,
	c ProviderCallback,
) (Result, error) {
	fresh, _, err := o.signIn.throttle.succeed(ctx, q, acct.ID, c.Device)
	if err != nil {
		return nil, err
	}
	cookie, err := o.sessions.rotate(ctx, q, &at.ops, sess, auth.MethodProviderMFA, StepUpNow)
	if errors.Is(err, ErrSessionGone) {
		return nil, &UnauthenticatedError{}
	}
	if err != nil {
		return nil, err
	}
	if err := o.flows.endSetUp(ctx, q, c.Flow); err != nil {
		return nil, err
	}
	return &SignedIn{Session: cookie, Device: fresh, Scope: acct.Scope(auth.MethodProviderMFA)}, nil
}

// Unlink unlinks the provider's account from the account of s, a session
// that may make a sensitive change, as sensitive says, when current is
// the account's current credential, as Asks says it asks for one,
// checked as Passkeys checks a change's, through device: a wrong one is
// *InvalidError of its field with Wrong, and counted. In one write
// transaction, unless what is left is below the account's rules, as
// account.Account.CanRemove judges account.UnlinkProvider, a *ConflictError
// wrapping account.ErrLastMethod or account.ErrBelowRule, which takes no
// credential, it ends the account's second steps after the provider,
// records provider-unlinked, which raises NoticeMethodChanged, and gives s
// a new ID, its step-up kept, whose cookie it returns. An account linked
// to no account of the provider's is *NotFoundError, as is a site with no
// provider.
func (o *OIDC) Unlink(ctx context.Context, s Session, current Current, device DeviceCookie) (http.Cookie, error) {
	if err := o.ready(); err != nil {
		return http.Cookie{}, err
	}
	if err := sensitive(s, o.clock()); err != nil {
		return http.Cookie{}, err
	}
	// What the session's account already refuses is refused before the
	// credential is asked for.
	if err := unlinkable(s.Account()); err != nil {
		return http.Cookie{}, err
	}
	pr, err := o.passkeys.proofOf(ctx, s, current, device)
	if err != nil {
		return http.Cookie{}, err
	}
	var c http.Cookie
	err = changeWith(ctx, o.store, o.signIn, s, pr, device, unlinkable,
		func(q *storedb.Queries, ops *opLog, now account.Account) error {
			user := now.ID
			if _, err := q.DeleteIdentity(ctx, storedb.DeleteIdentityParams{UserID: int64(user), Issuer: o.issuer}); err != nil {
				return fmt.Errorf("the provider's account cannot be unlinked in the database: %w", err)
			}
			if _, err := q.DeleteProviderSecondSteps(ctx, sql.NullInt64{Int64: int64(user), Valid: true}); err != nil {
				return fmt.Errorf("the account's second steps after the provider cannot be deleted from the database: %w",
					err)
			}
			if err := o.log.in(q, ops).record(ctx, user, Event{
				Kind: EventProviderUnlinked, Actor: ActorAccount, Agent: s.Agent(),
			}); err != nil {
				return err
			}
			var err error
			c, err = o.sessions.rotate(ctx, q, ops, s, s.Method(), StepUpKept)
			if errors.Is(err, ErrSessionGone) {
				return &UnauthenticatedError{}
			}
			return err
		})
	if err != nil {
		return http.Cookie{}, err
	}
	return c, nil
}

// unlinkable returns nil when a holds a link to the provider the site
// offers that it may unlink: *NotFoundError when it holds none, and the
// refusal of a removal that would leave it below its rules.
func unlinkable(a account.Account) error {
	if a.Methods.Providers <= 0 {
		return &NotFoundError{}
	}
	return removal(a, account.UnlinkProvider)
}
