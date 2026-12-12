package benchmark

import (
	"encoding/xml"
	"io"
	"strings"
	"unicode/utf8"
)

const svgPreviewHead = `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><style>html,body{margin:0;width:100%;height:100%;overflow:hidden}body>svg{display:block;width:100%;height:100%}</style></head><body>`
const svgPreviewTail = `</body></html>`

// WrapPreviewSVG keeps the original scene in the same sandboxed HTML preview
// as generated pages. Require a single well-formed SVG root before wrapping.
func WrapPreviewSVG(source string) string {
	source = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(source), "\ufeff"))
	if !utf8.ValidString(source) || len(source) > MaxHTMLBytes {
		return ""
	}
	decoder := xml.NewDecoder(strings.NewReader(source))
	start, end, depth := -1, 0, 0
	for {
		offset := int(decoder.InputOffset())
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return ""
		}
		switch value := token.(type) {
		case xml.StartElement:
			if depth == 0 {
				if start >= 0 || value.Name.Local != "svg" || !strings.HasPrefix(source[offset:], "<svg") ||
					(value.Name.Space != "" && value.Name.Space != "http://www.w3.org/2000/svg") {
					return ""
				}
				start = offset
			}
			depth++
		case xml.EndElement:
			depth--
			if depth == 0 {
				end = int(decoder.InputOffset())
			}
		case xml.CharData:
			if depth == 0 && strings.TrimSpace(string(value)) != "" {
				return ""
			}
		case xml.Directive:
			return ""
		}
	}
	if start < 0 || end <= start || depth != 0 {
		return ""
	}
	return svgPreviewHead + source[start:end] + svgPreviewTail
}
