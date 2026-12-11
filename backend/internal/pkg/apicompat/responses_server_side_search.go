package apicompat

import "strings"

// IsServerSideSearchCall identifies xAI search calls executed by the upstream.
func IsServerSideSearchCall(itemType, callID string) bool {
	return itemType == "custom_tool_call" && (strings.HasPrefix(callID, "xs_") || strings.HasPrefix(callID, "as_"))
}
