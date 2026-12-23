package vcodigo

import (
	"net/url"
	"strings"
)

// feedHref es el feed del tronco de una ruta ("" es todo).
func feedHref(base, rel string) string {
	if rel = strings.Trim(rel, "/"); rel == "" {
		return base + "/tronco.atom"
	}
	return base + "/tronco.atom?ruta=" + url.QueryEscape(rel)
}
