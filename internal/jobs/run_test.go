// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package jobs_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// River's own intervals, which Pisati leaves as they are: its scheduler
// makes a retry due every 5 s, and its rescuer and cleaner run every 30 s.
const (
	schedulerEvery = 5 * time.Second
	rescuerEvery   = 30 * time.Second
)

// deadlineWarning is what Run logs when it returns at the stop deadline.
const deadlineWarning = "jobs still running at the stop deadline were left unfinished: each runs again after Pisati " +
	"next starts, once its try is older than the rescue time"

func TestRunsAJob(t *testing.T) {
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		var ts tries[testArgs]
		opts := jobs.DefaultOptions()
		c, _ := newClient(t, s, registry{do: func(_ context.Context, j *river.Job[testArgs]) error {
			ts.add(j)
			return nil
		}}, opts, half)

		// A job queued before Run is fetched as River starts, and one queued
		// while it runs at its next poll, which River jitters by up to a
		// tenth of Poll; River records outcomes in batches every 50 ms.
		insert(t, s, c, testArgs{N: 1})
		stop := start(t, c)
		time.Sleep(opts.Poll)
		wantRow(t, onlyRow(t, s), "completed", 1)

		insert(t, s, c, testArgs{N: 2})
		time.Sleep(opts.Poll + opts.Poll/10 + 100*time.Millisecond)
		all := jobRows(t, s)
		if len(all) != 2 {
			t.Fatalf("%d jobs, want 2", len(all))
		}
		wantRow(t, all[1], "completed", 1)
		if !all[1].finalizedAt.Valid {
			t.Error("the job has no time it finished")
		}
		stopped(t, stop)
		if n := len(ts.list()); n != 2 {
			t.Errorf("%d tries, want one each", n)
		}
	})
}

func TestRetryBacksOffThenDiscards(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		var ts tries[testArgs]
		opts := jobs.DefaultOptions()
		r := registry{do: func(_ context.Context, j *river.Job[testArgs]) error {
			ts.add(j)
			return errors.New("the far end is down")
		}}
		c, _ := newClient(t, s, r, opts, half)
		insert(t, s, c, testArgs{N: 1})
		// River runs here only from a few seconds before each try is due
		// until it has run, as a Pisati restarted between the tries would:
		// River's own loops run many times a second, which over the 14 h 31
		// min of waits would take the bubble minutes.
		var logged []logRecord
		for k := 1; k <= opts.MaxAttempts; k++ {
			c, rec := newClient(t, s, r, opts, half)
			stop := start(t, c)
			for limit := time.Now().Add(time.Minute); len(ts.list()) < k && time.Now().Before(limit); {
				time.Sleep(opts.Poll)
			}
			stopped(t, stop)
			logged = append(logged, rec.all()...)
			row := onlyRow(t, s)
			if len(ts.list()) != k || row.attempt != k {
				t.Fatalf("%d tries, and the job at attempt %d, want %d", len(ts.list()), row.attempt, k)
			}
			if k < opts.MaxAttempts {
				wantRow(t, row, "retryable", k)
				time.Sleep(time.Until(row.scheduledAt.Add(-schedulerEvery)))
			}
		}

		got := ts.list()
		for k := 1; k < len(got); k++ {
			want := jobs.Backoff(k, at(0.5))
			// The retry is due want after the try failed, which was as it
			// began, to the millisecond River keeps; it runs once River's
			// scheduler has made it due and a poll has fetched it.
			if due := got[k].job.ScheduledAt.Sub(got[k-1].at); (due - want).Abs() > time.Millisecond {
				t.Errorf("try %d was due %v after try %d, want %v", k+1, due, k, want)
			}
			if gap := got[k].at.Sub(got[k-1].at); gap < want || gap > want+schedulerEvery+2*opts.Poll {
				t.Errorf("try %d ran %v after try %d, want %v, and at most %v later", k+1, gap, k, want,
					schedulerEvery+2*opts.Poll)
			}
			if got[k].job.Attempt != k+1 {
				t.Errorf("try %d is attempt %d", k+1, got[k].job.Attempt)
			}
		}
		if last := jobs.Backoff(len(got)-1, at(0.5)); last != 6*time.Hour {
			t.Errorf("the last wait is %v, want the cap, 6 h", last)
		}
		row := onlyRow(t, s)
		wantRow(t, row, "discarded", opts.MaxAttempts)
		if n := strings.Count(row.errors, "the far end is down"); n != opts.MaxAttempts {
			t.Errorf("the job records %d errors, want one for each attempt, %d", n, opts.MaxAttempts)
		}

		// Each failed try is logged: a warning for each that another
		// follows, giving the wait River then schedules, and an error for
		// the last.
		var retries, failed []logRecord
		for _, rec := range logged {
			switch {
			case rec.msg == "job will be tried again" && rec.level == slog.LevelWarn:
				retries = append(retries, rec)
			case rec.msg == "job marked as failed: it will not be tried again" && rec.level == slog.LevelError:
				failed = append(failed, rec)
			default:
				t.Errorf("an unexpected record: %+v", rec)
			}
		}
		if len(retries) != opts.MaxAttempts-1 || len(failed) != 1 {
			t.Fatalf("%d retries and %d failures logged, want %d and 1", len(retries), len(failed), opts.MaxAttempts-1)
		}
		for k, rec := range retries {
			want := map[string]string{
				"kind": "test.job", "job_id": strconv.FormatInt(row.id, 10), "attempt": strconv.Itoa(k + 1),
				"retry_in": jobs.Backoff(k+1, at(0.5)).String(), "error": "The far end is down.",
			}
			if !maps.Equal(rec.attrs, want) {
				t.Errorf("retry %d logged %v, want %v", k+1, rec.attrs, want)
			}
		}
		if want := map[string]string{
			"kind": "test.job", "job_id": strconv.FormatInt(row.id, 10), "attempt": strconv.Itoa(opts.MaxAttempts),
			"error": "The far end is down.",
		}; !maps.Equal(failed[0].attrs, want) {
			t.Errorf("the failure logged %v, want %v", failed[0].attrs, want)
		}

		// A discarded job never runs again: past the longest wait, a job
		// still to be tried would run as River starts.
		time.Sleep(opts.BackoffCap * 6 / 5)
		c, _ = newClient(t, s, r, opts, half)
		stop := start(t, c)
		time.Sleep(time.Minute)
		stopped(t, stop)
		if n := len(ts.list()); n != opts.MaxAttempts {
			t.Errorf("%d tries once discarded, want %d", n, opts.MaxAttempts)
		}
	})
}

func TestRetryJitterComesFromRnd(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		rnd  io.Reader
		want time.Duration
		// warned says whether Pisati logs that the source failed.
		warned bool
	}{
		{"the lowest number", lowest, 24 * time.Second, false},
		// Just under 36 s, which River keeps to the millisecond.
		{"the highest number", highest, 36 * time.Second, false},
		{"a source that cannot be read: no jitter", failingRand{}, 30 * time.Second, true},
		// The number read for the wait the warning gives is the one River
		// schedules, not a second.
		{"a source that changes at each read", &alternatingRand{}, 24 * time.Second, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			inBubble(t, func(t *testing.T, s *store.Store) {
				var ts tries[testArgs]
				opts := jobs.DefaultOptions()
				cl, rec := newClient(t, s, registry{do: func(_ context.Context, j *river.Job[testArgs]) error {
					ts.add(j)
					return errors.New("try again")
				}}, opts, c.rnd)
				insert(t, s, cl, testArgs{N: 1})
				stop := start(t, cl)
				time.Sleep(opts.Poll)
				stopped(t, stop)

				got := ts.list()
				if len(got) != 1 {
					t.Fatalf("%d tries, want 1", len(got))
				}
				row := onlyRow(t, s)
				wantRow(t, row, "retryable", 1)
				if due := row.scheduledAt.Sub(got[0].at); (due - c.want).Abs() > time.Millisecond {
					t.Errorf("the retry is due %v after the try, want %v", due, c.want)
				}
				retries := rec.find("job will be tried again")
				if len(retries) != 1 {
					t.Fatalf("%d warnings that the job will be tried again, want 1", len(retries))
				}
				if logged, err := time.ParseDuration(retries[0].attrs["retry_in"]); err != nil ||
					(logged-row.scheduledAt.Sub(got[0].at)).Abs() > time.Millisecond {
					t.Errorf("the warning gives the wait %s, want the one scheduled, %v", retries[0].attrs["retry_in"],
						row.scheduledAt.Sub(got[0].at))
				}
				warnings := rec.find("random source unreadable, so the wait before a job's next try is not varied at random")
				if c.warned != (len(warnings) == 1) || len(warnings) > 1 {
					t.Errorf("%d warnings that the random source failed, want %v", len(warnings), c.warned)
				}
			})
		})
	}
}

func TestJobTimeoutEndsTheTry(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		type end struct {
			after time.Duration
			err   error
		}
		ends := make(chan end, 1)
		opts := jobs.DefaultOptions()
		c, _ := newClient(t, s, registry{do: func(ctx context.Context, _ *river.Job[testArgs]) error {
			began := time.Now()
			<-ctx.Done()
			ends <- end{time.Since(began), ctx.Err()}
			return ctx.Err()
		}}, opts, half)
		insert(t, s, c, testArgs{N: 1})
		stop := start(t, c)
		time.Sleep(opts.JobTimeout + time.Second)

		select {
		case e := <-ends:
			if e.after != opts.JobTimeout || !errors.Is(e.err, context.DeadlineExceeded) {
				t.Errorf("the try's context ended after %v with %v, want %v with DeadlineExceeded", e.after, e.err,
					opts.JobTimeout)
			}
		default:
			t.Fatal("the try's context had not ended")
		}
		// A try cut off by its time limit counts, and waits its backoff.
		wantRow(t, onlyRow(t, s), "retryable", 1)
		stopped(t, stop)
	})
}

func TestPanicCancelsAtOnce(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	// The arguments are a number the log must never show.
	const args = 7_340_219
	for _, c := range []struct {
		name string
		do   work[testArgs]
		// logged is what the record gives for the panic: only the type of a
		// value, which may hold the job's data, and a runtime error's own
		// message, which holds none.
		logged string
	}{
		{"a value that holds the job's data", func(_ context.Context, j *river.Job[testArgs]) error {
			panic(fmt.Sprintf("the worker cannot handle job %d", j.Args.N))
		}, "a value of type string"},
		{"a runtime error", func(_ context.Context, j *river.Job[testArgs]) error {
			// The first try's attempt is 1.
			return fmt.Errorf("%d", 1/(j.Attempt-1))
		}, "runtime error: integer divide by zero"},
	} {
		t.Run(c.name, func(t *testing.T) {
			inBubble(t, func(t *testing.T, s *store.Store) {
				var ts tries[testArgs]
				opts := jobs.DefaultOptions()
				cl, rec := newClient(t, s, registry{do: func(ctx context.Context, j *river.Job[testArgs]) error {
					ts.add(j)
					return c.do(ctx, j)
				}}, opts, half)
				insert(t, s, cl, testArgs{N: args})
				stop := start(t, cl)
				time.Sleep(opts.Poll)

				row := onlyRow(t, s)
				wantRow(t, row, "cancelled", 1)
				if !row.finalizedAt.Valid || row.errors == "" {
					t.Errorf("the cancelled job finished at %v with errors %s, want a time and the panic", row.finalizedAt,
						row.errors)
				}
				// Never tried again, as a bug would only repeat: a retry would
				// come after the first backoff.
				time.Sleep(2 * jobs.Backoff(1, at(0.5)))
				stopped(t, stop)
				if n := len(ts.list()); n != 1 {
					t.Errorf("%d tries, want 1", n)
				}

				errs := rec.atLeast(slog.LevelError)
				if len(errs) != 1 {
					t.Fatalf("%d records at error level, want Pisati's one: %+v", len(errs), errs)
				}
				got := errs[0]
				if got.msg != "job handler crashed with a panic" || got.attrs["kind"] != "test.job" ||
					got.attrs["job_id"] != strconv.FormatInt(row.id, 10) || got.attrs["attempt"] != "1" ||
					got.attrs["panic"] != c.logged || got.attrs["stack"] == "" {
					t.Errorf("the record %+v does not give the job's kind, ID and attempt, %q and a stack", got, c.logged)
				}
				if rec.mentions(strconv.Itoa(args)) {
					t.Error("the log shows the job's arguments")
				}
			})
		})
	}
}

func TestCancelledJobLogged(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		var ts tries[testArgs]
		opts := jobs.DefaultOptions()
		c, rec := newClient(t, s, registry{do: func(_ context.Context, j *river.Job[testArgs]) error {
			ts.add(j)
			// River's way to say that no try can succeed.
			return river.JobCancel(errors.New("this job can never run"))
		}}, opts, half)
		insert(t, s, c, testArgs{N: 1})
		stop := start(t, c)
		time.Sleep(2 * jobs.Backoff(1, at(0.5)))
		stopped(t, stop)

		row := onlyRow(t, s)
		wantRow(t, row, "cancelled", 1)
		if n := len(ts.list()); n != 1 {
			t.Errorf("%d tries, want 1", n)
		}
		all := rec.all()
		want := map[string]string{
			"kind": "test.job", "job_id": strconv.FormatInt(row.id, 10), "attempt": "1", "error": "This job can never run.",
		}
		if len(all) != 1 || all[0].level != slog.LevelError ||
			all[0].msg != "job marked as failed: it will not be tried again" || !maps.Equal(all[0].attrs, want) {
			t.Errorf("logged %+v, want one error that the job will not be tried again, with %v", all, want)
		}
	})
}

func TestLoggedErrorsAreBounded(t *testing.T) {
	t.Parallel()
	// 3,000 bytes of two-byte letters: past the 1 KiB a logged error takes.
	long := strings.Repeat("é", 1500)
	inBubble(t, func(t *testing.T, s *store.Store) {
		opts := jobs.DefaultOptions()
		c, rec := newClient(t, s, registry{
			do: func(_ context.Context, j *river.Job[testArgs]) error {
				if j.Args.N == 2 {
					return river.JobCancel(errors.New(long))
				}
				return errors.New(long)
			},
			once: func(context.Context, *river.Job[onceArgs]) error { return errors.New(long) },
		}, opts, half)
		// A retry, a job cancelled, and a job out of attempts.
		insert(t, s, c, testArgs{N: 1}, testArgs{N: 2}, onceArgs{N: 3})
		stop := start(t, c)
		time.Sleep(opts.Poll)
		stopped(t, stop)

		all := rec.all()
		if len(all) != 3 {
			t.Fatalf("%d records, want 3: %+v", len(all), all)
		}
		// The sentence of the error: its first letter a capital, and a full
		// stop at its end.
		whole := "É" + long[len("é"):] + "."
		for _, r := range all {
			got := r.attrs["error"]
			if len(got) > 1024 || !utf8.ValidString(got) || !strings.HasSuffix(got, ".") ||
				!strings.HasPrefix(whole, strings.TrimSuffix(got, ".")) || len(got) < 1000 {
				t.Errorf("%q gives an error of %d bytes, valid UTF-8 %t; want at most 1 KiB of the error's sentence, "+
					"cut at a letter, ending with its full stop", r.msg, len(got), utf8.ValidString(got))
			}
		}
	})
}

func TestStuckJobRescued(t *testing.T) {
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		var ts tries[testArgs]
		opts := jobs.DefaultOptions()
		c, _ := newClient(t, s, registry{do: func(_ context.Context, j *river.Job[testArgs]) error {
			ts.add(j)
			return nil
		}}, opts, half)
		insert(t, s, c, testArgs{N: 1})
		// As a Pisati that stopped mid-try leaves it: running, the try
		// counted, and begun longer than RescueAfter ago.
		began := time.Now().Add(-(opts.RescueAfter + time.Second)).UTC().Format(riverTime)
		if _, err := s.DB().ExecContext(t.Context(), `UPDATE river_job SET state = 'running', attempt = 1,
			attempted_at = ?`, began); err != nil {
			t.Fatal(err)
		}
		started := time.Now()
		stop := start(t, c)

		// River's rescuer runs once River is elected to lead, as it starts,
		// and every 30 s after: the try is given back to wait its backoff.
		time.Sleep(rescuerEvery - schedulerEvery)
		row := onlyRow(t, s)
		wantRow(t, row, "retryable", 1)
		if !strings.Contains(row.errors, "Stuck job rescued") {
			t.Errorf("the rescued job records %s, want River's rescue", row.errors)
		}
		time.Sleep(time.Until(started.Add(rescuerEvery + jobs.Backoff(1, at(0.5)) + schedulerEvery + 2*opts.Poll)))
		got := ts.list()
		if len(got) != 1 || got[0].job.Attempt != 2 {
			t.Fatalf("tries %+v, want one, attempt 2: the try cut off counts", got)
		}
		wantRow(t, onlyRow(t, s), "completed", 2)
		stopped(t, stop)
	})
}

func TestRunDrainsOnShutdown(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		opts := jobs.DefaultOptions()
		running := make(chan struct{}, 3)
		stopping := make(chan struct{})
		type end struct {
			at  time.Time
			err error
		}
		var mu sync.Mutex
		ends := map[int]end{}
		c, rec := newClient(t, s, registry{do: func(ctx context.Context, j *river.Job[testArgs]) error {
			running <- struct{}{}
			var err error
			switch j.Args.N {
			case 1:
				// Finishes within the drain, whatever its context says.
				<-stopping
				time.Sleep(3 * time.Second)
			case 2:
				// Waits on its context, and returns its error.
				<-ctx.Done()
				err = ctx.Err()
			case 3:
				// Waits on its context, and returns an error of its own, as a
				// query that SQLite interrupts does.
				<-ctx.Done()
				err = errors.New("the query was interrupted")
			}
			mu.Lock()
			ends[j.Args.N] = end{time.Now(), ctx.Err()}
			mu.Unlock()
			return err
		}}, opts, half)
		insert(t, s, c, testArgs{N: 1}, testArgs{N: 2}, testArgs{N: 3})
		stop := start(t, c)
		for range 3 {
			<-running
		}
		// Run has run a while: the drain runs from the stop.
		time.Sleep(time.Minute)

		stopAt := time.Now()
		close(stopping)
		if err := stop(); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if took := time.Since(stopAt); took >= opts.Drain {
			t.Errorf("Run returned %v after its context ended, want under %v", took, opts.Drain)
		}
		cut := opts.Drain - opts.Reserve
		for _, n := range []int{2, 3} {
			if e := ends[n]; e.at.Sub(stopAt) != cut || !errors.Is(e.err, context.Canceled) {
				t.Errorf("job %d's context ended %v after the stop with %v, want %v with Canceled", n, e.at.Sub(stopAt),
					e.err, cut)
			}
		}
		all := jobRows(t, s)
		if len(all) != 3 {
			t.Fatalf("%d jobs, want 3", len(all))
		}
		wantRow(t, all[0], "completed", 1)
		// Cut off by the stop, which says nothing of the job: ready again at
		// once, its try not counted, no error kept.
		for _, j := range all[1:] {
			wantRow(t, j, "available", 0)
			if j.errors != "" {
				t.Errorf("job %d (%s) records %s, want no error", j.id, j.args, j.errors)
			}
		}
		if n := len(rec.find(deadlineWarning)); n != 0 {
			t.Errorf("Run warned %d times that jobs were left at the deadline", n)
		}
		// A try the stop cut off says nothing of the job: no retry or
		// failure of it is logged.
		for _, msg := range []string{"job will be tried again", "job marked as failed: it will not be tried again"} {
			if n := len(rec.find(msg)); n != 0 {
				t.Errorf("%d records %q for the tries the stop cut off, want none", n, msg)
			}
		}
	})
}

func TestRunReturnsAtTheDeadline(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		opts := jobs.DefaultOptions()
		running := make(chan struct{}, 1)
		release := make(chan struct{})
		c, rec := newClient(t, s, registry{do: func(context.Context, *river.Job[testArgs]) error {
			running <- struct{}{}
			// Ignores its context.
			<-release
			return nil
		}}, opts, half)
		insert(t, s, c, testArgs{N: 1})
		stop := start(t, c)
		<-running
		// Run has run a while: the deadline runs from the stop.
		time.Sleep(time.Minute)

		stopAt := time.Now()
		if err := stop(); err != nil {
			t.Errorf("Run: %v, want nil at the deadline", err)
		}
		if took := time.Since(stopAt); took != opts.Drain {
			t.Errorf("Run returned %v after its context ended, want the whole drain, %v", took, opts.Drain)
		}
		warnings := rec.find(deadlineWarning)
		if len(warnings) != 1 || warnings[0].level != slog.LevelWarn {
			t.Errorf("Run logged %+v, want one warning", warnings)
		}
		// Left for River's rescuer, as a crash would leave it.
		wantRow(t, onlyRow(t, s), "running", 1)

		// River's goroutines end once the job returns, and the bubble waits
		// for them.
		close(release)
	})
}

func TestRunRefusesSecondCall(t *testing.T) {
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		c, _ := newClient(t, s, registry{}, jobs.DefaultOptions(), half)
		// A Run refused in error would serve until its context ended.
		bounded := func() context.Context {
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			t.Cleanup(cancel)
			return ctx
		}
		stop := start(t, c)
		synctest.Wait()
		if err := c.Run(bounded()); err == nil {
			t.Error("a second Run while the first runs: no error")
		}
		stopped(t, stop)
		if err := c.Run(bounded()); err == nil {
			t.Error("a second Run once the first has returned: no error")
		}
		if err := new(jobs.Client).Run(bounded()); err == nil {
			t.Error("Run of the zero Client: no error")
		}
	})
}

func TestFinishedJobsDeleted(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		opts := jobs.DefaultOptions()
		r := registry{
			do: func(_ context.Context, j *river.Job[testArgs]) error {
				if j.Args.N == 3 {
					panic("cancelled at once, and kept as a failed job is")
				}
				return nil
			},
			once: func(context.Context, *river.Job[onceArgs]) error {
				return errors.New("fails its one attempt")
			},
		}
		// runFor runs a new Client on s for d, and stops it.
		runFor := func(d time.Duration) {
			c, _ := newClient(t, s, r, opts, half)
			stop := start(t, c)
			time.Sleep(d)
			stopped(t, stop)
		}
		states := func() map[string]string {
			got := map[string]string{}
			for _, j := range jobRows(t, s) {
				got[j.kind+" "+j.args] = j.state
			}
			return got
		}
		want := func(when string, w map[string]string) {
			t.Helper()
			got := states()
			if len(got) != len(w) {
				t.Errorf("%s: jobs %v, want %v", when, got, w)
			}
			for k, state := range w {
				if got[k] != state {
					t.Errorf("%s: %s is %q, want %q", when, k, got[k], state)
				}
			}
		}

		c, _ := newClient(t, s, r, opts, half)
		insert(t, s, c, testArgs{N: 1}, onceArgs{N: 2}, testArgs{N: 3})
		finished := time.Now()
		runFor(opts.Poll)
		all := map[string]string{
			`test.job {"n":1}`:  "completed",
			`test.once {"n":2}`: "discarded",
			`test.job {"n":3}`:  "cancelled",
		}
		want("once run", all)

		// River's cleaner runs as River starts and then every 30 s: these
		// runs each span two minutes, around the end of each retention.
		time.Sleep(time.Until(finished.Add(opts.KeepDone - 2*time.Minute)))
		runFor(time.Minute)
		want("a minute before 7 days", all)
		runFor(2 * time.Minute)
		delete(all, `test.job {"n":1}`)
		want("a minute after 7 days", all)

		time.Sleep(time.Until(finished.Add(opts.KeepDead - 2*time.Minute)))
		runFor(time.Minute)
		want("a minute before 30 days", all)
		runFor(2 * time.Minute)
		want("a minute after 30 days", map[string]string{})
	})
}

func TestRiverLogsWarningsOnly(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		// River's reindexer runs at midnight UTC. The bubble's clock starts
		// at midnight, so the first run spans the next.
		time.Sleep(24*time.Hour - time.Minute)
		var logged []logRecord
		for n, runs := range []time.Duration{
			2 * time.Minute, 10 * time.Second, 10 * time.Second, 10 * time.Second,
			10 * time.Second, 10 * time.Second, 10 * time.Second, 10 * time.Second, 10 * time.Second, 10 * time.Second,
			10 * time.Second, 10 * time.Second,
		} {
			// River's elector re-elects itself every 5 s from its start, so each
			// stop comes as it queries the database, as a stop sometimes does.
			c, rec := newClient(t, s, registry{}, jobs.DefaultOptions(), half)
			insert(t, s, c, testArgs{N: n})
			stop := start(t, c)
			time.Sleep(runs)
			stopped(t, stop)
			logged = append(logged, rec.all()...)
		}
		for _, j := range jobRows(t, s) {
			wantRow(t, j, "completed", 1)
		}
		if len(logged) != 0 {
			t.Errorf("clean runs and stops logged %d records: %+v", len(logged), logged)
		}
	})
}
