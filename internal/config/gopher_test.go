// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package config_test

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/config"
)

// gopherEnv is the four gopher variables, every one given.
func gopherEnv() env {
	return env{
		"PISATI_GOPHER_LISTEN":  ":7070",
		"PISATI_GOPHER_HOST":    "Example.ORG",
		"PISATI_GOPHER_PORT":    "70",
		"PISATI_GOPHER_CONTACT": "me@example.org",
	}
}

// withBase is e with the site's base URL.
func withBase(e env) env {
	e["PISATI_SERVER_BASE_URL"] = baseURL
	return e
}

func TestGopherOffByDefault(t *testing.T) {
	t.Parallel()

	cfg, err := setup{env: env{"PISATI_SERVER_BASE_URL": baseURL}}.load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Gopher.On() {
		t.Error("Gopher is on with no gopher section")
	}

	cfg, err = setup{env: withBase(gopherEnv())}.load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	g := cfg.Gopher
	if !g.On() || g.Listen.String() != ":7070" || g.Host.String() != "example.org" || g.Port != 70 ||
		g.Contact.String() != "me@example.org" {
		t.Errorf("got %+v, want the settings given", g)
	}
}

// TestGopherNeedsAllFour: each of the 14 partial sets lists every missing
// setting at once, one line each.
func TestGopherNeedsAllFour(t *testing.T) {
	t.Parallel()

	all := gopherEnv()
	keys := []string{"gopher.listen", "gopher.host", "gopher.port", "gopher.contact"}
	envs := map[string]string{}
	names := []string{"PISATI_GOPHER_LISTEN", "PISATI_GOPHER_HOST", "PISATI_GOPHER_PORT", "PISATI_GOPHER_CONTACT"}
	for i, name := range names {
		envs[keys[i]] = name
	}
	for mask := 1; mask < 15; mask++ {
		e := env{"PISATI_SERVER_BASE_URL": baseURL}
		var set, unset []string
		for i, name := range names {
			if mask&(1<<i) != 0 {
				e[name] = all[name]
				set = append(set, keys[i])
			} else {
				unset = append(unset, keys[i])
			}
		}
		_, err := setup{env: e}.load(t.Context())
		if !errors.Is(err, config.ErrMissing) {
			t.Fatalf("set %q: error %v does not wrap ErrMissing", set, err)
		}
		verb := "are"
		if len(set) == 1 {
			verb = "is"
		}
		var want []string
		for _, key := range unset {
			want = append(want, key+" ("+envs[key]+") is not set, but "+strings.Join(set, ", ")+" "+verb+
				". Set all four gopher settings to turn Gopher on, or remove them all")
		}
		var got []string
		for _, p := range errorParts(err) {
			got = append(got, p.Error())
		}
		if !slices.Equal(got, want) {
			t.Errorf("set %q: problems %q, want %q", set, got, want)
		}
	}
}

// TestGopherRefuses: a value the section refuses is listed with the others
// that are wrong, all in one go.
func TestGopherRefuses(t *testing.T) {
	t.Parallel()

	for name, change := range map[string]env{
		"port 0":                {"PISATI_GOPHER_PORT": "0"},
		"port 65536":            {"PISATI_GOPHER_PORT": "65536"},
		"host with a scheme":    {"PISATI_GOPHER_HOST": "gopher://example.org"},
		"host with a port":      {"PISATI_GOPHER_HOST": "example.org:70"},
		"host not in ASCII":     {"PISATI_GOPHER_HOST": "bücher.example"},
		"contact with a name":   {"PISATI_GOPHER_CONTACT": "Me <me@example.org>"},
		"contact not in ASCII":  {"PISATI_GOPHER_CONTACT": "jörg@example.org"},
		"listen without a port": {"PISATI_GOPHER_LISTEN": "localhost"},
	} {
		e := withBase(gopherEnv())
		maps.Copy(e, change)
		e["PISATI_SERVER_LISTEN"] = "nonsense"
		_, err := setup{env: e}.load(t.Context())
		if !errors.Is(err, config.ErrInvalid) {
			t.Errorf("%s: error %v does not wrap ErrInvalid", name, err)
			continue
		}
		if parts := errorParts(err); len(parts) != 2 {
			t.Errorf("%s: %d problems, want 2 (the gopher one and server.listen): %v", name, len(parts), err)
		}
	}

	// A missing setting and a wrong one are listed together.
	e := withBase(env{"PISATI_GOPHER_PORT": "0"})
	_, err := setup{env: e}.load(t.Context())
	if parts := errorParts(err); len(parts) != 4 {
		t.Errorf("one wrong, three missing: %d problems, want 4: %v", len(parts), err)
	}
}

// TestGopherHostShown: a refused gopher.host is shown, as Gopher shows
// the host to every reader, but not one with an @, which a URL holding
// a password has.
func TestGopherHostShown(t *testing.T) {
	t.Parallel()

	for value, shown := range map[string]bool{
		"example.org:70":                 true,
		"gopher://me:secret@example.org": false,
	} {
		e := withBase(gopherEnv())
		e["PISATI_GOPHER_HOST"] = value
		_, err := setup{env: e}.load(t.Context())
		if got := strings.Contains(fmt.Sprint(err), value); got != shown {
			t.Errorf("%q: shown %t, want %t: %v", value, got, shown, err)
		}
	}
}
