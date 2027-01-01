// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The admin panel's pages and forms.
const (
	// adminPath is the panel's overview.
	adminPath = "/admin"
	// adminSignupsPath lists the sign-ups waiting; adminApprovePattern
	// and adminDeclinePattern approve and decline the one of the account
	// whose username is {username}.
	adminSignupsPath    = "/admin/signups"
	adminApprovePattern = "/admin/signups/{username}/approve"
	adminDeclinePattern = "/admin/signups/{username}/decline"
	// adminAccountsPath lists the accounts; adminAccountPattern is the
	// page of the account whose username is {username}, and the patterns
	// after it its forms.
	adminAccountsPath      = "/admin/accounts"
	adminAccountPattern    = "/admin/accounts/{username}"
	adminRolePattern       = adminAccountPattern + "/role"
	adminDisablePattern    = adminAccountPattern + "/disable"
	adminEnablePattern     = adminAccountPattern + "/enable"
	adminSignOutPattern    = adminAccountPattern + "/signout"
	adminAllowBlogsPattern = adminAccountPattern + "/allow-blogs"
	adminDeletePattern     = adminAccountPattern + "/delete"
	// adminOwnershipPath moves the site's ownership.
	adminOwnershipPath = "/admin/ownership"
	// adminInvitesPath lists every invite; adminWithdrawPattern withdraws
	// the one whose public ID is {id}.
	adminInvitesPath     = "/admin/invites"
	adminWithdrawPattern = "/admin/invites/{id}/withdraw"
	// adminBlogsPath lists the blogs; adminBlogPattern is the page of the
	// blog named {name}, adminStandingPattern the form that changes its
	// standing, and adminPostPattern the page of its published post
	// whose public ID is {id}.
	adminBlogsPath       = "/admin/blogs"
	adminBlogPattern     = "/admin/blogs/{name}"
	adminStandingPattern = adminBlogPattern + "/standing"
	adminPostPattern     = adminBlogPattern + "/{id}"
	// adminReportsPath lists the reports; adminReportPattern is the page
	// of the report whose public ID is {id}, and the patterns after it
	// close it and open it again.
	adminReportsPath         = "/admin/reports"
	adminReportPattern       = "/admin/reports/{id}"
	adminReportClosePattern  = adminReportPattern + "/close"
	adminReportReopenPattern = adminReportPattern + "/reopen"
	// adminSearchPath is the panel's search, whose form posts to it.
	adminSearchPath = "/admin/search"
	// adminBlockPath is the page that confirms the block of a server,
	// which a report's page links to by the server's name, and whose form
	// posts to it.
	adminBlockPath = "/admin/federation/block"
	// adminSettingsPath is the settings page, whose form posts to it;
	// adminEmbedAddPath and adminEmbedRemovePath change the embed hosts.
	adminSettingsPath    = "/admin/settings"
	adminEmbedAddPath    = adminSettingsPath + "/embed-hosts/add"
	adminEmbedRemovePath = adminSettingsPath + "/embed-hosts/remove"
	// adminFederationPath is the federation page; the paths after it are
	// the forms that lift a block and that allow and stop allowing a server.
	adminFederationPath = "/admin/federation"
	adminUnblockPath    = adminFederationPath + "/unblock"
	adminAllowPath      = adminFederationPath + "/allow"
	adminDisallowPath   = adminFederationPath + "/disallow"
	// adminMessagesPath is the messages page; adminPreviewPath and
	// adminSendPath are the forms that preview a message and send it.
	adminMessagesPath = "/admin/messages"
	adminPreviewPath  = adminMessagesPath + "/preview"
	adminSendPath     = adminMessagesPath + "/send"
	// adminHistoryPath is the history.
	adminHistoryPath = "/admin/history"
	// adminPagePattern is the page that edits the site's page {page}, about
	// or privacy, whose form posts to it.
	adminPagePattern = "/admin/pages/{page}"
)

// missingPath is a path no route takes, which a request the admin check
// refuses is answered as.
const missingPath = "/.missing"

// usernameValue is the wildcard of the panel's paths that names an
// account.
const usernameValue = "username"

// adminRoutes registers the admin panel's routes on mux. Each is of
// *Admin, cross-origin isolated but a post's page, and its answers kept by
// no cache. The pages of accounts, sign-ups, invites and blogs are a
// multi-user site's alone:
// on a single-user site no route takes their paths, which answer as
// every missing page does.
func (s *Site) adminRoutes(mux *http.ServeMux) {
	page := func(pattern string, h http.HandlerFunc) {
		s.Route(mux, "GET "+pattern, &Admin{}, httpx.Isolated, noBody, storeNothing(h))
	}
	form := func(pattern string, h http.HandlerFunc) {
		s.Route(mux, "POST "+pattern, &Admin{}, httpx.Isolated, httpx.FormLimit, storeNothing(h))
	}
	// A message and a site's page are long texts, as a post is.
	long := func(pattern string, h http.HandlerFunc) {
		s.Route(mux, "POST "+pattern, &Admin{}, httpx.Isolated, httpx.PadLimit, storeNothing(h))
	}
	page(adminPath, s.adminOverviewPage)
	page(adminOwnershipPath, s.adminOwnershipPage)
	form(adminOwnershipPath, s.adminMoveOwnership)
	page(adminSearchPath, s.adminSearchPage)
	form(adminSearchPath, s.adminSearchResults)
	page(adminSettingsPath, s.adminSettingsPage)
	form(adminSettingsPath, s.adminSaveSettings)
	form(adminEmbedAddPath, s.adminAddEmbed)
	form(adminEmbedRemovePath, s.adminRemoveEmbed)
	page(adminFederationPath, s.adminFederationPage)
	page(adminBlockPath, s.adminBlockPage)
	form(adminBlockPath, s.adminBlock)
	form(adminUnblockPath, s.adminListChange(s.fed.Unblock, doneUnblocked))
	form(adminAllowPath, s.adminListChange(s.fed.Allow, doneAllowed))
	form(adminDisallowPath, s.adminListChange(s.fed.Disallow, doneDisallowed))
	page(adminMessagesPath, s.adminMessagesPage)
	if s.mail {
		long(adminPreviewPath, s.adminMessagePreview)
		long(adminSendPath, s.adminMessageSend)
	}
	page(adminHistoryPath, s.adminHistoryPage)
	page(adminReportsPath, s.adminReportsPage)
	page(adminReportPattern, s.adminReportPage)
	form(adminReportClosePattern, s.adminReportChange(s.adminReports.Close, doneReportClosed))
	form(adminReportReopenPattern, s.adminReportChange(s.adminReports.Reopen, doneReportReopened))
	// The page of a post shows what its writer wrote, which may hold
	// frames and media, so it is not cross-origin isolated.
	s.Route(mux, "GET "+adminPostPattern, &Admin{}, httpx.NotIsolated, noBody, storeNothing(http.HandlerFunc(s.adminPostPage)))
	if s.mode != site.ModeMulti {
		return
	}
	page(adminSignupsPath, s.adminSignupsPage)
	signups := func(account.Username) string { return adminSignupsPath }
	form(adminApprovePattern, s.adminChange(s.signups.Approve, signups, doneApproved))
	form(adminDeclinePattern, s.adminChange(s.signups.Decline, signups, doneDeclined))
	page(adminAccountsPath, s.adminAccountsPage)
	page(adminAccountPattern, s.adminAccountPage)
	form(adminRolePattern, s.adminSetRole)
	form(adminDisablePattern, s.adminChange(s.accounts.Disable, adminAccountPath, doneOff))
	form(adminEnablePattern, s.adminChange(s.accounts.Enable, adminAccountPath, doneOn))
	form(adminSignOutPattern, s.adminChange(func(ctx context.Context, by app.Changer, u account.Username) error {
		_, err := s.accounts.SignOutUser(ctx, by, u)
		return err
	}, adminAccountPath, doneSignedOut))
	form(adminAllowBlogsPattern, s.adminChange(s.moderation.AllowNewBlogs, adminAccountPath, doneBlogs))
	page(adminDeletePattern, s.adminDeletePage)
	form(adminDeletePattern, s.adminDelete)
	page(adminInvitesPath, s.adminInvitesPage)
	form(adminWithdrawPattern, s.adminWithdraw)
	page(adminPagePattern, s.adminSitePage)
	long(adminPagePattern, s.adminSaveSitePage)
	page(adminBlogsPath, s.adminBlogsPage)
	page(adminBlogPattern, s.adminBlogPage)
	form(adminStandingPattern, s.adminStanding)
}

// admittedKey marks a request's context once admitted has let it in, so
// that a route of *Admin does not check it again.
type admittedKey struct{}

// adminGate sends every request for a path of the admin panel, /admin or
// one under /admin/, through admitted before mux, next, sees it, whatever
// its method and whether or not a route takes it: so that a request a
// visitor who is not an admin sends there, to a page, to a form, with
// another method or to a path no route takes, is answered as asMissing
// answers it, and tells nothing of which of the panel's paths exist.
func (s *Site) adminGate(next http.Handler) http.Handler {
	checked := s.admitted(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == adminPath || strings.HasPrefix(r.URL.Path, adminPath+"/") {
			checked.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// admitted serves next a request whose session may use the admin panel,
// as app.Panel.Enter judges it, stepped up lately or not; sends a visitor
// with no session to sign in; and answers any other as asMissing does,
// once it has logged a warning naming the account and the method alone,
// never the path, its query or its body. A request it has let in already
// is served at once.
func (s *Site) admitted(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Context().Value(admittedKey{}) != nil {
			next.ServeHTTP(w, r)
			return
		}
		sess, ok := SessionFrom(r.Context())
		if !ok {
			s.redirectToSignIn(w, r)
			return
		}
		_, err := s.panel.Enter(r.Context(), sess)
		_, missing := errors.AsType[*app.NotFoundError](err)
		_, stale := errors.AsType[*app.StepUpRequiredError](err)
		switch {
		case err == nil, stale:
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), admittedKey{}, true)))
		case missing:
			s.log.WarnContext(r.Context(), "a non-admin asked for the admin panel",
				"actor", sess.Account().PublicID.String(), "method", r.Method)
			s.asMissing(w, r)
		default:
			s.serverError(w, r, err)
		}
	})
}

// asMissing answers r as the site's own routes answer the same request
// to missingPath, a path no route takes: its method, headers, query and
// body kept.
func (s *Site) asMissing(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, asMissingPath(r))
}

// asMissingPath returns a copy of r to missingPath, with its method,
// headers, query and body.
func asMissingPath(r *http.Request) *http.Request {
	m := r.Clone(r.Context())
	m.URL.Path, m.URL.RawPath, m.Pattern = missingPath, "", ""
	m.RequestURI = m.URL.RequestURI()
	return m
}

// adminFailed answers r, a request of the admin panel, as WriteError
// answers err; a refusal, as one sent by hand by an admin for what the
// pages do not offer them, is told to the operator's log first, by the
// route and the admin's public ID alone.
func (s *Site) adminFailed(w http.ResponseWriter, r *http.Request, err error) {
	if _, refused := errors.AsType[*app.ForbiddenError](err); refused {
		actor := ""
		if sess, ok := SessionFrom(r.Context()); ok {
			actor = sess.Account().PublicID.String()
		}
		s.log.WarnContext(r.Context(), "an admin panel request was refused, as the admin may not do what it asks",
			"route", r.Pattern, "actor", actor)
	}
	s.WriteError(w, r, err)
}

// adminDone is a change the panel has made, which the page it sends the
// browser back to says in one line, named in its query's done.
type adminDone string

// The changes, as the query names them.
const (
	doneRole      adminDone = "role"
	doneOff       adminDone = "off"
	doneOn        adminDone = "on"
	doneSignedOut adminDone = "signed-out"
	doneBlogs     adminDone = "blogs"
	doneDeleted   adminDone = "deleted"
	doneOwnership adminDone = "ownership"
	doneApproved  adminDone = "approved"
	doneDeclined  adminDone = "declined"
	doneWithdrawn adminDone = "withdrawn"
	doneStanding  adminDone = "standing"
	// doneReportClosed and doneReportReopened are a report closed and
	// opened again.
	doneReportClosed   adminDone = "report-closed"
	doneReportReopened adminDone = "report-reopened"
	// The settings, the embed hosts, the federation's lists, the messages
	// and the site's pages.
	doneSettings      adminDone = "settings"
	doneEmbedAdded    adminDone = "embed-added"
	doneEmbedRemoved  adminDone = "embed-removed"
	doneEmbedHeld     adminDone = "embed-held"
	doneEmbedNotHeld  adminDone = "embed-not-held"
	doneBlocked       adminDone = "blocked"
	doneUnblocked     adminDone = "unblocked"
	doneAllowed       adminDone = "allowed"
	doneDisallowed    adminDone = "disallowed"
	doneMessage       adminDone = "message"
	doneMessageNobody adminDone = "message-nobody"
	donePage          adminDone = "page"
)

// doneQuery is the query's key of the change a page says was made.
const doneQuery = "done"

// doneLine returns the line r's page shows for the change its query
// names: "" for none, and for a name that is no change's.
func doneLine(l msg.Lang, r *http.Request) string {
	// A list of pairs, which holds no allocation to build, searched one by
	// one: a request names one change.
	lines := [...]struct {
		done adminDone
		line func(msg.Lang) string
	}{
		{doneRole, msg.AdminDoneRole},
		{doneOff, msg.AdminDoneOff},
		{doneOn, msg.AdminDoneOn},
		{doneSignedOut, msg.AdminDoneSignedOut},
		{doneBlogs, msg.AdminDoneBlogs},
		{doneDeleted, msg.AdminDoneDeleted},
		{doneOwnership, msg.AdminDoneOwnership},
		{doneApproved, msg.AdminDoneApproved},
		{doneDeclined, msg.AdminDoneDeclined},
		{doneWithdrawn, msg.AdminDoneWithdrawn},
		{doneStanding, msg.AdminDoneStanding},
		{doneReportClosed, msg.AdminDoneReportClosed},
		{doneReportReopened, msg.AdminDoneReportReopened},
		{doneSettings, msg.AdminSettingsSaved},
		{doneEmbedAdded, msg.AdminDoneEmbedAdded},
		{doneEmbedRemoved, msg.AdminDoneEmbedRemoved},
		{doneEmbedHeld, msg.AdminDoneEmbedHeld},
		{doneEmbedNotHeld, msg.AdminDoneEmbedNotHeld},
		{doneBlocked, msg.AdminDoneBlocked},
		{doneUnblocked, msg.AdminDoneUnblocked},
		{doneAllowed, msg.AdminDoneAllowed},
		{doneDisallowed, msg.AdminDoneDisallowed},
		{doneMessage, msg.AdminDoneMessage},
		{doneMessageNobody, msg.AdminMessageNobody},
		{donePage, msg.AdminDonePage},
	}
	done := adminDone(r.URL.Query().Get(doneQuery))
	for _, c := range lines {
		if c.done == done {
			return c.line(l)
		}
	}
	return ""
}

// redirectDone sends the browser to path, a page of the panel, which then
// says done was made.
func redirectDone(w http.ResponseWriter, path string, done adminDone) {
	redirectTo(w, path+"?"+url.Values{doneQuery: {string(done)}}.Encode())
}

// adminAccountPath returns the path of the panel's page of the account u.
func adminAccountPath(u account.Username) string {
	return adminAccountsPath + "/" + url.PathEscape(u.String())
}

// adminAccountForm returns the path of the form of the account u's page
// that does what, a pattern's last part.
func adminAccountForm(u account.Username, what string) string {
	return adminAccountPath(u) + "/" + what
}

// adminChange returns the handler of a form of the panel that makes, as
// change does by the admin of the request's session, a change of the
// account the path names, and sends the browser to back(u), a page of the
// panel, saying done. A path that names no username could be is 404;
// change's errors are answered as adminFailed answers them.
func (s *Site) adminChange(change func(context.Context, app.Changer, account.Username) error,
	back func(account.Username) string, done adminDone,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := s.readForm(w, r); !ok {
			return
		}
		u, ok := usernameIn(r)
		if !ok {
			s.notFound(w, r)
			return
		}
		sess, _ := SessionFrom(r.Context())
		if err := change(r.Context(), app.ByAdmin{Session: sess}, u); err != nil {
			s.adminFailed(w, r, err)
			return
		}
		redirectDone(w, back(u), done)
	}
}

// usernameIn returns the account r's path names, or false when it names
// none a username could be.
func usernameIn(r *http.Request) (account.Username, bool) {
	u, err := account.ParseUsername(r.PathValue(usernameValue))
	return u, err == nil
}
