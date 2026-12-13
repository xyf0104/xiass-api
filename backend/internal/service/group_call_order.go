package service

import (
	"context"
	"sort"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// account_call_order keeps the existing positive account IDs. A negative entry
// represents a single tier for pool -id, never an additional source of accounts.
type groupCallOrderRanks struct {
	accounts map[int64]int
	pools    map[string]int
}

func (r groupCallOrderRanks) size() int { return len(r.accounts) + len(r.pools) }

func groupCallRanks(order []int64) groupCallOrderRanks {
	var ranks groupCallOrderRanks
	for _, id := range order {
		if id > 0 {
			if ranks.accounts == nil {
				ranks.accounts = make(map[int64]int, len(order))
			}
			if _, ok := ranks.accounts[id]; !ok {
				ranks.accounts[id] = ranks.size()
			}
		} else if id < 0 && -id > 0 {
			if ranks.pools == nil {
				ranks.pools = make(map[string]int)
			}
			key := strconv.FormatInt(-id, 10)
			if _, ok := ranks.pools[key]; !ok {
				ranks.pools[key] = ranks.size()
			}
		}
	}
	return ranks
}

func (r groupCallOrderRanks) rank(a *Account) int {
	if a != nil {
		// A previously ranked account can join a ranked pool after the group was saved.
		if len(r.pools) != 0 {
			if rank, ok := r.pools[strings.TrimSpace(a.GetExtraString(AccountPoolExtraKey))]; ok {
				return rank
			}
		}
		if rank, ok := r.accounts[a.ID]; ok {
			return rank
		}
	}
	return r.size()
}

func (s *adminServiceImpl) validateGroupCallOrder(ctx context.Context, groupID int64, order []int64) error {
	if len(order) == 0 {
		return nil
	}
	members, err := s.groupRepo.GetAccountIDsByGroupIDs(ctx, []int64{groupID})
	if err != nil {
		return err
	}
	available := make(map[int64]bool, len(members))
	for _, id := range members {
		available[id] = true
	}
	ranks := groupCallRanks(order)
	if len(ranks.pools) > 0 {
		pools, err := s.ListAccountPools(ctx)
		if err != nil {
			return err
		}
		for _, pool := range pools {
			if _, selected := ranks.pools[strconv.FormatInt(pool.ID, 10)]; !selected {
				continue
			}
			for _, id := range pool.AccountIDs {
				if available[id] {
					available[-pool.ID] = true
					delete(available, id) // never save a member twice, individually and in a pool
				}
			}
		}
	}
	for _, id := range order {
		if !available[id] {
			return infraerrors.BadRequest("INVALID_ACCOUNT_CALL_ORDER", "call order must contain distinct accounts or non-empty pools belonging to this group")
		}
		delete(available, id)
	}
	return nil
}

// The generic schedulers compare account.Priority. Project ranks onto a request-local
// copy only; unranked members retain their normal priority relative to one another.
func groupOrderedCandidates(ctx context.Context, groupID *int64, accounts []Account, repo GroupRepository) []Account {
	if groupID == nil || len(accounts) < 2 {
		return accounts
	}
	g, _ := ctx.Value(ctxkey.Group).(*Group)
	if g == nil || g.ID != *groupID {
		if repo == nil {
			return accounts
		}
		g, _ = repo.GetByIDLite(ctx, *groupID)
	}
	if g == nil || len(g.AccountCallOrder) == 0 {
		return accounts
	}
	ranks := groupCallRanks(g.AccountCallOrder)
	var unranked []int
	for i := range accounts {
		if ranks.rank(&accounts[i]) == ranks.size() {
			unranked = append(unranked, accounts[i].Priority)
		}
	}
	sort.Ints(unranked)
	out := append([]Account(nil), accounts...)
	for i := range out {
		if rank := ranks.rank(&out[i]); rank < ranks.size() {
			out[i].Priority = rank
		} else {
			out[i].Priority = ranks.size() + sort.SearchInts(unranked, out[i].Priority)
		}
	}
	return out
}
