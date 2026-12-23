package issueload_test

import (
	"archive/zip"
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issuefile"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Ni al exportar ni al importar se cuela un archivo de otro proyecto u organización por nombrarlo en un texto, y el nombre
// que traiga un archivo de fuera no lleva ruta.
func TestLosAdjuntosAjenosNoSeCuelan(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ex, iss := e.exporter()

	sibling := e.another(t, "hermano")
	org, err := e.q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	far, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "lejano", Name: "lejano", JigdProject: "lejano", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	// comment abre un issue en p y devuelve el comentario de su descripción.
	comment := func(p store.Project, orgSlug string) (id uuid.UUID) {
		cp := conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: orgSlug, Slug: p.Slug}
		if _, err := iss.Create(ctx, cp, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: "Con adjunto", Body: "x"}); err != nil {
			t.Fatal(err)
		}
		if err := e.pool.QueryRow(ctx, `SELECT id FROM conv_comments WHERE project_id = $1 AND subject_kind = 'issue'`, p.ID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	add := func(p store.Project, in uuid.UUID, data string) uuid.UUID {
		id := uuid.New()
		if err := e.q.InsertImportedFile(ctx, store.InsertImportedFileParams{ID: id, ProjectID: p.ID, CommentID: in, UploaderID: e.ana.ID,
			Data: []byte(data), FileName: data + ".txt"}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	source := comment(e.proj, "equipo")
	mine, held := add(e.proj, source, "propio"), add(e.proj, source, "apartado")
	near := add(sibling, comment(sibling, "equipo"), "hermano")
	other := add(far, comment(far, "otra"), "lejano")
	if _, err := e.pool.Exec(ctx, `UPDATE issue_images SET quarantined_at = now() WHERE id = $1`, held); err != nil {
		t.Fatal(err)
	}
	var body strings.Builder
	for _, id := range []uuid.UUID{mine, held, near, other} {
		body.WriteString("[f](" + conv.IssueFilePath(id) + ") ")
	}
	if _, err := e.pool.Exec(ctx, `UPDATE conv_comments SET body = $2 WHERE id = $1`, source, body.String()); err != nil {
		t.Fatal(err)
	}

	out := export(t, ex, e.proj, e.ana)
	zr, err := zip.NewReader(bytes.NewReader(out), int64(len(out)))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, issuefile.FilesDir) {
			got = append(got, f.Name)
		}
	}
	if want := issuefile.FilesDir + source.String() + "_" + mine.String(); len(got) != 1 || got[0] != want {
		t.Errorf("salen %q, se esperaba solo %q", got, want)
	}

	// El archivo hostil: nombres con rutas, uno que dice tener el identificador de un adjunto de aquí y un texto que nombra
	// el de otra organización sin traerlo.
	in := uuid.New()
	up, back, dots := uuid.New(), uuid.New(), uuid.New()
	docs := []struct {
		id         uuid.UUID
		name, data string
	}{
		{up, "../../../etc/hola.txt", "a"},
		{back, `..\..\arranque.ini`, "b"},
		{dots, "..", "c"},
		{near, "copia.txt", "falso"},
	}
	text := "[f](" + conv.IssueFilePath(other) + ")"
	for _, d := range docs {
		text += " [f](" + conv.IssueFilePath(d.id) + ")"
	}
	var buf bytes.Buffer
	w := issuefile.NewWriter(&buf, issuefile.DefaultLimits)
	for _, name := range []string{issuefile.LabelsName, issuefile.MilestonesName, issuefile.IssuesName, issuefile.CommentsName,
		issuefile.EventsName, issuefile.ChangesName} {
		if err := w.Entry(name); err != nil {
			t.Fatal(err)
		}
		var lines []any
		switch name {
		case issuefile.IssuesName:
			for _, x := range hostile().issues {
				lines = append(lines, x)
			}
		case issuefile.CommentsName:
			lines = append(lines, issuefile.Comment{ID: in.String(), Issue: 3, Role: "description",
				Author: &issuefile.Actor{Name: "ana", Kind: "person"}, Body: text, CreatedAt: then})
		}
		for _, l := range lines {
			if err := w.Line(l); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, d := range docs {
		if err := w.File(in, d.id, d.name, []byte(d.data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(issuefile.Manifest{Format: issuefile.Format, Version: issuefile.Version, CreatedAt: then, ExportedBy: "ana", LastNumber: 8,
		Source: issuefile.Source{URL: "https://viejo.ejemplo", Org: "equipo", Project: "jighub"}}); err != nil {
		t.Fatal(err)
	}

	dst := e.another(t, "destino")
	row, err := e.svc.Receive(ctx, dst, e.ana, bytes.NewReader(buf.Bytes()), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Run(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Confirm(ctx, dst, e.ana, row.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Run(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	if r := e.row(t, row.ID); r.State != "done" {
		t.Fatalf("%s %s", r.State, r.Error)
	}

	var here string
	if err := e.pool.QueryRow(ctx, `SELECT body FROM conv_comments WHERE project_id = $1 AND position('-/archivo/' IN body) > 0`,
		dst.ID).Scan(&here); err != nil {
		t.Fatal(err)
	}
	for _, old := range []uuid.UUID{other, near, up, back, dots} {
		if strings.Contains(here, old.String()) {
			t.Errorf("queda %s en %q", old, here)
		}
	}
	for data, name := range map[string]string{"a": "hola.txt", "b": "arranque.ini", "c": "adjunto", "falso": "copia.txt"} {
		var id uuid.UUID
		var saved string
		if err := e.pool.QueryRow(ctx, `SELECT id, file_name FROM issue_images WHERE project_id = $1 AND data = $2`,
			dst.ID, []byte(data)).Scan(&id, &saved); err != nil {
			t.Fatal(err)
		}
		if saved != name || !strings.Contains(here, conv.IssueFilePath(id)) {
			t.Errorf("%q: nombre %q, se esperaba %q; texto %q", data, saved, name, here)
		}
	}
	if n := e.count(t, "SELECT count(*) FROM issue_images i JOIN projects p ON p.id = i.project_id WHERE p.slug = 'destino'"); n != 4 {
		t.Errorf("en el destino hay %d archivos", n)
	}
	for id, of := range map[uuid.UUID]struct {
		project uuid.UUID
		data    string
	}{near: {sibling.ID, "hermano"}, other: {far.ID, "lejano"}} {
		var project uuid.UUID
		var data []byte
		if err := e.pool.QueryRow(ctx, `SELECT project_id, data FROM issue_images WHERE id = $1`, id).Scan(&project, &data); err != nil {
			t.Fatal(err)
		}
		if project != of.project || string(data) != of.data {
			t.Errorf("el adjunto ajeno %s cambió", id)
		}
	}
}
