// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package auth_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/auth"
)

func TestReadAgent(t *testing.T) {
	for _, c := range []struct {
		name, ua string
		want     auth.Agent
	}{
		{
			"Firefox on Windows",
			"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:133.0) Gecko/20100101 Firefox/133.0",
			auth.Agent{Browser: auth.BrowserFirefox, System: auth.SystemWindows},
		},
		{
			"Chrome on macOS",
			"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
			auth.Agent{Browser: auth.BrowserChrome, System: auth.SystemMacOS},
		},
		{
			"Safari on iPhone",
			"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 " +
				"Mobile/15E148 Safari/604.1",
			auth.Agent{Browser: auth.BrowserSafari, System: auth.SystemIOS},
		},
		{
			"Edge on Windows",
			"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 " +
				"Edg/131.0.0.0",
			auth.Agent{Browser: auth.BrowserEdge, System: auth.SystemWindows},
		},
		{
			"Samsung Internet on Android",
			"Mozilla/5.0 (Linux; Android 14; SAMSUNG SM-S921B) AppleWebKit/537.36 (KHTML, like Gecko) SamsungBrowser/27.0 " +
				"Chrome/125.0.0.0 Mobile Safari/537.36",
			auth.Agent{Browser: auth.BrowserSamsung, System: auth.SystemAndroid},
		},
		{
			"Chrome on Android",
			"Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36",
			auth.Agent{Browser: auth.BrowserChrome, System: auth.SystemAndroid},
		},
		{
			"Firefox on Linux",
			"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0",
			auth.Agent{Browser: auth.BrowserFirefox, System: auth.SystemLinux},
		},
		{
			"Firefox on Ubuntu",
			"Mozilla/5.0 (X11; Ubuntu; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0",
			auth.Agent{Browser: auth.BrowserFirefox, System: auth.SystemLinux},
		},
		{
			"Chrome on ChromeOS",
			"Mozilla/5.0 (X11; CrOS x86_64 14541.0.0) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
			auth.Agent{Browser: auth.BrowserChrome, System: auth.SystemChromeOS},
		},
		{
			"Opera on Windows",
			"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 " +
				"OPR/116.0.0.0",
			auth.Agent{Browser: auth.BrowserOpera, System: auth.SystemWindows},
		},
		{
			"Opera on Android",
			"Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Mobile Safari/537.36 " +
				"OPR/86.0.0.0",
			auth.Agent{Browser: auth.BrowserOpera, System: auth.SystemAndroid},
		},
		{
			"Safari on macOS",
			"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15",
			auth.Agent{Browser: auth.BrowserSafari, System: auth.SystemMacOS},
		},
		{
			"Safari on iPad",
			"Mozilla/5.0 (iPad; CPU OS 17_7 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.4 Mobile/15E148 " +
				"Safari/604.1",
			auth.Agent{Browser: auth.BrowserSafari, System: auth.SystemIOS},
		},
		// On iOS, every browser is Safari's engine, and names itself by
		// its own marker.
		{
			"Chrome on iPhone",
			"Mozilla/5.0 (iPhone; CPU iPhone OS 17_7 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/131.0.6778.73 " +
				"Mobile/15E148 Safari/604.1",
			auth.Agent{Browser: auth.BrowserChrome, System: auth.SystemIOS},
		},
		{
			"Firefox on iPhone",
			"Mozilla/5.0 (iPhone; CPU iPhone OS 17_7 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) FxiOS/133.0 " +
				"Mobile/15E148 Safari/605.1.15",
			auth.Agent{Browser: auth.BrowserFirefox, System: auth.SystemIOS},
		},
		{
			"Edge on iPhone",
			"Mozilla/5.0 (iPhone; CPU iPhone OS 17_7 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 " +
				"EdgiOS/131.0.2903.68 Mobile/15E148 Safari/605.1.15",
			auth.Agent{Browser: auth.BrowserEdge, System: auth.SystemIOS},
		},
		{
			"Edge on Android",
			"Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36 " +
				"EdgA/131.0.0.0",
			auth.Agent{Browser: auth.BrowserEdge, System: auth.SystemAndroid},
		},
		{"curl", "curl/8.7.1", auth.Agent{}},
		{"empty", "", auth.Agent{}},
	} {
		if got := auth.ReadAgent(c.ua); got != c.want {
			t.Errorf("%s: ReadAgent = %s on %s, want %s on %s", c.name, got.Browser, got.System, c.want.Browser, c.want.System)
		}
	}

	// Only the first 512 bytes are read: a marker that ends at byte 512
	// is seen, and one that ends at byte 513 is not.
	if auth.MaxAgentBytes != 512 {
		t.Errorf("MaxAgentBytes = %d, want 512", auth.MaxAgentBytes)
	}
	for _, c := range []struct {
		marker string
		want   auth.Agent
	}{
		{"Firefox/", auth.Agent{Browser: auth.BrowserFirefox}},
		{"Windows", auth.Agent{System: auth.SystemWindows}},
	} {
		within := strings.Repeat("x", 512-len(c.marker)) + c.marker
		if got := auth.ReadAgent(within); got != c.want {
			t.Errorf("ReadAgent(%q ending at byte 512) = %s on %s, want %s on %s", c.marker, got.Browser, got.System,
				c.want.Browser, c.want.System)
		}
		if got := auth.ReadAgent("x" + within); got != (auth.Agent{}) {
			t.Errorf("ReadAgent(%q ending at byte 513) = %s on %s, want other on other", c.marker, got.Browser, got.System)
		}
	}
}

// The database spellings are written out, so that a change to one fails
// the tests: a stored row holds them.
func TestAgentNamesRoundTrip(t *testing.T) {
	for _, c := range []struct {
		b auth.Browser
		s string
	}{
		{auth.BrowserOther, "other"},
		{auth.BrowserFirefox, "firefox"},
		{auth.BrowserChrome, "chrome"},
		{auth.BrowserSafari, "safari"},
		{auth.BrowserEdge, "edge"},
		{auth.BrowserOpera, "opera"},
		{auth.BrowserSamsung, "samsung"},
	} {
		if got := c.b.String(); got != c.s {
			t.Errorf("Browser %d String() = %q, want %q", c.b, got, c.s)
		}
		if got, err := auth.ParseBrowser(c.s); err != nil || got != c.b {
			t.Errorf("ParseBrowser(%q) = %s, %v; want %s", c.s, got, err, c.b)
		}
	}
	for _, c := range []struct {
		sys auth.System
		s   string
	}{
		{auth.SystemOther, "other"},
		{auth.SystemWindows, "windows"},
		{auth.SystemMacOS, "macos"},
		{auth.SystemIOS, "ios"},
		{auth.SystemAndroid, "android"},
		{auth.SystemLinux, "linux"},
		{auth.SystemChromeOS, "chromeos"},
	} {
		if got := c.sys.String(); got != c.s {
			t.Errorf("System %d String() = %q, want %q", c.sys, got, c.s)
		}
		if got, err := auth.ParseSystem(c.s); err != nil || got != c.sys {
			t.Errorf("ParseSystem(%q) = %s, %v; want %s", c.s, got, err, c.sys)
		}
	}
	if (auth.Agent{}) != (auth.Agent{Browser: auth.BrowserOther, System: auth.SystemOther}) {
		t.Error("the zero Agent is not other on other")
	}
	for _, s := range []string{"", "Firefox", "msie", "other "} {
		if got, err := auth.ParseBrowser(s); !errors.Is(err, auth.ErrInvalid) || got != auth.BrowserOther {
			t.Errorf("ParseBrowser(%q) = %s, %v; want ErrInvalid", s, got, err)
		}
		if got, err := auth.ParseSystem(s); !errors.Is(err, auth.ErrInvalid) || got != auth.SystemOther {
			t.Errorf("ParseSystem(%q) = %s, %v; want ErrInvalid", s, got, err)
		}
	}
	if got := auth.Browser(200).String(); got != "" {
		t.Errorf("Browser(200).String() = %q, want \"\"", got)
	}
	if got := auth.System(200).String(); got != "" {
		t.Errorf("System(200).String() = %q, want \"\"", got)
	}
}

// FuzzReadAgent checks that ReadAgent never panics, reads only the first
// MaxAgentBytes bytes, and gives a browser and a system that each have a
// spelling the database can hold.
func FuzzReadAgent(f *testing.F) {
	for _, s := range []string{
		"", "curl/8.7.1", "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:133.0) Gecko/20100101 Firefox/133.0",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 17_7 like Mac OS X) CriOS/131.0 Mobile/15E148 Safari/604.1",
		strings.Repeat("x", 505) + "Firefox/", "\xff\xfeEdg/",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, ua string) {
		a := auth.ReadAgent(ua)
		if b := auth.ReadAgent(ua[:min(len(ua), auth.MaxAgentBytes)]); b != a {
			t.Fatalf("ReadAgent(%q) = %v, but %v from its first %d bytes", ua, a, b, auth.MaxAgentBytes)
		}
		if b, err := auth.ParseBrowser(a.Browser.String()); err != nil || b != a.Browser {
			t.Fatalf("ReadAgent(%q) gave the browser %d, which does not round-trip: %v", ua, a.Browser, err)
		}
		if s, err := auth.ParseSystem(a.System.String()); err != nil || s != a.System {
			t.Fatalf("ReadAgent(%q) gave the system %d, which does not round-trip: %v", ua, a.System, err)
		}
	})
}

// FuzzParseBrowser checks that ParseBrowser never panics, that a spelling
// it accepts is a browser's String, and that what it refuses is
// ErrInvalid with BrowserOther.
func FuzzParseBrowser(f *testing.F) {
	for _, s := range []string{"other", "firefox", "samsung", "", "Firefox", "msie", "\xff"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		b, err := auth.ParseBrowser(s)
		if err != nil {
			if !errors.Is(err, auth.ErrInvalid) || b != auth.BrowserOther {
				t.Fatalf("ParseBrowser(%q) = %d, %v; want BrowserOther and ErrInvalid", s, b, err)
			}
			return
		}
		if b.String() != s {
			t.Fatalf("ParseBrowser(%q) = %d, whose String is %q", s, b, b.String())
		}
	})
}

// FuzzParseSystem checks ParseSystem as FuzzParseBrowser checks
// ParseBrowser.
func FuzzParseSystem(f *testing.F) {
	for _, s := range []string{"other", "windows", "chromeos", "", "Windows", "macOS", "\xff"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		sys, err := auth.ParseSystem(s)
		if err != nil {
			if !errors.Is(err, auth.ErrInvalid) || sys != auth.SystemOther {
				t.Fatalf("ParseSystem(%q) = %d, %v; want SystemOther and ErrInvalid", s, sys, err)
			}
			return
		}
		if sys.String() != s {
			t.Fatalf("ParseSystem(%q) = %d, whose String is %q", s, sys, sys.String())
		}
	})
}
