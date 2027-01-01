// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"crypto/rand"
	"crypto/rsa"
	"log/slog"
	"sync"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/outbound"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// actorKey is the one private key every actor of the tests' sites signs
// with: made once, as a key of the size Pisati makes takes a while.
var actorKey = sync.OnceValues(func() (*rsa.PrivateKey, error) { return rsa.GenerateKey(rand.Reader, 2048) })

// newFederation gives p the federation's use cases, as serve builds
// them: its switches and lists, its documents, the verifier of
// signatures, which fetches keys from o.verse, and, for a base at https,
// the inbox.
func (p *pisati) newFederation(base config.BaseURL, o options, log *slog.Logger) {
	t := p.t
	t.Helper()
	var err error
	if p.docs, err = app.NewFedDocs(app.FedDocsDeps{
		Store: o.store, Federation: p.fed, Reading: p.reading, Base: base, Mode: o.mode, Clock: o.clock,
		Version: "test", ReadTheRest: msg.FeedReadTheRest(msg.English),
	}); err != nil {
		t.Fatalf("NewFedDocs: %v", err)
	}
	client := func(opts outbound.Options) *outbound.Client {
		if o.verse != nil {
			opts = o.verse.Options(opts)
		}
		c, err := outbound.New(opts)
		if err != nil {
			t.Fatalf("outbound.New: %v", err)
		}
		t.Cleanup(c.CloseIdleConnections)
		return c
	}
	fetcher, err := app.NewFetcher(app.FetcherDeps{
		Docs: client(app.DocumentOptions()), WebFinger: client(app.WebFingerOptions()), Store: o.store,
		Federation: p.fed, Clock: o.clock,
	})
	if err != nil {
		t.Fatalf("NewFetcher: %v", err)
	}
	hosts := o.followHosts
	if hosts == nil {
		if hosts, err = httpx.NewLimiter(httpx.FollowHostLimiterOptions(), o.clock); err != nil {
			t.Fatalf("NewLimiter: %v", err)
		}
	}
	if p.followForm, err = app.NewFollowForm(app.FollowFormDeps{
		Federation: p.fed, Fetcher: fetcher, Limit: hosts.AdmitKey, Log: log,
	}); err != nil {
		t.Fatalf("NewFollowForm: %v", err)
	}
	if p.verifier, err = app.NewVerifier(app.VerifierDeps{
		Fetcher: fetcher, Federation: p.fed, Base: base, Clock: o.clock,
	}); err != nil {
		t.Fatalf("NewVerifier: %v", err)
	}
	reports, err := app.NewReports(app.ReportsDeps{Store: o.store, Clock: o.clock, Rand: rand.Reader, Logger: log})
	if err != nil {
		t.Fatalf("NewReports: %v", err)
	}
	p.adminReports = reports
	addrs, err := federation.NewAddresses(base.String())
	if err != nil {
		return
	}
	if p.inbox, err = app.NewInbox(app.InboxDeps{
		Store: o.store, Federation: p.fed, Verifier: p.verifier, Jobs: queuedJobs{}, Clock: o.clock, Rand: rand.Reader,
		Log: log, Addresses: addrs, Reports: reports,
	}); err != nil {
		t.Fatalf("NewInbox: %v", err)
	}
}

// newPublicID returns a new public ID, which nothing on any site holds.
func newPublicID(t testing.TB) account.PublicID {
	t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	id, err := account.NewPublicID(b)
	if err != nil {
		t.Fatal(err)
	}
	return id
}
