package mcpsrv

import (
	"net/http"
	"strings"
	"testing"
)

// Lo cortado dice cómo seguir, y el trozo siguiente llega desde ahí y entre las marcas de texto ajeno.
func TestElTextoCortadoDeUnIssueSeSigue(t *testing.T) {
	var seen []string
	body := strings.Repeat("a", 4000) + "cola" + strings.Repeat("b", 100)
	s, ctx := conversationAPI(map[string]string{
		"GET /api/v1/projects/a/b/issues/1": `{"number":1,"body":"` + body + `","thread":[{"id":"c1","body":"` + body + `"}],"comments":1}`,
	}, &seen)
	ref := issueRef{Project: "a/b", Number: 1}

	out, err := s.getIssue(ctx, getIssueInput{issueRef: ref})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`text_from="body@4000"`, `text_from="c1@1200"`} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %s en:\n%s", want, out)
		}
	}
	for _, id := range []string{"body", "c1"} {
		out, err = s.getIssue(ctx, getIssueInput{issueRef: ref, textFromInput: textFromInput{TextFrom: id + "@4000"}})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "  cola") || !strings.Contains(out, "INICIO DEL TEXTO AJENO") || strings.Contains(out, "faltan") {
			t.Errorf("%s:\n%s", id, out)
		}
	}
	for _, bad := range []string{"body", "@3", "body@-1", "otro@0"} {
		if _, err := s.getIssue(ctx, getIssueInput{issueRef: ref, textFromInput: textFromInput{TextFrom: bad}}); err == nil {
			t.Errorf("%q no vale", bad)
		}
	}
}

// get_review corta la propuesta, las revisiones y los comentarios de un hilo: cada uno se sigue con su valor.
func TestElTextoCortadoDeUnaRevisionSeSigue(t *testing.T) {
	var seen []string
	long := func(tail string) string { return strings.Repeat("a", 2000) + tail }
	s, ctx := conversationAPI(map[string]string{
		"GET /api/v1/projects/a/b/proposals/2":          `{"number":2,"body":"` + long("cuerpo") + `"}`,
		"GET /api/v1/projects/a/b/proposals/2/comments": `{"data":[{"id":"h1","comments":[{"id":"c1","body":"` + long("hilo") + `"}]}]}`,
		"GET /api/v1/projects/a/b/changes/3/reviews":    `{"data":[{"id":"r1","body":"` + long("revision") + `"}]}`,
		"GET /api/v1/projects/a/b/changes/3":            `{"tx":3,"agent_says":{"notes":"` + long("notas") + `"},"jig_notes":[{"text":"` + long("nota") + `"}]}`,
	}, &seen)
	for _, c := range []struct {
		in   reviewInput
		from string
		want string
	}{
		{reviewInput{Proposal: 2}, "body@2000", "cuerpo"},
		{reviewInput{Proposal: 2}, "h1/c1@2000", "hilo"},
		{reviewInput{Change: 3}, "review:r1@2000", "revision"},
		{reviewInput{Change: 3}, "notes@2000", "notas"},
		{reviewInput{Change: 3}, "note0@2000", "nota"},
	} {
		in := c.in
		in.Project, in.TextFrom = "a/b", c.from
		out, err := s.getReview(ctx, in)
		if err != nil {
			t.Fatalf("%s: %v", c.from, err)
		}
		if !strings.Contains(out, "  "+c.want) || !strings.Contains(out, "INICIO DEL TEXTO AJENO") || strings.Contains(out, strings.Repeat("a", 40)) {
			t.Errorf("%s:\n%s", c.from, out)
		}
	}
}

// Las notas de una versión y los archivos de un fragmento cortados se siguen igual.
func TestElTextoCortadoDeUnaVersionYUnFragmentoSeSigue(t *testing.T) {
	var seen []string
	long := strings.Repeat("a", 40000) + "cola"
	s, ctx := conversationAPI(map[string]string{
		"GET /api/v1/projects/a/b/releases/v1":         `{"tag":"v1","notes":"` + long + `"}`,
		"GET /api/v1/fragments/abcdefghijklmnopqrstuv": `{"files":[{"name":"a@b.txt","content":"` + long + `"},{"name":"b.txt","content":"` + long + `"}]}`,
	}, &seen)

	out, err := s.getRelease(ctx, releaseGetInput{Project: "a/b", Tag: "v1", textFromInput: textFromInput{TextFrom: "notes@40000"}})
	if err != nil || !strings.Contains(out, "  cola") {
		t.Fatalf("%v\n%s", err, out)
	}
	in := getSnippetIn{Snippet: "abcdefghijklmnopqrstuv"}
	out, err = s.getSnippet(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`text_from="a@b.txt@40000"`, `text_from="b.txt@19996"`} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %s", want)
		}
	}
	in.TextFrom = "a@b.txt@40000"
	out, err = s.getSnippet(ctx, in)
	if err != nil || !strings.Contains(out, "  cola") || !strings.Contains(out, "INICIO DEL TEXTO AJENO") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// Una línea que no cabe sola dice cómo seguirla, y el trozo siguiente llega desde ese carácter.
func TestLaLineaCortadaDeUnArchivoSeSigue(t *testing.T) {
	var seen string
	line := strings.Repeat("a", 40000) + "cola"
	ctx, s := codeSession(http.StatusOK, `{"path":"min.js","tx":7,"kind":"file","size":40004,"encoding":"utf-8","content":"`+line+`\ndos\n"}`, &seen)
	out, err := s.readFile(ctx, readFileInput{Project: "a/b", Path: "min.js"})
	if err != nil || !strings.Contains(out, `path="min.js" offset=1 column=7500 ref=7`) {
		t.Fatalf("%v\n%s", err, out[max(len(out)-400, 0):])
	}
	out, err = s.readFile(ctx, readFileInput{Project: "a/b", Path: "min.js", Offset: 1, Column: 40000})
	if err != nil || !strings.Contains(out, "\ncola\n") || !strings.Contains(out, "offset=2") || !strings.Contains(out, "INICIO DEL TEXTO AJENO") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// Del registro llega el final, que es donde está el fallo, y lo anterior se pide desde el principio; un resultado de análisis
// largo se pide entero.
func TestElRegistroYElResultadoCortadosSeSiguen(t *testing.T) {
	var seen []string
	s, ctx := conversationAPI(map[string]string{
		"GET /api/v1/projects/a/b/verification/why":  `{"enabled":true,"checks":[{}],"log":{"tip":7,"text":"principio` + strings.Repeat("a", 9000) + `fallo"}}`,
		"GET /api/v1/projects/a/b/analysis/findings": `{"data":[{"id":"f1","message":"` + strings.Repeat("a", 700) + `cola"}]}`,
	}, &seen)

	out, err := s.whyRed(ctx, whyRedInput{Project: "a/b"})
	if err != nil || !strings.Contains(out, "fallo") || strings.Contains(out, "principio"+"aaa") || !strings.Contains(out, `text_from="log@0"`) {
		t.Fatalf("%v\n%s", err, out[:min(len(out), 600)])
	}
	out, err = s.whyRed(ctx, whyRedInput{Project: "a/b", textFromInput: textFromInput{TextFrom: "log@0"}})
	if err != nil || !strings.Contains(out, "  principio") {
		t.Fatalf("%v", err)
	}
	out, err = s.analysisResults(ctx, analysisInput{Project: "a/b"})
	if err != nil || !strings.Contains(out, `text_from="f1@0"`) {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err = s.analysisResults(ctx, analysisInput{Project: "a/b", textFromInput: textFromInput{TextFrom: "f1@0"}})
	if err != nil || !strings.Contains(out, "cola") || !strings.Contains(out, "INICIO DEL TEXTO AJENO") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// Los diffs que no tienen diff_from (comparar proyectos, la wiki, lo retenido y las celdas) se siguen con text_from.
func TestElDiffCortadoDeUnaComparacionSeSigue(t *testing.T) {
	var seen []string
	s, ctx := conversationAPI(map[string]string{
		"GET /api/v1/projects/a/b/comparison": `{"files":[{"path":"x.go","op":"mod","diff":"` + strings.Repeat("a", diffLimit) + `cola"}]}`,
	}, &seen)
	out, err := s.compareProjects(ctx, compareProjectsInput{Project: "a/b", Path: "x.go"})
	if err != nil || !strings.Contains(out, `text_from="x.go@12000"`) {
		t.Fatalf("%v\n%s", err, out[max(len(out)-400, 0):])
	}
	out, err = s.compareProjects(ctx, compareProjectsInput{Project: "a/b", textFromInput: textFromInput{TextFrom: "x.go@12000"}})
	if err != nil || !strings.Contains(out, "  cola") || !strings.Contains(seen[len(seen)-1], "path=x.go") {
		t.Fatalf("%v %v\n%s", err, seen, out)
	}
}

// De cada archivo de una versión: su suma, de qué @N es, quién lo subió y cuándo, y dónde están las sumas de todos.
func TestUnaVersionDiceDeDondeSaleCadaArchivo(t *testing.T) {
	var seen []string
	s, ctx := conversationAPI(map[string]string{
		"GET /api/v1/projects/a/b/releases/v1": `{"tag":"v1","tx":7,"sha256sums_url":"https://h/a/b/versiones/v1/descargar/SHA256SUMS","assets":[` +
			`{"name":"b-v1.zip","state":"ready","sha256":"ab","built_at":"2026-12-22T10:00:00Z"},` +
			`{"name":"app","state":"ready","sha256":"cd","uploaded_by":"ana","built_at":"2026-12-22T11:30:00Z"}]}`,
	}, &seen)
	out, err := s.getRelease(ctx, releaseGetInput{Project: "a/b", Tag: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"generado de @7 el 2026-12-22 10:00 UTC", "para @7 el 2026-12-22 11:30 UTC", "ana", "descargar/SHA256SUMS"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
}
