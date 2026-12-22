package proposals

import (
	"bytes"
	"fmt"
	"strings"
)

// Patch arma el diff de una versión con las cabeceras de git: lo entienden `git apply`, `git am` y «pegar un parche». cs son las
// filas de Changes. Lo que no tiene texto (binario, sin comparar) sale como «Binary files … differ», con el que `git apply`
// rechaza el parche entero en vez de aplicar una parte. De lo que se borró no hay diff (Rebuildable): es un error.
func Patch(cs []Change) ([]byte, error) {
	var b bytes.Buffer
	for _, c := range cs {
		if c.Rebuildable() {
			return nil, purgedContent(c.Path)
		}
		old := c.Path
		if c.Op == "rename" && c.OldPath != "" {
			old = c.OldPath
		}
		fmt.Fprintf(&b, "diff --git a/%s b/%s\n", old, c.Path)
		mode := "100644"
		if c.Executable {
			mode = "100755"
		}
		from, to := patchPath("a/", old), patchPath("b/", c.Path)
		switch c.Op {
		case "add":
			fmt.Fprintf(&b, "new file mode %s\n", mode)
			from = "/dev/null"
		case "delete":
			fmt.Fprintf(&b, "deleted file mode %s\n", mode)
			to = "/dev/null"
		case "rename":
			fmt.Fprintf(&b, "rename from %s\nrename to %s\n", old, c.Path)
		}
		switch {
		case c.Binary || c.NotCompared():
			name := func(p string) string { return strings.TrimSuffix(p, "\t") }
			fmt.Fprintf(&b, "Binary files %s and %s differ\n", name(from), name(to))
		case c.Diff != "":
			fmt.Fprintf(&b, "--- %s\n+++ %s\n", from, to)
			b.WriteString(c.Diff)
		}
	}
	return b.Bytes(), nil
}

// patchPath es la ruta de una línea «---» o «+++»: con espacios lleva un tabulador detrás, como la escribe git.
func patchPath(prefix, path string) string {
	if strings.Contains(path, " ") {
		return prefix + path + "\t"
	}
	return prefix + path
}

// PatchMail es la cabecera de correo que `git am` necesita delante del diff para crear el commit con el título y el nombre de
// quien propone. La dirección es inventada (.invalid): la de la cuenta no sale de jighub.
func PatchMail(pr Proposal) string {
	name := strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || r == '<' || r == '>' {
			return -1
		}
		return r
	}, pr.Author.Handle)
	local := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		case r >= 'A' && r <= 'Z':
			return r + 'a' - 'A'
		}
		return -1
	}, name)
	if local == "" {
		local, name = "autor", "autor"
	}
	title := strings.Join(strings.Fields(pr.Title), " ")
	return fmt.Sprintf("From 0000000000000000000000000000000000000000 Mon Sep 17 00:00:00 2001\nFrom: %s <%s@jighub.invalid>\nDate: %s\nSubject: [PATCH] %s\n\n---\n\n",
		name, local, pr.CreatedAt.UTC().Format("Mon, 2 Jan 2006 15:04:05 -0700"), title)
}
