package vcodigo

import (
	"net/url"
)

func relSBOMHref(projBase, tag, format string) string {
	return projBase + "/dependencias/sbom?version=" + url.QueryEscape(tag) + "&formato=" + format
}
