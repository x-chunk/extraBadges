package httpx

import (
	"net/http"
	"strings"
)

// NotModified reports whether If-None-Match lists etag, which is quoted.
func NotModified(r *http.Request, etag string) bool {
	for _, header := range r.Header.Values("If-None-Match") {
		for tag := range strings.SplitSeq(header, ",") {
			tag = strings.TrimSpace(tag)
			// Proxies that compress a response mark its tag as weak.
			if tag == "*" || strings.TrimPrefix(tag, "W/") == etag {
				return true
			}
		}
	}
	return false
}
