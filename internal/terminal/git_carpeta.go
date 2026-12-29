package terminal

import (
	"os"
	"path/filepath"
)

// argumentosGit son los argumentos con los que git hace args en dir. Un repositorio desnudo se nombra (--git-dir): con
// safe.bareRepository=explicit, que Git 3 trae puesto, git ya no lo toma de la carpeta. Solo se nombra el que es tuyo:
// nombrarlo también se salta la comprobación de dueño de git.
func argumentosGit(dir string, args ...string) []string {
	v := []string{"-C", dir}
	if esDesnudo(dir) && esPropia(dir) {
		v = append(v, "--git-dir=.")
	}
	return append(v, args...)
}

// esDesnudo dice si dir es por sí misma un repositorio sin archivos de trabajo (una carpeta «.git» no cuenta: git la toma).
func esDesnudo(dir string) bool {
	if filepath.Base(dir) == ".git" {
		return false
	}
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
		return false
	}
	head, err := os.Stat(filepath.Join(dir, "HEAD"))
	if err != nil || head.IsDir() {
		return false
	}
	objects, err := os.Stat(filepath.Join(dir, "objects"))
	return err == nil && objects.IsDir()
}
