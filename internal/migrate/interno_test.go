package migrate

import (
	"errors"
	"strings"
	"testing"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/store"
)

// Pruebas de lo pequeño y puro: textos importados, colores, piezas, token. No tocan la red ni la base.

func testRunner() *runner {
	return &runner{m: store.Migration{Provider: "github", Source: "github.com/acme/app"}}
}

func day(d int) time.Time { return time.Date(2024, 3, d, 10, 0, 0, 0, time.UTC) }

func TestNormColor(t *testing.T) {
	cases := map[string]string{"#D73A4A": "d73a4a", " 0e8a16 ": "0e8a16", "no-es-un-color": "6b7280", "": "6b7280", "fff": "6b7280", "#12345g": "6b7280"}
	for in, want := range cases {
		if got := normColor(in); got != want {
			t.Errorf("normColor(%q) = %q, quería %q", in, got, want)
		}
	}
}

func TestClipNoPartePorElMedioDeUnCaracter(t *testing.T) {
	if got := clip("abc", 10); got != "abc" {
		t.Errorf("clip corto = %q", got)
	}
	if got := clip("ñññ", 3); got != "ñ" { // 3 bytes caen en medio de la segunda ñ: se retrocede hasta un límite válido
		t.Errorf("clip = %q, quería %q", got, "ñ")
	}
}

func TestOneLine(t *testing.T) {
	if got := oneLine("uno\n  dos\t\ttres"); got != "uno dos tres" {
		t.Errorf("oneLine = %q", got)
	}
	long := oneLine(strings.Repeat("palabra ", 100))
	if r := []rune(long); len(r) != 301 || r[300] != '…' {
		t.Errorf("un texto largo se corta a 300 caracteres con «…», dio %d", len(r))
	}
}

func TestKindOffsetSeparaLosIdsDeCadaTipo(t *testing.T) {
	a, b, c := kindOffset(CommentIssue), kindOffset(CommentReview), kindOffset(CommentLine)
	if a != 0 || b == a || c == a || b == c {
		t.Errorf("offsets = %d, %d, %d: deben ser distintos y el de la conversación, 0", a, b, c)
	}
}

func TestNormPieces(t *testing.T) {
	got, err := normPieces([]string{"issues", "labels", "labels"}, TargetNew)
	if err != nil || strings.Join(got, ",") != "code,labels,issues" {
		t.Errorf("proyecto nuevo: %v, %v (el código va siempre, primero y sin repetir)", got, err)
	}
	if got, err = normPieces(nil, TargetNew); err != nil || strings.Join(got, ",") != "code" {
		t.Errorf("proyecto nuevo sin piezas: %v, %v", got, err)
	}
	if got, err = normPieces([]string{"pulls", "code", "labels"}, TargetExisting); err != nil || strings.Join(got, ",") != "labels,pulls" {
		t.Errorf("proyecto que ya existe: %v, %v (el código no se vuelve a traer)", got, err)
	}
	for _, bad := range [][]string{{"code"}, nil, {"paquetes"}} {
		_, err := normPieces(bad, TargetExisting)
		var ae *accounts.Error
		if !errors.As(err, &ae) || ae.Kind != accounts.KindInvalid {
			t.Errorf("normPieces(%v, existing) debe fallar como inválido: %v", bad, err)
		}
	}
}

func TestCleanToken(t *testing.T) {
	if got, err := cleanToken("  ghp_abc\n"); err != nil || got != "ghp_abc" {
		t.Errorf("token con espacios de borde: %q, %v", got, err)
	}
	if got, err := cleanToken(""); err != nil || got != "" {
		t.Errorf("sin token: %q, %v", got, err)
	}
	for _, bad := range []string{"ghp abc", "ghp\nabc", "ghp\x00abc", strings.Repeat("a", 5000)} {
		if _, err := cleanToken(bad); err == nil {
			t.Errorf("cleanToken(%q…) debe fallar", bad[:3])
		}
	}
}

func TestLive(t *testing.T) {
	for _, st := range []string{StQueued, StRunning, StWaiting} {
		if !Live(st) {
			t.Errorf("%s está viva", st)
		}
	}
	for _, st := range []string{StDone, StFailed, StCanceled} {
		if Live(st) {
			t.Errorf("%s ya terminó", st)
		}
	}
}

func TestLastSegment(t *testing.T) {
	if lastSegment("github.com/acme/app") != "app" || lastSegment("sinbarra") != "sinbarra" {
		t.Error("lastSegment")
	}
}

func TestProgressSummary(t *testing.T) {
	cases := []struct {
		p    progress
		want string
	}{
		{progress{created: 2, existing: 1, unlinked: 1, failed: 2}, "2 nuevos, 1 ya estaba, 1 sin enlazar, 2 fallaron"},
		{progress{created: 1}, "1 nuevo"},
		{progress{existing: 3}, "3 ya estaban"},
		{progress{}, "nada que traer"},
		{progress{detail: "El código entró"}, "El código entró"},
		{progress{detail: "3 pull requests van aparte", created: 1}, "3 pull requests van aparte (1 nuevo)"},
	}
	for _, c := range cases {
		if got := c.p.summary(); got != c.want {
			t.Errorf("summary(%+v) = %q, quería %q", c.p, got, c.want)
		}
	}
}

func TestPersonaDeOrigen(t *testing.T) {
	r := testRunner()
	if r.person("octo-cat") != "github:octo-cat" || r.person("") != "GitHub" || r.label() != "GitHub" {
		t.Errorf("person/label: %q %q %q", r.person("octo-cat"), r.person(""), r.label())
	}
}

func TestNotasDeVersionNeutralizanReferenciasYDicenDeDondeVienen(t *testing.T) {
	r := testRunner()
	rel := Release{Tag: "V1.0.0", Body: "Notas: mira #7 y @ana\r\nfin", Author: "maint", URL: "https://github.com/acme/app/releases/tag/V1.0.0", PublishedAt: day(20)}
	got, _ := r.releaseNotes(rel, "v1.0.0")
	for _, want := range []string{`\#7`, `\@ana`, "publicada por maint", "el 2024-03-20", "[github.com/acme/app V1.0.0](https://github.com/acme/app/releases/tag/V1.0.0)",
		"La etiqueta era `V1.0.0`; jig pide minúsculas, así que quedó `v1.0.0`.", "\n\n---\n\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("las notas no contienen %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "\r") {
		t.Error("las notas no deben conservar los \\r")
	}
	// Una versión sin texto es solo la línea de procedencia, sin separador.
	empty, _ := r.releaseNotes(Release{Tag: "v2", PublishedAt: day(21)}, "v2")
	if !strings.HasPrefix(empty, "*Importada de GitHub") || strings.Contains(empty, "---") || strings.Contains(empty, "La etiqueta era") {
		t.Errorf("notas vacías = %q", empty)
	}
}

func TestDescripcionDeUnPullRequest(t *testing.T) {
	r := testRunner()
	p := PullRequest{Number: 1, Title: "Agrega [login] *ya*", Body: "Cierra #4, gracias @ana", Author: "octo-cat", URL: "https://github.com/acme/app/pull/1",
		Merged: true, MergedAt: day(5), CreatedAt: day(1), HeadRef: "feature-1", BaseRef: "main"}
	got, _ := r.pullBody(p, "")
	for _, want := range []string{`**Agrega \[login\] \*ya\***`, `\#4`, `\@ana`, "Importado de [github.com/acme/app#1](https://github.com/acme/app/pull/1)", "abierto por octo-cat", "el 2024-03-01",
		"unido el 2024-03-05", "(rama `feature-1` hacia `main`)", "no enlazan a nada"} {
		if !strings.Contains(got, want) {
			t.Errorf("la descripción no contiene %q:\n%s", want, got)
		}
	}
	// Cerrado sin unir, sin texto y con una nota extra: sin separador ni aviso de referencias.
	q := PullRequest{Number: 2, Title: "Prueba", Author: "x", Merged: false, ClosedAt: day(7), CreatedAt: day(6)}
	got, _ = r.pullBody(q, "Pull request cerrado sin unir.")
	if !strings.Contains(got, "cerrado sin unir el 2024-03-07") || !strings.Contains(got, "Pull request cerrado sin unir.") || strings.Contains(got, "no enlazan a nada") || strings.Contains(got, "---") {
		t.Errorf("descripción de un cerrado sin unir:\n%s", got)
	}
}

func TestComentariosImportadosLlevanSuProcedencia(t *testing.T) {
	r := testRunner()
	review, _ := r.commentBody(Comment{Kind: CommentReview, Author: "revisora", Body: "Pido un cambio, ver #4", Verdict: "changes_requested", URL: "https://x/r"})
	for _, want := range []string{"Reseña de revisora: pidió cambios en GitHub", "[ver el original](https://x/r)", `\#4`} {
		if !strings.Contains(review, want) {
			t.Errorf("la reseña no contiene %q:\n%s", want, review)
		}
	}
	line, _ := r.commentBody(Comment{Kind: CommentLine, Author: "revisora", Body: "Mejor `hash`", Path: "auth/login.go", Line: 12})
	if !strings.Contains(line, "Comentario de revisora sobre `auth/login.go:12` en GitHub") || strings.Contains(line, "ver el original") {
		t.Errorf("comentario de línea:\n%s", line)
	}
	plain, _ := r.commentBody(Comment{Kind: CommentIssue, Body: "hola"})
	if !strings.Contains(plain, "Comentario de GitHub en GitHub") {
		t.Errorf("comentario sin autor:\n%s", plain)
	}
	if verdictText("approved") != "aprobó" || verdictText("commented") != "comentó" || verdictText("") != "comentó" {
		t.Error("verdictText")
	}
}
