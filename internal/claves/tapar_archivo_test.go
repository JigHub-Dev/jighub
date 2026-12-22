package claves

import (
	"strings"
	"testing"
)

func TestRedactFileTapaSinCambiarLasLineas(t *testing.T) {
	body := strings.Repeat("MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEA", 2)
	text := "uno\nk = `-----BEGIN " + "PRIVATE KEY-----\n" + body + "\n" + body + "\n-----END PRIVATE KEY-----`\n" +
		"t = \"jh_pat_" + "Q7f9Kp2LmZ4xRt8VbN3cHj6WsD1aYg5eU0\"\nfin"
	out, ok := RedactFile(text)
	if !ok {
		t.Fatal("no debía negarse")
	}
	if strings.Count(out, "\n") != strings.Count(text, "\n") {
		t.Errorf("cambian las líneas:\n%s", out)
	}
	for _, no := range []string{body[:40], "Q7f9Kp2LmZ4x"} {
		if strings.Contains(out, no) {
			t.Errorf("queda a la vista %q:\n%s", no, out)
		}
	}
	for _, si := range []string{"uno\n", "\nfin", Mask} {
		if !strings.Contains(out, si) {
			t.Errorf("falta %q:\n%s", si, out)
		}
	}
	if plain, ok := RedactFile("package a\n\nfunc A() {}"); !ok || plain != "package a\n\nfunc A() {}" {
		t.Errorf("sin claves no se toca: %q", plain)
	}
}
