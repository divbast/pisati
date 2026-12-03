// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/divbast/pisati/internal/core/blog"
	"github.com/divbast/pisati/internal/core/render"
	"github.com/divbast/pisati/internal/store/storedb"
)

// Blogs returns the site's settings for blogs, as the database holds them
// now: how many an account may have, and the visibility a new one starts
// with. A value the database holds that this Pisati does not write is an
// error.
func (s *Settings) Blogs(ctx context.Context) (blog.SiteSettings, error) {
	if err := s.Made(); err != nil {
		return blog.SiteSettings{}, err
	}
	return blogSettingsIn(ctx, s.store.Queries())
}

// blogSettingsIn reads the site's settings for blogs through q.
func blogSettingsIn(ctx context.Context, q *storedb.Queries) (blog.SiteSettings, error) {
	row, err := q.SiteSettings(ctx)
	if err != nil {
		return blog.SiteSettings{}, fmt.Errorf("the site's settings cannot be read from the database: %w", err)
	}
	per, err := blog.ParsePerAccount(strconv.FormatInt(row.BlogsPerAccount, 10))
	if err != nil {
		return blog.SiteSettings{}, fmt.Errorf("the site's settings in the database cannot be read: %w", err)
	}
	v, ok := blog.ParseDefaultVisibility(row.DefaultVisibility)
	if !ok {
		return blog.SiteSettings{}, errors.New("the site's settings in the database cannot be read: the default " +
			"visibility is not one this Pisati writes")
	}
	return blog.SiteSettings{PerAccount: per, DefaultVisibility: v}, nil
}

// ChangeBlogs reads the site's settings for blogs, has change change
// them, and saves them, all in one write transaction, as Change does for
// the other settings, and returns the settings saved. An error change
// returns is returned as it is, and changes nothing; so does a default
// visibility change leaves that blog.ParseDefaultVisibility refuses,
// password among them, which is a bug.
func (s *Settings) ChangeBlogs(ctx context.Context, change func(*blog.SiteSettings) error) (blog.SiteSettings, error) {
	if err := s.Made(); err != nil {
		return blog.SiteSettings{}, err
	}
	var saved blog.SiteSettings
	err := inTx(ctx, s.store, func(q *storedb.Queries, _ *opLog) error {
		set, err := blogSettingsIn(ctx, q)
		if err != nil {
			return err
		}
		if err := change(&set); err != nil {
			return err
		}
		v := set.DefaultVisibility.String()
		if _, ok := blog.ParseDefaultVisibility(v); !ok {
			return fmt.Errorf("app.Settings was given a default visibility that no new blog may start with, %s", bug)
		}
		n, err := q.SetBlogSiteSettings(ctx, storedb.SetBlogSiteSettingsParams{
			BlogsPerAccount: int64(set.PerAccount.Count()), DefaultVisibility: v,
		})
		if err != nil {
			return fmt.Errorf("the site's settings cannot be saved in the database: %w", err)
		}
		if n != 1 {
			return errors.New("the site's settings cannot be saved, as the database has no row for them: the " +
				"database's schema is damaged; restore a backup with pisati restore")
		}
		saved = set
		return nil
	})
	if err != nil {
		return blog.SiteSettings{}, err
	}
	return saved, nil
}

// EmbedHosts returns the hosts a safe-set post may embed frames and media
// from, as the database holds them now.
func (s *Settings) EmbedHosts(ctx context.Context) (render.EmbedHosts, error) {
	if err := s.Made(); err != nil {
		return render.EmbedHosts{}, err
	}
	return loadEmbeds(ctx, s.store.Queries())
}

// AddEmbedHost adds h to the embed hosts, and queues through j, in the
// same transaction, the job that draws again every render the list is an
// input of (RerenderEmbeds). It returns the list saved, and whether it
// changed: a host the list holds already changes nothing, and queues
// nothing. A list that holds render.MaxEmbedHosts hosts already is a
// *Conflict wrapping render.ErrTooManyEmbedHosts, and changes nothing.
func (s *Settings) AddEmbedHost(ctx context.Context, j Jobs, h render.EmbedHost) (render.EmbedHosts, bool, error) {
	return s.changeEmbeds(ctx, j, h, func(q *storedb.Queries) (int64, error) {
		return q.AddEmbedHost(ctx, h.String())
	})
}

// RemoveEmbedHost removes h from the embed hosts, and queues the job as
// AddEmbedHost does. It returns the list saved, and whether it changed: a
// host the list does not hold changes nothing, and queues nothing.
func (s *Settings) RemoveEmbedHost(ctx context.Context, j Jobs, h render.EmbedHost) (render.EmbedHosts, bool, error) {
	return s.changeEmbeds(ctx, j, h, func(q *storedb.Queries) (int64, error) {
		return q.RemoveEmbedHost(ctx, h.String())
	})
}

// changeEmbeds runs change, which adds or removes h and says how many
// rows it changed, in one write transaction, and queues the job when it
// changed one: see AddEmbedHost.
func (s *Settings) changeEmbeds(ctx context.Context, j Jobs, h render.EmbedHost,
	change func(*storedb.Queries) (int64, error),
) (render.EmbedHosts, bool, error) {
	if err := s.Made(); err != nil {
		return render.EmbedHosts{}, false, err
	}
	if h == (render.EmbedHost{}) {
		return render.EmbedHosts{}, false, fmt.Errorf("app.Settings was given no embed host, %s", bug)
	}
	var saved render.EmbedHosts
	changed := false
	err := inSQLTx(ctx, s.store, func(tx *sql.Tx, q *storedb.Queries, _ *opLog) error {
		n, err := change(q)
		if err != nil {
			return fmt.Errorf("the embed hosts cannot be changed in the database: %w", err)
		}
		list, err := q.EmbedHosts(ctx)
		if err != nil {
			return fmt.Errorf("the embed hosts cannot be read from the database: %w", err)
		}
		if len(list) > render.MaxEmbedHosts {
			return fmt.Errorf("%w: %w", &Conflict{}, render.ErrTooManyEmbedHosts)
		}
		if saved, err = loadEmbeds(ctx, q); err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		changed = true
		return queueRerender(ctx, tx, j, RerenderArgs{Scope: RerenderEmbeds})
	})
	if err != nil {
		return render.EmbedHosts{}, false, err
	}
	return saved, changed, nil
}
