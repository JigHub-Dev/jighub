package api_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/review"
	"jighub/internal/store"
)

// Los archivos vistos de un @N: cada quien marca los suyos, una ruta ajena al cambio no marca nada y sin project.comment no se
// escribe.
func TestArchivosVistosDeUnCambio(t *testing.T) {
	f := setup(t)
	jd := fakeJigd(t, func(op string, args map[string]any) (any, string) {
		if op == "diff" {
			return map[string]any{"files": []any{
				map[string]any{"path": "a.go", "op": "M", "added": 1, "diff": "+a"},
				map[string]any{"path": "b.go", "op": "A", "added": 1, "diff": "+b"},
			}}, ""
		}
		return nil, "NotFound"
	})
	cs := conv.New(f.pool, f.q)
	f.a.SetTools(api.Tools{JD: jd, Conv: cs, Reviews: review.New(f.q, cs)})
	if err := f.q.UpsertTrunkRecord(t.Context(), store.UpsertTrunkRecordParams{ProjectID: f.pub.ID, Tx: 1, Kind: "land", Agent: "beto", Motive: "cambio", Files: 2, LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	const url = "/api/v1/projects/acme/abierto/changes/1/viewed"
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	soloLee := f.token(t, f.ana, f.ana, authz.ProjectRead)

	if code, o, _ := f.send("PUT", url, soloLee, `{"all":true}`); code != http.StatusForbidden {
		t.Fatalf("sin project.comment: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", url, ana, `{"paths":["a.go","no-esta.go"]}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("una ruta que el cambio no toca: %d %v", code, o)
	}
	code, o, _, _ := f.get(url, ana)
	if code != http.StatusOK || o["viewed"] != float64(0) || o["total"] != float64(2) {
		t.Fatalf("nada marcado todavía: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", url, ana, `{"paths":["a.go"]}`); code != http.StatusOK || o["viewed"] != float64(1) {
		t.Fatalf("marcar: %d %v", code, o)
	}
	if code, o, _, _ := f.get(url, soloLee); code != http.StatusOK || o["viewed"] != float64(1) {
		t.Fatalf("es la misma persona: %d %v", code, o)
	}
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	if code, o, _, _ := f.get(url, beto); code != http.StatusOK || o["viewed"] != float64(0) {
		t.Fatalf("lo de otra cuenta no se ve: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", url, ana, `{"all":true,"viewed":false}`); code != http.StatusOK || o["viewed"] != float64(0) {
		t.Fatalf("desmarcar todo: %d %v", code, o)
	}
}
