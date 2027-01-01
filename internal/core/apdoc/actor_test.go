// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package apdoc_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/apdoc"
	"github.com/pisati-platform/pisati/internal/core/federation"
)

// blogInput is a blog with a description and a verification link.
func blogInput(t *testing.T) apdoc.BlogActorInput {
	t.Helper()
	return apdoc.BlogActorInput{
		Addresses:       addresses(t),
		Blog:            publicID(t, 1),
		Name:            "notes",
		Title:           "Notes & sketches",
		DescriptionHTML: "<p>Short notes on <em>Go</em>.</p>",
		Home:            origin + "/notes/",
		Verification:    "https://example.org/about?a=1&b=2",
		Host:            host,
		KeyPEM:          testKey,
		Published:       at(t, "2026-11-01T08:00:00Z"),
	}
}

func TestBlogActorGolden(t *testing.T) {
	full := blogInput(t)
	bare := blogInput(t)
	bare.DescriptionHTML = ""
	bare.Verification = ""
	for _, c := range []struct {
		name string
		in   apdoc.BlogActorInput
	}{
		{"blog-actor", full},
		{"blog-actor-bare", bare},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, err := apdoc.BlogActor(c.in)
			if err != nil {
				t.Fatalf("BlogActor: %v", err)
			}
			golden(t, c.name, &a)
		})
	}
}

// TestBlogActorFields checks the members Mastodon and GoToSocial read
// from an actor, by value.
func TestBlogActorFields(t *testing.T) {
	in := blogInput(t)
	a, err := apdoc.BlogActor(in)
	if err != nil {
		t.Fatal(err)
	}
	actor := origin + "/users/" + in.Blog.String()
	for _, c := range []struct{ name, got, want string }{
		{"id", a.ID.String(), actor},
		{"type", string(a.Type), "Person"},
		{"preferredUsername", a.PreferredUsername, "notes"},
		{"webfinger", a.Webfinger, "notes@blog.example"},
		{"name", a.Name, "Notes & sketches"},
		{"summary", a.Summary, "<p>Short notes on <em>Go</em>.</p>"},
		{"url", a.URL.String(), origin + "/notes/"},
		{"inbox", a.Inbox.String(), actor + "/inbox"},
		{"outbox", a.Outbox.String(), actor + "/outbox"},
		{"followers", a.Followers.String(), actor + "/followers"},
		{"following", a.Following.String(), actor + "/following"},
		{"sharedInbox", a.SharedInbox.String(), origin + "/inbox"},
		{"publicKey.id", a.PublicKey.ID.String(), actor + "#main-key"},
		{"publicKey.owner", a.PublicKey.Owner.String(), actor},
		{"publicKey.publicKeyPem", a.PublicKey.PEM, testKey},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
	if a.Discoverable != activitypub.True || a.Indexable != activitypub.True {
		t.Errorf("discoverable %v, indexable %v, want both true", a.Discoverable, a.Indexable)
	}
	if a.ManuallyApprovesFollowers != activitypub.False {
		t.Errorf("manuallyApprovesFollowers %v, want false", a.ManuallyApprovesFollowers)
	}
	if len(a.AttributionDomains) != 1 || a.AttributionDomains[0] != host {
		t.Errorf("attributionDomains %q, want [%q]", a.AttributionDomains, host)
	}
	if !a.Published.Equal(in.Published) {
		t.Errorf("published %v, want %v", a.Published, in.Published)
	}
	want := []activitypub.PropertyValue{{
		Name:  "Website",
		Value: `<a href="https://example.org/about?a=1&amp;b=2" rel="me">https://example.org/about?a=1&amp;b=2</a>`,
	}}
	if len(a.Attachment) != 1 || a.Attachment[0] != want[0] {
		t.Errorf("attachment %q, want %q", a.Attachment, want)
	}
}

func TestBlogActorRefuses(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(*apdoc.BlogActorInput)
		want error
	}{
		{"no blog", func(in *apdoc.BlogActorInput) { in.Blog = account.PublicID{} }, apdoc.ErrInput},
		{"no name", func(in *apdoc.BlogActorInput) { in.Name = "" }, apdoc.ErrInput},
		{"no host", func(in *apdoc.BlogActorInput) { in.Host = "" }, apdoc.ErrInput},
		{"no key", func(in *apdoc.BlogActorInput) { in.KeyPEM = "" }, apdoc.ErrInput},
		{"no addresses", func(in *apdoc.BlogActorInput) { in.Addresses = federation.Addresses{} }, apdoc.ErrAddress},
		{"a plain http home page", func(in *apdoc.BlogActorInput) { in.Home = "http://secret.example/x" }, apdoc.ErrAddress},
		{"a verification link that is not https", func(in *apdoc.BlogActorInput) {
			in.Verification = "javascript:secret()"
		}, apdoc.ErrAddress},
		{"a plain http verification link", func(in *apdoc.BlogActorInput) {
			in.Verification = "http://secret.example/about"
		}, apdoc.ErrAddress},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := blogInput(t)
			c.edit(&in)
			a, err := apdoc.BlogActor(in)
			if !errors.Is(err, c.want) {
				t.Fatalf("BlogActor: %v, want %v", err, c.want)
			}
			if !a.ID.IsZero() {
				t.Errorf("BlogActor returned an actor with its error")
			}
			if strings.Contains(err.Error(), "secret") {
				t.Errorf("the error %q repeats the input", err)
			}
		})
	}
}

func TestSiteActorGolden(t *testing.T) {
	a, err := apdoc.SiteActor(addresses(t), host, testKey)
	if err != nil {
		t.Fatalf("SiteActor: %v", err)
	}
	if a.Type != activitypub.Application || a.PreferredUsername != host {
		t.Errorf("type %q, preferredUsername %q, want Application and %q", a.Type, a.PreferredUsername, host)
	}
	golden(t, "site-actor", &a)
}

func TestSiteActorRefuses(t *testing.T) {
	for _, c := range []struct {
		name         string
		a            federation.Addresses
		host, keyPEM string
		want         error
	}{
		{"no host", addresses(t), "", testKey, apdoc.ErrInput},
		{"no key", addresses(t), host, "", apdoc.ErrInput},
		{"no addresses", federation.Addresses{}, host, testKey, apdoc.ErrAddress},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := apdoc.SiteActor(c.a, c.host, c.keyPEM); !errors.Is(err, c.want) {
				t.Errorf("SiteActor: %v, want %v", err, c.want)
			}
		})
	}
}
