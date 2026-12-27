package web_test

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/autoria"
	"jighub/internal/store"
)

var opcionDeRevisor = regexp.MustCompile(`<option value="([^"]*)"`)

// aQuienPedir son los nombres que ofrece el selector de «pedir revisión».
func aQuienPedir(pagina string) []string {
	_, resto, ok := strings.Cut(pagina, `name="quien"`)
	if !ok {
		return nil
	}
	resto, _, _ = strings.Cut(resto, "</select>")
	var out []string
	for _, m := range opcionDeRevisor.FindAllStringSubmatch(resto, -1) {
		if m[1] != "" {
			out = append(out, m[1])
		}
	}
	slices.Sort(out)
	return out
}

// Un cambio con de todo (dueños del código, carriles, vínculos, nombres de antes, agentes lanzados por otros, solicitudes,
// revisiones e hilos): lo que ve cada quien no depende de en cuántas idas se lea, y lo que se quita deja de verse al momento.
func TestPaginaDeUnCambioOfreceLoSuyoACadaQuien(t *testing.T) {
	e, contador := countingEnv(t)
	lastJigd.mu.Lock()
	lastJigd.files = map[string]string{"CODEOWNERS": "* @ana @bea @pedro-viejo @equipo/nucleo @nadie @luis @robot-b @dani @carril-c\n"}
	lastJigd.mu.Unlock()
	e.login(t) // ana, dueña
	ctx := context.Background()
	ana := mustUser(t, e, "ana")
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	cuenta := func(nombre, papel string) store.User {
		t.Helper()
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: nombre, DisplayName: strings.ToUpper(nombre[:1]) + nombre[1:]})
		if err != nil {
			t.Fatal(err)
		}
		if papel != "" {
			if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: papel}); err != nil {
				t.Fatal(err)
			}
		}
		return u
	}
	rol := func(u store.User, papel string) {
		t.Helper()
		if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &u.ID, Role: papel}); err != nil {
			t.Fatal(err)
		}
	}
	bea, carl, dani := cuenta("bea", "contributor"), cuenta("carl", "contributor"), cuenta("dani", "contributor")
	luis, externa, ida := cuenta("luis", ""), cuenta("externa", ""), cuenta("ida", "")
	rol(bea, "contributor")
	rol(carl, "contributor")
	rol(externa, "contributor")
	agente := func(nombre string, responsable uuid.UUID) (id uuid.UUID) {
		t.Helper()
		if err := e.pl.QueryRow(ctx, `INSERT INTO users (handle, display_name, kind, responsible_user_id) VALUES ($1, $1, 'agent', $2) RETURNING id`, nombre, responsable).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	agente("robot", ana.ID)
	agente("robot-b", bea.ID)
	lanzado := agente("robot-lanzado", carl.ID)
	agente("robot-suelto", dani.ID)
	e.sql(t, `INSERT INTO agent_backings (source, agent_id, backer_id, started_at) VALUES (gen_random_uuid(), $1, $2, now() - interval '2 hours')`, lanzado, bea.ID)
	for tx, agent := range map[int]string{1: "robot", 2: "ana", 3: "jigd"} {
		e.sql(t, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, human, motive, task, folder, files, has_notes, landed_at)
			VALUES ($1, $2, $3, 'land', $4, 'bea', 'motivo', 't', 'f', 1, false, now() - interval '1 hour')`, p.ID, tx, tx-1, agent)
	}
	if err := autoria.Registrar(ctx, e.q, p.ID, 2, ana.ID, bea.ID); err != nil {
		t.Fatal(err)
	}
	e.sql(t, `INSERT INTO renamed_names (kind, slug, subject) VALUES ('user', 'luisito', $1), ('user', 'pedro-viejo', $2)`, luis.ID, carl.ID)
	e.sql(t, `UPDATE users SET deleted_at = now(), disabled_at = now() WHERE id = $1`, ida.ID)
	e.sql(t, `INSERT INTO trunk_counts (project_id, kind, name_hash, name, changes, last_tx)
		SELECT $1, 'agent', sha256(convert_to(n, 'UTF8')), n, 1, 2 FROM unnest($2::text[]) n ON CONFLICT DO NOTHING`, p.ID,
		[]string{"carril-a", "carril-b/sub", "carril-c", "luisito", "pedro-viejo", "ida", "robot", "jighub"})
	e.sql(t, `INSERT INTO jig_name_links (org_id, name, user_id) VALUES ($1, 'carril-a', $2), ($1, 'carril-c', $3)`, org.ID, bea.ID, dani.ID)
	equipo, err := e.q.CreateTeam(ctx, store.CreateTeamParams{OrgID: org.ID, Slug: "nucleo", Name: "Núcleo"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddTeamMember(ctx, store.AddTeamMemberParams{TeamID: equipo.ID, OrgID: org.ID, UserID: dani.ID}); err != nil {
		t.Fatal(err)
	}
	if w := e.postForm(t, "/equipo/jig/issues", url.Values{"titulo": {"Lo pedido"}, "texto": {"cuerpo"}}); w.Code != 303 {
		t.Fatalf("crear issue: %d %s", w.Code, body(w))
	}
	const base = "/equipo/jig/cambio/"
	enviar := func(quien uuid.UUID, ruta string, f url.Values) {
		t.Helper()
		e.sessionFor(t, quien)
		if w := e.postForm(t, base+ruta, f); w.Code != 303 {
			t.Fatalf("%s: %d %s", ruta, w.Code, body(w))
		}
	}
	enviar(ana.ID, "2/comentarios", url.Values{"body": {"Mira @bea esto de @robot en #1"}})
	enviar(ana.ID, "2/solicitudes", url.Values{"quien": {"dani"}, "nota": {"las pruebas"}})
	enviar(ana.ID, "1/solicitudes", url.Values{"quien": {"carl"}})
	enviar(carl.ID, "2/revision", url.Values{"estado": {"concern"}, "body": {"un reparo"}})
	enviar(bea.ID, "1/comentarios", url.Values{"body": {"visto"}})

	ver := func(nombre string, quien *store.User, tx int) (int, string) {
		t.Helper()
		e.cookie = nil
		if quien != nil {
			e.sessionFor(t, quien.ID)
		}
		ruta := fmt.Sprintf("%s%d", base, tx)
		e.get(t, ruta)
		var codigo int
		var pagina string
		antes := contador.idas
		by := contador.during(func() {
			w := e.get(t, ruta)
			codigo, pagina = w.Code, body(w)
		})
		t.Logf("%s @%d: %d, %d consultas en %d idas\n%s", nombre, tx, codigo, total(by), contador.idas-antes, strings.Join(contador.viajes, "\n"))
		volcar(t, fmt.Sprintf("pedir-%s-%d", nombre, tx), codigo, pagina)
		return codigo, pagina
	}
	todos := []struct {
		nombre string
		quien  *store.User
	}{{"duena", &ana}, {"parte", &bea}, {"miembro", &carl}, {"externa", &externa}, {"ajeno", &luis}, {"anonimo", nil}}
	ofrece := map[string][]string{}
	for tx := 1; tx <= 3; tx++ {
		for _, v := range todos {
			codigo, pagina := ver(v.nombre, v.quien, tx)
			if (v.nombre == "ajeno" || v.nombre == "anonimo") && codigo == 200 {
				t.Errorf("%s ve @%d de un proyecto privado", v.nombre, tx)
			}
			ofrece[fmt.Sprintf("%s %d", v.nombre, tx)] = aQuienPedir(pagina)
		}
	}
	// De un cambio no se ofrece quien lo escribió o lo entró con su cuenta, ni los agentes de quien tiene parte; y nunca uno mismo. Las firmas del sistema (`jigd`) no revisan.
	for quien, quiere := range map[string]string{
		"duena 1":   "bea carril-a carril-b/sub carril-c dani externa ida luisito robot-b robot-lanzado robot-suelto",
		"duena 2":   "bea carl carril-a carril-b/sub carril-c externa ida luisito robot-b robot-lanzado robot-suelto",
		"parte 2":   "carl carril-a carril-b/sub carril-c externa ida luisito robot-b robot-lanzado robot-suelto",
		"miembro 2": "bea carril-a carril-b/sub carril-c externa ida luisito robot-b robot-lanzado robot-suelto",
		"externa 2": "bea carl carril-a carril-b/sub carril-c ida luisito robot-b robot-lanzado robot-suelto",
	} {
		if got := strings.Join(ofrece[quien], " "); got != quiere {
			t.Errorf("%s ofrece %q; se esperaba %q", quien, got, quiere)
		}
	}

	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	for _, v := range todos {
		ver("publico-"+v.nombre, v.quien, 2)
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	// Lo que se quita deja de verse al momento: el rol, el acceso y el nombre en la lista.
	e.sql(t, `DELETE FROM project_roles WHERE project_id = $1 AND user_id = $2`, p.ID, externa.ID)
	if codigo, _ := ver("sin-rol", &externa, 2); codigo == 200 {
		t.Error("sin su rol, sigue viendo el cambio")
	}
	_, pagina := ver("duena-sin-externa", &ana, 2)
	if slices.Contains(aQuienPedir(pagina), "externa") {
		t.Error("se sigue ofreciendo a quien ya no tiene acceso")
	}
}
