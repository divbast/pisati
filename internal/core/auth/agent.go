// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package auth

import "strings"

// MaxAgentBytes is how much of a User-Agent ReadAgent reads: its first
// 512 bytes.
const MaxAgentBytes = 512

// Agent is the browser and the operating system a session was signed in
// from, as a coarse reading of its User-Agent gives them. Only these two
// families are kept, never the string. The zero Agent is an unknown
// browser on an unknown system.
type Agent struct {
	Browser Browser
	System  System
}

// Browser is a family of browsers. The zero Browser is BrowserOther: one
// that ReadAgent does not tell apart. String spells each as the database
// holds it, and ParseBrowser reads that spelling back.
type Browser uint8

// The browsers ReadAgent tells apart.
const (
	BrowserOther Browser = iota
	BrowserFirefox
	BrowserChrome
	BrowserSafari
	BrowserEdge
	BrowserOpera
	BrowserSamsung
)

// String returns b as the database spells it, as in firefox; "" for any
// value that is not one of the constants.
func (b Browser) String() string {
	switch b {
	case BrowserOther:
		return "other"
	case BrowserFirefox:
		return "firefox"
	case BrowserChrome:
		return "chrome"
	case BrowserSafari:
		return "safari"
	case BrowserEdge:
		return "edge"
	case BrowserOpera:
		return "opera"
	case BrowserSamsung:
		return "samsung"
	}
	return ""
}

// ParseBrowser returns the Browser that String spells as s, or an error
// wrapping ErrInvalid for any other s. Its errors never repeat s.
func ParseBrowser(s string) (Browser, error) {
	// The constants are consecutive and String spells each, so the first
	// value it does not spell is past the last, however many are added.
	for b := BrowserOther; b.String() != ""; b++ {
		if b.String() == s {
			return b, nil
		}
	}
	return BrowserOther, refuse("a stored browser is not one that Pisati records")
}

// System is a family of operating systems. The zero System is
// SystemOther: one that ReadAgent does not tell apart. String spells each
// as the database holds it, and ParseSystem reads that spelling back.
type System uint8

// The operating systems ReadAgent tells apart. SystemIOS includes iPadOS,
// when the iPad says it is one.
const (
	SystemOther System = iota
	SystemWindows
	SystemMacOS
	SystemIOS
	SystemAndroid
	SystemLinux
	SystemChromeOS
)

// String returns s as the database spells it, as in macos; "" for any
// value that is not one of the constants.
func (s System) String() string {
	switch s {
	case SystemOther:
		return "other"
	case SystemWindows:
		return "windows"
	case SystemMacOS:
		return "macos"
	case SystemIOS:
		return "ios"
	case SystemAndroid:
		return "android"
	case SystemLinux:
		return "linux"
	case SystemChromeOS:
		return "chromeos"
	}
	return ""
}

// ParseSystem returns the System that String spells as s, or an error
// wrapping ErrInvalid for any other s. Its errors never repeat s.
func ParseSystem(s string) (System, error) {
	// The constants are consecutive and String spells each, so the first
	// value it does not spell is past the last, however many are added.
	for sys := SystemOther; sys.String() != ""; sys++ {
		if sys.String() == s {
			return sys, nil
		}
	}
	return SystemOther, refuse("a stored operating system is not one that Pisati records")
}

// ReadAgent reads the browser and the operating system from the first
// MaxAgentBytes bytes of the User-Agent ua, by the markers each family's
// User-Agent holds. Anything it does not recognise, a command-line tool's
// or "" included, is BrowserOther and SystemOther.
func ReadAgent(ua string) Agent {
	if len(ua) > MaxAgentBytes {
		ua = ua[:MaxAgentBytes]
	}
	return Agent{Browser: readBrowser(ua), System: readSystem(ua)}
}

// readBrowser checks each browser's markers in an order where none comes
// after a browser whose User-Agent also holds it: Edge's, Opera's and
// Samsung Internet's hold Chrome's and Safari's, Chrome's holds Safari's,
// and so does Firefox's on iOS (FxiOS).
func readBrowser(ua string) Browser {
	switch {
	case containsAny(ua, "Edg/", "EdgA/", "EdgiOS/", "Edge/"):
		return BrowserEdge
	case strings.Contains(ua, "OPR/"):
		return BrowserOpera
	case strings.Contains(ua, "SamsungBrowser/"):
		return BrowserSamsung
	case containsAny(ua, "Chrome/", "CriOS/"):
		return BrowserChrome
	case containsAny(ua, "Firefox/", "FxiOS/"):
		return BrowserFirefox
	case strings.Contains(ua, "Safari/"):
		return BrowserSafari
	}
	return BrowserOther
}

// readSystem checks each system's markers in an order where none comes
// after a system whose User-Agent also holds it: Android's and ChromeOS's
// say Linux. macOS is read from Macintosh, not Mac OS X, which iOS's
// holds too, in "like Mac OS X"; iOS comes first all the same.
func readSystem(ua string) System {
	switch {
	case containsAny(ua, "iPhone", "iPad"):
		return SystemIOS
	case strings.Contains(ua, "Android"):
		return SystemAndroid
	case strings.Contains(ua, "CrOS"):
		return SystemChromeOS
	case strings.Contains(ua, "Windows"):
		return SystemWindows
	case strings.Contains(ua, "Macintosh"):
		return SystemMacOS
	case strings.Contains(ua, "Linux"):
		return SystemLinux
	}
	return SystemOther
}

// containsAny reports whether s holds any of markers.
func containsAny(s string, markers ...string) bool {
	for _, m := range markers {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}
