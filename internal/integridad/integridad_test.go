package integridad_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/dbtest"
	"jighub/internal/integridad"
	"jighub/internal/jigd"
)

// jigFijo tiene los proyectos de la lista; el resto no existen.
type jigFijo []string

func (j jigFijo) Projects(context.Context) ([]string, error) { return j, nil }
func (j jigFijo) Log(context.Context, string, uint64, uint64, int) (jigd.LogResult, error) {
	return jigd.LogResult{}, &jigd.Error{Code: "NotFound"}
}

func TestRevisarDiceLoQueFalta(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	dir := t.TempDir()
	var org, project, release uuid.UUID
	uno := func(dest *uuid.UUID, sql string, args ...any) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, args...).Scan(dest); err != nil {
			t.Fatal(err)
		}
	}
	uno(&org, `INSERT INTO organizations (slug, name) VALUES ('equipo', 'Equipo') RETURNING id`)
	uno(&project, `INSERT INTO projects (org_id, slug, name, jigd_project) VALUES ($1, 'esta', 'esta', 'esta') RETURNING id`, org)
	var perdido uuid.UUID
	uno(&perdido, `INSERT INTO projects (org_id, slug, name, jigd_project) VALUES ($1, 'perdido', 'perdido', 'perdido') RETURNING id`, org)
	uno(&release, `INSERT INTO releases (project_id, tag, tx, title, created_by) VALUES ($1, 'v1', 1, 'v1', 'ana') RETURNING id`, project)

	contenido := []byte("hola")
	suma := sha256.Sum256(contenido)
	if err := os.WriteFile(filepath.Join(dir, "bien"), contenido, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cambiado"), []byte("HOLA"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, clave := range []string{"bien", "cambiado", "no-esta"} {
		var id uuid.UUID
		uno(&id, `INSERT INTO release_attachments (release_id, name, size, sha256, storage_key, uploaded_by)
			VALUES ($1, $2, 4, $3, $2, 'ana') RETURNING id`, release, clave, hex.EncodeToString(suma[:]))
	}
	var asset uuid.UUID
	uno(&asset, `INSERT INTO release_assets (release_id, format, name, state, size, storage_key) VALUES ($1, 'zip', 'v1.zip', 'ready', 4, 'no-esta.zip') RETURNING id`, release)

	grupo := func(inf integridad.Informe, clave string) integridad.Grupo {
		for _, g := range inf.Groups {
			if g.Key == clave {
				return g
			}
		}
		t.Fatalf("no está el grupo %s", clave)
		return integridad.Grupo{}
	}
	inf := integridad.Revisar(ctx, pool, jigFijo{"esta"}, dir, integridad.Opciones{})
	if g := grupo(inf, integridad.Proyectos); g.Total != 2 || g.Good != 1 || g.Bad != 1 || g.Problems[0].ID != perdido {
		t.Errorf("proyectos: %+v", g)
	}
	if g := grupo(inf, integridad.Adjuntos); g.Total != 3 || g.Good != 2 || g.Bad != 1 {
		t.Errorf("adjuntos sin sumas: %+v", g)
	}
	// Una descarga se puede volver a construir: avisa, no se ha perdido nada.
	if g := grupo(inf, integridad.Descargas); g.Bad != 0 || g.Warn != 1 {
		t.Errorf("descargas: %+v", g)
	}
	if inf.OK || !inf.Complete {
		t.Errorf("informe: ok=%v completo=%v", inf.OK, inf.Complete)
	}
	inf = integridad.Revisar(ctx, pool, jigFijo{"esta"}, dir, integridad.Opciones{Sumas: true})
	if g := grupo(inf, integridad.Adjuntos); g.Good != 1 || g.Bad != 2 {
		t.Errorf("adjuntos con sumas: %+v", g)
	}

	var sinNombres, conNombres strings.Builder
	integridad.Escribir(&sinNombres, inf, false)
	integridad.Escribir(&conNombres, inf, true)
	if strings.Contains(sinNombres.String(), "perdido (") || !strings.Contains(sinNombres.String(), perdido.String()) {
		t.Errorf("sin nombres:\n%s", sinNombres.String())
	}
	if !strings.Contains(conNombres.String(), "falta: perdido (") {
		t.Errorf("con nombres:\n%s", conNombres.String())
	}
}
