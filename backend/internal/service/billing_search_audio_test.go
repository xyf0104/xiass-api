package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestInflightSearchAndAudioPricing(t *testing.T) {
	s := &BillingService{}
	search, realtime, tts, stt, zero := 10.0, 0.10, 15.0, 0.50, 0.0
	key := &APIKey{Group: &Group{
		SearchPricePer1k:             &search,
		AudioRealtimePricePerMin:     &realtime,
		AudioTTSPricePerMillionChars: &tts,
		AudioSTTPricePerHour:         &stt,
	}}

	require.InDelta(t, 0.025, s.CalculateSearchCost(5, nil, 1).ActualCost, 1e-9)
	require.InDelta(t, 1.5, s.CalculateSearchCost(100, groupSearchPricePer1kFromAPIKey(key), 1.5).ActualCost, 1e-9)
	require.Zero(t, s.CalculateSearchCost(5, &zero, 1).ActualCost)
	require.Zero(t, s.CalculateSearchCost(5, nil, -1).ActualCost)

	cfg := groupAudioPriceConfigFromAPIKey(key)
	require.InDelta(t, 0.2, s.CalculateAudioCost("realtime", 2, cfg, 1).ActualCost, 1e-9)
	require.InDelta(t, 1.5, s.CalculateAudioCost("TTS", 0.1, cfg, 1).ActualCost, 1e-9)
	require.InDelta(t, 0.25, s.CalculateAudioCost("stt", 0.5, cfg, 1).ActualCost, 1e-9)
	require.InDelta(t, 0.05, s.CalculateAudioCost("realtime", 1, nil, 1).ActualCost, 1e-9)
	require.Zero(t, s.CalculateAudioCost("realtime", 1, &audioPriceConfig{RealtimePerMin: &zero}, 1).ActualCost)
	require.Zero(t, s.CalculateAudioCost("unknown", 1, cfg, 1).ActualCost)
	require.Nil(t, groupSearchPricePer1kFromAPIKey(nil))
	require.Nil(t, groupAudioPriceConfigFromAPIKey(nil))
}
