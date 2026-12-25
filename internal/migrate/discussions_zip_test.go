package migrate_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"jighub/internal/migrate"
	"jighub/internal/store"
	"jighub/internal/wiki"
)

func discZip(t *testing.T, entries ...[2]string) *bytes.Reader {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		f, err := zw.Create(e[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(e[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(buf.Bytes())
}

func exportedDiscussion(prefix string) [][2]string {
	return [][2]string{
		{prefix + "discusiones/categorias.json", `[{"ruta":"preguntas","nombre":"Preguntas","tipo":"pregunta"}]`},
		{prefix + "discusiones/7/discusion.json", `{"numero":7,"titulo":"Cómo se instala","categoria":"preguntas","estado":"cerrada","autor":"ana",
			"respuesta":"c1","creada":"2025-03-04T10:00:00Z","encuesta":[{"opcion":"a mano","votos":3}]}`},
		{prefix + "discusiones/7/comentarios.jsonl", `{"id":"d","papel":"description","autor":"ana","texto":"Pregunta de @lector sobre #1","creado":"2025-03-04T10:00:00Z"}
{"id":"c1","papel":"comment","autor":"beto","texto":"Con el instalador","creado":"2025-03-04T11:00:00Z"}
{"id":"c2","papel":"comment","hilo":"c1","autor":"ana","texto":"Gracias","creado":"2025-03-04T12:00:00Z"}
{"id":"c3","papel":"comment","hilo":"c2","autor":"beto","texto":"De nada","creado":"2025-03-04T13:00:00Z"}
{"id":"c4","papel":"comment","oculto":true,"creado":"2025-03-04T14:00:00Z"}
`},
	}
}

func TestTraerDiscusionesDeUnaExportacion(t *testing.T) {
	e := newEnv(t)
	proj, err := e.q.GetProjectByID(e.ctx, e.proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	load := func(entries ...[2]string) (migrate.DiscussionZipResult, error) {
		z := discZip(t, entries...)
		return migrate.ImportDiscussionsZip(e.ctx, e.pool, proj, "admin", z, z.Size())
	}
	res, err := load(exportedDiscussion("")...)
	if err != nil || res.Created != 1 || res.Comments != 3 || res.Hidden != 1 {
		t.Fatalf("primera: %+v %v", res, err)
	}
	d, err := e.q.GetDiscussion(e.ctx, store.GetDiscussionParams{ProjectID: proj.ID, Number: 1})
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "Cómo se instala" || d.State != "cerrada" || d.AuthorName != "archivo:ana" || d.AuthorID != nil || d.AnswerCommentID == nil {
		t.Errorf("discusión: %+v", d)
	}
	body, err := e.q.GetDescriptionBody(e.ctx, store.GetDescriptionBodyParams{ProjectID: proj.ID, SubjectKind: "discussion", SubjectKey: "1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Importada de un archivo (allí #7)", "Encuesta original (3 votos", "a mano: 3"} {
		if !strings.Contains(body, want) {
			t.Errorf("falta %q en %q", want, body)
		}
	}
	if strings.Contains(body, " @lector ") {
		t.Errorf("la mención quedó viva: %q", body)
	}
	// Repetir no duplica, tampoco desde un zip con la carpeta delante.
	res, err = load(exportedDiscussion("copia/")...)
	if err != nil || res.Created != 0 || res.Existing != 1 || res.Comments != 0 {
		t.Errorf("repetir: %+v %v", res, err)
	}
}

func TestTraerDiscusionesRechaza(t *testing.T) {
	e := newEnv(t)
	proj, err := e.q.GetProjectByID(e.ctx, e.proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	for name, entries := range map[string][][2]string{
		"sin discusiones":  {{"wiki/inicio.md", "hola"}},
		"ruta que se sale": {{"discusiones/1/discusion.json", `{"numero":1}`}, {"../fuera", "x"}},
		"dos carpetas":     {{"a/discusiones/1/discusion.json", `{}`}, {"b/discusiones/2/discusion.json", `{}`}},
	} {
		z := discZip(t, entries...)
		_, err := migrate.ImportDiscussionsZip(e.ctx, e.pool, proj, "admin", z, z.Size())
		var we *wiki.Error
		if !errors.As(err, &we) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Una discusión estropeada se nombra y las demás entran.
	z := discZip(t, append(exportedDiscussion(""), [2]string{"discusiones/8/discusion.json", "{"})...)
	res, err := migrate.ImportDiscussionsZip(e.ctx, e.pool, proj, "admin", z, z.Size())
	if err != nil || res.Created != 1 || len(res.Skipped) != 1 || res.Skipped[0].Title != "#8" {
		t.Errorf("estropeada: %+v %v", res, err)
	}
	proj.DiscussionsOn = false
	z = discZip(t, exportedDiscussion("")...)
	var we *wiki.Error
	if _, err := migrate.ImportDiscussionsZip(e.ctx, e.pool, proj, "admin", z, z.Size()); !errors.As(err, &we) {
		t.Errorf("apagadas: %v", err)
	}
}

// Lo que pasa del tope de comentarios se dice, y la descripción entra aunque venga después.
func TestTraerDiscusionesDiceLoQueNoCupo(t *testing.T) {
	e := newEnv(t)
	proj, err := e.q.GetProjectByID(e.ctx, e.proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	var lines strings.Builder
	for i := range 1001 {
		fmt.Fprintf(&lines, `{"id":"c%d","papel":"comment","autor":"ana","texto":"sí","creado":"2025-03-04T11:00:00Z"}`+"\n", i)
	}
	lines.WriteString(`{"id":"d","papel":"description","autor":"ana","texto":"La pregunta entera","creado":"2025-03-04T10:00:00Z"}`)
	z := discZip(t, [2]string{"discusiones/1/discusion.json", `{"numero":1,"titulo":"Muy larga","categoria":"general","creada":"2025-03-04T10:00:00Z"}`},
		[2]string{"discusiones/1/comentarios.jsonl", lines.String()})
	res, err := migrate.ImportDiscussionsZip(e.ctx, e.pool, proj, "admin", z, z.Size())
	if err != nil || res.Comments != 1000 || len(res.Cut) != 1 || !strings.Contains(res.Cut[0].Why, "primeros 1000") {
		t.Fatalf("%+v %v", res, err)
	}
	body, err := e.q.GetDescriptionBody(e.ctx, store.GetDescriptionBodyParams{ProjectID: proj.ID, SubjectKind: "discussion", SubjectKey: "1"})
	if err != nil || !strings.Contains(body, "La pregunta entera") {
		t.Errorf("descripción: %q %v", body, err)
	}
}
