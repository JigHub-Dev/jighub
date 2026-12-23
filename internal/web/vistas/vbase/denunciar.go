package vbase

import (
	"net/url"
)

// reportHref es el enlace para reportar la página path.
func ReportHref(path string) string { return "/reportar?direccion=" + url.QueryEscape(path) }
