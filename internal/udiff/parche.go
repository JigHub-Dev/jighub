package udiff

// El parche, como el de git, de lo que jig dice que cambió: lo que se descarga de un cambio o de una comparación.

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf8"

	"jighub/internal/jigd"
)

// GitPatch arma el parche de files. De un archivo sin texto (binario, demasiado grande o que no está en UTF-8) queda la línea de
// git para binarios y, delante, por qué: aplicar el parche no lo trae.
func GitPatch(files []jigd.FileDiff) []byte {
	var b bytes.Buffer
	for _, f := range files {
		old := f.Path
		if f.OldPath != "" {
			old = f.OldPath
		}
		// jig manda como U+FFFD los bytes que no son UTF-8: aplicar ese texto cambiaría las letras sin avisar.
		if strings.ContainsRune(f.Diff, utf8.RuneError) {
			f.Diff, f.Note = "", "no está en UTF-8" // idioma: no (va dentro del parche)
		}
		if f.Diff == "" && f.Note != "" {
			fmt.Fprintf(&b, "# jighub: sin el contenido de %s (%s)\n", strings.ReplaceAll(f.Path, "\n", " "), strings.ReplaceAll(f.Note, "\n", " ")) // idioma: no (va dentro del parche)
		}
		from, to := gitSide("a/", old), gitSide("b/", f.Path)
		whole := strings.HasPrefix(f.Diff, "diff ") // ya trae su cabecera
		if !whole {
			fmt.Fprintf(&b, "diff --git a/%s b/%s\n", old, f.Path)
			switch f.Op {
			case "add":
				b.WriteString("new file mode 100644\n")
				from = "/dev/null"
			case "delete":
				b.WriteString("deleted file mode 100644\n")
				to = "/dev/null"
			case "rename":
				fmt.Fprintf(&b, "rename from %s\nrename to %s\n", old, f.Path)
			}
		}
		switch {
		case f.Diff != "":
			if !whole && !strings.HasPrefix(f.Diff, "--- ") {
				fmt.Fprintf(&b, "--- %s\n+++ %s\n", from, to)
			}
			b.WriteString(f.Diff)
			if !strings.HasSuffix(f.Diff, "\n") {
				b.WriteByte('\n')
			}
		case f.Binary || f.Note != "":
			fmt.Fprintf(&b, "Binary files %s and %s differ\n", strings.TrimSuffix(from, "\t"), strings.TrimSuffix(to, "\t"))
		}
	}
	return b.Bytes()
}

// gitSide es la ruta de una línea «---» o «+++»: con espacios lleva un tabulador detrás, como la escribe git.
func gitSide(prefix, path string) string {
	if strings.Contains(path, " ") {
		return prefix + path + "\t"
	}
	return prefix + path
}
