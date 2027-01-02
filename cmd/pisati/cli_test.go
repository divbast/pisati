// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/testtier"
)

func TestVersion(t *testing.T) {
	r := newSite(t).run(t, "version")
	if r.code != 0 || r.stdout != "Pisati dev\n" || r.stderr != "" {
		t.Errorf("pisati version = %d, %q, %q; want 0, %q and nothing on stderr", r.code, r.stdout, r.stderr, "Pisati dev\n")
	}
}

func TestUnknownCommand(t *testing.T) {
	for _, tc := range []struct {
		args         []string
		error, usage string
	}{
		{[]string{"bogus"}, "pisati: unexpected argument bogus", "Usage: pisati <command>"},
		{nil, `pisati: expected one of "serve", "migrate"`, "Usage: pisati <command>"},
		{[]string{"backup"}, `pisati: expected "<dest>"`, "Usage: pisati backup <dest>"},
		{[]string{"keys", "rewrap"}, "pisati: missing flags: --new-main-key-file=PATH", "Usage: pisati keys rewrap --new-main-key-file=PATH"},
		{[]string{"version", "extra"}, "pisati: unexpected argument extra", "Usage: pisati version"},
	} {
		r := newSite(t).run(t, tc.args...)
		if r.code != 2 {
			t.Errorf("pisati %q exited %d, want 2", tc.args, r.code)
		}
		if r.stdout != "" {
			t.Errorf("pisati %q wrote to stdout: %q", tc.args, r.stdout)
		}
		first, rest, _ := strings.Cut(r.stderr, "\n")
		if !strings.HasPrefix(first, tc.error) || !strings.Contains(rest, tc.usage) {
			t.Errorf("pisati %q wrote %q to stderr, want %q and then the usage %q", tc.args, r.stderr, tc.error, tc.usage)
		}
	}
}

func TestHelp(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"-h"}} {
		r := newSite(t).run(t, args...)
		if r.code != 0 || r.stderr != "" {
			t.Errorf("pisati %q = %d, stderr %q; want 0 and nothing on stderr", args, r.code, r.stderr)
		}
		for _, want := range []string{
			"Usage: pisati <command>", "serve", "migrate", "backup <dest>", "restore <src>",
			"keys rewrap --new-main-key-file=PATH", "keys rotate", "user create <username>", "user reset <username>",
			"--methods", "user list", "user show <username>",
			"user role <username> <role>", "user disable <username>", "user enable <username>",
			"user transfer-owner <username>", "user sign-out [<username>]", "--all", "user acknowledge-log [<username>]", "user delete <username>", "invite create", "invite list",
			"invite revoke <id>", "signup list", "signup approve <username>", "signup decline <username>", "settings show",
			"settings set <name> <value>", "mail test <address>", "health", "version",
		} {
			if !strings.Contains(r.stdout, want) {
				t.Errorf("pisati %q: the help does not name %q:\n%s", args, want, r.stdout)
			}
		}
	}
}

// TestLinkCommandsHelp: each link command's help names its flags, and
// what it does, and the reset's says when it takes effect without --now,
// and what --now is for.
func TestLinkCommandsHelp(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"user", "create", "--help"}, []string{
			"--role=\"user\"", "The link works once, for 24 hours.", "user, trusted, admin or owner",
			"The role owner is given only while the site has no owner.",
		}},
		{[]string{"user", "reset", "--help"}, []string{
			"--methods", "--now", "Without --now, nothing changes until the link is used: until then, every way the " +
				"account signs in now keeps working.",
			"With --now, the reset happens at once: every session of the account ends, and what was reset stops working.",
			"Use --now when you think someone else can sign in to the account.",
		}},
	} {
		r := newSite(t).run(t, tc.args...)
		if r.code != 0 {
			t.Errorf("pisati %q = %d, want 0", tc.args, r.code)
		}
		// kong wraps the help to the terminal's width: the words are
		// judged with every run of space made one.
		said := strings.Join(strings.Fields(r.stdout), " ")
		for _, want := range tc.want {
			if !strings.Contains(said, want) {
				t.Errorf("pisati %q does not say %q:\n%s", tc.args, want, r.stdout)
			}
		}
	}
}

func TestUnknownEnvRefused(t *testing.T) {
	for _, tc := range []struct {
		command []string
		line    string
	}{
		{[]string{"serve"}, `pisati: the environment variable "PISATI_BOGUS" is set, but`},
		{[]string{"migrate"}, `pisati: the environment variable "PISATI_BOGUS" is set, but`},
		{[]string{"backup", "/nowhere/copy.db"}, `pisati: the environment variable "PISATI_BOGUS" is set, but`},
		{[]string{"health"}, `config: the environment variable "PISATI_BOGUS" is set, but`},
	} {
		s := newSite(t)
		s.env["PISATI_BOGUS"] = "1"
		r := s.run(t, tc.command...)
		if line := r.line(t); r.code != 1 || !strings.HasPrefix(line, tc.line) || !holdsAll(line, nil) || r.stdout != "" {
			t.Errorf("pisati %q with PISATI_BOGUS set = %d, %q, %q; want 1 and one line starting %q", tc.command, r.code,
				r.stdout, r.stderr, tc.line)
		}
	}
}

func TestConfigProblemsOneLineEach(t *testing.T) {
	for _, tc := range []struct {
		command []string
		prefix  string
	}{
		{[]string{"migrate"}, "pisati: "},
		{[]string{"health"}, "config: "},
	} {
		s := newSite(t)
		s.env["PISATI_BOGUS"] = "1"
		delete(s.env, "PISATI_SERVER_BASE_URL")
		r := s.run(t, tc.command...)
		lines := r.lines(t)
		if r.code != 1 || len(lines) != 2 {
			t.Fatalf("pisati %q with two problems = %d, %q; want 1 and two lines", tc.command, r.code, r.stderr)
		}
		for i, want := range []string{`the environment variable "PISATI_BOGUS" is set`, "server.base_url"} {
			if !strings.HasPrefix(lines[i], tc.prefix) || !strings.Contains(lines[i], want) || !strings.HasSuffix(lines[i], ".") {
				t.Errorf("pisati %q: line %d is %q, want it to start %q, name %q and end with a full stop",
					tc.command, i+1, lines[i], tc.prefix, want)
			}
		}
	}
}

func TestConfigValueOneLine(t *testing.T) {
	// A value config refuses is one problem, however many errors its
	// message wraps: one line, with the value and what config wants.
	for _, tc := range []struct {
		command []string
		prefix  string
	}{
		{[]string{"migrate"}, "pisati: "},
		{[]string{"health"}, "config: "},
	} {
		s := newSite(t)
		s.env["PISATI_SERVER_LISTEN"] = "bogus"
		r := s.run(t, tc.command...)
		want := []string{
			tc.prefix + `server.listen (PISATI_SERVER_LISTEN) is set to "bogus", which is not written as host:port.`,
			"Set it to host:port, with a port from 1 to 65535",
		}
		if r.code != 1 || strings.Count(r.stderr, "\n") != 1 || !holdsAll(strings.TrimSuffix(r.stderr, "\n"), want) {
			t.Errorf("pisati %q with a bad listen address = %d, %q; want 1, and one line holding each of %q", tc.command,
				r.code, r.stderr, want)
		}
	}
}

func TestDirectoryVariablesRefused(t *testing.T) {
	for _, name := range []string{"CONFIGURATION_DIRECTORY", "CREDENTIALS_DIRECTORY"} {
		for _, tc := range []struct{ value, rule string }{
			{"/a:/b", `which has ":" in it. In this variable, ":" separates two directories, but Pisati takes only one ` +
				`directory from it. Set it to one directory, whose full path has no ":" in it.`},
			{"etc/pisati", `which is not a full path. Set it to a full path that starts with "/".`},
			{"/etc//pisati", `which has "//" in it. Write one "/" there instead.`},
			{"/etc/pisati/", `which ends with "/". Remove the "/" at the end.`},
			{"/etc/./pisati", `which has "." or ".." as one of its directory names. Set it to the full path of the ` +
				`directory it names, written with no "." or ".." in it.`},
			{"/etc/pisati/..", `which has "." or ".." as one of its directory names. Set it to the full path of the ` +
				`directory it names, written with no "." or ".." in it.`},
		} {
			s := newSite(t)
			s.env[name] = tc.value
			r := s.run(t, "migrate")
			want := "pisati: " + name + ` is set to "` + tc.value + `", ` + tc.rule
			if r.code != 1 || r.line(t) != want {
				t.Errorf("%s=%q: pisati migrate = %d, %q; want 1, %q", name, tc.value, r.code, r.stderr, want)
			}
		}
	}
	s := newSite(t)
	s.env["CREDENTIALS_DIRECTORY"] = ""
	s.mustRun(t, "migrate")
}

func TestSecondSignalStopsOtherCommands(t *testing.T) {
	testtier.Slow(t)
	const line = "pisati: the command stopped at once, before it finished, because a second SIGTERM or SIGINT signal arrived."
	for _, tc := range []struct {
		name    string
		args    []string
		migrate bool
	}{
		{"migrate, waiting for the write lock", []string{"migrate"}, false},
		{"keys rotate, waiting for the write lock", []string{"keys", "rotate"}, true},
		{"keys rewrap, waiting for the write lock", []string{"keys", "rewrap", "--new-main-key-file", "new.key"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Empty, so that pisati migrate has migrations to run, and
			// waits for the write lock to run them.
			s := newEmptySite(t)
			if tc.migrate {
				s.mustRun(t, "migrate")
			}
			dir := t.TempDir()
			t.Chdir(dir)
			writeKeyFile(t, dir, "new.key")
			release := holdWriteLock(t, s.state)
			halt, wait := s.halting(t, tc.args...)
			time.Sleep(500 * time.Millisecond)
			halting := time.Now()
			halt()
			r := wait()
			// The keys commands log to stderr too, a generated key's
			// warning among them: the halt's line comes last.
			lines := r.lines(t)
			if took := time.Since(halting); r.code != 1 || lines[len(lines)-1] != line || took >= time.Second {
				t.Errorf("pisati %q halted = %d, %q after %v; want 1, %q last, at once", tc.args, r.code, r.stderr, took, line)
			}
			release()
			settle(t)
		})
	}
	t.Run("health, waiting for an answer", func(t *testing.T) {
		var lc net.ListenConfig
		ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		accepted := make(chan net.Conn, 1)
		go func() {
			conn, err := ln.Accept()
			if err == nil {
				accepted <- conn
			}
			close(accepted)
		}()
		s := newEmptySite(t)
		s.env["PISATI_SERVER_INTERNAL_LISTEN"] = fmt.Sprintf("127.0.0.1:%d", portOf(t, ln))
		halt, wait := s.halting(t, "health")
		time.Sleep(500 * time.Millisecond)
		halting := time.Now()
		halt()
		r := wait()
		// health's lines are all "<check>: <reason>".
		const healthLine = "healthz: pisati health stopped at once, before it finished, because a second SIGTERM or " +
			"SIGINT signal arrived."
		if took := time.Since(halting); r.code != 1 || r.line(t) != healthLine || took >= time.Second {
			t.Errorf("pisati health halted = %d, %q after %v; want 1, %q at once", r.code, r.stderr, took, healthLine)
		}
		if err := ln.Close(); err != nil {
			t.Error(err)
		}
		for conn := range accepted {
			if err := conn.Close(); err != nil {
				t.Error(err)
			}
		}
		settle(t)
	})
}

func TestDirectoryVariablesAmongOtherProblems(t *testing.T) {
	// A bad directory variable is reported with every other problem. With
	// no configuration directory read, no setting is reported missing, as
	// its files may hold it; with the credentials alone unreadable, the
	// configuration's own problems are all there.
	for _, tc := range []struct {
		name    string
		missing bool
	}{
		{"CONFIGURATION_DIRECTORY", false},
		{"CREDENTIALS_DIRECTORY", true},
	} {
		s := newSite(t)
		s.env[tc.name] = "relative"
		s.env["PISATI_BOGUS"] = "1"
		delete(s.env, "PISATI_SERVER_BASE_URL")
		r := s.run(t, "migrate")
		lines := r.lines(t)
		want := 2
		if tc.missing {
			want = 3
		}
		if r.code != 1 || len(lines) != want {
			t.Fatalf("%s bad, PISATI_BOGUS set, no base URL: pisati migrate = %d, %q; want 1 and %d lines", tc.name, r.code, r.stderr, want)
		}
		text := r.stderr
		if !strings.Contains(text, "pisati: "+tc.name+` is set to "relative"`) ||
			!strings.Contains(text, `pisati: the environment variable "PISATI_BOGUS" is set`) {
			t.Errorf("%s bad: the lines are %q, want the variable and PISATI_BOGUS each named", tc.name, lines)
		}
		if named := strings.Contains(text, "server.base_url"); named != tc.missing {
			t.Errorf("%s bad: server.base_url reported missing: %t, want %t:\n%s", tc.name, named, tc.missing, text)
		}
	}
}

func TestHealthStoppedBySignal(t *testing.T) {
	// A listener that accepts, and never answers.
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := ln.Accept()
		if err == nil {
			accepted <- conn
		}
		close(accepted)
	}()
	s := newSite(t)
	s.env["PISATI_SERVER_INTERNAL_LISTEN"] = fmt.Sprintf("127.0.0.1:%d", portOf(t, ln))
	h, stdout, stderr := s.host("health")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan int, 1)
	go func() { done <- run(ctx, h) }()
	time.Sleep(500 * time.Millisecond)
	cancel()
	code := <-done
	r := result{code: code, stdout: stdout.String(), stderr: stderr.String()}
	want := "healthz: pisati health stopped before it finished, because a SIGTERM or SIGINT signal arrived."
	if r.code != 1 || r.line(t) != want || r.stdout != "" {
		t.Errorf("pisati health stopped by its context = %d, %q, %q; want 1, %q", r.code, r.stdout, r.stderr, want)
	}
	if err := ln.Close(); err != nil {
		t.Error(err)
	}
	for conn := range accepted {
		if err := conn.Close(); err != nil {
			t.Error(err)
		}
	}
	settle(t)
}

func TestCommandStoppedWhileWaiting(t *testing.T) {
	testtier.Slow(t)
	// A first signal while a command waits for a lock another connection
	// holds: SQLite's wait then ends with "database is locked", which the
	// store reports as the stop it is, and no failure.
	const line = "pisati: the command stopped before it finished, because a SIGTERM or SIGINT signal arrived."
	for _, tc := range []struct {
		name string
		args []string
		// read holds the lock that keeps the database from being opened,
		// rather than the write lock.
		read bool
		// code and want are the exit code and the last line on stderr.
		code int
		want string
	}{
		{"keys rotate, for the write lock", []string{"keys", "rotate"}, false, 1, line},
		{"migrate, to open the database", []string{"migrate"}, true, 1, line},
		// serve stopped in its start exits 0, with nothing on stderr.
		{"serve, for the write lock", []string{"serve"}, false, 0, ""},
		{"serve, to open the database", []string{"serve"}, true, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSite(t)
			s.mustRun(t, "migrate")
			release := holdWriteLock
			if tc.read {
				release = holdReadLock
			}
			defer release(t, s.state)()
			h, _, stderr := s.host(tc.args...)
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan int, 1)
			go func() { done <- run(ctx, h) }()
			time.Sleep(500 * time.Millisecond)
			cancel()
			code := <-done
			last := ""
			if lines := strings.Split(strings.TrimSuffix(stderr.String(), "\n"), "\n"); stderr.String() != "" {
				last = lines[len(lines)-1]
			}
			if code != tc.code || last != tc.want {
				t.Errorf("pisati %q stopped while waiting = %d, %q; want %d, and %q last", tc.args, code, stderr.String(), tc.code, tc.want)
			}
		})
	}
}

func TestCommandStoppedBySignal(t *testing.T) {
	s := newSite(t)
	h, stdout, stderr := s.host("migrate")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	code := run(ctx, h)
	r := result{code: code, stdout: stdout.String(), stderr: stderr.String()}
	want := "pisati: the command stopped before it finished, because a SIGTERM or SIGINT signal arrived."
	if r.code != 1 || r.line(t) != want || r.stdout != "" {
		t.Errorf("pisati migrate stopped by its context = %d, %q, %q; want 1, %q", r.code, r.stdout, r.stderr, want)
	}
}
