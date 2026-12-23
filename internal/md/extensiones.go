package md

import (
	"path"
	"strings"
)

// IsFile dice si un archivo se lee como markdown por su extensión, como en GitHub. La web, la API y MCP preguntan aquí: lo que
// la web enseña pintado es lo mismo de lo que a un agente se le quita lo que no se ve.
func IsFile(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".markdown", ".mdown", ".mdwn", ".mkd", ".mkdn", ".mkdown", ".mdx", ".rmd", ".qmd":
		return true
	}
	return false
}
