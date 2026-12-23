package issueload_test

// Llevar los issues de un proyecto a otro de punta a punta, con las dos piezas: lo que sale, lo que queda en disco, un corte a
// la mitad y dos a la vez.

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/conv"
	"jighub/internal/issueexport"
	"jighub/internal/issuefile"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// exporter es el servicio de exportar sobre la misma base y la misma carpeta que el de importar.
func (e *env) exporter() (*issueexport.Service, *issues.Service) {
	iss := issues.New(e.pool, e.q, e.svc.Conv, labels.New(e.q, e.svc.Conv))
	return &issueexport.Service{Pool: e.pool, Q: e.q, Authz: e.svc.Authz, Conv: e.svc.Conv, Issues: iss, Audit: audit.New(e.q),
		Dir: e.svc.Dir, BaseURL: "https://jighub.ejemplo", Enqueue: func(context.Context, uuid.UUID) error { return nil }}, iss
}

// another es otro proyecto vacío de la misma organización, que ana mantiene.
func (e *env) another(t *testing.T, slug string) store.Project {
	t.Helper()
	ctx := context.Background()
	p, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: e.proj.OrgID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: p.OrgID, ProjectID: p.ID, UserID: &e.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	return p
}

// source llena e.proj con dos issues escritos como en la web: uno con descripción y comentario y otro sin descripción.
func (e *env) source(t *testing.T, iss *issues.Service) {
	t.Helper()
	ctx := context.Background()
	cp := conv.Project{ID: e.proj.ID, OrgID: e.proj.OrgID, OrgSlug: "equipo", Slug: e.proj.Slug}
	ana := conv.User(e.ana.ID, "ana")
	for _, in := range []issues.CreateInput{{Title: "Falla al entrar", Body: "Pasa al pulsar **Entrar**."}, {Title: "Sin descripción"}} {
		if _, err := iss.Create(ctx, cp, ana, in); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.svc.Conv.AddComment(ctx, issues.Subject(cp, 1), ana, conv.CommentInput{Body: "Confirmado."}); err != nil {
		t.Fatal(err)
	}
}

// export prepara y lee el archivo de p.
func export(t *testing.T, ex *issueexport.Service, p store.Project, u store.User) []byte {
	t.Helper()
	ctx := context.Background()
	row, err := ex.Request(ctx, p, u, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := ex.Run(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	f, _, err := ex.Open(ctx, p, u, row.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// lines son las líneas de un JSONL del archivo.
func lines[T any](t *testing.T, b []byte, name string) []T {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	r, err := zr.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var out []T
	for d := json.NewDecoder(r); ; {
		var v T
		if err := d.Decode(&v); errors.Is(err, io.EOF) {
			return out
		} else if err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
}

// files son los archivos que hay bajo la carpeta de datos.
func (e *env) files(t *testing.T) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(e.svc.Dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out = append(out, filepath.Base(path))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestLoQueSaleDeUnImportadoEsLoMismo(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ex, iss := e.exporter()
	e.source(t, iss)
	first := export(t, ex, e.proj, e.ana)

	// Sacar dos veces lo mismo da las mismas líneas.
	again := export(t, ex, e.proj, e.ana)
	for _, name := range []string{issuefile.IssuesName, issuefile.CommentsName, issuefile.EventsName} {
		a, b := lines[map[string]any](t, first, name), lines[map[string]any](t, again, name)
		if x, y := mustJSON(t, a), mustJSON(t, b); x != y {
			t.Errorf("%s cambia entre dos exportaciones:\n%s\n%s", name, x, y)
		}
	}

	to := e.another(t, "destino")
	row, err := e.svc.Receive(ctx, to, e.ana, bytes.NewReader(first), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Run(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Confirm(ctx, to, e.ana, row.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Run(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	if got := e.row(t, row.ID); got.State != "done" {
		t.Fatalf("la fila: %+v", got)
	}
	second := export(t, ex, to, e.ana)

	was, is := lines[issuefile.Issue](t, first, issuefile.IssuesName), lines[issuefile.Issue](t, second, issuefile.IssuesName)
	if len(was) != 2 || len(is) != 2 {
		t.Fatalf("issues: %d y %d", len(was), len(is))
	}
	for i := range was {
		a, b := was[i], is[i]
		if a.Number != b.Number || a.Title != b.Title || a.Kind != b.Kind || a.State != b.State || a.Status != b.Status ||
			!a.CreatedAt.Equal(b.CreatedAt) || b.Author.Name != "importado:"+a.Author.Name {
			t.Errorf("issue #%d:\n%+v\n%+v", a.Number, a, b)
		}
	}
	// El texto sale entero, detrás de quién lo escribió; el issue que no traía descripción gana la que dice de dónde viene.
	before, after := lines[issuefile.Comment](t, first, issuefile.CommentsName), lines[issuefile.Comment](t, second, issuefile.CommentsName)
	if len(after) != len(before)+1 {
		t.Fatalf("comentarios: %d de %d", len(after), len(before))
	}
	for _, a := range before {
		if !slices.ContainsFunc(after, func(b issuefile.Comment) bool {
			return b.Issue == a.Issue && b.Role == a.Role && b.CreatedAt.Equal(a.CreatedAt) && strings.HasSuffix(b.Body, "\n\n"+a.Body)
		}) {
			t.Errorf("falta %+v", a)
		}
	}

	// En disco quedan solo los archivos listos para descargar, hasta que caducan: nada a medias ni lo subido.
	if left := e.files(t); slices.ContainsFunc(left, func(n string) bool { return !strings.HasSuffix(n, ".zip") }) || len(left) != 2 {
		t.Fatalf("en disco: %v", left) // el último de cada proyecto
	}
	if _, err := e.pool.Exec(ctx, "UPDATE issue_exports SET expires_at = now() - interval '1 second'"); err != nil {
		t.Fatal(err)
	}
	if err := ex.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if left := e.files(t); len(left) != 0 {
		t.Fatalf("tras caducar: %v", left)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCortarAMitadNoDejaNadaYSePuedeRepetir(t *testing.T) {
	e := setup(t)
	ctx := context.Background()

	// La subida se corta.
	body := pack(t, hostile())
	cut := io.MultiReader(bytes.NewReader(body[:len(body)/2]), iotest.ErrReader(io.ErrUnexpectedEOF))
	if _, err := e.svc.Receive(ctx, e.proj, e.ana, cut, ""); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("subida cortada: %v", err)
	}
	if left := e.files(t); len(left) != 0 {
		t.Fatalf("la subida cortada dejó %v", left)
	}

	// Se corta mientras entra, con todo ya escrito en la transacción.
	id := e.checked(t, hostile())
	if err := e.svc.Confirm(ctx, e.proj, e.ana, id, ""); err != nil {
		t.Fatal(err)
	}
	stopped, stop := context.WithCancel(ctx)
	e.svc.Conv.Meter = medidor{antes: func() error { stop(); return nil }}
	if err := e.svc.Run(stopped, id); err == nil {
		t.Fatal("cortado y sin error: no se reintentaría")
	}
	e.nothingEntered(t)
	if row := e.row(t, id); row.State != "confirmed" {
		t.Fatalf("tras el corte: %+v", row)
	}
	e.svc.Conv.Meter = nil
	if err := e.svc.Run(ctx, id); err != nil {
		t.Fatal(err)
	}
	if row := e.row(t, id); row.State != "done" {
		t.Fatalf("al repetir: %+v", row)
	}
	if left := e.files(t); len(left) != 0 {
		t.Fatalf("lo subido sigue: %v", left)
	}

	// Se corta mientras se prepara la exportación, con el archivo casi escrito.
	ex, _ := e.exporter()
	row, err := ex.Request(ctx, e.proj, e.ana, false, "")
	if err != nil {
		t.Fatal(err)
	}
	stopped, stop = context.WithCancel(ctx)
	ex.Now = func() time.Time { stop(); return time.Now() }
	if err := ex.Run(stopped, row.ID); err == nil {
		t.Fatal("cortada y sin error: no se reintentaría")
	}
	ex.Now = nil
	if left := e.files(t); len(left) != 0 {
		t.Fatalf("la exportación cortada dejó %v", left)
	}
	if err := ex.Run(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := e.q.GetIssueExport(ctx, row.ID); err != nil || got.State != "ready" {
		t.Fatalf("al repetir: %+v %v", got, err)
	}
}

// El mismo archivo metido por dos trabajos a la vez entra una vez.
func TestDosMetiendoLoMismoALaVez(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	id := e.checked(t, hostile())
	if err := e.svc.Confirm(ctx, e.proj, e.ana, id, ""); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() { defer wg.Done(); errs[i] = e.svc.Run(ctx, id) }()
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("errores: %v", errs)
	}
	if row := e.row(t, id); row.State != "done" || e.count(t, "SELECT count(*) FROM issues") != 2 {
		t.Fatalf("la fila: %+v", row)
	}
}

// Las imágenes viajan con su texto, entran con identificador nuevo y a cuenta de quien importa; apagadas, ni salen ni entran.
func TestLasImagenesViajan(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ex, iss := e.exporter()
	ex.Images, e.svc.Images = true, true
	cp := conv.Project{ID: e.proj.ID, OrgID: e.proj.OrgID, OrgSlug: "equipo", Slug: e.proj.Slug}

	var raw bytes.Buffer
	if err := png.Encode(&raw, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	old, err := conv.AddIssueImage(ctx, e.q, e.proj.ID, e.ana.ID, "image/png", raw.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	ajena := uuid.New()
	body := "![a](" + conv.IssueImagePath(old) + ") ![b](" + conv.IssueImagePath(ajena) + ")"
	if _, err := iss.Create(ctx, cp, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: "Con foto", Body: body}); err != nil {
		t.Fatal(err)
	}

	ex.Images = false
	if a := export(t, ex, e.proj, e.ana); bytes.Contains(a, []byte(issuefile.ImagesDir)) {
		t.Error("apagadas, el archivo no lleva imágenes")
	}
	ex.Images = true
	file := export(t, ex, e.proj, e.ana)

	dst := e.another(t, "destino")
	row, err := e.svc.Receive(ctx, dst, e.ana, bytes.NewReader(file), "")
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
	got := e.row(t, row.ID)
	if got.State != "done" || got.Images != 1 || got.ImagesLost != 1 {
		t.Fatalf("%s %s: %d imágenes, %d perdidas", got.State, got.Error, got.Images, got.ImagesLost)
	}
	var id, uploader uuid.UUID
	var text string
	err = e.pool.QueryRow(ctx, `SELECT i.id, i.uploader_id, c.body FROM issue_images i JOIN conv_comments c ON c.id = i.comment_id WHERE i.project_id = $1`,
		dst.ID).Scan(&id, &uploader, &text)
	if err != nil {
		t.Fatal(err)
	}
	if id == old || uploader != e.ana.ID || !strings.Contains(text, conv.IssueImagePath(id)) ||
		strings.Contains(text, old.String()) || strings.Contains(text, ajena.String()) {
		t.Errorf("imagen %s de %s en %q", id, uploader, text)
	}
}

// Sin imágenes el archivo es el de antes (siete entradas y ningún campo nuevo), dice cuántas quedan fuera y al entrar ninguna
// referencia apunta a la de allí. Pasar el tope lo ofrece.
func TestExportarSinImagenes(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ex, iss := e.exporter()
	ex.Images, e.svc.Images = true, true
	cp := conv.Project{ID: e.proj.ID, OrgID: e.proj.OrgID, OrgSlug: "equipo", Slug: e.proj.Slug}
	old, err := conv.AddIssueImage(ctx, e.q, e.proj.ID, e.ana.ID, "image/png", []byte("bytes"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := iss.Create(ctx, cp, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: "Con foto", Body: "![a](" + conv.IssueImagePath(old) + ")"}); err != nil {
		t.Fatal(err)
	}

	// Con el tope en cero no cabe: falla diciendo cuántas hay y cómo salir sin ellas.
	ex.Max = issuefile.DefaultLimits
	ex.Max.Images = 0
	row, err := ex.Request(ctx, e.proj, e.ana, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := ex.Run(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	got, err := e.q.GetIssueExport(ctx, row.ID)
	if err != nil || got.State != "failed" || !strings.Contains(got.Error, "hay 1 imágenes") || !strings.Contains(got.Error, "sin imágenes") {
		t.Fatalf("%s %q %v", got.State, got.Error, err)
	}

	row, err = ex.Request(ctx, e.proj, e.ana, true, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := ex.Run(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	got, err = e.q.GetIssueExport(ctx, row.ID)
	if err != nil || got.State != "ready" || got.Images != 0 || got.ImagesLeft != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	f, _, err := ex.Open(ctx, e.proj, e.ana, row.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	file, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil || len(zr.File) != 7 {
		t.Fatalf("%d entradas, %v", len(zr.File), err)
	}
	manifest := lines[map[string]any](t, file, issuefile.ManifestName)
	if counts, _ := manifest[0]["conteos"].(map[string]any); counts["imagenes"] != nil {
		t.Errorf("el manifiesto lleva un campo que una instalación anterior rechaza: %v", counts)
	}

	dst := e.another(t, "sin")
	load, err := e.svc.Receive(ctx, dst, e.ana, bytes.NewReader(file), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Run(ctx, load.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Confirm(ctx, dst, e.ana, load.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Run(ctx, load.ID); err != nil {
		t.Fatal(err)
	}
	if x := e.row(t, load.ID); x.State != "done" || x.Images != 0 || x.ImagesLost != 1 {
		t.Fatalf("%s %s: %d y %d", x.State, x.Error, x.Images, x.ImagesLost)
	}
	var left int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM conv_comments WHERE project_id = $1 AND position($2 IN body) > 0`, dst.ID, old.String()).Scan(&left); err != nil || left != 0 {
		t.Errorf("queda la referencia de allí: %d %v", left, err)
	}
}

// Un adjunto copiado del origen viaja con su nombre y entra con identificador nuevo, aunque la instalación no admita imágenes.
func TestLosAdjuntosViajan(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ex, iss := e.exporter()
	cp := conv.Project{ID: e.proj.ID, OrgID: e.proj.OrgID, OrgSlug: "equipo", Slug: e.proj.Slug}
	if _, err := iss.Create(ctx, cp, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: "Con adjunto", Body: "x"}); err != nil {
		t.Fatal(err)
	}
	var comment, old uuid.UUID
	old = uuid.New()
	if err := e.pool.QueryRow(ctx, `SELECT id FROM conv_comments WHERE project_id = $1 AND subject_kind = 'issue'`, e.proj.ID).Scan(&comment); err != nil {
		t.Fatal(err)
	}
	if err := e.q.InsertImportedFile(ctx, store.InsertImportedFileParams{ID: old, ProjectID: e.proj.ID, CommentID: comment, UploaderID: e.ana.ID,
		Data: []byte("zip"), FileName: "datos.zip"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE conv_comments SET body = $2 WHERE id = $1`, comment, "[datos.zip]("+conv.IssueFilePath(old)+")"); err != nil {
		t.Fatal(err)
	}
	file := export(t, ex, e.proj, e.ana)

	dst := e.another(t, "destino")
	row, err := e.svc.Receive(ctx, dst, e.ana, bytes.NewReader(file), "")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := e.svc.Run(ctx, row.ID); err != nil {
			t.Fatal(err)
		}
		if e.row(t, row.ID).State == "done" {
			break
		}
		if err := e.svc.Confirm(ctx, dst, e.ana, row.ID, ""); err != nil {
			t.Fatal(err)
		}
	}
	var id uuid.UUID
	var name, text string
	err = e.pool.QueryRow(ctx, `SELECT i.id, i.file_name, c.body FROM issue_images i JOIN conv_comments c ON c.id = i.comment_id WHERE i.project_id = $1`,
		dst.ID).Scan(&id, &name, &text)
	if err != nil {
		t.Fatal(err)
	}
	if id == old || name != "datos.zip" || !strings.Contains(text, conv.IssueFilePath(id)) || strings.Contains(text, old.String()) {
		t.Errorf("adjunto %s %q en %q", id, name, text)
	}
}
