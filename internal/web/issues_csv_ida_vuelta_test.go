package web_test

import (
	"context"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"testing"
	"time"

	"jighub/internal/issueimport"
)

// Lo que baja «Descargar CSV» vuelve a entrar con su estado, sus fechas, su clase, su columna y sus relaciones.
func TestCSVDeIssuesIdaYVuelta(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/issues"
	e.get(t, "/equipo/jig/tronco")
	for _, title := range []string{"=HYPERLINK(1)", "No se hará"} {
		if w := e.post(t, base, url.Values{"titulo": {title}, "body": {"x"}, "plantilla": {"-"}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("abrir %q: %d", title, w.Code)
		}
	}
	e.post(t, base+"/2/estado", url.Values{"motivo": {"no-se-hara"}}, nil)
	if _, err := e.pl.Exec(ctx, "UPDATE issues SET kind = 'idea', status = 'doing', due_on = '2060-03-04' WHERE number = 1"); err != nil {
		t.Fatal(err)
	}
	// El 2 cuelga del 1 y el 1 bloquea al 2.
	if _, err := e.pl.Exec(ctx, `INSERT INTO issue_parents (child_id, parent_id, created_by, position)
		SELECT c.id, p.id, 'x', 1 FROM issues c, issues p WHERE c.number = 2 AND p.number = 1;
		INSERT INTO issue_blocks (blocker_id, blocked_id, created_by) SELECT p.id, c.id, 'x' FROM issues c, issues p WHERE c.number = 2 AND p.number = 1`); err != nil {
		t.Fatal(err)
	}
	file := e.get(t, base+"/csv?q=").Body.Bytes()

	f, err := issueimport.ReadCSV("issues.csv", file)
	if err != nil {
		t.Fatal(err)
	}
	m := f.Propose()
	v := url.Values{}
	for k, n := range map[string]int{"t": m.Title, "b": m.Body, "s": m.Status, "h": m.Milestone, "f": m.Date, "a": m.Author, "i": m.ID, "y": m.Type} {
		v.Set(k, strconv.Itoa(n))
	}
	for k, list := range map[string][]int{"l": m.Labels, "z": m.Closed, "g": m.Assignees, "c": m.Comments, "e": m.Estimates, "u": m.Dues, "p": m.Parents, "q": m.Blockers, "k": m.Blocks} {
		for _, n := range list {
			v.Add(k, strconv.Itoa(n))
		}
	}
	const form = "/equipo/jig/issues/importar/csv"
	at := e.upload(t, form, file).Header().Get("Location")
	if !strings.HasPrefix(at, form+"/") {
		t.Fatalf("subir: %q", at)
	}
	w := e.cpost(t, at+"/importar", v)
	to := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.Contains(to, "/issues/importar/run/") {
		t.Fatalf("importar: %d %q", w.Code, to)
	}
	if !e.srv.ImportManager().Wait(path.Base(to), 30*time.Second) {
		t.Fatal("no terminó")
	}

	// Los dos nuevos (#3 y #4) son iguales a los que bajaron.
	var same int
	err = e.pl.QueryRow(ctx, `SELECT count(*) FROM issues a JOIN issues b ON b.title = a.title AND b.number > 2
		WHERE a.number <= 2 AND a.kind = b.kind AND a.state = b.state AND a.close_reason IS NOT DISTINCT FROM b.close_reason
		AND a.due_on IS NOT DISTINCT FROM b.due_on AND date_trunc('second', a.created_at) = date_trunc('second', b.created_at)
		AND (a.state = 'closed' OR a.status = b.status)`).Scan(&same)
	if err != nil || same != 2 {
		t.Fatalf("iguales: %d %v", same, err)
	}
	// Las relaciones quedan entre los nuevos, y las dos entradas de cada una no avisaron a nadie.
	var parents, blocks int
	err = e.pl.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM issue_parents x JOIN issues c ON c.id = x.child_id JOIN issues p ON p.id = x.parent_id WHERE c.number > 2 AND p.number > 2),
		(SELECT count(*) FROM issue_blocks x JOIN issues c ON c.id = x.blocked_id JOIN issues b ON b.id = x.blocker_id WHERE c.number > 2 AND b.number > 2)`).Scan(&parents, &blocks)
	if err != nil || parents != 1 || blocks != 1 {
		t.Fatalf("relaciones: %d %d %v", parents, blocks, err)
	}
}
