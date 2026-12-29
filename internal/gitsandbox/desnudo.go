package gitsandbox

import (
	"os"
	"path/filepath"
)

// inRepo son las opciones con las que git trabaja en repo. Un repositorio desnudo se nombra (--git-dir): con
// safe.bareRepository=explicit, que Git 3 trae puesto, git ya no lo toma de la carpeta. Estos repositorios son de jighub.
func inRepo(repo string) []string {
	v := []string{"-C", repo}
	if _, err := os.Lstat(filepath.Join(repo, ".git")); err != nil && filepath.Base(repo) != ".git" {
		if head, err := os.Stat(filepath.Join(repo, "HEAD")); err == nil && !head.IsDir() {
			v = append(v, "--git-dir=.")
		}
	}
	return v
}
