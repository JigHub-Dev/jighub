package highlight

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"
)

var runRe = regexp.MustCompile(`(\d+)([a-z]*) ?`)

// colored devuelve los trozos con color de una línea del diff, como «clase:texto», contando como JavaScript.
func colored(t *testing.T, line, hl string) []string {
	t.Helper()
	body := utf16.Encode([]rune(line[1:]))
	var out []string
	at := 0
	for _, m := range runRe.FindAllStringSubmatch(hl, -1) {
		n, _ := strconv.Atoi(m[1])
		if at+n > len(body) {
			t.Fatalf("los tramos %q pasan del largo de %q", hl, line)
		}
		if m[2] != "" {
			out = append(out, m[2]+":"+string(utf16.Decode(body[at:at+n])))
		}
		at += n
	}
	return out
}

func hasRun(runs []string, want string) bool {
	for _, r := range runs {
		if r == want {
			return true
		}
	}
	return false
}

func TestDiffColoursEachSide(t *testing.T) {
	diff := "--- a/x.go\n+++ b/x.go\n@@ -1,3 +1,3 @@\n func f() {\n-\treturn \"viejo\" // antes\n+\treturn 42\n }\n"
	got := Diff(context.Background(), "a/x.go", "", diff)
	lines := strings.Split(diff, "\n")
	if len(got) != len(lines) {
		t.Fatalf("una entrada por línea del diff: %d, hay %d", len(got), len(lines))
	}
	for i := range 3 {
		if got[i] != "" {
			t.Errorf("la cabecera %q salió coloreada: %q", lines[i], got[i])
		}
	}
	for i, want := range map[int][]string{3: {"k:func", "nf:f"}, 4: {"k:return", `s:"viejo"`, "c:// antes"}, 5: {"k:return", "m:42"}} {
		runs := colored(t, lines[i], got[i])
		for _, w := range want {
			if !hasRun(runs, w) {
				t.Errorf("línea %q: falta %q en %q", lines[i], w, runs)
			}
		}
	}
}

// Lo que escribió otra persona no puede salir en la respuesta: solo largos y clases.
func TestDiffNeverSendsTheText(t *testing.T) {
	diff := "--- a/x.html\n+++ b/x.html\n@@ -0,0 +1,2 @@\n+<script>alert(\"</script>\")</script>\n+<img src=x onerror=alert(1)>\n"
	got := Diff(context.Background(), "x.html", "", diff)
	if got == nil {
		t.Fatal("sin color")
	}
	for _, l := range got {
		if !regexp.MustCompile(`^(\d+(k|m|kt|nf|nb|s|c|o)? ?)*$`).MatchString(l) {
			t.Errorf("tramos con algo más que largos y clases: %q", l)
		}
	}
}

func TestDiffCountsLikeJavaScript(t *testing.T) {
	diff := "@@ -1 +1 @@\n-x = \"a\"\r\n+x = \"😀 ñ\ry\" # fin\r\n"
	got := Diff(context.Background(), "x.py", "", diff)
	runs := colored(t, strings.Split(diff, "\n")[2], got[2])
	if !hasRun(runs, "c:# fin") {
		t.Errorf("tras un emoji y un retorno suelto los largos no casan: %q → %q", got[2], runs)
	}
}

func TestDiffUsesTheOldNameForRemovedLines(t *testing.T) {
	diff := "--- a/viejo.py\n+++ b/nuevo.go\n@@ -1 +1 @@\n-def f(): pass\n+func f() {}\n"
	got := Diff(context.Background(), "nuevo.go", "", diff)
	lines := strings.Split(diff, "\n")
	if !hasRun(colored(t, lines[3], got[3]), "k:def") || !hasRun(colored(t, lines[4], got[4]), "k:func") {
		t.Errorf("cada lado con su lenguaje: %q", got)
	}
}

func TestDiffWithoutColour(t *testing.T) {
	big := "@@ -0,0 +1 @@\n+x := \"" + strings.Repeat("a", MaxDiffBytes) + "\"\n"
	for name, c := range map[string][2]string{
		"lenguaje desconocido": {"datos.zzz", "@@ -0,0 +1 @@\n+hola\n"},
		"demasiado grande":     {"x.go", big},
		"sin tramos":           {"x.go", "Binary files differ\n"},
		"vacío":                {"x.go", ""},
	} {
		if got := Diff(context.Background(), c[0], "", c[1]); got != nil {
			t.Errorf("%s: salió color: %.80q", name, got)
		}
	}
}

func TestDiffLongLineStopsWhereTheIslandCuts(t *testing.T) {
	line := "+a := []int{" + strings.Repeat("1,", 3000) + "}"
	got := Diff(context.Background(), "x.go", "", "@@ -0,0 +1 @@\n"+line+"\n")
	total := 0
	for _, m := range runRe.FindAllStringSubmatch(got[1], -1) {
		n, _ := strconv.Atoi(m[1])
		total += n
	}
	if total > maxDiffLine {
		t.Errorf("tramos hasta %d, la isla pinta %d", total, maxDiffLine)
	}
}

func TestDiffShebang(t *testing.T) {
	got := Diff(context.Background(), "bin/arranca", "", "--- /dev/null\n+++ b/bin/arranca\n@@ -0,0 +1,2 @@\n+#!/bin/sh\n+echo \"hola\"\n")
	if got == nil || !strings.Contains(got[4], "s") {
		t.Errorf("un guion sin extensión sale sin color: %q", got)
	}
}
