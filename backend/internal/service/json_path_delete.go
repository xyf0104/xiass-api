package service

import "github.com/tidwall/sjson"

// deleteJSONPathIfPresent avoids copying the body when the path is absent.
// Paths must use the simple syntax shared by gjson and sjson.
func deleteJSONPathIfPresent(body []byte, path string) ([]byte, error) {
	if !parseRawJSONView(body).Get(path).Exists() {
		return body, nil
	}
	return sjson.DeleteBytes(body, path)
}
