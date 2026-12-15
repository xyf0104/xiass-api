package service

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/patrickmn/go-cache"
	"golang.org/x/sync/singleflight"
)

// Share only the outcome of a quota read, never account data or permissions.
type PoolQuotaRefresher struct {
	refresh func(context.Context, int64) bool
	slots   chan struct{}
	flight  singleflight.Group
	recent  *cache.Cache
}

func NewPoolQuotaRefresher(quota *OpenAIQuotaService) *PoolQuotaRefresher {
	return &PoolQuotaRefresher{
		refresh: quota.refreshPoolWindows,
		slots:   make(chan struct{}, 4),
		recent:  cache.New(15*time.Second, time.Minute),
	}
}

func (s *OpenAIQuotaService) refreshPoolWindows(ctx context.Context, id int64) bool {
	usage, err := s.queryUsage(ctx, id, quotaQueryOptions{})
	if err != nil || usage == nil || usage.requestIdentity == nil || usage.requestIdentity.target == nil || usage.requestIdentity.target.IsShadow() {
		return false
	}
	updates := poolQuotaUpdates(usage.RateLimit, usage.requestIdentity.observedAt)
	if len(updates) == 0 {
		return false
	}
	applied, err := persistBoundOpenAIQuotaSnapshot(ctx, s.accountRepo, id, usage.requestIdentity, updates)
	return err == nil && applied
}

// A response with missing percentages or a partial weekly window must not
// erase the last known quota. Order varies by plan; the duration identifies it.
func poolQuotaUpdates(limits *OpenAIRateLimit, observed time.Time) map[string]any {
	if limits == nil || observed.IsZero() {
		return nil
	}
	snapshot := &OpenAICodexUsageSnapshot{UpdatedAt: observed.UTC().Format(time.RFC3339Nano)}
	var hasWeek, hasFiveHour bool
	for index, w := range []*OpenAIRateLimitWindow{limits.PrimaryWindow, limits.SecondaryWindow} {
		if w == nil {
			continue
		}
		if !validOpenAIResetWindow(w) {
			return nil
		}
		if w.LimitWindowSeconds == 0 && w.ResetAfterSeconds == 0 && w.UsedPercent == 0 && w.ResetAt <= observed.Unix() {
			continue
		}
		switch {
		case w.LimitWindowSeconds == 5*3600 && !hasFiveHour:
			hasFiveHour = true
		case w.LimitWindowSeconds == 7*24*3600 && !hasWeek:
			hasWeek = true
		default:
			return nil
		}
		minutes := int(w.LimitWindowSeconds / 60)
		seconds := int(w.ResetAfterSeconds)
		if w.ResetAt > 0 {
			seconds = int(w.ResetAt - observed.Unix())
		}
		var reset *int
		if seconds > 0 && seconds <= int(w.LimitWindowSeconds)+60 {
			reset = &seconds
		} else if seconds != 0 || w.UsedPercent != 0 {
			return nil
		}
		if index == 0 {
			snapshot.PrimaryWindowMinutes, snapshot.PrimaryUsedPercent, snapshot.PrimaryResetAfterSeconds = &minutes, &w.UsedPercent, reset
		} else {
			snapshot.SecondaryWindowMinutes, snapshot.SecondaryUsedPercent, snapshot.SecondaryResetAfterSeconds = &minutes, &w.UsedPercent, reset
		}
	}
	if !hasWeek {
		return nil
	}
	return buildCodexUsageExtraUpdates(snapshot, observed)
}

func (p *PoolQuotaRefresher) refreshOne(ctx context.Context, id int64) string {
	key := strconv.FormatInt(id, 10)
	result, _, _ := p.flight.Do(key, func() (any, error) {
		if recent, ok := p.recent.Get(key); ok {
			return recent, nil
		}
		call, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		if !p.refresh(call, id) {
			if ctx.Err() == nil {
				p.recent.Set(key, "failed", 5*time.Second)
			}
			return "failed", nil
		}
		p.recent.SetDefault(key, "recent")
		return "updated", nil
	})
	status, ok := result.(string)
	if !ok {
		return "failed"
	}
	return status
}

func (s *UserService) RefreshPoolViewMembers(ctx context.Context, userID, scopeID int64, settings OpsOpenAIAccountQuotaAutoPauseSettings, p *PoolQuotaRefresher) ([]PoolViewMember, error) {
	if p == nil {
		return nil, ErrAccountPoolUnavailable
	}
	before, err := s.PoolViewMembers(ctx, userID, scopeID, settings)
	if err != nil {
		return nil, err
	}
	batch, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i := range before {
		row := &before[i]
		if !row.Refreshable {
			continue
		}
		row.RefreshResult = "failed"
		if batch.Err() != nil {
			continue
		}
		select {
		case p.slots <- struct{}{}:
			wg.Go(func() {
				defer func() { <-p.slots }()
				row.RefreshResult = p.refreshOne(batch, row.ID)
			})
		case <-batch.Done():
		}
	}
	wg.Wait()
	// The grant, role, and pool membership could have changed during network I/O.
	after, err := s.PoolViewMembers(ctx, userID, scopeID, settings)
	if err != nil {
		return nil, err
	}
	results := make(map[int64]string, len(before))
	for _, row := range before {
		results[row.ID] = row.RefreshResult
	}
	for i := range after {
		if after[i].Refreshable {
			after[i].RefreshResult = results[after[i].ID]
		}
	}
	return after, nil
}
