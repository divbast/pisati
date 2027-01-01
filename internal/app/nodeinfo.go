// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/pisati-platform/pisati/internal/activitypub/nodeinfo"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// NodeInfoPath is where NodeInfo's document is served.
const NodeInfoPath = "/nodeinfo/2.1"

// NodeInfo returns the site's NodeInfo document: the software and its
// version, the one protocol, whether sign-up is open and the site's name.
// Its counts are 0 while nodeinfo-usage is off. With it on they are the
// active accounts, those among them who published in the last month and
// in the last six, and the public posts. The document is worked out at
// most once every NodeInfoCache and held in memory, and at once when
// nodeinfo-usage changes. It is *NotFoundError while
// federation is off.
func (d *FedDocs) NodeInfo(ctx context.Context) ([]byte, error) {
	set, err := d.federating(ctx)
	if err != nil {
		return nil, err
	}
	d.nodeMu.Lock()
	defer d.nodeMu.Unlock()
	now := d.clock()
	if d.nodeBody != nil && d.nodeUsage == set.Usage && now.Sub(d.nodeAt) < NodeInfoCache && !now.Before(d.nodeAt) {
		return slices.Clone(d.nodeBody), nil
	}
	body, err := d.nodeInfo(ctx)
	if err != nil {
		return nil, err
	}
	d.nodeBody, d.nodeAt, d.nodeUsage = body, now, set.Usage
	return slices.Clone(body), nil
}

// nodeInfo works the document out.
func (d *FedDocs) nodeInfo(ctx context.Context) ([]byte, error) {
	var set federation.Settings
	var own site.Settings
	var signup account.Settings
	var usage nodeinfo.Usage
	now := d.clock()
	err := d.store.InReadTx(ctx, func(q *storedb.Queries) error {
		var err error
		if set, err = federationIn(ctx, q); err != nil {
			return err
		}
		if own, err = siteSettingsIn(ctx, q); err != nil {
			return err
		}
		if signup, err = settingsIn(ctx, q); err != nil {
			return err
		}
		if set.Usage != site.On {
			return nil
		}
		total, err := q.CountActiveAccounts(ctx)
		if err != nil {
			return fmt.Errorf("the active accounts cannot be counted: %w", err)
		}
		month, err := q.CountPostingAccountsSince(ctx, sql.NullInt64{Int64: now.AddDate(0, -1, 0).UnixMilli(), Valid: true})
		if err != nil {
			return fmt.Errorf("the accounts active this month cannot be counted: %w", err)
		}
		half, err := q.CountPostingAccountsSince(ctx, sql.NullInt64{Int64: now.AddDate(0, -6, 0).UnixMilli(), Valid: true})
		if err != nil {
			return fmt.Errorf("the accounts active this half year cannot be counted: %w", err)
		}
		posts, err := q.CountPublicPosts(ctx)
		if err != nil {
			return fmt.Errorf("the public posts cannot be counted: %w", err)
		}
		usage = nodeinfo.Usage{
			Users:      nodeinfo.Users{Total: int(total), ActiveMonth: int(month), ActiveHalfyear: int(half)},
			LocalPosts: int(posts),
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	body, err := nodeinfo.Encode(nodeinfo.Document{
		Software:          nodeinfo.Software{Name: "pisati", Version: d.version},
		Protocols:         []string{"activitypub"},
		Services:          nodeinfo.Services{Inbound: []string{}, Outbound: []string{}},
		OpenRegistrations: site.SignUpOpen(d.mode, signup.Signup) != account.SignupClosed,
		Usage:             usage,
		NodeName:          own.Name.String(),
	})
	if err != nil {
		return nil, fmt.Errorf("the NodeInfo document cannot be written: %w", err)
	}
	return body, nil
}

// NodeInfoDiscovery returns the document served at /.well-known/nodeinfo,
// which links to NodeInfo's. It is *NotFoundError while federation is off.
func (d *FedDocs) NodeInfoDiscovery(ctx context.Context) ([]byte, error) {
	if _, err := d.federating(ctx); err != nil {
		return nil, err
	}
	body, err := nodeinfo.Discovery(d.base.String() + NodeInfoPath)
	if err != nil {
		return nil, fmt.Errorf("the NodeInfo discovery document cannot be written: %w", err)
	}
	return body, nil
}
