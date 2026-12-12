package benchmark

import (
	"strings"
	"testing"
)

func TestWrapPreviewSVG(t *testing.T) {
	const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><script><![CDATA[if (1 < 2 && true) {}]]></script></svg>`
	if got := WrapPreviewSVG("\ufeff\n<?xml version=\"1.0\"?>\n<!-- start -->" + svg + "<!-- end -->"); got != svgPreviewHead+svg+svgPreviewTail {
		t.Fatalf("SVG source changed: %q", got)
	}
	if got := WrapPreviewSVG(`<svg/>`); got != svgPreviewHead+`<svg/>`+svgPreviewTail {
		t.Fatalf("self-closing SVG: %q", got)
	}
	for _, source := range []string{
		`<svg><g></svg>`, `<svg><g/>`, `<svg/><svg/>`, `<svg/>Explanation`, `<html></html>`,
		`<svg xmlns="https://example.test/"/>`, `<!DOCTYPE svg><svg/>`, "<svg>\x00</svg>",
		`<svg>` + strings.Repeat("x", MaxHTMLBytes) + `</svg>`,
	} {
		if WrapPreviewSVG(source) != "" {
			t.Fatalf("accepted invalid or oversized SVG (%d bytes)", len(source))
		}
	}
}
