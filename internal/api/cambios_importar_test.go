package api_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Lo hablado de un cambio en otra instalación lo trae quien mantiene el destino: autor de texto aunque se llame como una
// cuenta, sin menciones, sin dar el cambio por revisado y sin repetirse.
func TestAPITraerComentariosDeUnCambio(t *testing.T) {
	f := conPropuestas(t)
	ctx := context.Background()
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: f.pub.ID, Tx: 1, Kind: "land", Agent: "beto", Motive: "cambio", Files: 1,
		LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	const url = "/api/v1/projects/acme/abierto/changes/1/import-comments"
	in := `{"origin":"vieja/tienda","comments":[{"author":"beto","body":"@beto mira #1","created_at":"2025-01-02T11:00:00Z"}]}`
	for name, tok := range map[string]string{
		"sin mantener":          f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment),
		"token sin administrar": f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment),
		"token sin comentar":    f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings),
	} {
		if code, o, _ := f.send("POST", url, tok, in); code != 403 {
			t.Errorf("%s: %d %v", name, code, o)
		}
	}
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings, authz.ProjectComment)
	if code, o, _ := f.send("POST", strings.Replace(url, "/1/", "/7/", 1), maint, in); code != 404 {
		t.Errorf("un @N que no existe: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", url, maint, in); code != 200 || o["added"] != float64(1) {
		t.Fatalf("traer: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", url, maint, in); code != 200 || o["added"] != float64(0) || o["existing"] != float64(1) {
		t.Errorf("repetir: %d %v", code, o)
	}
	var who, body string
	var author *string
	if err := f.pool.QueryRow(ctx, `SELECT author_name, author_id::text, body FROM conv_comments WHERE project_id = $1 AND subject_kind = 'land' AND subject_key = '1'`,
		f.pub.ID).Scan(&who, &author, &body); err != nil {
		t.Fatal(err)
	}
	if who != "zip:beto" || author != nil || strings.HasPrefix(body, "@beto") || strings.Contains(body, " #1") {
		t.Errorf("guardado: %q %v %q", who, author, body)
	}
	var reviews, notices int
	if err := f.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM land_reviews), (SELECT count(*) FROM notifications)`).Scan(&reviews, &notices); err != nil {
		t.Fatal(err)
	}
	if reviews != 0 || notices != 0 {
		t.Errorf("revisiones %d, avisos %d", reviews, notices)
	}
}
