package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/analysis"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/checks"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

// withGate conecta análisis, checks y webhooks como el servidor. ana mantiene «abierto»; beto solo contribuye.
func (f *fixture) withGate(t *testing.T) {
	t.Helper()
	wh := webhooks.New(f.q, webhooks.Config{MasterKey: []byte("0123456789abcdef0123456789abcdef"), BaseURL: "https://hub.example.com", AllowPrivate: true})
	wh.Inline = true
	cs := checks.New(f.pool, f.q)
	cs.OnReport = webhooks.Bridge{S: wh}.CheckReported // como la web: sin esto check.reported nunca sale y no se prueba qué calla
	svc := &analysis.Service{Q: f.q, Pool: f.pool, Checks: cs, OnAlert: webhooks.Bridge{S: wh}.AnalysisAlert}
	f.a.SetTools(api.Tools{Analysis: svc, Webhooks: wh})
	f.a.SetChecks(api.CheckTools{Checks: cs})
	f.seedTrunk(t, f.pub, 4)
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
}

const gateBase = "/api/v1/projects/acme/abierto"

// checkStates lee los checks de un @N con ese token (vacío: anónimo): nombre → estado. Falla si un resumen cuenta algo del
// informe.
func (f *fixture) checkStates(t *testing.T, tx, token string) map[string]string {
	t.Helper()
	code, obj, list := f.send("GET", gateBase+"/changes/"+tx+"/checks", token, "")
	if code != 200 {
		t.Fatalf("checks de @%s: %d %v", tx, code, obj)
	}
	out := map[string]string{}
	for _, x := range list {
		c := x.(map[string]any)
		summary, _ := c["summary"].(string)
		if strings.Contains(summary, "vet") || strings.Contains(summary, "a/b.go") || strings.ContainsAny(summary, "0123456789%") {
			t.Errorf("el resumen, que es público, cuenta demasiado: %q", summary)
		}
		out[c["name"].(string)] = c["state"].(string)
	}
	return out
}

func TestAnalisisComoCheck(t *testing.T) {
	f := setup(t)
	f.withGate(t)
	admin := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectChecks, authz.ProjectLand, authz.ProjectSettings)
	ci := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectChecks)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings)

	// Sin umbrales no hay check.
	if code, obj, _ := f.send("POST", gateBase+"/changes/1/analysis/sarif", ci, sarifOne); code != 201 {
		t.Fatalf("enviar: %d %v", code, obj)
	}
	if got := f.checkStates(t, "1", admin); len(got) != 0 {
		t.Fatalf("sin ajustes: %v", got)
	}

	set := `{"gate_severity":"high","gate_coverage":80}`
	for _, tok := range []string{ci, beto} {
		if code, _, _ := f.send("PUT", gateBase+"/analysis/settings", tok, set); code != 403 {
			t.Errorf("cambiar ajustes sin mantener: %d", code)
		}
	}
	if code, _, _ := f.send("GET", gateBase+"/analysis/settings", ci, ""); code != 403 {
		t.Errorf("leer ajustes sin project.land: %d", code)
	}
	for _, bad := range []string{`{"gate_severity":"todo"}`, `{"gate_coverage":101}`, `{"gate_coverage":-1}`} {
		if code, _, _ := f.send("PUT", gateBase+"/analysis/settings", admin, bad); code != 422 {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if code, obj, _ := f.send("PUT", gateBase+"/analysis/settings", admin, set); code != 200 || obj["notify"] != true {
		t.Fatalf("guardar: %d %v", code, obj)
	}
	// Guardar pone al día los vigentes.
	if got := f.checkStates(t, "1", admin); got[analysis.CheckResults] != "failure" {
		t.Fatalf("al poner el umbral: %v", got)
	}
	if code, obj, _ := f.send("POST", gateBase+"/changes/2/analysis/coverage?format=lcov", ci, "SF:a/b.go\nDA:1,1\nDA:2,0\nend_of_record\n"); code != 201 {
		t.Fatalf("cobertura: %d %v", code, obj)
	}
	if got := f.checkStates(t, "2", admin); got[analysis.CheckCoverage] != "failure" || got[analysis.CheckResults] != "" {
		t.Fatalf("50 %% con mínimo 80: %v", got)
	}

	// Una CI no puede escribir esos nombres, ni parecidos.
	for _, name := range []string{"jighub/analisis", "JigHub/Analisis", "jighub / cobertura", "jighub\u200b/analisis", "jighub\uff0fx"} {
		if code, obj, _ := f.send("POST", gateBase+"/changes/1/checks", ci, `{"name":"`+name+`","state":"success"}`); code != 422 {
			t.Errorf("%q: %d %v", name, code, obj)
		}
	}
	if got := f.checkStates(t, "1", admin); got[analysis.CheckResults] != "failure" || len(got) != 1 {
		t.Fatalf("una CI cambió el check: %v", got)
	}

	// Descartar y reabrir lo recalculan.
	_, _, found := f.send("GET", gateBase+"/analysis/findings?tx=1", admin, "")
	id := found[0].(map[string]any)["id"].(string)
	if code, _, _ := f.send("POST", gateBase+"/analysis/findings/"+id+"/dismiss", admin, `{"reason":"de prueba"}`); code != 204 {
		t.Fatal("no descartó")
	}
	if got := f.checkStates(t, "1", admin); got[analysis.CheckResults] != "success" {
		t.Fatalf("descartado: %v", got)
	}
	if code, _, _ := f.send("POST", gateBase+"/analysis/findings/"+id+"/reopen", admin, ""); code != 204 {
		t.Fatal("no reabrió")
	}
	if got := f.checkStates(t, "1", admin); got[analysis.CheckResults] != "failure" {
		t.Fatalf("reabierto: %v", got)
	}

	// Quitar el umbral no deja el rojo colgado.
	if code, _, _ := f.send("PUT", gateBase+"/analysis/settings", admin, `{"gate_coverage":40}`); code != 200 {
		t.Fatal("no guardó")
	}
	if got := f.checkStates(t, "1", admin); got[analysis.CheckResults] != "success" {
		t.Fatalf("sin umbral: %v", got)
	}
	if got := f.checkStates(t, "2", admin); got[analysis.CheckCoverage] != "success" {
		t.Fatalf("50 %% con mínimo 40: %v", got)
	}

	// Borrar el último informe lo deja pendiente.
	_, _, reports := f.send("GET", gateBase+"/analysis/reports?tx=2", admin, "")
	if code, _, _ := f.send("DELETE", gateBase+"/analysis/reports/"+reports[0].(map[string]any)["id"].(string), admin, ""); code != 204 {
		t.Fatal("no borró")
	}
	if got := f.checkStates(t, "2", admin); got[analysis.CheckCoverage] != "pending" {
		t.Fatalf("sin informes: %v", got)
	}
}

func TestAnalisisNoPisaElCheckDeOtraFuente(t *testing.T) {
	f := setup(t)
	f.withGate(t)
	admin := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectChecks, authz.ProjectLand, authz.ProjectSettings)
	// Uno que una CI hubiera escrito con ese nombre antes de reservarlo.
	if _, err := f.q.UpsertChangeCheck(context.Background(), store.UpsertChangeCheckParams{ProjectID: f.pub.ID, Tx: 1, Name: analysis.CheckResults,
		State: "success", ReportedByKind: "user", ReportedByID: &f.ana.ID, ReportedByName: "ana", Source: "api"}); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := f.send("PUT", gateBase+"/analysis/settings", admin, `{"gate_severity":"low"}`); code != 200 {
		t.Fatal("no guardó")
	}
	if code, obj, _ := f.send("POST", gateBase+"/changes/1/analysis/sarif", admin, sarifOne); code != 201 {
		t.Fatalf("enviar: %d %v", code, obj)
	}
	if got := f.checkStates(t, "1", admin); got[analysis.CheckResults] != "success" {
		t.Fatalf("el informe pisó el check de otra fuente: %v", got)
	}
}

// El check de resultados no existe para quien no ve los resultados: ni en la lista, ni por su nombre, ni en el historial, ni
// en la cuenta del cambio, ni sale por el webhook check.reported o la actividad.
func TestAnalisisCheckSoloParaQuienVeResultados(t *testing.T) {
	f := setup(t)
	f.withGate(t)
	admin := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectChecks, authz.ProjectLand, authz.ProjectSettings)
	ci := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectChecks)
	rd := f.token(t, f.ana, f.ana, authz.ProjectRead)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectLand) // contribuye: ve los resultados

	all := newRecv()
	t.Cleanup(all.srv.Close)
	if code, obj, _ := f.send("POST", gateBase+"/webhooks", admin, `{"name":"todo","url":"`+all.srv.URL+`","events":["*"]}`); code != 201 {
		t.Fatalf("webhook: %d %v", code, obj)
	}
	if code, _, _ := f.send("PUT", gateBase+"/analysis/settings", admin, `{"gate_severity":"high","gate_coverage":80,"notify":false}`); code != 200 {
		t.Fatal("no guardó")
	}
	if code, obj, _ := f.send("POST", gateBase+"/changes/1/analysis/sarif", ci, sarifOne); code != 201 {
		t.Fatalf("enviar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", gateBase+"/changes/1/analysis/coverage?format=lcov", ci, "SF:a/b.go\nDA:1,0\nend_of_record\n"); code != 201 {
		t.Fatalf("cobertura: %d %v", code, obj)
	}

	for name, tok := range map[string]string{"anónimo": "", "solo lectura": rd, "quien reporta": ci} {
		got := f.checkStates(t, "1", tok)
		if len(got) != 1 || got[analysis.CheckCoverage] != "failure" {
			t.Errorf("%s: %v", name, got)
		}
		if code, _, _ := f.send("GET", gateBase+"/changes/1/checks/jighub%2Fanalisis/history", tok, ""); code != 404 {
			t.Errorf("%s, historial: %d", name, code)
		}
		_, _, changes := f.send("GET", gateBase+"/changes", tok, "")
		for _, x := range changes {
			c := x.(map[string]any)
			if c["tx"] == float64(1) && c["checks"].(map[string]any)["total"] != float64(1) {
				t.Errorf("%s, cuenta en la lista: %v", name, c["checks"])
			}
		}
	}
	for name, tok := range map[string]string{"quien mantiene": admin, "quien entra cambios": beto} {
		if got := f.checkStates(t, "1", tok); got[analysis.CheckResults] != "failure" || len(got) != 2 {
			t.Errorf("%s: %v", name, got)
		}
		if code, _, _ := f.send("GET", gateBase+"/changes/1/checks/jighub%2Fanalisis/history", tok, ""); code != 200 {
			t.Errorf("%s, historial: %d", name, code)
		}
	}

	covered := false
	for _, b := range all.body {
		covered = covered || strings.Contains(string(b), analysis.CheckCoverage)
		if strings.Contains(string(b), analysis.CheckResults) {
			t.Errorf("el check reservado salió por webhook: %s", b)
		}
	}
	if !covered {
		t.Error("el de cobertura es público y sí avisa")
	}
	var leaked int
	if err := f.pool.QueryRow(context.Background(), "SELECT count(*) FROM events WHERE to_jsonb(events)::text LIKE '%jighub/analisis%'").Scan(&leaked); err != nil || leaked != 0 {
		t.Errorf("en la actividad: %d %v", leaked, err)
	}
}

func (f *fixture) verified(t *testing.T, tx, run int, green bool) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), "INSERT INTO verify_runs (project_id, run_ms, ok, scope, tip, duration_ms) VALUES ($1, $2, $3, 'full', $4, 1)", f.pub.ID, run, green, tx); err != nil {
		t.Fatal(err)
	}
}

func TestAnalisisUmbralSoloSobreLoNuevo(t *testing.T) {
	f := setup(t)
	f.withGate(t)
	admin := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectChecks, authz.ProjectLand, authz.ProjectSettings)
	upload := func(tx, sarif string) string {
		t.Helper()
		if code, obj, _ := f.send("POST", gateBase+"/changes/"+tx+"/analysis/sarif", admin, sarif); code != 201 {
			t.Fatalf("enviar @%s: %d %v", tx, code, obj)
		}
		return f.checkStates(t, tx, admin)[analysis.CheckResults]
	}
	if code, _, _ := f.send("PUT", gateBase+"/analysis/settings", admin, `{"gate_severity":"high","notify":false}`); code != 200 {
		t.Fatal("no guardó")
	}
	// Sin verde anterior, todo es nuevo.
	if got := upload("1", sarifOne); got != "failure" {
		t.Fatalf("sin verde: %s", got)
	}
	// Con @1 en verde y su informe, lo mismo en @2 ya no es nuevo.
	f.verified(t, 1, 100, true)
	if got := upload("2", sarifOne); got != "success" {
		t.Fatalf("ya estaba en el verde: %s", got)
	}
	// Otra herramienta no tiene informe en el verde: todo lo suyo es nuevo.
	if got := upload("2", strings.Replace(sarifOne, `"name":"vet"`, `"name":"otra"`, 1)); got != "failure" {
		t.Fatalf("herramienta sin informe en el verde: %s", got)
	}
	// Un @N que luego salió en rojo no sirve de referencia: aunque @2 ya traía el hallazgo, el último verde sigue siendo @1.
	moved := strings.Replace(sarifOne, "a/b.go", "c/d.go", 1)
	upload("2", moved)
	f.verified(t, 2, 200, true)
	f.verified(t, 2, 300, false)
	if got := upload("3", moved); got != "failure" {
		t.Fatalf("comparó con un @N en rojo: %s", got)
	}
	// Con @3 en verde, @4 ya no lo cuenta.
	f.verified(t, 3, 400, true)
	if got := upload("4", moved); got != "success" {
		t.Fatalf("ya estaba en @3: %s", got)
	}
	// La opción de contar todo.
	if code, obj, _ := f.send("PUT", gateBase+"/analysis/settings", admin, `{"gate_severity":"high","gate_all":true,"notify":false}`); code != 200 || obj["gate_all"] != true {
		t.Fatalf("guardar: %d %v", code, obj)
	}
	if got := upload("2", sarifOne); got != "failure" {
		t.Fatalf("contando todo: %s", got)
	}
}

func TestAnalisisDeFabricaNoHayCheck(t *testing.T) {
	f := setup(t)
	f.withGate(t)
	admin := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectChecks, authz.ProjectLand, authz.ProjectSettings)
	if code, _, _ := f.send("POST", gateBase+"/changes/1/analysis/sarif", admin, sarifOne); code != 201 {
		t.Fatal("no entró")
	}
	_, obj, _ := f.send("GET", gateBase+"/analysis/settings", admin, "")
	if obj["gate_severity"] != "" || obj["gate_coverage"] != float64(0) || obj["gate_all"] != false {
		t.Fatalf("ajustes de fábrica: %v", obj)
	}
	if f.analysisRows(t, "change_checks") != 0 {
		t.Fatal("sin ajustar nada no se escribe ningún check")
	}
}

// Un informe que quita resultados abiertos deja en la auditoría quién lo envió.
func TestAnalisisAuditaLoQueDesaparece(t *testing.T) {
	f := setup(t)
	f.withGate(t)
	admin := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectChecks, authz.ProjectLand, authz.ProjectSettings)
	gone := func() (n int) {
		t.Helper()
		if err := f.pool.QueryRow(context.Background(), "SELECT count(*) FROM audit_events WHERE action = 'project.analysis.results.gone' AND actor_id = $1", f.ana.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	upload := func(tx, sarif string) {
		t.Helper()
		if code, obj, _ := f.send("POST", gateBase+"/changes/"+tx+"/analysis/sarif", admin, sarif); code != 201 {
			t.Fatalf("enviar @%s: %d %v", tx, code, obj)
		}
	}
	upload("1", sarifOne)
	upload("1", sarifOne) // lo mismo: nada desaparece
	upload("2", sarifOne)
	if gone() != 0 {
		t.Fatal("anotó sin que desapareciera nada")
	}
	upload("3", sarifNone) // en un @N más nuevo
	if gone() != 1 {
		t.Fatalf("informe vacío: %d", gone())
	}
	upload("2", sarifNone) // sustituir uno viejo con su mismo @N también cuenta: cambia lo que dice ese cambio
	if gone() != 2 {
		t.Fatalf("sustituir el de @2: %d", gone())
	}

	// Lo descartado ya no estaba abierto.
	upload("4", sarifOne)
	_, _, found := f.send("GET", gateBase+"/analysis/findings?tx=4", admin, "")
	id := found[0].(map[string]any)["id"].(string)
	if code, _, _ := f.send("POST", gateBase+"/analysis/findings/"+id+"/dismiss", admin, `{"reason":"x"}`); code != 204 {
		t.Fatal("no descartó")
	}
	upload("4", sarifNone)
	if gone() != 2 {
		t.Fatalf("quitar lo descartado: %d", gone())
	}
}

// notices son los avisos de análisis de una persona.
func (f *fixture) notices(t *testing.T, user store.User) (n int, text string) {
	t.Helper()
	if err := f.pool.QueryRow(context.Background(), "SELECT count(*), coalesce(string_agg(title || ' ' || body, ' '), '') FROM notifications WHERE user_id = $1 AND kind = 'analisis-grave'", user.ID).Scan(&n, &text); err != nil {
		t.Fatal(err)
	}
	return n, text
}

func TestAnalisisAvisaUnaVez(t *testing.T) {
	f := setup(t)
	f.withGate(t)
	admin := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectChecks, authz.ProjectLand, authz.ProjectSettings)
	noLand := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)

	all, marked := newRecv(), newRecv()
	t.Cleanup(all.srv.Close)
	t.Cleanup(marked.srv.Close)
	if code, obj, _ := f.send("POST", gateBase+"/webhooks", admin, `{"name":"todo","url":"`+all.srv.URL+`","events":["*"]}`); code != 201 {
		t.Fatalf("webhook de todo: %d %v", code, obj)
	}
	body := `{"name":"graves","url":"` + marked.srv.URL + `","events":["analysis.security"]}`
	if code, _, _ := f.send("POST", gateBase+"/webhooks", noLand, body); code != 403 {
		t.Fatalf("pedir analysis.security sin project.land: %d", code)
	}
	code, obj, _ := f.send("POST", gateBase+"/webhooks", admin, body)
	if code != 201 {
		t.Fatalf("webhook: %d %v", code, obj)
	}
	hook := gateBase + "/webhooks/" + obj["id"].(string)
	for _, path := range []string{hook, hook + "/deliveries"} {
		if code, _, _ := f.send("GET", path, noLand, ""); code != 403 {
			t.Errorf("GET %s sin project.land: %d", path, code)
		}
	}
	if code, _, _ := f.send("PATCH", hook, noLand, `{"url":"`+all.srv.URL+`"}`); code != 403 {
		t.Errorf("cambiar el destino sin project.land: %d", code)
	}

	// El nombre de la herramienta viene de fuera.
	hostile := strings.Replace(sarifOne, `"name":"vet"`, `"name":"<!channel> evil.example.com"`, 1)
	if code, obj, _ := f.send("POST", gateBase+"/changes/1/analysis/sarif", admin, hostile); code != 201 {
		t.Fatalf("enviar: %d %v", code, obj)
	}
	n, text := f.notices(t, f.ana)
	if n != 1 || strings.Contains(text, "evil.example.com") || strings.Contains(text, "<!") || strings.Contains(text, "mal") && strings.Contains(text, "a/b.go") {
		t.Fatalf("aviso: %d %q", n, text)
	}
	if n, _ := f.notices(t, f.beto); n != 0 {
		t.Fatal("se avisó a quien no mantiene")
	}
	if len(marked.body) != 1 {
		t.Fatalf("entregas al que lo marcó: %d", len(marked.body))
	}
	got := string(marked.body[0])
	if !strings.Contains(got, "analysis.security") || strings.Contains(got, "evil.example.com") || strings.Contains(got, "a/b.go") {
		t.Fatalf("cuerpo del webhook: %s", got)
	}
	for _, b := range all.body {
		if strings.Contains(string(b), "analysis.security") {
			t.Fatal("el comodín recibió analysis.security")
		}
	}

	// El mismo hallazgo otra vez, en el mismo @N o en otro, no avisa.
	for _, tx := range []string{"1", "2"} {
		if code, _, _ := f.send("POST", gateBase+"/changes/"+tx+"/analysis/sarif", admin, hostile); code != 201 {
			t.Fatal("no entró")
		}
	}
	if n, _ := f.notices(t, f.ana); n != 1 || len(marked.body) != 1 {
		t.Fatalf("avisó otra vez: %d avisos, %d entregas", n, len(marked.body))
	}

	// Quien pierde project.land deja de ver el aviso: se comprueba al leer (notify.Reader).
	if f.analysisRows(t, "analysis_alerted") != 1 {
		t.Fatal("no quedó apuntado")
	}

	// Al desligar se borra lo apuntado y el aviso.
	f.doubt(t, f.pub) // solo se desliga un proyecto en duda
	if n, err := f.q.UnlinkProject(context.Background(), store.UnlinkProjectParams{ID: f.pub.ID, OldName: "abierto", NewName: "abierto-desligado"}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if n, _ := f.notices(t, f.ana); n != 0 || f.analysisRows(t, "analysis_alerted") != 0 {
		t.Error("desligar dejó el aviso o lo apuntado")
	}
}

func TestAnalisisSinAviso(t *testing.T) {
	f := setup(t)
	f.withGate(t)
	admin := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectChecks, authz.ProjectLand, authz.ProjectSettings)
	if code, _, _ := f.send("PUT", gateBase+"/analysis/settings", admin, `{"notify":false}`); code != 200 {
		t.Fatal("no guardó")
	}
	if code, _, _ := f.send("POST", gateBase+"/changes/1/analysis/sarif", admin, sarifOne); code != 201 {
		t.Fatal("no entró")
	}
	// Encenderlo después no suelta lo que ya estaba.
	if code, _, _ := f.send("PUT", gateBase+"/analysis/settings", admin, `{"notify":true}`); code != 200 {
		t.Fatal("no guardó")
	}
	if code, _, _ := f.send("POST", gateBase+"/changes/2/analysis/sarif", admin, sarifOne); code != 201 {
		t.Fatal("no entró")
	}
	if n, text := f.notices(t, f.ana); n != 0 {
		t.Fatalf("no debía avisar: %q", text)
	}
}
