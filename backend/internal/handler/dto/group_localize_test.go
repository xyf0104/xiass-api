package dto

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestUsageLogLocalizedPreservesXIASSMultiGroupSupport(t *testing.T) {
	group := &service.Group{
		ID: 7, Name: "original", Description: "original description",
		I18n: service.GroupI18n{
			"en": {Name: "localized", Description: "localized description"},
		},
	}
	usage := &UsageLog{
		Group: GroupFromService(group),
		APIKey: &APIKey{
			Group:  GroupFromService(group),
			Groups: []*Group{GroupFromService(group), nil},
		},
		Subscription: &UserSubscription{Group: GroupFromService(group)},
	}

	require.Same(t, usage, usage.Localized("en-US,zh;q=0.5"))
	for _, localized := range []*Group{usage.Group, usage.APIKey.Group, usage.APIKey.Groups[0], usage.Subscription.Group} {
		require.Equal(t, "localized", localized.Name)
		require.Equal(t, "localized description", localized.Description)
		require.Nil(t, localized.I18n)
	}
	require.Equal(t, "original", group.Name)
	require.NotEmpty(t, GroupFromServiceAdmin(group).I18n)

	require.Nil(t, (*UsageLog)(nil).Localized("en"))
	require.Same(t, usage, usage.Localized("en"))
}
