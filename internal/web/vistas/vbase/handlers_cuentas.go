package vbase

import (
	"net/url"
)

func Escape(s string) string { return url.PathEscape(s) }
