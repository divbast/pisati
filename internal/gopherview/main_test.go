// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gopherview_test

import (
	"testing"

	"go.uber.org/goleak"

	"github.com/pisati-platform/pisati/internal/storetest"
)

// templateDB is the database at Pisati's schema that the package's tests
// copy, so that each test does not migrate one of its own.
var templateDB storetest.Template

// TestMain fails the package when its tests leave a goroutine running.
func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}
