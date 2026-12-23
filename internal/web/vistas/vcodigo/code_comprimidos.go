package vcodigo

import (
	"path"
	"strings"
)

// archiveFormat es «zip», «tar», «targz» o «» según el nombre.
func ArchiveFormat(rel string) string {
	name := strings.ToLower(path.Base(rel))
	switch {
	case strings.HasSuffix(name, ".tar.gz"), strings.HasSuffix(name, ".tgz"), strings.HasSuffix(name, ".crate"):
		return "targz"
	case strings.HasSuffix(name, ".tar"):
		return "tar"
	}
	switch path.Ext(name) {
	case ".zip", ".jar", ".war", ".whl", ".nupkg", ".vsix":
		return "zip"
	}
	return ""
}
