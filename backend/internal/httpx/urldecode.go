package httpx

import "net/url"

func urlDecode(s string) (string, error) { return url.PathUnescape(s) }
