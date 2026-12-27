package web

import (
	"context"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
	"strings"
	"testing"
)

func TestSaltosDeLinea(t *testing.T) {
	for _, c := range []struct {
		in    string
		eol   string
		mixed bool
	}{
		{"uno\ndos\n", "lf", false},
		{"uno\r\ndos\r\n", "crlf", false},
		{"sin saltos", "lf", false},
		{"", "lf", false},
		{"uno\r\ndos\r\ntres\n", "crlf", true},
		{"uno\ndos\ntres\r\n", "lf", true},
		{"uno\r\ndos\n", "crlf", true}, // empate: gana CRLF
	} {
		eol, mixed := eolOf([]byte(c.in))
		if eol != c.eol || mixed != c.mixed {
			t.Errorf("eolOf(%q) = %s, %v; quería %s, %v", c.in, eol, mixed, c.eol, c.mixed)
		}
	}
	if got := vbase.ToLF("a\r\nb\rc\nd"); got != "a\nb\nc\nd" {
		t.Errorf("toLF: %q", got)
	}
	// Ida y vuelta: lo que el navegador manda (siempre CRLF) vuelve a como estaba el archivo.
	orig := "uno\r\ndos\r\n"
	if got := withEOL(vbase.ToLF(orig), "crlf"); got != orig {
		t.Errorf("CRLF no se conserva: %q", got)
	}
	if got := withEOL(vbase.ToLF("uno\r\ndos\r\n"), "lf"); got != "uno\ndos\n" {
		t.Errorf("LF: %q", got)
	}
}

func TestCheckEditPath(t *testing.T) {
	ok := []string{"a.go", "docs/guia.md", "src/a b/c.txt", ".github/workflows/ci.yml", "ñandú/ø.md", ".jighub/ISSUE_TEMPLATE/bug.md"}
	for _, p := range ok {
		if got, err := vcodigo.CheckEditPath(p); err != nil || got != p {
			t.Errorf("%q debería valer: %q, %v", p, got, err)
		}
	}
	if got, err := vcodigo.CheckEditPath("  docs/a.md \n"); err != nil || got != "docs/a.md" {
		t.Errorf("los espacios de los bordes se quitan: %q, %v", got, err)
	}
	bad := map[string]string{
		"":                               "Escribe la ruta",
		"   ":                            "Escribe la ruta",
		"/etc/passwd":                    "no empieces con",
		"docs/":                          "terminar en el nombre",
		"../fuera.txt":                   "no puede llevar",
		"a/../b":                         "no puede llevar",
		"a/./b":                          "no puede llevar",
		"a//b":                           "no puede llevar",
		"a\\b":                           "Usa «/»",
		"a/\x00b":                        "control",
		"a/\tb":                          "control",
		".jig/estado":                    "reservada",
		".git/config":                    "reservada",
		".git":                           "reservada",
		strings.Repeat("a", 256):         "demasiado largo",
		strings.Repeat("ab/", 400) + "c": "demasiado larga",
		"a/\xff":                         "UTF-8",
	}
	for p, want := range bad {
		_, err := vcodigo.CheckEditPath(p)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q debería fallar con %q, dio %v", p, want, err)
		}
	}
}

func TestEditableText(t *testing.T) {
	if vcodigo.EditableText([]byte("hola\n")) != "" || vcodigo.EditableText(nil) != "" {
		t.Error("el texto normal y el vacío se editan")
	}
	if !strings.Contains(vcodigo.EditableText([]byte("a\x00b")), "binario") || !strings.Contains(vcodigo.EditableText([]byte{0xff, 0xfe}), "UTF-8") {
		t.Error("un binario o un UTF-8 roto no se edita")
	}
	if !strings.Contains(vcodigo.EditableText(make([]byte, vcodigo.MaxEditBytes+1)), "1 MiB") {
		t.Error("más de 1 MiB no se edita")
	}
	if vcodigo.EditableText([]byte(strings.Repeat("a", vcodigo.MaxEditBytes))) != "" {
		t.Error("exactamente 1 MiB sí")
	}
}

func TestValidHashYModo(t *testing.T) {
	h := contentHash([]byte("x"))
	for _, v := range []string{"", h, "jig:abc123", "jig:h-9_a.b:c"} {
		if !validHash(v) {
			t.Errorf("%q debería valer", v)
		}
	}
	for _, v := range []string{"zz", h + "0", strings.ToUpper(h[:63]) + "g", "jig:", "jig:a b", "jig:" + strings.Repeat("a", 129), "<script>"} {
		if validHash(v) {
			t.Errorf("%q no debería valer", v)
		}
	}
	for m, want := range map[string]bool{"0755": true, "0644": false, "0700": true, "0600": false, "": false, "x": false, "100755": true} {
		if vcodigo.ModeExec(m) != want {
			t.Errorf("modeExec(%q) debería ser %v", m, want)
		}
	}
}

func TestCheckEditForm(t *testing.T) {
	h := contentHash([]byte("viejo\n"))
	base := editForm{Base: 3, Hash: h, Orig: "docs/a.md", Path: "docs/a.md", Content: "nuevo\n"}
	if rel, msg := checkEditForm(base); msg != "" || rel != "docs/a.md" {
		t.Errorf("formulario válido: %q %q", rel, msg)
	}
	// Archivo nuevo: sin huella ni ruta original.
	if rel, msg := checkEditForm(editForm{Base: 3, Path: "docs/b.md", Content: "x"}); msg != "" || rel != "docs/b.md" {
		t.Errorf("archivo nuevo: %q %q", rel, msg)
	}
	for name, f := range map[string]editForm{
		"huella sin ruta original": {Base: 3, Hash: h, Path: "a.md", Content: "x"},
		"ruta original sin huella": {Base: 3, Orig: "a.md", Path: "a.md", Content: "x"},
		"huella mala":              {Base: 3, Hash: "no", Orig: "a.md", Path: "a.md", Content: "x"},
		"sin @N":                   {Hash: h, Orig: "a.md", Path: "a.md", Content: "x"},
		"ruta original mala":       {Base: 3, Hash: h, Orig: "../a.md", Path: "a.md", Content: "x"},
		"ruta nueva mala":          {Base: 3, Hash: h, Orig: "a.md", Path: "a/../../b", Content: "x"},
		"contenido binario":        {Base: 3, Hash: h, Orig: "a.md", Path: "a.md", Content: "a\x00b"},
		"contenido enorme":         {Base: 3, Hash: h, Orig: "a.md", Path: "a.md", Content: strings.Repeat("x", vcodigo.MaxEditBytes+1)},
	} {
		if _, msg := checkEditForm(f); msg == "" {
			t.Errorf("%s: debería fallar", name)
		}
	}
}

func TestCheckEditMotive(t *testing.T) {
	if checkEditMotive(editForm{Motive: "Corrige la guía"}, false) != "" {
		t.Error("un motivo normal vale")
	}
	if !strings.Contains(checkEditMotive(editForm{}, false), "motivo") || !strings.Contains(checkEditMotive(editForm{}, true), "título") {
		t.Error("sin motivo se pide, con el nombre que le toca")
	}
	if checkEditMotive(editForm{Motive: strings.Repeat("a", 201)}, false) == "" || checkEditMotive(editForm{Motive: "a\nb"}, false) == "" {
		t.Error("el motivo es una línea de hasta 200 caracteres")
	}
	if checkEditMotive(editForm{Motive: "ok", Notes: strings.Repeat("n", vcodigo.MaxEditNotes+1)}, false) == "" {
		t.Error("las notas tienen tope")
	}
}

func TestEditOpYNotas(t *testing.T) {
	for _, c := range []struct {
		f    editForm
		rel  string
		want string
	}{
		{editForm{Orig: "a.md"}, "a.md", "edit"},
		{editForm{}, "a.md", "create"},
		{editForm{Orig: "a.md"}, "b.md", "rename"},
	} {
		if got := editOp(c.f, c.rel); got != c.want {
			t.Errorf("editOp(%+v) = %s; quería %s", c.f, got, c.want)
		}
	}
	if !strings.Contains(editNotes(codigoEditarES, editForm{}), "editor web") || !strings.HasPrefix(editNotes(codigoEditarES, editForm{Notes: "Por esto"}), "Por esto\n\n") {
		t.Error("las notas llevan siempre de dónde vienen")
	}
	if editTask(codigoEditarES, "rename", "b.md", "a.md") != "Renombrar a.md a b.md desde la web" {
		t.Error("tarea de renombrar")
	}
}

func TestDiffLines(t *testing.T) {
	lines, added, removed, hidden := diffOf(context.Background(), "uno\ndos\ntres\n", "uno\nDOS\ntres\ncuatro\n")
	if added != 2 || removed != 1 || hidden != 0 {
		t.Fatalf("cuentas: +%d -%d ocultas %d", added, removed, hidden)
	}
	var kinds []byte
	for _, l := range lines {
		kinds = append(kinds, l.Kind)
	}
	if lines[0].Kind != 'h' {
		t.Errorf("la primera línea es el encabezado del tramo: %q", kinds)
	}
	var del, add vbase.DiffLine
	for _, l := range lines {
		switch {
		case l.Kind == '-':
			del = l
		case l.Kind == '+' && l.Text == "DOS":
			add = l
		}
	}
	if del.Text != "dos" || add.Text != "DOS" || del.Sign() != "-" || add.Sign() != "+" || !strings.Contains(add.Class(), "ed-add") || !strings.Contains(del.Class(), "ed-del") {
		t.Errorf("signo y clase de cada línea: %+v %+v", del, add)
	}
	if l, _, _, _ := diffOf(context.Background(), "igual\n", "igual\n"); len(l) != 0 {
		t.Error("sin diferencias no hay líneas")
	}
	// Un diff enorme se corta y dice cuántas líneas quedaron fuera.
	var sb strings.Builder
	for i := 0; i < maxDiffLines+500; i++ {
		sb.WriteString("x\n")
	}
	l, _, _, hidden := diffOf(context.Background(), "", sb.String())
	if len(l) != maxDiffLines || hidden == 0 {
		t.Errorf("tope del diff: %d líneas, %d ocultas", len(l), hidden)
	}
	// Falta de salto final: queda el aviso, sin signo.
	l, _, _, _ = diffOf(context.Background(), "a\n", "a")
	found := false
	for _, x := range l {
		if x.Kind == '\\' && x.Sign() == "" {
			found = true
		}
	}
	if !found {
		t.Error("el aviso «No newline at end of file» se pinta aparte")
	}
}
