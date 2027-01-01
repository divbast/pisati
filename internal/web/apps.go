// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/a-h/templ"
	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

const (
	authorizePath = "/_/indieauth/authorize"
	consentPath   = "/_/indieauth/consent"
	consentGet    = "GET " + consentPath
)

func consentMethod(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Allow", http.MethodPost)
	w.WriteHeader(http.StatusMethodNotAllowed)
}

func (s *Site) authorize(w http.ResponseWriter, r *http.Request) {
	on, err := s.apps.On(r.Context())
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	if !on {
		s.Missing().ServeHTTP(w, r)
		return
	}
	next, ok := parseLocalPath(r.URL.RequestURI())
	if !ok {
		s.appProblem(w, r, app.AppFaultTooLong)
		return
	}
	// URL.Query silently drops malformed pairs, including repeated addresses.
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		s.appProblem(w, r, app.AppFaultMissing)
		return
	}
	if err := s.apps.Shape(q); err != nil {
		//nolint:contextcheck // templ takes the request context at Render in renderPage, not when it builds the component.
		s.answerConsent(w, r, app.Consent{}, err, r.URL.RawQuery)
		return
	}
	sess, signed := SessionFrom(r.Context())
	if !signed {
		redirectTo(w, nextPage{path: next, carried: true}.on(signInPath))
		return
	}
	if sess.Scope() != account.ScopeFull {
		redirectTo(w, enrolPath)
		return
	}
	c, err := s.apps.Begin(r.Context(), sess, q)
	//nolint:contextcheck // templ takes the request context at Render in renderPage, not when it builds the component.
	s.answerConsent(w, r, c, err, r.URL.RawQuery)
}

func (s *Site) consent(w http.ResponseWriter, r *http.Request) {
	f, ok := s.readForm(w, r, "handle", "blog", "scope", "life", "decision", "request")
	if !ok {
		return
	}
	for _, name := range []string{"handle", "decision", "blog", "request", "life"} {
		if len(f[name]) > 1 {
			s.appProblem(w, r, app.AppFaultEnded)
			return
		}
	}
	sess, _ := SessionFrom(r.Context())
	var to string
	var err error
	switch f.Get("decision") {
	case "allow":
		id, valid := account.ParsePublicID(f.Get("blog"))
		if !valid {
			s.appProblem(w, r, app.AppFaultEnded)
			return
		}
		to, err = s.apps.Approve(r.Context(), sess, app.ConsentDecision{Handle: f.Get("handle"), Blog: id, Scopes: f["scope"], Life: f.Get("life")})
	case "refuse":
		to, err = s.apps.Refuse(r.Context(), sess, f.Get("handle"))
	default:
		s.appProblem(w, r, app.AppFaultEnded)
		return
	}
	if err != nil {
		//nolint:contextcheck // templ takes the request context at Render in renderPage, not when it builds the component.
		s.answerConsent(w, r, app.Consent{}, err, f.Get("request"))
		return
	}
	//nolint:contextcheck // templ takes the request context at Render in renderPage, not when it builds the component.
	s.returnToApp(w, r, to)
}

// returnToApp answers with a page that sends the browser on to the app, at
// to. A browser applies form-action to every redirect that follows a form,
// so one to the app would be blocked after the consent form, and after the
// sign-in and confirm forms that lead back here. A fresh document can
// navigate there itself.
func (s *Site) returnToApp(w http.ResponseWriter, r *http.Request, to string) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	text := msg.ContinueButton(msg.English)
	p := s.consentPage(r, text)
	p.refresh = to
	s.renderPage(w, r, http.StatusOK, p, providerRedirect(text, to))
}

func (s *Site) answerConsent(w http.ResponseWriter, r *http.Request, c app.Consent, err error, query string) {
	if err == nil {
		s.showConsent(w, r, c, query)
		return
	}
	if _, ok := errors.AsType[*app.StepUpRequiredError](err); ok {
		next, valid := parseLocalPath(authorizePath + "?" + query)
		if !valid {
			s.appProblem(w, r, app.AppFaultTooLong)
			return
		}
		redirectTo(w, nextPage{path: next, carried: true}.on(confirmPath))
		return
	}
	if e, ok := errors.AsType[*app.ConsentPageError](err); ok {
		s.appProblem(w, r, e.Why)
		return
	}
	if e, ok := errors.AsType[*app.ConsentRedirectError](err); ok {
		s.returnToApp(w, r, e.To)
		return
	}
	if e, ok := errors.AsType[*app.ConsentLimitError](err); ok {
		s.showConsent(w, r, e.Consent, query)
		return
	}
	s.WriteError(w, r, err)
}

func (s *Site) showConsent(w http.ResponseWriter, r *http.Request, c app.Consent, query string) {
	var unknown []string
	for _, scope := range c.Asked {
		if !scope.Known {
			unknown = append(unknown, scope.Name)
		}
	}
	s.appPage(w, r, http.StatusOK, consentContent(msg.English, c, query, unknown))
}

func (s *Site) appProblem(w http.ResponseWriter, r *http.Request, why app.ConsentFault) {
	s.appPage(w, r, http.StatusBadRequest, consentError(msg.English, why))
}

func (s *Site) appPage(w http.ResponseWriter, r *http.Request, status int, content templ.Component) {
	s.renderPage(w, r, status, s.consentPage(r, msg.ConsentTitle(msg.English)), content)
}

func (s *Site) consentPage(r *http.Request, title string) page {
	p := s.page(r, title)
	p.script, p.devClient = asset{}, asset{}
	if p.style.crossOrigin {
		p.style = asset{}
	}
	return p
}
