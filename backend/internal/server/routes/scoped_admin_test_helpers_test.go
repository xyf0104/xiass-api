//go:build unit

package routes

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type scopedRouteKeys struct {
	service.ScopedAdminKeyRepository
	item *service.ScopedAdminKey
}

func (r *scopedRouteKeys) InsertScopedAdminKey(_ context.Context, item *service.ScopedAdminKey) error {
	r.item = item
	return nil
}

func (r *scopedRouteKeys) GetScopedAdminKey(context.Context, string) (*service.ScopedAdminKey, error) {
	return r.item, nil
}

func (r *scopedRouteKeys) TouchScopedAdminKey(context.Context, string, string, time.Time, string, time.Time) error {
	return nil
}

type scopedRouteUsers struct{ service.UserRepository }

func (*scopedRouteUsers) GetByID(context.Context, int64) (*service.User, error) {
	return &service.User{ID: 9, Role: service.RoleAdmin, Status: service.StatusActive}, nil
}

func (*scopedRouteUsers) GetUserAvatar(context.Context, int64) (*service.UserAvatar, error) {
	return nil, nil
}
