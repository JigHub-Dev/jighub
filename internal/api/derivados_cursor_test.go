package api_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Con más derivados que una página, `next_cursor` lleva a los que faltan sin repetir ninguno; sin más, no aparece.
func TestDerivadosSeSiguenConCursor(t *testing.T) {
	f, jd := conDerivado(t, "public")
	f.withCommunity()
	f.a.SetForks(api.ForkTools{Jig: jigSinCopias{t}, Props: proposals.New(f.pool, f.q, jd, conv.New(f.pool, f.q), nil)})
	const ruta = "/api/v1/projects/acme/abierto/forks"

	code, obj, _, _ := f.get(ruta, "")
	if code != 200 || obj["next_cursor"] != nil || obj["truncated"] != nil {
		t.Fatalf("una sola página no trae cursor: %d %v", code, obj)
	}

	ctx := context.Background()
	for i := range 200 { // con «derivado» son 201
		name := fmt.Sprintf("copia-%03d", i)
		p, err := f.q.CreateProject(ctx, store.CreateProjectParams{OrgID: f.org.ID, Slug: name, Name: name, JigdProject: name, Visibility: "public"})
		if err != nil {
			t.Fatal(err)
		}
		cut := int64(1)
		if err := f.q.SetProjectOrigin(ctx, store.SetProjectOriginParams{ID: p.ID, OriginProjectID: &f.pub.ID, OriginTx: &cut}); err != nil {
			t.Fatal(err)
		}
	}
	token := f.token(t, f.ana, f.ana, authz.ProjectRead)
	code, obj, _, _ = f.get(ruta, token)
	next, _ := obj["next_cursor"].(string)
	if code != 200 || obj["total"] != float64(200) || obj["truncated"] != true || next == "" {
		t.Fatalf("primera página: %d total=%v truncated=%v cursor=%q", code, obj["total"], obj["truncated"], next)
	}
	seen := map[any]bool{}
	for _, row := range obj["data"].([]any) {
		seen[row.(map[string]any)["project"]] = true
	}
	code, obj, _, _ = f.get(ruta+"?cursor="+next, token)
	if code != 200 || obj["total"] != float64(1) || obj["next_cursor"] != nil {
		t.Fatalf("segunda página: %d %v", code, obj)
	}
	if last := obj["data"].([]any)[0].(map[string]any)["project"]; seen[last] {
		t.Errorf("repite %v", last)
	}

	for _, bad := range []string{"%21%21", base64.RawURLEncoding.EncodeToString([]byte("ayer"))} {
		if code, obj, _, _ := f.get(ruta+"?cursor="+bad, token); code != 400 || errCode(obj) != "invalid_cursor" {
			t.Errorf("cursor %q: %d %v", bad, code, obj)
		}
	}
}
