package service

import "bytes"

func JSONMayEscapePlainASCII(body []byte) bool {
	for i := 0; ; {
		j := bytes.IndexByte(body[i:], '\\')
		if j < 0 {
			return false
		}
		next := i + j + 1
		if next >= len(body) {
			return true
		}
		if body[next] != 'u' {
			i = next + 1
			continue
		}
		if next+5 > len(body) {
			return true
		}
		r, ok := parseJSONHex4(body[next+1 : next+5])
		if !ok || jsonEscapeHidesPlainASCII(r) {
			return true
		}
		i = next + 5
	}
}

func parseJSONHex4(b []byte) (rune, bool) {
	var r rune
	for _, c := range b {
		switch {
		case c >= '0' && c <= '9':
			r = r<<4 | rune(c-'0')
		case c >= 'a' && c <= 'f':
			r = r<<4 | rune(c-'a'+10)
		case c >= 'A' && c <= 'F':
			r = r<<4 | rune(c-'A'+10)
		default:
			return 0, false
		}
	}
	return r, true
}

func jsonEscapeHidesPlainASCII(r rune) bool {
	if r < 0x20 || r >= 0x7f {
		return false
	}
	switch r {
	case '"', '\\', '<', '>', '&', '\'':
		return false
	}
	return true
}
