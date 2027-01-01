// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/alecthomas/kong"
	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/render"
	coresite "github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/explain"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/mailview"
	"github.com/pisati-platform/pisati/internal/maths"
	"github.com/pisati-platform/pisati/internal/outbound"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/throttle"
)

// Host is everything run takes from the process it runs in. main builds it
// once, from the process itself; a test builds one of its own.
type Host struct {
	appTransport func(*outbound.Options)
	// Args are the command line's arguments, after the program's name.
	Args []string
	// Lookup looks up one environment variable, as os.LookupEnv does.
	Lookup func(string) (string, bool)
	// EnvNames names every environment variable set.
	EnvNames []string
	// Clock reads the time, as time.Now does. It must be safe for
	// concurrent use.
	Clock func() time.Time
	// Rand is the random source, crypto/rand's Reader. It must be safe for
	// concurrent use.
	Rand io.Reader
	// Stdin gives a command the text it reads when it is given no file,
	// as pisati mail users does. Nil is an empty input.
	Stdin io.Reader
	// Stdout takes a command's result, and serve's log. Stderr takes the
	// other commands' logs, and the errors that end a command.
	Stdout, Stderr io.Writer
	// Halt is closed when a second SIGTERM or SIGINT arrives: run's ctx
	// ends at the first. serve then stops at once, without finishing its
	// drain. Nil means it never closes.
	Halt <-chan struct{}
}

// The codes run exits with.
const (
	exitOK     = 0
	exitFailed = 1
	exitUsage  = 2
)

// defaultConfigDir is the configuration directory when
// $CONFIGURATION_DIRECTORY is not set.
const defaultConfigDir = "/etc/pisati"

// description is the help's description of the program.
const description = "Pisati serves a blog. These commands run it, look after its database and its keys, and " +
	"manage its accounts and settings."

// cli is the command line: one field for each command, each with a Run
// method that kong calls with the context and the Host.
type cli struct {
	Serve      serveCmd      `cmd:"" help:"Serve the blog on server.listen, and /healthz and /metrics on server.internal_listen. Keep running until a SIGTERM or SIGINT signal arrives."`
	Migrate    migrateCmd    `cmd:"" help:"Update the database's schema to the one this Pisati uses. Print the schema's number before and after, as: schema <before> -> <after>."`
	Backup     backupCmd     `cmd:"" help:"Copy the database to a new file. pisati serve can keep running. The copy does not hold the main key, so keep a copy of the main key too: pisati serve refuses to start with a restored database whose main key it does not have."`
	Restore    restoreCmd    `cmd:"" help:"Replace the database with a copy that pisati backup made. Stop pisati serve first. Pisati then needs the main key that was in use when the copy was made."`
	Keys       keysCmd       `cmd:"" help:"Change the encryption keys: the main key, and the data keys that the main key encrypts."`
	User       userCmd       `cmd:"" help:"Look after the accounts: make one, reset how one signs in, list them, show one, change an account's role, turn an account off or on, move the site's ownership, sign accounts out, and delete one. pisati serve can keep running."`
	Invite     inviteCmd     `cmd:"" help:"Make invites, each a link that makes accounts whatever the sign-up mode is; list every invite, and withdraw any. pisati serve can keep running."`
	Signup     signupCmd     `cmd:"" help:"List the applications waiting for approval, and approve or decline them. pisati serve can keep running."`
	Settings   settingsCmd   `cmd:"" help:"Show or change the site's settings: who may sign up, and who may make invites. pisati serve can keep running."`
	Federation federationCmd `cmd:"" help:"Look after federation: block and allow servers, list them, show how federation stands, and give a blog or the site a new key. pisati serve can keep running."`
	Mail       mailCmd       `cmd:"" help:"Check that Pisati can send mail through the relay the smtp section names, and send service messages to the accounts."`
	Health     healthCmd     `cmd:"" help:"Send GET /healthz to the running pisati serve, on server.internal_listen. Print nothing and exit 0 when it answers 200, which means that it runs and its database answers. Otherwise print why, and exit 1."`
	Version    versionCmd    `cmd:"" help:"Print the version of Pisati."`
}

// errReported is the error of a command that has already reported why it
// ended, in its log or on stderr: run exits 1, and writes nothing more.
var errReported = errors.New("reported")

// run runs the command h.Args names, and returns the code to exit with:
// exitOK, exitFailed with the reasons on h.Stderr, or exitUsage when kong
// refuses the command line, with kong's error and usage on h.Stderr.
func run(ctx context.Context, h Host) int {
	// Every file Pisati creates, the database and its journals among them,
	// is its own user's alone, whatever umask it was started with.
	syscall.Umask(0o077)

	exited, code := false, exitOK
	var c cli
	parser, err := kong.New(&c,
		kong.Name("pisati"),
		kong.Description(description),
		kong.Writers(h.Stdout, h.Stderr),
		// Only --help calls it: run returns its code rather than exit.
		kong.Exit(func(n int) { exited, code = true, n }),
		kong.BindTo(ctx, (*context.Context)(nil)),
		kong.Bind(h),
	)
	if err != nil {
		// A bug in cli's tags, which every test would show.
		report(h.Stderr, fmt.Errorf("the list of commands built into Pisati is broken, which is a bug in Pisati: %w", err))
		return exitFailed
	}
	cmd, err := parser.Parse(h.Args)
	switch {
	case exited:
		return code
	case err != nil:
		usage(h.Stderr, parser, err, h.Args)
		return exitUsage
	}
	err = cmd.Run()
	if err == nil {
		return exitOK
	}
	if halted, ok := errors.AsType[*haltError](err); ok {
		if !halted.logged {
			say(h.Stderr, "pisati: Pisati stopped at once, because a second SIGTERM or SIGINT signal arrived.\n")
		}
		if halted.closing != nil {
			report(h.Stderr, halted.closing)
		}
		return exitFailed
	}
	switch {
	case errors.Is(err, errReported):
	case errors.Is(err, errHalted):
		report(h.Stderr, errors.New("the command stopped at once, before it finished, because a second SIGTERM or SIGINT "+
			"signal arrived"))
	case stopped(ctx, err):
		report(h.Stderr, errors.New(stopLine))
	default:
		report(h.Stderr, plainStop(ctx, err))
	}
	return exitFailed
}

// stopLine is the line of a command that a first SIGTERM or SIGINT
// stopped.
const stopLine = "the command stopped before it finished, because a SIGTERM or SIGINT signal arrived"

// plainStop returns err with the problems that are a stop, ctx's own
// error once ctx has ended, given as one stopLine before the others, which
// keep their words: a stop that came with another failure, such as a
// database that did not close, says that it was a stop as plainly as a
// stop alone does. With no stop among them, it returns err.
func plainStop(ctx context.Context, err error) error {
	if ctx.Err() == nil {
		return err
	}
	stop := false
	var others []error
	for _, p := range separate(err) {
		if errors.Is(p.err, ctx.Err()) {
			stop = true
			continue
		}
		others = append(others, explain.New(p.err, "%s", p.msg))
	}
	if !stop {
		return err
	}
	return errors.Join(append([]error{errors.New(stopLine)}, others...)...)
}

// errHalted is the error of a command that a second SIGTERM or SIGINT
// stopped at once: run exits 1, saying so.
var errHalted = errors.New("halted")

// haltError is serve stopped at once by a second SIGTERM or SIGINT, at any
// point of its life. logged says whether serve's log holds the halt's
// record already; closing holds every failure in closing what serve had
// opened, joined, or nil.
type haltError struct {
	logged  bool
	closing error
}

func (e *haltError) Error() string {
	if e.closing != nil {
		return "halted: " + e.closing.Error()
	}
	return "halted"
}

func (e *haltError) Unwrap() error { return e.closing }

// untilHalt runs work, and returns its error, or errHalted as soon as
// h.Halt closes: a second SIGTERM or SIGINT ends a command at once,
// whatever it is doing. work then goes on without the command, and ends
// with the process, which exits just after.
func untilHalt(h Host, work func() error) error {
	done := make(chan error, 1)
	go func() { done <- work() }()
	select {
	case err := <-done:
		return err
	case <-h.Halt:
		return errHalted
	}
}

// stopped reports whether err is what a stop leaves, after ctx has ended:
// the command was stopped by a signal, and nothing else failed. Each
// problem err reports must be ctx's own error, as the store reports a
// wait for a lock that ctx cut short.
func stopped(ctx context.Context, err error) bool {
	if ctx.Err() == nil || err == nil {
		return false
	}
	for _, p := range separate(err) {
		if !errors.Is(p.err, ctx.Err()) {
			return false
		}
	}
	return true
}

// keyArgument is the line usage writes in place of kong's error when the
// command line holds a value that reads as a key.
const keyArgument = "the command line holds a value that reads as a key, where Pisati does not take one, so Pisati " +
	"does not show the command line's error. Give the path of a key file, never the key itself, as in: pisati keys " +
	"rewrap --new-main-key-file /path/to/new.key"

// usage writes kong's error for the command line, err, and the short usage
// of the command it was for. kong's error may quote an argument, so when
// any of args, the command line, or a flag's value written after "=" in
// one, reads as a key (crypto.LooksLikeKey), usage writes keyArgument in
// its place.
func usage(w io.Writer, parser *kong.Kong, err error, args []string) {
	if slices.ContainsFunc(args, func(arg string) bool {
		_, value, _ := strings.Cut(arg, "=")
		return crypto.LooksLikeKey(arg) || crypto.LooksLikeKey(value)
	}) {
		say(w, "pisati: %s.\n", keyArgument)
	} else {
		say(w, "pisati: %s\n", err)
	}
	pe, ok := errors.AsType[*kong.ParseError](err)
	if !ok {
		return
	}
	// kong prints usage to its stdout; on a refused command line it
	// belongs on stderr, with the error.
	parser.Stdout = w
	//nolint:errcheck // it fails only when stderr cannot be written, and nothing is left to report that on
	kong.DefaultShortHelpPrinter(kong.HelpOptions{}, pe.Context)
}

// report writes err to w as the errors that end a command: one line for
// each problem it reports, each starting "pisati: ".
func report(w io.Writer, err error) {
	for _, line := range problems(err) {
		say(w, "pisati: %s\n", line)
	}
}

// problems returns each problem err reports, one a line, each a whole
// sentence: it ends with a full stop, which takes the place of a trailing
// ":", but for a problem that is an *asWrittenError, which ends as it is. Each
// error a join holds is a problem of its own, and so is each of a wrapped
// join's, with the wrapper's words before it. Any other error, one from
// fmt.Errorf with several %w among them, is one problem, its lines joined
// with spaces.
func problems(err error) []string {
	var lines []string
	for _, p := range separate(err) {
		line := strings.Join(strings.Fields(p.msg), " ")
		if line == "" {
			continue
		}
		if _, ends := errors.AsType[*asWrittenError](p.err); !ends {
			line = strings.TrimSuffix(line, ":")
			if !strings.HasSuffix(line, ".") {
				line += "."
			}
		}
		lines = append(lines, line)
	}
	return lines
}

// asWrittenError is a problem that report writes as it is, with no full stop
// added: an approved line that ends with a command to run, which a full
// stop after it would seem part of. It wraps err.
type asWrittenError struct {
	err error
}

func (e *asWrittenError) Error() string { return e.err.Error() }
func (e *asWrittenError) Unwrap() error { return e.err }

// joined returns the errors err joins, when it is a join of separate
// problems, as errors.Join makes: its message is theirs, a line each, and
// nothing more. fmt.Errorf with several %w also holds several errors, but
// says in its own words how they make one problem, so it is no join here.
func joined(err error) ([]error, bool) {
	j, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return nil, false
	}
	var msgs []string
	held := j.Unwrap()
	for _, e := range held {
		if e != nil {
			msgs = append(msgs, e.Error())
		}
	}
	return held, err.Error() == strings.Join(msgs, "\n")
}

// separate returns the separate problems err reports, each with its
// message: one for each error a join holds, the wrapper's words kept
// before each of a wrapped join's, and err itself for any other error.
func separate(err error) []problem {
	if errs, ok := joined(err); ok {
		var out []problem
		for _, e := range errs {
			if e != nil {
				out = append(out, separate(e)...)
			}
		}
		return out
	}
	if inner := errors.Unwrap(err); inner != nil {
		if _, ok := joined(inner); ok {
			if words, ok := strings.CutSuffix(err.Error(), inner.Error()); ok {
				out := separate(inner)
				for i := range out {
					out[i].msg = words + out[i].msg
				}
				return out
			}
		}
	}
	return []problem{{msg: err.Error(), err: err}}
}

// problem is one problem an error reports: its message, and the error
// that holds it, to tell what it is.
type problem struct {
	msg string
	err error
}

// say writes to stderr, w. A failure to write is not reported: stderr is
// where it would be reported.
func say(w io.Writer, format string, args ...any) {
	fmt.Fprintf(w, format, args...) //nolint:errcheck // stderr itself failed, and there is nowhere left to say so
}

// configError is the configuration Pisati refuses: every problem
// config.Load found, and every problem with the directories it reads
// from, joined.
type configError struct {
	problems error
}

func (e *configError) Error() string {
	return e.problems.Error()
}

func (e *configError) Unwrap() error {
	return e.problems
}

// loadConfig returns the configuration, read as every command but version
// reads it: from $CONFIGURATION_DIRECTORY, or /etc/pisati, then the
// environment, with $STATE_DIRECTORY and the credentials in
// $CREDENTIALS_DIRECTORY. It returns the credentials directory too, nil
// when there is none. A refused configuration is a *configError holding
// every problem: one with either directory variable among the rest. With
// no usable configuration directory, no setting is reported missing, as
// config does for a file it cannot read: the files there may hold it.
func loadConfig(ctx context.Context, h Host) (config.Config, fs.FS, error) {
	confDir, confErr := directory(h, "CONFIGURATION_DIRECTORY")
	credsDir, credsErr := directory(h, "CREDENTIALS_DIRECTORY")
	var files, creds fs.FS
	if confErr == nil {
		files = os.DirFS(cmp.Or(confDir, defaultConfigDir))
	}
	if credsErr == nil && credsDir != "" {
		creds = os.DirFS(credsDir)
	}
	stateDir, _ := lookup(h, "STATE_DIRECTORY")
	cfg, err := config.Load(ctx, config.Sources{
		Files:       files,
		Env:         h.Lookup,
		EnvNames:    h.EnvNames,
		Credentials: creds,
	}, stateDir)
	if stopped(ctx, err) {
		return config.Config{}, nil, err
	}
	if confErr != nil {
		err = withoutMissing(err)
	}
	if err := errors.Join(confErr, credsErr, err); err != nil {
		return config.Config{}, nil, &configError{problems: err}
	}
	return cfg, creds, nil
}

// withoutMissing returns the problems err joins, but those of a setting
// reported missing.
func withoutMissing(err error) error {
	joined, ok := errors.AsType[interface {
		error
		Unwrap() []error
	}](err)
	if !ok {
		if errors.Is(err, config.ErrMissing) {
			return nil
		}
		return err
	}
	var kept []error
	for _, e := range joined.Unwrap() {
		if !errors.Is(e, config.ErrMissing) {
			kept = append(kept, e)
		}
	}
	return errors.Join(kept...)
}

// lookup looks up the variable name in h's environment.
func lookup(h Host, name string) (string, bool) {
	if h.Lookup == nil {
		return "", false
	}
	return h.Lookup(name)
}

// directory returns the directory the variable name holds, or "" when it
// is not set or empty. A value that is not one absolute, clean path is an
// error naming the variable and the value, which is a path, and no secret.
func directory(h Host, name string) (string, error) {
	v, ok := lookup(h, name)
	if !ok || v == "" {
		return "", nil
	}
	if rule := directoryRule(v); rule != "" {
		return "", fmt.Errorf("%s is set to %q, %s", name, v, rule)
	}
	return v, nil
}

// directoryRule returns the rule a directory variable's value v breaks,
// as the end of the sentence that names it, or "" when it is one absolute,
// clean path.
func directoryRule(v string) string {
	switch {
	case strings.Contains(v, ":"):
		return `which has ":" in it. In this variable, ":" separates two directories, but Pisati takes only one ` +
			`directory from it. Set it to one directory, whose full path has no ":" in it`
	case !filepath.IsAbs(v):
		return `which is not a full path. Set it to a full path that starts with "/"`
	case strings.Contains(v, "//"):
		return `which has "//" in it. Write one "/" there instead`
	case len(v) > 1 && strings.HasSuffix(v, "/"):
		return `which ends with "/". Remove the "/" at the end`
	case filepath.Clean(v) != v:
		return `which has "." or ".." as one of its directory names. Set it to the full path of the directory it ` +
			`names, written with no "." or ".." in it`
	}
	return ""
}

// absolute returns path as an absolute path: a relative one is resolved
// against the working directory, as a command line's paths are.
func absolute(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", explain.New(err, "Pisati cannot find the full path of %s, because it cannot read the current directory: %s. "+
			`Give the full path instead, starting with "/"`, path, reason(err))
	}
	return abs, nil
}

// reason returns what the innermost error err wraps says, such as
// "permission denied" or "address already in use": what the operating
// system said, without the call and path around it.
func reason(err error) string {
	for {
		inner := errors.Unwrap(err)
		if inner == nil {
			return err.Error()
		}
		err = inner
	}
}

// state is a state directory under its lock, with its database open and
// migrated.
type state struct {
	dir  config.StateDir
	lock store.Lock
	db   *store.Store
}

// openState checks that the state directory dir can be written to, takes
// its lock, opens its database and migrates it. It returns the schema
// versions it found and left, as Migrate does. On an error it leaves
// nothing open or held.
func openState(ctx context.Context, dir config.StateDir) (_ *state, from, to store.SchemaVersion, err error) {
	if err := checkStateDir(ctx, dir); err != nil {
		return nil, 0, 0, err
	}
	lock, err := lockState(ctx, dir)
	if err != nil {
		return nil, 0, 0, err
	}
	db, err := store.Open(ctx, store.DatabasePath(dir))
	if err != nil {
		return nil, 0, 0, errors.Join(err, lock.Release())
	}
	st := &state{dir: dir, lock: lock, db: db}
	from, to, err = db.Migrate(ctx, lock)
	if err != nil {
		return nil, from, to, errors.Join(err, st.close())
	}
	return st, from, to, nil
}

// close closes the database, which checkpoints its write-ahead log, and
// then releases the lock.
func (s *state) close() error {
	return errors.Join(s.db.Close(), s.lock.Release())
}

// stateDirSetting names the state directory's setting and its variable,
// for the advice the state directory's errors give.
const stateDirSetting = "storage.state_dir (PISATI_STORAGE_STATE_DIR)"

// checkFile starts the name of the file checkStateDir makes.
const checkFile = ".pisati-write-check-"

// checkStateDir checks that the state directory dir exists and can be
// written to, by making a file in it and removing it again: the one test
// that sees every reason a write can fail, a read-only mount, a mode or
// an access list among them. Each error says what to do about its cause.
// Once ctx has ended, it checks nothing, and returns ctx's error.
func checkStateDir(ctx context.Context, dir config.StateDir) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Stat(dir.String())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return explain.New(err, "the state directory %s does not exist. Create it, and give the user that runs Pisati permission "+
			"to write to it. Or set %s to another directory", dir, stateDirSetting)
	case err != nil:
		return explain.New(err, "Pisati cannot read the state directory %s: %s. Set %s to a directory that the user that "+
			"runs Pisati can read and write", dir, reason(err), stateDirSetting)
	case !info.IsDir():
		return fmt.Errorf("the state directory %s is not a directory. Set %s to a directory", dir, stateDirSetting)
	}
	f, err := os.CreateTemp(dir.String(), checkFile+"*")
	switch {
	case errors.Is(err, syscall.EROFS):
		return explain.New(err, "Pisati cannot write to the state directory %s, because it is on a read-only file system. "+
			"Mount a writable volume at %s, or set %s to a writable directory", dir, dir, stateDirSetting)
	case errors.Is(err, fs.ErrPermission):
		return explain.New(err, "Pisati cannot write to the state directory %s, because the user that runs Pisati does not "+
			"have permission to. Give that user permission to write to %s, or set %s to a directory it can write to",
			dir, dir, stateDirSetting)
	case errors.Is(err, syscall.ENOSPC):
		return explain.New(err, "Pisati cannot write to the state directory %s, because its disk is full. Free some space "+
			"on that disk, or set %s to a directory on another disk", dir, stateDirSetting)
	case errors.Is(err, syscall.EDQUOT):
		return explain.New(err, "Pisati cannot write to the state directory %s, because a disk quota is full: the quota "+
			"of the user or the group that runs Pisati, or of the directory itself, allows no more data on that disk. "+
			"Delete files that count against that quota, or raise the quota", dir)
	case err != nil:
		return explain.New(err, "Pisati cannot write to the state directory %s: %s. Set %s to a directory that the user "+
			"that runs Pisati can write to", dir, reason(err), stateDirSetting)
	}
	name := f.Name()
	var errs []error
	if err := f.Close(); err != nil {
		errs = append(errs, closeFailed(err, name, dir))
	}
	// A check file that something else has removed leaves nothing behind.
	if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		errs = append(errs, explain.New(err, "Pisati made the file %s to check that it can write to the state directory %s, "+
			"but cannot remove it: %s. Remove that file", name, dir, reason(err)))
	}
	return errors.Join(errs...)
}

// closeFailed is the error for the file name, which checkStateDir made in
// the state directory dir, and which err says the file system refused to
// close: the file system reported a fault in writing it, so Pisati cannot
// be sure that it can write there. What to do follows the fault.
func closeFailed(err error, name string, dir config.StateDir) error {
	made := fmt.Sprintf("Pisati made the file %s to check that it can write to the state directory %s, and closing "+
		"that file failed: %s. The file system that holds %s reported this as the file was closed, so Pisati cannot be "+
		"sure that it can write there", name, dir, reason(err), dir)
	switch {
	case errors.Is(err, syscall.ENOSPC):
		return explain.New(err, "%s. The disk is full: free some space on it, or set %s to a directory on another disk",
			made, stateDirSetting)
	case errors.Is(err, syscall.EDQUOT):
		return explain.New(err, "%s. A disk quota is full: delete files that count against it, or raise the quota",
			made)
	case errors.Is(err, syscall.EIO):
		return explain.New(err, "%s. That is a fault of the disk, or of the network share, that holds it: the system "+
			"log may say more. Fix the fault, or set %s to a directory on another file system", made, stateDirSetting)
	}
	return explain.New(err, "%s. Set %s to a directory on another file system", made, stateDirSetting)
}

// lockState takes the lock on the state directory dir, which a running
// Pisati holds.
func lockState(ctx context.Context, dir config.StateDir) (store.Lock, error) {
	lock, err := store.AcquireLock(ctx, dir)
	if errors.Is(err, store.ErrLocked) {
		return store.Lock{}, explain.New(err, "another Pisati process is using the state directory %s. "+
			"Only one Pisati process can use it at a time. Stop the other process, then run this command again", dir)
	}
	return lock, err
}

// keyOrigin is whether the main key Pisati loaded is one it generated on
// this start. The zero keyOrigin is not.
type keyOrigin uint8

const (
	// keyKept is a key that was there before this start, or one the
	// operator gives: it is not generated now.
	keyKept keyOrigin = iota
	// keyGeneratedNow is a key Pisati generated on this start, as there
	// was none at <state>/keys/main.key.
	keyGeneratedNow
)

// generatedKeyPath returns where Pisati keeps the main key it generates
// in the state directory dir.
func generatedKeyPath(dir config.StateDir) string {
	return filepath.Join(dir.String(), "keys", "main.key")
}

// loadMainKey loads the main key from where src says it is, with the
// state directory dir opened as a root for the key Pisati generates, and
// says whether it was generated on this start. It runs under the state
// directory's lock, so nothing else makes the key meanwhile.
func loadMainKey(ctx context.Context, src config.SecretSource, creds fs.FS, dir config.StateDir, log *slog.Logger) (crypto.MainKey, keyOrigin, error) {
	origin := keyKept
	if _, ok := src.(config.Generated); ok {
		if _, err := os.Lstat(generatedKeyPath(dir)); errors.Is(err, fs.ErrNotExist) {
			origin = keyGeneratedNow
		}
	}
	root, err := os.OpenRoot(dir.String())
	if err != nil {
		return crypto.MainKey{}, keyKept, err
	}
	key, err := crypto.LoadMainKey(ctx, src, creds, root, log)
	if err := errors.Join(err, root.Close()); err != nil {
		return crypto.MainKey{}, keyKept, err
	}
	return key, origin, nil
}

// openKeyring opens the keyring of the database db, in the state
// directory dir, with key, the main key src gave, given every field Pisati
// seals, so that a database that has lost its data keys, but holds values
// they sealed, is refused rather than given new keys. A key that does not
// decrypt the database's data keys is reported with mainKeyMismatch.
func openKeyring(ctx context.Context, db *store.Store, dir config.StateDir, src config.SecretSource, key crypto.MainKey,
	origin keyOrigin,
) (*crypto.Keyring, error) {
	k, err := crypto.OpenKeyring(ctx, db, key, app.SealedFields()...)
	if errors.Is(err, crypto.ErrMainKeyMismatch) {
		return nil, mainKeyMismatch(err, src, dir, origin)
	}
	return k, err
}

// newJobs returns the jobs Client of the database db: River, running
// the re-encryption of every field Pisati seals with keyring, and, with
// renderer, the jobs a post's change queues (addPostWorkers), whose
// activities name their objects at base, the site's address, and which
// queue each new public post's newsletter when mailOn, reading h's
// clock and random source, logging to log, and stopping within serve's
// deadline. Every command that queues a job builds its Client here, with
// the real workers, as a Client queues only the kinds it has a worker
// for. A nil renderer leaves out the jobs of posts, for a command that
// never queues one, and so never compiles Temml: pisati keys rotate.
// register, when not nil, registers more workers before the Client is
// made, as serve's fan-out and delivery workers (newDeliveryWorkers); a
// command passes nil when it queues none of their jobs. It queues jobs
// only until Run is called, as pisati keys rotate's does.
func newJobs(db *store.Store, keyring *crypto.Keyring, renderer *app.Renderer, base config.BaseURL, mailOn bool,
	h Host, log *slog.Logger, register func(*river.Workers) error,
) (*jobs.Client, error) {
	reencrypt, err := crypto.NewReencrypter(keyring, app.SealedFields()...)
	if err != nil {
		return nil, err
	}
	workers := river.NewWorkers()
	if err := river.AddWorkerSafely(workers, reencrypt); err != nil {
		return nil, explain.Wrap(err, "Pisati cannot register the worker that runs its re-encryption jobs, which is a "+
			"bug in Pisati")
	}
	if renderer != nil {
		if err := addPostWorkers(workers, db, renderer, base, mailOn, h, log); err != nil {
			return nil, err
		}
	}
	if register != nil {
		if err := register(workers); err != nil {
			return nil, err
		}
	}
	opts := jobs.DefaultOptions()
	opts.Drain = drain
	return jobs.New(jobs.Deps{Store: db, Workers: workers, Clock: h.Clock, Rand: h.Rand, Log: log, Options: opts})
}

// newMailJobs returns the jobs Client of the database db for a command that
// queues the jobs of mail alone, with the one worker whose kind it
// queues, the mailing's, as serve builds it with mail on: a Client queues
// only the kinds it has a worker for. It is never run.
func newMailJobs(db *store.Store, keyring *crypto.Keyring, cfg config.Config, h Host, log *slog.Logger) (*jobs.Client, error) {
	host, on := cfg.SMTP.Host.Get()
	if !on {
		return nil, explain.New(nil, "%s", mailOff)
	}
	opts := app.MailOptions{
		On: true, Sender: cfg.SMTP.Sender, Base: cfg.Server.BaseURL, RelayHost: host, RelayPort: cfg.SMTP.Port,
		Rate: cfg.SMTP.Rate,
	}
	mailing, err := app.NewMailingWorker(app.MailingDeps{
		Store: db, Text: mailview.Texts{}, Mail: opts, Mode: cfg.Site.Mode, Jobs: jobs.Running{}, Clock: h.Clock,
		Rand: h.Rand, Log: log,
	})
	if err != nil {
		return nil, err
	}
	return newJobs(db, keyring, nil, cfg.Server.BaseURL, true, h, log, func(w *river.Workers) error {
		return river.AddWorkerSafely(w, mailing)
	})
}

// addPostWorkers registers with workers the workers of the jobs a post's
// change queues, each of which takes its text with renderer: those that
// publish scheduled posts, draw posts again, index a post's working copy
// and write every post's search documents again. A publication's
// activities name their objects at base, and a post published, when mailOn,
// has its newsletter queued.
func addPostWorkers(workers *river.Workers, db *store.Store, renderer *app.Renderer, base config.BaseURL, mailOn bool,
	h Host, log *slog.Logger,
) error {
	publish, err := app.NewPublishWorker(app.PublishDeps{
		Store: db, Renderer: renderer, Jobs: jobs.Running{}, Base: base, Clock: h.Clock, Log: log, MailOn: mailOn,
		Rand: h.Rand,
	})
	if err != nil {
		return err
	}
	rerender, err := app.NewRerenderWorker(renderer)
	if err != nil {
		return err
	}
	index, err := app.NewIndexWorker(renderer)
	if err != nil {
		return err
	}
	reindex, err := app.NewReindexWorker(renderer)
	if err != nil {
		return err
	}
	for _, add := range []struct {
		err  error
		what string
	}{
		{river.AddWorkerSafely(workers, publish), "publishes scheduled posts"},
		{river.AddWorkerSafely(workers, rerender), "draws posts again"},
		{river.AddWorkerSafely(workers, index), "indexes a post for its writer's search"},
		{river.AddWorkerSafely(workers, reindex), "makes the search indexes again"},
	} {
		if add.err != nil {
			return explain.Wrap(add.err, "Pisati cannot register the worker that %s, which is a bug in Pisati", add.what)
		}
	}
	return nil
}

// senders is what the workers that send activities are built from, and
// what serve uses of it too: the password hasher, the unlocks of password
// blogs, the reading of posts, the federation of actors, and register,
// which registers the workers that fan activities out, deliver them and
// announce the actors, before a jobs Client is made.
type senders struct {
	hasher  *app.Hasher
	unlocks *app.Unlocks
	reading *app.Reading
	fed     *app.Federation
	// fetcher is the one Fetcher of the process, which the lookup of
	// mentions and serve's verifier of signatures share, so that its bound
	// on the fetches that run at once holds for them all.
	fetcher  *app.Fetcher
	register func(*river.Workers) error
}

// newSenders builds the senders of the database db, whose sealed fields
// keyring opens, drawing with renderer, as of started: serve's, and those
// of every command that may queue an activity, as a Client refuses to
// queue a job whose kind has no worker.
func newSenders(ctx context.Context, db *store.Store, keyring *crypto.Keyring, renderer *app.Renderer, cfg config.Config,
	h Host, log *slog.Logger, started time.Time,
) (senders, error) {
	// The pepper every password is hashed under, made on the first start.
	// The hasher makes its decoy under it now, one hash's time, so that
	// the first sign-in of a name no account has costs what every later one
	// does.
	pepper, err := app.LoadPepper(ctx, db, keyring, h.Rand)
	if err != nil {
		return senders{}, err
	}
	hasher, err := app.NewHasher(ctx, pepper, h.Rand)
	if err != nil {
		return senders{}, err
	}
	unlocks, err := newUnlocks(db, hasher, log, h)
	if err != nil {
		return senders{}, err
	}
	fed, err := app.NewFederation(app.FederationDeps{
		Store: db, Keyring: keyring, Clock: h.Clock, Rand: h.Rand, Log: log, Base: cfg.Server.BaseURL, Mode: cfg.Site.Mode,
	})
	if err != nil {
		return senders{}, err
	}
	_, mailOn := cfg.SMTP.Host.Get()
	reading, err := app.NewReading(app.ReadingDeps{
		Store: db, Renderer: renderer, Unlocks: unlocks, Zones: time.LoadLocation, Started: started, Federation: fed,
		MailOn: mailOn,
	})
	if err != nil {
		return senders{}, err
	}
	fetcher, err := newFetcher(db, fed, h)
	if err != nil {
		return senders{}, err
	}
	// They send nothing while federation is off: every delivery is
	// dropped as it runs.
	register, err := newDeliveryWorkers(db, fed, reading, renderer, fetcher, cfg, h, log)
	if err != nil {
		return senders{}, err
	}
	return senders{hasher: hasher, unlocks: unlocks, reading: reading, fed: fed, fetcher: fetcher, register: register}, nil
}

// newUnlocks returns the unlocks of the password blogs in db, their
// passwords verified with hasher, which log to log: each blog's failed
// guesses are kept in memory, in a table of app.UnlockTableSize blogs
// that a restart empties, and judged by app.UnlockPolicy.
func newUnlocks(db *store.Store, hasher *app.Hasher, log *slog.Logger, h Host) (*app.Unlocks, error) {
	table, err := throttle.NewTable(app.UnlockTableSize)
	if err != nil {
		return nil, explain.Wrap(err, "Pisati cannot make the table of password guesses at its blogs, which is a bug "+
			"in Pisati")
	}
	return app.NewUnlocks(app.UnlockDeps{
		Store: db, Hasher: hasher, Clock: h.Clock, Rand: h.Rand, Table: table, Policy: app.UnlockPolicy(), Logger: log,
	})
}

// newRenderer returns the Renderer of the database db on a site in mode
// m, logging to log: the core's renderer, which finds maths with the
// maths library's parser, and the maths engine, which compiles Temml
// once, with the default bounds for this machine's processors.
func newRenderer(db *store.Store, clock func() time.Time, log *slog.Logger, m coresite.Mode) (*app.Renderer, error) {
	engine, err := maths.NewEngine(maths.DefaultOptions(runtime.GOMAXPROCS(0)))
	if err != nil {
		return nil, explain.Wrap(err, "Pisati cannot start its maths engine, which is a bug in Pisati")
	}
	core, err := newCore(clock, m)
	if err != nil {
		return nil, err
	}
	return app.NewRenderer(app.RendererDeps{Store: db, Core: core, Engine: engine, Log: log, Mode: m, Clock: clock})
}

// newCore returns the core's renderer, which finds maths with the maths
// library's parser, stamps its renders with the fingerprint of the
// libraries this binary was built with and of the site's mode m, and
// measures highlighting's
// budget by clock: its
// parser alone, which needs no maths engine, is what an account's export
// finds its posts' tags with.
func newCore(clock func() time.Time, m coresite.Mode) (*render.Renderer, error) {
	core, err := render.New(render.Config{
		MathsParser: maths.NewParser(), Clock: clock, Fingerprint: buildFingerprint(m, maths.TemmlSource()),
	})
	if err != nil {
		return nil, explain.Wrap(err, "Pisati cannot start its renderer, which is a bug in Pisati")
	}
	return core, nil
}

// mainKeyMismatch is the error, around cause, for a main key that does
// not decrypt the data keys in the database in the state directory dir:
// it says where the key came from, and where to put the right one.
func mainKeyMismatch(cause error, src config.SecretSource, dir config.StateDir, origin keyOrigin) error {
	const (
		needs = "This database needs the main key that its data keys are encrypted with: the one pisati serve " +
			"used with it, or, after pisati keys rewrap, the new one. A backup made by pisati backup does not hold it. "
		other = "set keys.main_key_file or PISATI_KEYS_MAIN_KEY_FILE to the file that holds it"
	)
	switch s := src.(type) {
	case config.Generated:
		path := generatedKeyPath(dir)
		what := fmt.Sprintf("the main key in %s cannot decrypt the data keys in this database. ", path)
		if origin == keyGeneratedNow {
			what = fmt.Sprintf("there was no main key in %s, so Pisati created one on this start. "+
				"That new key cannot decrypt the data keys in this database. ", path)
		}
		return explain.New(cause, "%s%sReplace the file %s with that key, or %s, or put it in the credential pisati-main-key",
			what, needs, path, other)
	case config.FromFile:
		return explain.New(cause, "the main key in %[1]s cannot decrypt the data keys in this database. "+
			"keys.main_key_file or PISATI_KEYS_MAIN_KEY_FILE names that file. %[2]sReplace the file %[1]s with that key, "+
			"or %[3]s", s.Path, needs, other)
	case config.FromCredential:
		return explain.New(cause, "the main key in the credential %[1]s cannot decrypt the data keys in this database. "+
			"%[2]sPut that key in the credential %[1]s, or %[3]s", s.Name, needs, other)
	case config.NoSecret:
		return explain.New(cause, "the main key cannot decrypt the data keys in this database, and it came from no "+
			"source at all, which is a bug in Pisati")
	default:
		// config.Load returns no other source: a bug.
		return explain.New(cause, "the main key cannot decrypt the data keys in this database, and it came from a source "+
			"that Pisati does not know, %T, which is a bug in Pisati", src)
	}
}

// versionCmd is pisati version.
type versionCmd struct{}

// Run prints the version.
func (versionCmd) Run(h Host) error {
	_, err := fmt.Fprintf(h.Stdout, "Pisati %s\n", version)
	return err
}
