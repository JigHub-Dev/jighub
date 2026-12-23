package usos

import (
	"path"
	"strings"
)

// nearest es el manifiesto de la carpeta más cercana por encima de file.
func nearest[T any](file string, list []T, at func(T) string) (best T, found bool) {
	deep := -1
	for _, m := range list {
		dir := path.Dir(at(m))
		if dir == "." {
			dir = ""
		}
		if dir != "" && !strings.HasPrefix(file, dir+"/") {
			continue
		}
		if len(dir) > deep {
			best, found, deep = m, true, len(dir)
		}
	}
	return best, found
}

// relDir es dir relativo a base ("" si es la misma). dir cuelga de base.
func relDir(base, dir string) string {
	if base == "." {
		base = ""
	}
	if dir == "." {
		dir = ""
	}
	if base == "" {
		return dir
	}
	return strings.TrimPrefix(strings.TrimPrefix(dir, base), "/")
}
