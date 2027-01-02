// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"slices"
	"testing"
	"time"

	"github.com/pisati-platform/ci/contract"
	"github.com/pisati-platform/ci/harness"
)

// What the image's contract says of every container here.
const (
	// tmpfsSize is the size of /tmp the README states. Every container
	// gets exactly this, so no check passes on more room than the
	// contract grants.
	tmpfsSize = "16m"
	// appPort serves the site, and healthPort /healthz and /metrics.
	appPort    = 8080
	healthPort = 8081
)

// binary is the app, which the image's ENTRYPOINT, HEALTHCHECK and the
// contract's Exec all run.
const binary = "/usr/local/bin/pisati"

// serverArgv is PID 1's argv: the image's ENTRYPOINT, since nothing runs
// before the server.
var serverArgv = []string{binary, "serve"}

// healthCmd is the shipped health probe, as the image's HEALTHCHECK runs
// it and a Podman user passes it with --health-cmd.
var healthCmd = []string{binary, "health"}

// TestContract runs pisati-platform/ci's confinement contract against the
// image, on a network with no route out: no capability, no new privileges,
// a seccomp filter, a read-only root and no writable mount that can
// execute, but on Docker the state volume, uid 65532, the server as PID 1,
// no shell and no package manager, two listeners, no egress, the
// HEALTHCHECK and the health port.
func TestContract(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	mounts := func(tb testing.TB) []harness.Mount {
		return []harness.Mount{stateMount(tb, e)}
	}
	contract.Run(t, contractOf(image, mounts, pisatiEnv(), nil, ""))
	// With the gopher section set, which is the one setting that adds a
	// listener: exactly one more TCP port, and everything else as above.
	contract.Run(t, contractOf(image, mounts, gopherEnv(gopherHost), []int{gopherPort}, "gopher on"))
}

// contractOf returns the contract of image in the configuration scenario
// names, whose container under it runs with env and listens on the extra
// TCP ports besides the two, and is given the mounts mounts returns: the
// state volume, which every serve needs.
func contractOf(image string, mounts func(testing.TB) []harness.Mount, env map[string]string, extraPorts []int, scenario string,
) *contract.Config {
	return &contract.Config{
		Image:      image,
		AppPort:    appPort,
		HealthPort: healthPort,
		TmpfsSize:  tmpfsSize,
		PID1:       serverArgv,
		Exec:       []string{binary, "version"},
		HealthCmd:  healthCmd,
		Healthcheck: contract.Healthcheck{
			Test:        slices.Concat([]string{"CMD"}, healthCmd),
			Interval:    30 * time.Second,
			Timeout:     10 * time.Second,
			StartPeriod: 60 * time.Second,
			Retries:     3,
		},
		Env:           env,
		ExtraTCPPorts: extraPorts,
		Scenario:      scenario,
		Mounts:        mounts,
		// The health port's root, and the site's sign-in page: neither may
		// answer there
		HealthOnly404: []string{"/", "/login"},
	}
}
