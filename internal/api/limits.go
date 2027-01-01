// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package api

import "github.com/pisati-platform/pisati/internal/app"

// badToken spends from the budget of c's address for calls with no token
// that works, and returns the error to answer c with: too many calls when
// the budget is spent, and otherwise no token. A nil c is a bug.
func (s *service) badToken(c *call) app.Error {
	if c == nil {
		return &app.UnauthenticatedError{}
	}
	if wait, ok := s.d.ByAddress.Admit(c.r, s.d.ClientIP); !ok {
		return &app.RateLimitedError{RetryAfter: wait}
	}
	return &app.UnauthenticatedError{}
}

// admitToken spends from caller's token's budget, by its public ID, and
// returns too many calls when the budget is spent.
func (s *service) admitToken(caller app.TokenCaller) error {
	if wait, ok := s.d.ByToken.AdmitKey(s.d.Tokens.Info(caller).PublicID.String()); !ok {
		return &app.RateLimitedError{RetryAfter: wait}
	}
	return nil
}
