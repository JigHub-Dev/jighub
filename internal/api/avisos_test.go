package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

type marcadoresAPI map[string]uint64

func (m marcadoresAPI) Markers(context.Context, string) (jigd.MarkersResult, error) {
	var out jigd.MarkersResult
	for name, tx := range m {
		out.Markers = append(out.Markers, jigd.MarkerInfo{Name: name, Kind: "moving", Tx: tx})
	}
	return out, nil
}

// withAvisos conecta las rutas de «Avisarme» y de reportes; ana mantiene el proyecto público.
func (f *fixture) withAvisos(t *testing.T) {
	t.Helper()
	f.a.SetCommunity(api.CommunityTools{Pool: f.pool, Jig: marcadoresAPI{"produccion": 2}})
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
}

func TestAPIReportesDeSeguridadPidenSuPermiso(t *testing.T) {
	f := setup(t)
	f.withAvisos(t)
	const base = "/api/v1/projects/acme/abierto/security-reports"
	// Ningún otro permiso lo incluye.
	rest := f.token(t, f.beto, f.beto, authz.TokenGrantable...)
	reporter := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectSecurityReports)
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSecurityReports)
	maintBlind := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)
	// Solo en el token personal de su titular: a un agente no se le emite.
	if _, _, err := f.tok.Create(context.Background(), f.caller(f.ana), tokens.CreateInput{Owner: f.bot, Name: "t",
		Permissions: []authz.Action{authz.ProjectSecurityReports}}); err == nil {
		t.Error("se emitió el permiso de reportes a un agente")
	}
	if authz.IsTokenGrantable(authz.ProjectSecurityReports) {
		t.Error("una aplicación OAuth podría pedirlo")
	}
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)

	const body = `{"title":"Inyeccion en el buscador","body":"Pasos para repetirlo"}`
	if code, _, _ := f.send("POST", base, rest, body); code != http.StatusForbidden {
		t.Errorf("sin el permiso se pudo reportar: %d", code)
	}
	if code, _, _ := f.send("POST", base, agent, body); code != http.StatusForbidden {
		t.Errorf("un agente pudo reportar: %d", code)
	}
	code, obj, _ := f.send("POST", base, reporter, body)
	if code != http.StatusCreated {
		t.Fatalf("reportar: %d %v", code, obj)
	}
	id, _ := obj["id"].(string)

	for name, tok := range map[string]string{"sin el permiso": rest, "quien mantiene sin el permiso": maintBlind, "un agente": agent, "sin token": ""} {
		if code, _, rows := f.send("GET", base, tok, ""); code != http.StatusOK || len(rows) != 0 {
			t.Errorf("%s ve la lista: %d %v", name, code, rows)
		}
		if code, _, _ := f.send("GET", base+"/"+id, tok, ""); code != http.StatusNotFound {
			t.Errorf("%s ve el reporte: %d", name, code)
		}
	}
	for _, tok := range []string{reporter, maint} {
		if code, obj, _ := f.send("GET", base+"/"+id, tok, ""); code != http.StatusOK || obj["body"] != "Pasos para repetirlo" {
			t.Fatalf("quien envía y quien mantiene lo leen: %d %v", code, obj)
		}
	}
	if code, _, _ := f.send("POST", base+"/"+id+"/state", reporter, `{"state":"aceptado"}`); code == http.StatusOK {
		t.Error("quien reporta cambió el estado")
	}
	if code, obj, _ := f.send("POST", base+"/"+id+"/state", maint, `{"state":"aceptado"}`); code != http.StatusOK {
		t.Fatalf("aceptar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/"+id+"/publish", maint, `{"title":"Aviso","body":"Actualiza a la 2","fixed_tx":2}`); code != http.StatusOK {
		t.Fatalf("publicar: %d %v", code, obj)
	}
	// Publicado, cualquiera ve el aviso y nada de lo privado.
	code, obj, _ = f.send("GET", base+"/"+id, "", "")
	if code != http.StatusOK || obj["private"] != false {
		t.Fatalf("aviso público: %d %v", code, obj)
	}
	for _, hidden := range []string{"title", "body", "reporter", "messages", "state_note"} {
		if _, there := obj[hidden]; there {
			t.Errorf("el aviso público lleva %s", hidden)
		}
	}
	if code, _, _ := f.send("DELETE", base+"/"+id, reporter, ""); code == http.StatusNoContent {
		t.Error("quien reporta borró el reporte")
	}
	if code, _, _ := f.send("DELETE", base+"/"+id, maint, ""); code != http.StatusNoContent {
		t.Errorf("borrar: %d", code)
	}
}

func TestAPIAvisarme(t *testing.T) {
	f := setup(t)
	f.withAvisos(t)
	const path = "/api/v1/projects/acme/abierto/release-watch"
	reader := f.token(t, f.beto, f.beto, authz.ProjectRead)
	writer := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)

	if code, _, _ := f.send("PUT", path, reader, `{"releases":true}`); code != http.StatusForbidden {
		t.Errorf("un token de solo lectura cambió los avisos: %d", code)
	}
	if code, _, _ := f.send("PUT", path, agent, `{"releases":true}`); code != http.StatusForbidden {
		t.Errorf("un agente pidió avisos: %d", code)
	}
	if code, _, _ := f.send("PUT", path, writer, `{"markers":["no-existe"]}`); code != http.StatusUnprocessableEntity {
		t.Errorf("un marcador que no existe: %d", code)
	}
	if code, obj, _ := f.send("PUT", path, writer, `{"releases":true,"markers":["produccion"]}`); code != http.StatusOK {
		t.Fatalf("guardar: %d %v", code, obj)
	}
	code, obj, _ := f.send("GET", path, reader, "")
	if code != http.StatusOK || obj["releases"] != true {
		t.Fatalf("leer: %d %v", code, obj)
	}
	if markers, _ := obj["markers"].([]any); len(markers) != 1 || markers[0].(map[string]any)["watching"] != true {
		t.Errorf("marcadores: %v", obj["markers"])
	}
	if code, _, _ := f.send("GET", strings.Replace(path, "abierto", "cerrado", 1), reader, ""); code != http.StatusNotFound {
		t.Errorf("proyecto que no se ve: %d", code)
	}

	// La lista de todos sus proyectos: con user.read, y no para un agente.
	const mine = "/api/v1/user/release-watches"
	me := f.token(t, f.beto, f.beto, authz.UserRead, authz.ProjectRead)
	code, obj, _ = f.send("GET", mine, me, "")
	rows, _ := obj["data"].([]any)
	if code != http.StatusOK || len(rows) != 1 || rows[0].(map[string]any)["project"] != "acme/abierto" || rows[0].(map[string]any)["releases"] != true {
		t.Fatalf("lista: %d %v", code, obj)
	}
	if code, _, _ := f.send("GET", mine, reader, ""); code != http.StatusForbidden {
		t.Errorf("sin user.read: %d", code)
	}
	if code, _, _ := f.send("GET", mine, f.token(t, f.bot, f.ana, authz.UserRead), ""); code != http.StatusForbidden {
		t.Errorf("un agente vio avisos: %d", code)
	}
}

func TestAPIRutasSeguidas(t *testing.T) {
	f := setup(t)
	f.withAvisos(t)
	const path = "/api/v1/projects/acme/abierto/path-watch"
	writer := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)

	if code, _, _ := f.send("PUT", path, agent, `{"paths":["src"]}`); code != http.StatusForbidden {
		t.Errorf("un agente pidió avisos: %d", code)
	}
	if code, obj, _ := f.send("GET", path, writer, ""); code != http.StatusOK || len(obj["paths"].([]any)) != 0 {
		t.Errorf("vacío: %d %v", code, obj)
	}
	if code, _, _ := f.send("PUT", path, writer, `{"paths":[]}`); code != http.StatusOK {
		t.Errorf("vaciar: %d", code)
	}
	if code, _, _ := f.send("GET", strings.Replace(path, "abierto", "cerrado", 1), writer, ""); code != http.StatusNotFound {
		t.Errorf("proyecto que no se ve: %d", code)
	}
}
