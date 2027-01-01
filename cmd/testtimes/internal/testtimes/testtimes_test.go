// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package testtimes_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/cmd/testtimes/internal/testtimes"
)

// header is the line that opens the list of slow tests.
const header = "These tests took 1s or more. Mark each with testtier.Slow, or make it faster:\n"

// run runs testtimes with args over the recorded stream testdata/name, and
// returns its exit code and what it wrote to stdout and stderr.
func run(t *testing.T, name string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	dir, err := os.OpenRoot("testdata")
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close() //nolint:errcheck // a read-only directory, which closing cannot lose anything from
	in, err := dir.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close() //nolint:errcheck // a read-only file, which closing cannot lose anything from
	var out, errs bytes.Buffer
	code = testtimes.Run(t.Context(), args, in, &out, &errs)
	return code, out.String(), errs.String()
}

// TestPrintsEachPackageLine checks that each package's result line is
// printed as go test prints it, and that a test that passed prints nothing.
func TestPrintsEachPackageLine(t *testing.T) {
	code, stdout, stderr := run(t, "pass.txt")
	want := "ok  \tp/a\t0.012s\n?   \tp/b\t[no test files]\n"
	if code != 0 || stdout != want || stderr != "" {
		t.Errorf("exit %d, stdout %q, stderr %q; want exit 0, stdout %q and no stderr", code, stdout, stderr, want)
	}
}

// TestPrintsAFailedTestsOutput checks that the output of the test that
// failed is printed, and the output of the test that passed is not.
func TestPrintsAFailedTestsOutput(t *testing.T) {
	_, stdout, _ := run(t, "failed-test.txt")
	for _, want := range []string{"    bad_test.go:7: got 1, want 2\n", "--- FAIL: TestBad (0.00s)\n", "FAIL\tp/a\t0.010s\n"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "noise of a test that passed") {
		t.Errorf("stdout holds the output of a test that passed:\n%s", stdout)
	}
}

// TestExitsOneOnAFailedTest checks the exit code of a failed test, and of one
// whose package never reported, as when go test is killed.
func TestExitsOneOnAFailedTest(t *testing.T) {
	for _, name := range []string{"failed-test.txt", "cut-off.txt"} {
		if code, _, _ := run(t, name); code != 1 {
			t.Errorf("%s: exit %d, want 1", name, code)
		}
	}
}

// TestPrintsTheOutputOfACutOffRun checks that the output of a failed
// test is printed even when its package never reported.
func TestPrintsTheOutputOfACutOffRun(t *testing.T) {
	_, stdout, _ := run(t, "cut-off.txt")
	if want := "    bad_test.go:7: got 1, want 2\n"; !strings.Contains(stdout, want) {
		t.Errorf("stdout lacks %q:\n%s", want, stdout)
	}
}

// TestExitsOneOnABuildFailure checks that a package that fails to build,
// with no test event, fails the run and shows why.
func TestExitsOneOnABuildFailure(t *testing.T) {
	code, stdout, _ := run(t, "build-failure.txt")
	if code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	for _, want := range []string{"a_test.go:5:2: undefined: Missing\n", "FAIL\tp/a [build failed]\n"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, stdout)
		}
	}
}

// TestListsTestsAtOrOverTheLimit checks that a test of exactly the limit is
// listed and one a hundredth short is not, slowest first.
func TestListsTestsAtOrOverTheLimit(t *testing.T) {
	_, stdout, _ := run(t, "slow.txt")
	want := "ok  \tp/a\t6.300s\nok  \tp/b\t2.600s\n" + header +
		"4.25s\tp/a\tTestSlowest\n2.50s\tp/b\tTestMiddle\n1.00s\tp/a\tTestEdge\n"
	if stdout != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", stdout, want)
	}
}

// TestLimitFlagMovesTheLimit checks -limit, and the line that names it.
func TestLimitFlagMovesTheLimit(t *testing.T) {
	_, stdout, _ := run(t, "slow.txt", "-limit", "2s")
	want := "ok  \tp/a\t6.300s\nok  \tp/b\t2.600s\n" +
		"These tests took 2s or more. Mark each with testtier.Slow, or make it faster:\n" +
		"4.25s\tp/a\tTestSlowest\n2.50s\tp/b\tTestMiddle\n"
	if stdout != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", stdout, want)
	}
}

// TestSkippedTestsAreNotListed checks that a skipped test is not listed,
// whatever time its event gives.
func TestSkippedTestsAreNotListed(t *testing.T) {
	_, stdout, _ := run(t, "skipped.txt")
	if want := "ok  \tp/a\t3.100s\n"; stdout != want {
		t.Errorf("stdout %q, want %q", stdout, want)
	}
}

// TestSubtestsAreNotListedApart checks that only top-level tests are
// listed: a slow subtest of a quick test is not, and the parent of two
// slow subtests is listed once.
func TestSubtestsAreNotListedApart(t *testing.T) {
	_, stdout, _ := run(t, "subtests.txt")
	want := "ok  \tp/a\t3.100s\n" + header + "3.00s\tp/a\tTestParent\n"
	if stdout != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", stdout, want)
	}
}

// TestASlowTestAloneExitsZero checks that a slow test does not fail the run.
func TestASlowTestAloneExitsZero(t *testing.T) {
	if code, _, _ := run(t, "slow.txt"); code != 0 {
		t.Errorf("exit %d, want 0", code)
	}
}

// TestInputThatIsNotJSONIsPrintedAsItIs checks that a line that is not an
// event is passed through, in its place, and does not stop the run.
func TestInputThatIsNotJSONIsPrintedAsItIs(t *testing.T) {
	code, stdout, _ := run(t, "not-json.txt")
	want := "go: downloading example.com/x v1.0.0\nok  \tp/a\t0.1s\nnot { json\n"
	if code != 0 || stdout != want {
		t.Errorf("exit %d, stdout %q; want exit 0, stdout %q", code, stdout, want)
	}
}

// TestCommandLine checks that a command line it does not take exits 2.
func TestCommandLine(t *testing.T) {
	for _, args := range [][]string{{"-limit", "soon"}, {"extra"}, {"-limit", "0s"}, {"-limit", "-1s"}} {
		code, stdout, stderr := run(t, "pass.txt", args...)
		if code != 2 || stdout != "" || stderr == "" {
			t.Errorf("%q: exit %d, stdout %q, stderr %q; want exit 2, no stdout and a reason", args, code, stdout, stderr)
		}
	}
}
