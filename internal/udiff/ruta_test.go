package udiff

import (
	"errors"
	"testing"
)

// Un nombre con caracteres invisibles o que invierten la lectura se hace pasar por otro (U+202E: «gpj.exe» se lee «exe.jpg»).
func TestValidPathRejectsHiddenRunes(t *testing.T) {
	for _, p := range []string{
		"a\u200b.go", "docs/\u202egpj.exe", "src\u2066/x", "\ufeffREADME.md", "a\u00adb.txt", "a\u200db", "linea\nnueva", "tab\t.txt",
	} {
		if err := ValidPath(p); !errors.Is(err, ErrHiddenRune) {
			t.Errorf("%q: %v", p, err)
		}
	}
	for _, p := range []string{"a.go", "docs/guía de instalación.md", "日本語/ファイル.txt", "emoji-😀.md"} {
		if err := ValidPath(p); err != nil {
			t.Errorf("%q debe valer: %v", p, err)
		}
	}
	patch := "--- /dev/null\n+++ b/a\u202etxt.exe\n@@ -0,0 +1 @@\n+a\n"
	if _, err := ParsePatch(patch); !errors.Is(err, ErrHiddenRune) {
		t.Errorf("un parche con esa ruta: %v", err)
	}
}

func TestValidPathRejectsGitAliases(t *testing.T) {
	for _, p := range []string{".git./config", "git~1/config", "a/.GIT/hooks", "a/.jig/x", ".git::$INDEX_ALLOCATION/x", "JIG~1"} {
		if ValidPath(p) == nil {
			t.Errorf("%q es una carpeta interna con otro nombre: no debe valer", p)
		}
	}
	for _, p := range []string{".gitignore", ".github/workflows/x.yml", "docs/git.md", ".jigignore"} {
		if err := ValidPath(p); err != nil {
			t.Errorf("%q es una ruta normal: %v", p, err)
		}
	}
}
