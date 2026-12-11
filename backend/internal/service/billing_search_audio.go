package service

import "strings"

const (
	defaultSearchPricePer1k             = 5.0
	defaultAudioRealtimePricePerMin     = 0.05
	defaultAudioTTSPricePerMillionChars = 15.0
	defaultAudioSTTPricePerHour         = 0.10
)

// CalculateSearchCost bills search and tool calls per thousand invocations.
func (s *BillingService) CalculateSearchCost(numCalls int, groupPricePer1k *float64, rateMultiplier float64) *CostBreakdown {
	if numCalls <= 0 {
		return &CostBreakdown{}
	}
	price := defaultSearchPricePer1k
	if groupPricePer1k != nil {
		price = *groupPricePer1k
	}
	if price <= 0 {
		return &CostBreakdown{}
	}
	if rateMultiplier < 0 {
		rateMultiplier = 0
	}
	total := price * float64(numCalls) / 1000
	return &CostBreakdown{TotalCost: total, ActualCost: total * rateMultiplier, BillingMode: string(BillingModePerRequest)}
}

type audioPriceConfig struct {
	RealtimePerMin *float64
	TTSPerMChars   *float64
	STTPerHour     *float64
}

// CalculateAudioCost bills realtime minutes, millions of TTS characters, or STT hours.
func (s *BillingService) CalculateAudioCost(mode string, units float64, groupConfig *audioPriceConfig, rateMultiplier float64) *CostBreakdown {
	if units <= 0 {
		return &CostBreakdown{}
	}
	var price float64
	switch strings.ToLower(mode) {
	case "realtime":
		price = defaultAudioRealtimePricePerMin
		if groupConfig != nil && groupConfig.RealtimePerMin != nil {
			price = *groupConfig.RealtimePerMin
		}
	case "tts":
		price = defaultAudioTTSPricePerMillionChars
		if groupConfig != nil && groupConfig.TTSPerMChars != nil {
			price = *groupConfig.TTSPerMChars
		}
	case "stt":
		price = defaultAudioSTTPricePerHour
		if groupConfig != nil && groupConfig.STTPerHour != nil {
			price = *groupConfig.STTPerHour
		}
	default:
		return &CostBreakdown{}
	}
	if price <= 0 {
		return &CostBreakdown{}
	}
	if rateMultiplier < 0 {
		rateMultiplier = 0
	}
	total := price * units
	return &CostBreakdown{TotalCost: total, ActualCost: total * rateMultiplier, BillingMode: string(BillingModePerRequest)}
}

func groupSearchPricePer1kFromAPIKey(apiKey *APIKey) *float64 {
	if apiKey == nil || apiKey.Group == nil {
		return nil
	}
	return apiKey.Group.SearchPricePer1k
}

func groupAudioPriceConfigFromAPIKey(apiKey *APIKey) *audioPriceConfig {
	if apiKey == nil || apiKey.Group == nil {
		return nil
	}
	group := apiKey.Group
	return &audioPriceConfig{
		RealtimePerMin: group.AudioRealtimePricePerMin,
		TTSPerMChars:   group.AudioTTSPricePerMillionChars,
		STTPerHour:     group.AudioSTTPricePerHour,
	}
}
