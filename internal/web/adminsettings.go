// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"slices"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/render"
	coresite "github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// hostField is the field the embed hosts' forms name a host in.
const hostField app.Field = "host"

// settingRow is a setting of the settings form: what it takes, its value
// as it is or as it was typed, and what was wrong with it, "" for nothing.
type settingRow struct {
	key     app.SiteKey
	value   string
	problem string
}

// settingDescribedBy returns what describes the radio buttons of row:
// what was wrong with it, then what it needs, each when it has one.
func settingDescribedBy(row settingRow) string {
	if row.key.Help == "" {
		return describedBy(row.key.Name, row.problem)
	}
	return describedBy(row.key.Name, row.problem, row.key.Name+"-hint")
}

// adminSettingsView is what the settings page shows: each of the site's
// settings, the lines about rules the last form broke, the embed hosts
// listed, and the host typed in the form that adds one, with what was wrong
// with it.
type adminSettingsView struct {
	rows        []settingRow
	rules       []string
	hosts       []string
	typedHost   string
	hostProblem string
}

// adminSettingsPage serves the settings page: a field for each of
// app.SiteKeys, holding its value now, and the embed hosts. What the file
// or the environment sets is not shown.
func (s *Site) adminSettingsPage(w http.ResponseWriter, r *http.Request) {
	s.showSettingsPanel(w, r, http.StatusOK, nil, adminSettingsView{})
}

// showSettingsPanel answers with status and the settings page, each field
// holding its value now but for those typed names, which hold what was
// typed, and the problems v carries.
func (s *Site) showSettingsPanel(w http.ResponseWriter, r *http.Request, status int, typed map[string]string,
	v adminSettingsView,
) {
	o, ok := s.adminOverview(w, r)
	if !ok {
		return
	}
	values, err := s.settings.Values(r.Context())
	if err != nil {
		s.adminFailed(w, r, err)
		return
	}
	hosts, err := s.settings.EmbedHosts(r.Context())
	if err != nil {
		s.adminFailed(w, r, err)
		return
	}
	problems := v.rows
	v.rows = nil
	for _, k := range app.SiteKeys() {
		row := settingRow{key: k, value: values[k.Name]}
		if t, ok := typed[k.Name]; ok {
			row.value = t
		}
		for _, p := range problems {
			if p.key.Name == k.Name {
				row.problem = p.problem
			}
		}
		v.rows = append(v.rows, row)
	}
	for _, h := range hosts.All() {
		v.hosts = append(v.hosts, h.String())
	}
	l := msg.English
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderAdminWith(w, r, status, s.page(r, msg.AdminNavSettings(l)), adminSettingsPath, o, adminSettingsContent(l, v))
}

// adminSaveSettings answers the settings form: every setting it holds goes
// to app.Settings.Apply, all or none, by the admin of the session, and the
// browser goes back to the page, saying it is saved. A value a setting does
// not take, and a rule of the site's mode or of federation the new settings
// break, come back as the page again, with every value as typed and each
// refusal said beside its setting, or at the top; any other error is
// answered as adminFailed answers it.
func (s *Site) adminSaveSettings(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r)
	if !ok {
		return
	}
	var changes []app.SettingChange
	typed := map[string]string{}
	for _, k := range app.SiteKeys() {
		if form.Has(k.Name) {
			changes = append(changes, app.SettingChange{Name: k.Name, Value: form.Get(k.Name)})
			typed[k.Name] = form.Get(k.Name)
		}
	}
	sess, _ := SessionFrom(r.Context())
	if _, err := s.settings.Apply(r.Context(), app.ByAdmin{Session: sess}, changes); err != nil {
		v, known := settingRefusals(msg.English, err)
		if !known {
			s.adminFailed(w, r, err)
			return
		}
		s.showSettingsPanel(w, r, http.StatusOK, typed, v)
		return
	}
	redirectDone(w, adminSettingsPath, doneSettings)
}

// settingRefusals returns the settings page err, the error of
// app.Settings.Apply, calls for: the problem of each setting it refuses a
// value of, and a line for each rule of the site's mode or of federation it
// breaks; and false when err holds none of them, which is not a refusal of
// what was typed.
func settingRefusals(l msg.Lang, err error) (adminSettingsView, bool) {
	var v adminSettingsView
	var walk func(error)
	walk = func(e error) {
		if joined, ok := e.(interface{ Unwrap() []error }); ok {
			for _, part := range joined.Unwrap() {
				walk(part)
			}
			return
		}
		if refused, ok := errors.AsType[*app.SettingRefusedError](e); ok {
			v.rows = append(v.rows, settingRow{key: app.SiteKey{Name: refused.Name}, problem: msg.AdminSettingRefused(l, refused.Name, refused.Value)})
		}
	}
	walk(err)
	rules := []struct {
		rule error
		line string
	}{
		{coresite.ErrSingleHasNoReader, msg.AdminRuleSingleMode(l)},
		{coresite.ErrSingleHasNoChorus, msg.AdminRuleSingleMode(l)},
		{coresite.ErrChorusNeedsReader, msg.AdminRuleChorusNeedsReader(l)},
		{coresite.ErrMembersOnlyFederates, msg.AdminRuleMembersOnly(l)},
		{federation.ErrMembersOnly, msg.AdminRuleFederation(l)},
		{federation.ErrNeedsHTTPS, msg.AdminRuleAddress(l)},
		{federation.ErrNeedsName, msg.AdminRuleAddress(l)},
		{federation.ErrNeedsNoPort, msg.AdminRuleAddress(l)},
	}
	for _, c := range rules {
		if errors.Is(err, c.rule) && !slices.Contains(v.rules, c.line) {
			v.rules = append(v.rules, c.line)
		}
	}
	return v, len(v.rows) > 0 || len(v.rules) > 0
}

// adminAddEmbed answers the form that adds the host it posts to the embed
// hosts, through app.Settings.AddEmbedHost, which queues the job that draws
// posts again in the same transaction. A host that is no host name, and an
// add to a full list, come back as the page again, saying so, the host as
// typed; a host the list holds already changes nothing, and says so.
func (s *Site) adminAddEmbed(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, hostField)
	if !ok {
		return
	}
	l := msg.English
	typed := form.Get(string(hostField))
	host, err := render.ParseEmbedHost(typed)
	if err != nil {
		s.showSettingsPanel(w, r, http.StatusOK, nil, adminSettingsView{
			typedHost: typed, hostProblem: msg.InvalidReason(l, app.Malformed),
		})
		return
	}
	sess, _ := SessionFrom(r.Context())
	_, changed, err := s.settings.AddEmbedHost(r.Context(), app.ByAdmin{Session: sess}, s.jobs, host)
	if errors.Is(err, render.ErrTooManyEmbedHosts) {
		s.showSettingsPanel(w, r, http.StatusConflict, nil, adminSettingsView{
			typedHost: typed, hostProblem: msg.AdminEmbedFull(l),
		})
		return
	}
	if err != nil {
		s.adminFailed(w, r, err)
		return
	}
	done := doneEmbedAdded
	if !changed {
		done = doneEmbedHeld
	}
	redirectDone(w, adminSettingsPath, done)
}

// adminRemoveEmbed answers the form that removes the host it posts from
// the embed hosts, as adminAddEmbed adds one. A host that is no host name
// is 400.
func (s *Site) adminRemoveEmbed(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, hostField)
	if !ok {
		return
	}
	host, err := render.ParseEmbedHost(form.Get(string(hostField)))
	if err != nil {
		s.WriteError(w, r, &app.InvalidError{Field: hostField, Reason: app.Malformed})
		return
	}
	sess, _ := SessionFrom(r.Context())
	_, changed, err := s.settings.RemoveEmbedHost(r.Context(), app.ByAdmin{Session: sess}, s.jobs, host)
	if err != nil {
		s.adminFailed(w, r, err)
		return
	}
	done := doneEmbedRemoved
	if !changed {
		done = doneEmbedNotHeld
	}
	redirectDone(w, adminSettingsPath, done)
}
