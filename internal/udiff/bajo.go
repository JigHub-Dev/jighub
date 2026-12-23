package udiff

import (
	"strings"

	"jighub/internal/jigd"
)

// Under son los archivos del diff que están en rel, sea un archivo o una carpeta; también los que salen de ahí al
// renombrarse. Sin rel, todos.
func Under(files []jigd.FileDiff, rel string) []jigd.FileDiff {
	if rel == "" {
		return files
	}
	out := []jigd.FileDiff{}
	for _, f := range files {
		if f.Path == rel || f.OldPath == rel || strings.HasPrefix(f.Path, rel+"/") || strings.HasPrefix(f.OldPath, rel+"/") {
			out = append(out, f)
		}
	}
	return out
}
