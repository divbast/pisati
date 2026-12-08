// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package interop_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/divbast/pisati/test/interop"
)

// The times a lab may take, for a first run: a target's whole start, and
// the removal of what it made.
const (
	startWithin = 30 * time.Minute
	downWithin  = 3 * time.Minute
)

// The lab's own handle: the site's actor, which answers a lookup with no
// blog made.
const siteHandle = interop.PisatiHost + "@" + interop.PisatiHost

// TestLabStarts brings the lab up for each target, in turn, since the labs
// share one network range. It checks that Pisati answers WebFinger to the
// driver, and to the target's server, which looks the site up for the
// account the lab made on it; and it measures how long every service took
// to be healthy and how much memory each used at most. IMAGE names Pisati's
// image, and INTEROP_REPORT, when set, a file the measurements are
// appended to as a table.
func TestLabStarts(t *testing.T) {
	image := os.Getenv("IMAGE")
	if image == "" {
		t.Skip("IMAGE is unset, so there is no image to test: just interop sets it")
	}
	for _, target := range []interop.Target{interop.GoToSocial, interop.Mastodon} {
		t.Run(target.String(), func(t *testing.T) {
			lab := bringUp(t, image, target)

			t.Run("pisati answers WebFinger to the driver", func(t *testing.T) {
				checkSiteWebFinger(t, lab.Client(interop.PisatiHost))
			})
			t.Run("the server finds pisati by WebFinger", func(t *testing.T) {
				checkServerResolves(t, lab, target)
			})

			each, all := lab.TimeToHealthy()
			mem, err := lab.Peaks()
			if err != nil {
				t.Errorf("reading the containers' memory: %v", err)
			}
			report(t, target, each, all, mem)
		})
	}
}

// bringUp starts the lab for target, and removes it when t ends.
func bringUp(t *testing.T, image string, target interop.Target) *interop.Lab {
	t.Helper()
	lab, err := interop.Up(t.Context(), target, &interop.Options{
		Image: image, Dir: t.TempDir(), Environ: os.Environ(), Now: time.Now, Logf: t.Logf,
		StartWithin: startWithin, Measure: true,
	})
	if lab != nil {
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), downWithin)
			defer cancel()
			if err := lab.Down(ctx); err != nil {
				t.Errorf("removing the lab: %v", err)
			}
		})
	}
	if err != nil {
		t.Fatalf("starting the lab for %s: %v", target, err)
	}
	return lab
}

// checkSiteWebFinger asks Pisati for the site's own handle.
func checkSiteWebFinger(t *testing.T, c *http.Client) {
	t.Helper()
	body := get(t, c, "https://"+interop.PisatiHost+"/.well-known/webfinger?resource="+url.QueryEscape("acct:"+siteHandle), "", http.StatusOK)
	var jrd struct {
		Subject string `json:"subject"`
	}
	if err := json.Unmarshal(body, &jrd); err != nil {
		t.Fatalf("WebFinger's answer is not JSON: %v: %s", err, body)
	}
	if want := "acct:" + siteHandle; jrd.Subject != want {
		t.Errorf("WebFinger's subject is %q, want %q", jrd.Subject, want)
	}
}

// checkServerResolves has the target's server look the site up, as its own
// account does, which makes the server ask Pisati for WebFinger and the
// actor, through the proxy, signed.
func checkServerResolves(t *testing.T, lab *interop.Lab, target interop.Target) {
	t.Helper()
	acct, ok := lab.Account(target.Host())
	if !ok {
		t.Fatalf("the lab made no account on %s", target.Host())
	}
	query := siteHandle
	if target == interop.GoToSocial {
		query = "@" + siteHandle
	}
	body := get(t, lab.Client(target.Host()),
		"https://"+target.Host()+"/api/v2/search?type=accounts&resolve=true&q="+url.QueryEscape(query), acct.Token, http.StatusOK)
	var found struct {
		Accounts []struct {
			Acct string `json:"acct"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(body, &found); err != nil {
		t.Fatalf("the search's answer is not JSON: %v: %s", err, body)
	}
	if !slices.ContainsFunc(found.Accounts, func(a struct {
		Acct string `json:"acct"`
	},
	) bool {
		return strings.EqualFold(a.Acct, siteHandle)
	}) {
		t.Errorf("%s found no account %s: %s", target.Host(), siteHandle, body)
	}
}

// get returns the body of a GET of u, which must answer want; token, when
// given, is the bearer token it is sent with.
func get(t *testing.T, c *http.Client, u, token string, want int) []byte {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, u, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", u, err)
	}
	defer resp.Body.Close() //nolint:errcheck // the body is read whole below
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		t.Fatalf("reading GET %s: %v", u, err)
	}
	if resp.StatusCode != want {
		t.Fatalf("GET %s answered %d, want %d: %s", u, resp.StatusCode, want, body)
	}
	return body
}

// report writes what a start took, as a table, to the log and, when
// INTEROP_REPORT names a file, at its end.
func report(t *testing.T, target interop.Target, each map[string]time.Duration, all time.Duration, mem interop.Memory) {
	t.Helper()
	services := make([]string, 0, len(each))
	for s := range each {
		services = append(services, s)
	}
	for s := range mem.Peak {
		if _, ok := each[s]; !ok {
			services = append(services, s)
		}
	}
	slices.Sort(services)
	var b strings.Builder
	fmt.Fprintf(&b, "\n### %s\n\n| service | healthy after | peak memory |\n|---|---|---|\n", target)
	for _, s := range services {
		healthy := "-"
		if d, ok := each[s]; ok {
			healthy = d.Round(100 * time.Millisecond).String()
		}
		fmt.Fprintf(&b, "| %s | %s | %.1f MiB |\n", s, healthy, float64(mem.Peak[s])/(1<<20))
	}
	fmt.Fprintf(&b, "| **all** | **%s** | **%.1f MiB** (the most in use at one reading) |\n", all.Round(100*time.Millisecond), float64(mem.PeakTotal)/(1<<20))
	t.Log(b.String())
	path := os.Getenv("INTEROP_REPORT")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644) //nolint:gosec // G302: a report the caller names
	if err != nil {
		t.Fatalf("opening the report: %v", err)
	}
	if _, err := f.WriteString(b.String()); err != nil {
		t.Errorf("writing the report: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Errorf("closing the report: %v", err)
	}
}
