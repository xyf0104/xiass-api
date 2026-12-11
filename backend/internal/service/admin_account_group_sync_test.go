package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBuildAccountForCreateGroupSync(t *testing.T) {
	enabled := true
	disabled := false
	input := &CreateAccountInput{
		Platform:         PlatformOpenAI,
		Type:             AccountTypeAPIKey,
		GroupSyncEnabled: &enabled,
	}
	account, err := buildAccountForCreate(input, map[string]any{})
	require.NoError(t, err)
	require.Equal(t, true, account.Extra[UpstreamBillingProbeEnabledExtraKey])
	require.Equal(t, true, account.Extra[UpstreamBillingGroupSyncEnabledExtraKey])

	input.ProbeEnabled = &disabled
	_, err = buildAccountForCreate(input, map[string]any{})
	require.ErrorIs(t, err, ErrUpstreamBillingGroupSyncRequiresProbe)
}
