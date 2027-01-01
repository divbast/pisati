// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/store"
)

// sweepFailed is the message SweepEvery logs a failed sweep with.
const sweepFailed = "sweep did not finish"

// insertExpiring stores a session of user 1, storing the account first
// when it is not there, that expires at expires, and returns its ID's
// hash.
func insertExpiring(t *testing.T, s *store.Store, expires time.Time) []byte {
	t.Helper()
	if count(t, s, `SELECT count(*) FROM users WHERE id = 1`) == 0 {
		addUsers(t, s, 1)
	}
	now := ms(time.Now())
	id, err := insertRawSession(t.Context(), s.Queries(), 1, now, ms(expires))
	if err != nil {
		t.Fatalf("InsertSession: %v", err)
	}
	return id
}

// kept reports whether the session whose ID hashes to id is still stored.
func kept(t *testing.T, s *store.Store, id []byte) bool {
	t.Helper()
	var n int
	if err := s.DB().QueryRowContext(t.Context(), `SELECT count(*) FROM sessions WHERE id_hash = ?`, id).Scan(&n); err != nil {
		t.Fatalf("look for the session: %v", err)
	}
	return n == 1
}

// loggedTo returns a logger that writes JSON to the buffer it returns.
func loggedTo() (*slog.Logger, *logBuffer) {
	logs := &logBuffer{}
	return slog.New(slog.NewJSONHandler(logs, nil)), logs
}

// sweepEvery runs SweepEvery with the sessions' sweep, logging to log,
// until the stop function it returns is called, which cancels its context
// and returns its error.
func sweepEvery(t *testing.T, log *slog.Logger, sessions *app.Sessions, every time.Duration) (stop func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- app.SweepEvery(ctx, log, every, app.Sweep{What: "expired sessions", Run: sessions.Sweep})
	}()
	return func() error {
		cancel()
		return <-done
	}
}

func TestSweepEvery(t *testing.T) {
	t.Parallel()
	t.Run("every interval, the first when one has passed", func(t *testing.T) {
		inBubble(t, func(t *testing.T, s *store.Store) {
			sessions := newSessions(t, s, time.Now, httpsBase)
			log, logs := loggedTo()
			start := time.Now()
			expired := insertExpiring(t, s, start.Add(-time.Millisecond))
			second := insertExpiring(t, s, start.Add(12*time.Minute))
			third := insertExpiring(t, s, start.Add(25*time.Minute))

			stop := sweepEvery(t, log, sessions, 10*time.Minute)
			for _, step := range []struct {
				at       time.Duration
				id       []byte
				name     string
				goneHere bool
			}{
				{0, expired, "the session that had expired before the start", false},
				{10*time.Minute - time.Second, expired, "the session that had expired before the start", false},
				{10 * time.Minute, expired, "the session that had expired before the start", true},
				{19*time.Minute + 59*time.Second, second, "the session expiring at 12 min", false},
				{20 * time.Minute, second, "the session expiring at 12 min", true},
				{29*time.Minute + 59*time.Second, third, "the session expiring at 25 min", false},
				{30 * time.Minute, third, "the session expiring at 25 min", true},
			} {
				time.Sleep(time.Until(start.Add(step.at)))
				synctest.Wait()
				if gone := !kept(t, s, step.id); gone != step.goneHere {
					t.Errorf("at %v: %s deleted: %t, want %t", step.at, step.name, gone, step.goneHere)
				}
			}
			if err := stop(); err != nil {
				t.Errorf("SweepEvery returned %v once its context ended, want nil", err)
			}
			wantLogged(t, logs, sweepFailed, "WARN", 0, "")
		})
	})

	t.Run("a failed sweep is logged, and the next runs on time", func(t *testing.T) {
		inBubble(t, func(t *testing.T, s *store.Store) {
			sessions := newSessions(t, s, time.Now, httpsBase)
			log, logs := loggedTo()
			exec(t, s, `DROP TABLE sessions`)
			start := time.Now()
			stop := sweepEvery(t, log, sessions, 10*time.Minute)
			time.Sleep(time.Until(start.Add(10*time.Minute - time.Second)))
			synctest.Wait()
			wantLogged(t, logs, sweepFailed, "WARN", 0, "")
			time.Sleep(time.Second)
			synctest.Wait()
			wantLogged(t, logs, sweepFailed, "WARN", 1, "")
			if got := logs.String(); !strings.Contains(got, `"sweep":"expired sessions"`) || !strings.Contains(got, `"deleted":0`) {
				t.Errorf("the record does not name the sweep and what it deleted:\n%s", got)
			}
			time.Sleep(10 * time.Minute)
			synctest.Wait()
			wantLogged(t, logs, sweepFailed, "WARN", 2, "")
			if err := stop(); err != nil {
				t.Errorf("SweepEvery returned %v once its context ended, want nil", err)
			}
		})
	})

	t.Run("an ended context sweeps nothing, and logs nothing", func(t *testing.T) {
		inBubble(t, func(t *testing.T, s *store.Store) {
			sessions := newSessions(t, s, time.Now, httpsBase)
			log, logs := loggedTo()
			expired := insertExpiring(t, s, time.Now().Add(-time.Millisecond))
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			sweep := app.Sweep{What: "expired sessions", Run: sessions.Sweep}
			if err := app.SweepEvery(ctx, log, 10*time.Minute, sweep); err != nil {
				t.Errorf("SweepEvery with an ended context returned %v, want nil", err)
			}
			if err := app.SweepNow(ctx, log, sweep); err != nil {
				t.Errorf("SweepNow with an ended context returned %v, want nil", err)
			}
			if !kept(t, s, expired) {
				t.Error("a sweep ran with an ended context")
			}
			wantLogged(t, logs, sweepFailed, "WARN", 0, "")
		})
	})

	t.Run("a bug is refused", func(t *testing.T) {
		inBubble(t, func(t *testing.T, s *store.Store) {
			sessions := newSessions(t, s, time.Now, httpsBase)
			log, logs := loggedTo()
			expired := insertExpiring(t, s, time.Now().Add(-time.Millisecond))
			sweep := app.Sweep{What: "expired sessions", Run: sessions.Sweep}
			for name, call := range map[string]func() error{
				"an interval of 0":    func() error { return app.SweepEvery(t.Context(), log, 0, sweep) },
				"a negative interval": func() error { return app.SweepEvery(t.Context(), log, -time.Minute, sweep) },
				"no logger":           func() error { return app.SweepEvery(t.Context(), nil, time.Minute, sweep) },
				"no sweep":            func() error { return app.SweepEvery(t.Context(), log, time.Minute) },
				"a sweep with no name": func() error {
					return app.SweepEvery(t.Context(), log, time.Minute, sweep, app.Sweep{Run: sessions.Sweep})
				},
				"a sweep with nothing to run": func() error {
					return app.SweepEvery(t.Context(), log, time.Minute, app.Sweep{What: "old rows"}, sweep)
				},
				"SweepNow with no logger": func() error { return app.SweepNow(t.Context(), nil, sweep) },
				"SweepNow with no sweep":  func() error { return app.SweepNow(t.Context(), log) },
				"SweepNow with a sweep with no name": func() error {
					return app.SweepNow(t.Context(), log, sweep, app.Sweep{Run: sessions.Sweep})
				},
			} {
				if err := call(); err == nil {
					t.Errorf("%s returned no error", name)
				}
			}
			if !kept(t, s, expired) {
				t.Error("a refused call deleted a session")
			}
			wantLogged(t, logs, sweepFailed, "WARN", 0, "")
		})
	})
}

func TestSweepNow(t *testing.T) {
	t.Parallel()
	t.Run("each once, in turn, and a failure stops none", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			log, logs := loggedTo()
			var ran []app.SweepName
			sweep := func(name app.SweepName, n int, err error) app.Sweep {
				return app.Sweep{What: name, Run: func(context.Context) (int, error) {
					ran = append(ran, name)
					return n, err
				}}
			}
			sweeps := []app.Sweep{sweep("first", 1, nil), sweep("old rows", 3, errors.New("the table is gone")), sweep("last", 0, nil)}
			if err := app.SweepNow(t.Context(), log, sweeps...); err != nil {
				t.Fatalf("SweepNow: %v", err)
			}
			if want := []app.SweepName{"first", "old rows", "last"}; !slices.Equal(ran, want) {
				t.Errorf("SweepNow ran %v, want %v", ran, want)
			}
			wantLogged(t, logs, sweepFailed, "WARN", 1, "")
			if got := logs.String(); !strings.Contains(got, `"sweep":"old rows"`) || !strings.Contains(got, `"deleted":3`) {
				t.Errorf("the record does not name the sweep and what it deleted before it failed:\n%s", got)
			}

			// SweepEvery's rounds are the same, a minute apart.
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { done <- app.SweepEvery(ctx, log, time.Minute, sweeps...) }()
			time.Sleep(150 * time.Second)
			synctest.Wait()
			cancel()
			if err := <-done; err != nil {
				t.Errorf("SweepEvery returned %v, want nil", err)
			}
			if want := []app.SweepName{"first", "old rows", "last", "first", "old rows", "last", "first", "old rows", "last"}; !slices.Equal(ran, want) {
				t.Errorf("the sweeps ran as %v, want %v", ran, want)
			}
			wantLogged(t, logs, sweepFailed, "WARN", 3, "")
		})
	})

	t.Run("a check that fails says how many it found broken", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			log, logs := loggedTo()
			err := app.SweepNow(t.Context(), log, app.Sweep{
				What: "chains", Counts: app.SweepCountsBroken,
				Run: func(context.Context) (int, error) { return 2, errors.New("the table is gone") },
			})
			if err != nil {
				t.Fatalf("SweepNow: %v", err)
			}
			wantLogged(t, logs, sweepFailed, "WARN", 1, "")
			if got := logs.String(); !strings.Contains(got, `"broken":2`) || strings.Contains(got, `"deleted"`) {
				t.Errorf("the record does not say how many chains the check found broken, and only that:\n%s", got)
			}
		})
	})

	t.Run("a sweep its context ends stops the round", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			log, logs := loggedTo()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			later := false
			err := app.SweepNow(ctx, log,
				app.Sweep{What: "first", Run: func(ctx context.Context) (int, error) {
					cancel()
					return 0, ctx.Err()
				}},
				app.Sweep{What: "later", Run: func(context.Context) (int, error) {
					later = true
					return 0, nil
				}},
			)
			if err != nil {
				t.Errorf("SweepNow returned %v, want nil", err)
			}
			if later {
				t.Error("a sweep started after the context ended")
			}
			wantLogged(t, logs, sweepFailed, "WARN", 0, "")
		})
	})
}
