// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package apitoken holds the rules of the tokens programs write with, the
// personal ones and the writing apps', as pure functions that take values
// and return decisions. It reads no clock and does no I/O, and of Pisati's
// packages it imports auth, whose Token a Secret is, and closed, which
// reads its closed sets back.
//
// A token's Grant is its Scopes and its Reach: what it may do, and which
// blogs. May says whether a grant allows an Action On a blog, and why
// not: the scope is checked first, from the grant and the action alone,
// and the blog after. A Name is what its writer calls it, from NewName;
// a Life is how long it lasts, of the lives offered; a Secret is the
// token itself, spelt as Prefix and 43 characters, which never prints.
// StandingAt says whether a token is Live at a time, or how it ended.
// The limits tokens keep to are constants: MaxNameChars, MaxLive,
// LongestLife, LastUseEvery, KeptAfterEnd and RefusedLogEvery.
package apitoken
