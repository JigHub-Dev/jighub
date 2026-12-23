package api_test

import (
	"context"
	"net/url"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Colaborar basta para crear etiquetas, cambiar su color y descripción y mandarlas a la papelera, también a un agente.
// Renombrar, fusionar y tapar las de la organización sigue siendo de quien mantiene; un lector o un token sin ese alcance,
// nada.
func TestQuienColaboraGestionaEtiquetasSinRenombrarNiFusionar(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	ctx := context.Background()
	f.projectRole(t, f.pub, f.bot, "contributor") // el agente necesita su propio rol, además del de Ana
	base := "/api/v1/projects/acme/abierto/labels"
	colabora := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectLand)
	agente := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand)
	sinAlcance := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)

	for _, tok := range []string{colabora, agente} {
		nombre := "de-colaborador"
		if tok == agente {
			nombre = "de-agente"
		}
		if code, obj, _ := f.send("POST", base, tok, `{"name":"`+nombre+`","color":"ff0000"}`); code != 201 {
			t.Fatalf("crear %s: %d %v", nombre, code, obj)
		}
		if code, obj, _ := f.send("PATCH", base+"/"+nombre, tok, `{"name":"`+nombre+`","color":"00ff00","description":"x"}`); code != 200 {
			t.Fatalf("color y descripción: %d %v", code, obj)
		}
		if code, obj, _ := f.send("PATCH", base+"/"+nombre, tok, `{"name":"otra"}`); code != 403 {
			t.Fatalf("renombrar: %d %v", code, obj)
		}
		if code, obj, _ := f.send("POST", base+"/"+nombre+"/merge", tok, `{"into":"bug"}`); code != 403 {
			t.Fatalf("fusionar: %d %v", code, obj)
		}
		if code, obj, _ := f.send("POST", base+"/defaults", tok, ""); code != 403 {
			t.Fatalf("añadir el juego: %d %v", code, obj)
		}
		if code, obj, _ := f.send("DELETE", base+"/"+nombre, tok, ""); code != 204 {
			t.Fatalf("borrar: %d %v", code, obj)
		}
		var guardadas int
		if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM trash_entries WHERE kind = 'label' AND name = $1`, nombre).Scan(&guardadas); err != nil || guardadas != 1 {
			t.Fatalf("%s no quedó en la papelera: %d %v", nombre, guardadas, err)
		}
	}

	// El juego de la organización no se tapa desde abajo.
	org, err := f.q.ListOrgLabels(ctx, f.org.ID)
	if err != nil || len(org) == 0 {
		t.Fatalf("la organización debe tener etiquetas: %v %d", err, len(org))
	}
	if code, obj, _ := f.send("POST", base, colabora, `{"name":"`+org[0].Name+`","color":"000000"}`); code != 403 {
		t.Fatalf("tapar una heredada: %d %v", code, obj)
	}
	if code, obj, _ := f.send("DELETE", base+"/"+url.PathEscape(org[0].Name), colabora, ""); code != 403 {
		t.Fatalf("borrar una heredada: %d %v", code, obj)
	}

	if code, obj, _ := f.send("POST", base, sinAlcance, `{"name":"no","color":"ff0000"}`); code != 403 {
		t.Fatalf("un token sin project.land: %d %v", code, obj)
	}
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &f.beto.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	lector := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectLand)
	if code, obj, _ := f.send("POST", "/api/v1/projects/acme/cerrado/labels", lector, `{"name":"no","color":"ff0000"}`); code != 403 {
		t.Fatalf("un lector: %d %v", code, obj)
	}
}
