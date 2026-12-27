package web_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/store"
)

// La prueba de un cambio, arriba en su página, la ve quien ve el proyecto: a quien no, no le llega nada; a quien no es
// miembro, sin claves; la anclada a un issue se apaga con la sección; y sin prueba no sale ni pide idas de más.
func TestLaPruebaDelCambioSegunQuienMira(t *testing.T) {
	e, contador := countingEnv(t)
	e.login(t) // ana, dueña
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	ana := mustUser(t, e, "ana")
	bea, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "bea", DisplayName: "Bea"})
	if err != nil {
		t.Fatal(err)
	}
	luis, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "luis", DisplayName: "Luis"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: bea.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &bea.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	for tx := 1; tx <= 2; tx++ {
		e.sql(t, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, human, motive, task, folder, files, has_notes, landed_at)
			VALUES ($1, $2, $3, 'land', 'robot', 'ana', 'motivo', 't', 'f', 1, false, now() - interval '1 hour')`, p.ID, tx, tx-1)
	}
	const cambio, otro = "/equipo/jig/cambio/2", "/equipo/jig/cambio/1"
	const bloque = `id="prueba-cambio"`
	idas := func() (int, string) {
		t.Helper()
		e.get(t, cambio) // lo que se guarda por @N ya está
		var pagina string
		antes := contador.idas
		contador.during(func() { pagina = expect(t, e.get(t, cambio), 200) })
		return contador.idas - antes, pagina
	}
	sinPrueba, antes := idas()
	for _, no := range []string{"Qué cambia para quien lo usa", "Adjuntos"} {
		if strings.Contains(antes, no) {
			t.Errorf("sin prueba sale %q", no)
		}
	}

	clave := "ghp_" + strings.Repeat("Zq7Rm2", 6)
	png := []byte("\x89PNG\r\n\x1a\n-prueba")
	dejar := func(nombre string, datos []byte) (id string) {
		t.Helper()
		if err := e.pl.QueryRow(ctx, `INSERT INTO request_files (project_id, change_tx, name, bytes, created_by_name, agent)
			VALUES ($1, 2, $2, $3, 'robot', true) RETURNING id::text`, p.ID, nombre, len(datos)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		e.sql(t, `INSERT INTO request_file_versions (file_id, project_id, rev, data, by_name) VALUES ($1::uuid, $2, 1, $3, 'robot')`, id, p.ID, datos)
		return id
	}
	captura := dejar("despues.png", png)
	e.sql(t, `INSERT INTO request_proofs (project_id, change_tx, rev, what, try_url, shots, changes, created_by_name, agent)
		VALUES ($1, 2, 1, $2, 'https://staging.example/x', $3::text::jsonb, '{2}', 'robot', true)`, p.ID,
		"Ya se puede **exportar** <script>alert(1)</script> con "+clave,
		`[{"caption":"La pantalla","after":{"id":"`+captura+`","name":"despues.png","rev":1}}]`)
	e.sql(t, `INSERT INTO request_proofs (project_id, issue_number, rev, what, changes, created_by_name, agent)
		VALUES ($1, 7, 1, 'Lo del issue siete', '{1}', 'robot', true)`, p.ID)
	conPrueba, _ := idas()
	if conPrueba > max(sinPrueba, topeIdasDuena) {
		t.Errorf("con prueba, %d idas; sin ella eran %d", conPrueba, sinPrueba)
	}
	t.Logf("idas de la dueña: %d sin prueba, %d con ella", sinPrueba, conPrueba)
	dejar("informe.md", []byte("# Cómo lo comprobé a mano"))

	suyo := []string{bloque, "<strong>exportar</strong>", "https://staging.example/x", "/equipo/jig/pedido-archivo/" + captura + "?rev=1", "informe.md", "Cómo lo comprobé a mano"}
	ve := func(quien string, tapada bool) {
		t.Helper()
		got := expect(t, e.get(t, cambio), 200, suyo...)
		if strings.Contains(got, "<script>alert(1)") {
			t.Errorf("%s: el texto de la prueba ejecuta", quien)
		}
		if strings.Contains(got, clave) == tapada {
			t.Errorf("%s: clave a la vista=%v", quien, !tapada)
		}
		if strings.Count(got, "despues.png") > 0 && strings.Contains(got, ">despues.png</a>") {
			t.Errorf("%s: la captura sale otra vez como adjunto", quien)
		}
	}
	noVe := func(quien string) {
		t.Helper()
		w := e.get(t, cambio)
		b := body(w)
		if w.Code == 200 {
			t.Errorf("%s: %d", quien, w.Code)
		}
		for _, no := range []string{"exportar", "informe", captura, "staging.example"} {
			if strings.Contains(b, no) {
				t.Errorf("%s ve %q de un proyecto privado", quien, no)
			}
		}
	}
	ve("dueña", false)
	expect(t, e.get(t, otro), 200, bloque, "Lo del issue siete")
	e.sessionFor(t, bea.ID)
	ve("miembro", false)
	e.sessionFor(t, luis.ID)
	noVe("ajeno")
	e.cookie = nil
	noVe("sin sesión")

	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, luis.ID)
	ve("ajeno en público", true)
	e.cookie = nil
	ve("sin sesión en público", true)

	e.sql(t, `UPDATE projects SET issues_off = true WHERE id = $1`, p.ID)
	e.sessionFor(t, ana.ID)
	if got := expect(t, e.get(t, otro), 200); strings.Contains(got, "Lo del issue siete") {
		t.Error("con los issues apagados sale la prueba de un issue")
	}
	ve("dueña sin issues", false)
}
