// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package account

import "slices"

// reservedNames returns the names that no account may have, in the order
// in which Go compares strings, so that isReserved can search them: the
// site's own route names, names that well-known services and protocols
// use, and words for roles and staff that a visitor could take for the
// site's own. Each is of a username's form and length, so none of them is
// dead.
func reservedNames() [135]string {
	return [...]string{
		"about", "account", "accounts", "activitypub", "actor", "admin", "administrator", "admins",
		"all", "anonymous", "api", "app", "assets", "atom", "auth", "authorize",
		"blog", "blogs", "callback", "confirm", "contact", "css", "dashboard", "delete",
		"docs", "draft", "drafts", "edit", "enrol", "enroll", "everyone", "export",
		"favicon", "feed", "feeds", "followers", "following", "fonts", "ftp", "guest",
		"healthz", "help", "here", "home", "hostmaster", "img", "inbox", "index",
		"indieauth", "info", "instance", "invite", "invites", "js", "link", "links",
		"localhost", "login", "logout", "mail", "mailer-daemon", "me", "media", "metrics",
		"micropub", "mod", "moderator", "mods", "new", "no-reply", "nobody", "noc",
		"nodeinfo", "noreply", "null", "oauth", "official", "oidc", "operator", "outbox",
		"owner", "page", "pages", "pisati", "post", "postmaster", "posts", "privacy",
		"read", "reader", "recover", "register", "root", "rss", "search", "security",
		"server", "session", "sessions", "settings", "setup", "share", "sign-in", "sign-out", "sign-up",
		"signin", "signout", "signup", "site", "sitemap", "staff", "static", "status",
		"superuser", "support", "sysadmin", "system", "tag", "tags", "team", "terms",
		"timeline", "token", "tokens", "trusted", "undefined", "upload", "uploads", "user",
		"users", "waiting", "webfinger", "webmaster", "well-known", "www",
	}
}

// isReserved reports whether name, a username of the right form and
// length, is one that no account may have.
func isReserved(name string) bool {
	names := reservedNames()
	_, found := slices.BinarySearch(names[:], name)
	return found
}
