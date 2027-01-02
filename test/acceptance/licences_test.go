// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/pisati-platform/ci/harness"
)

// licences is where the image holds the text of each licence, and
// repoLicences the folder of those texts in this repository, from this
// module's directory.
const (
	licences     = "/usr/share/doc/pisati/LICENSES"
	repoLicences = "../../LICENSES"
)

// TestLicenceTextsInImage checks the image holds the text of every licence
// of what is in it: most of them ask that their text goes where the
// program goes.
func TestLicenceTextsInImage(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()
	checks := harness.NewChecks(t)

	texts, err := os.ReadDir(repoLicences)
	if err != nil || len(texts) == 0 {
		t.Fatalf("%d licence texts in %s: %v", len(texts), repoLicences, err)
	}
	c, err := e.Start(ctx, t, &harness.RunSpec{
		Image:      image,
		Network:    "none",
		Confine:    harness.Contract(tmpfsSize),
		Entrypoint: []string{binary, "version"},
	})
	if err != nil {
		checks.True("a container of the image starts", false, err.Error())
		return
	}
	if _, err = c.WaitExit(ctx, harness.ServeWithin); err != nil {
		checks.True("pisati version exits", false, err.Error())
		return
	}
	files, err := copyOut(ctx, e, c, licences)
	if err != nil {
		checks.True("the image holds "+licences, false, err.Error())
		return
	}
	for _, text := range texts {
		want, err := os.ReadFile(filepath.Join(repoLicences, text.Name()))
		if err != nil {
			t.Fatal(err)
		}
		f, ok := files[text.Name()]
		checks.True("the image holds "+licences+"/"+text.Name()+" as it is here",
			ok && f.mode.IsRegular() && bytes.Equal(f.data, want), listed(files))
	}
}
