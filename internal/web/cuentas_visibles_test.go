package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Persona contra agente: un comentario, una discusión y la lista de miembros de un agente llevan su avatar propio y
// «agente de @responsable» con enlace; el aviso de una mención nombra la discusión.
func TestAgenteConSuResponsableYAvisoQueNombraLaDiscusion(t *testing.T) {
	e, beto, p := discEnv(t)
	ctx := context.Background()
	ana, _ := e.q.GetUserByHandle(ctx, "ana")
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robotito", DisplayName: "Robotito", ResponsibleUserID: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	openDisc(t, e, "ideas", "Cachear el diff", "Texto.", nil)
	expect(t, beto.cpost(t, "/equipo/jig/discusiones/1/comentarios", url.Values{"body": {"@ana mira esto"}}), 303)

	b := expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, "A favor", "Reportar")
	// El voto y el reporte de una respuesta van en la fila de acciones de su comentario.
	i := strings.Index(b, `class="com-acciones"`)
	if i < 0 || !strings.Contains(b[i:], "/reportar") || strings.Contains(b, `class="disc-acciones"><a class="btn btn-fantasma btn-pequeno"`) {
		t.Errorf("las acciones de la respuesta van en su comentario")
	}

	expect(t, e.get(t, "/avisos?tipo=mencion"), 200, "beto te mencionó en la discusión «Cachear el diff»")
	expect(t, e.get(t, "/avisos"), 200, "la discusión «Cachear el diff»")

	if _, err := e.pool(t).Exec(ctx, `UPDATE discussions SET author_id = $1, author_name = 'robotito' WHERE project_id = $2 AND number = 1`, bot.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE conv_comments SET author_kind = 'agent', author_id = $1, author_name = 'robotito' WHERE project_id = $2 AND role = 'comment'`, bot.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	const de = `agente de <a href="/u/ana">@ana</a>`
	b = expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, de, "avatar-agente")
	if n := strings.Count(b, de); n < 2 {
		t.Errorf("la cabecera y el comentario dicen de quién es el agente: %d", n)
	}
	expect(t, e.get(t, "/equipo/jig/discusiones"), 200, de)

	// Lo firmado por la cuenta va por su id: sigue diciendo de quién es aunque el agente sea de fuera, no tenga nada unido y su
	// nombre ya entrara cambios antes de existir.
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	otra, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE users SET responsible_user_id = NULL, responsible_org_id = $1 WHERE id = $2`, otra.ID, bot.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, motive, task, folder, files, has_notes, landed_at)
		VALUES ($1, 9001, 9000, 'land', 'robotito', 'm', 't', 'f', 1, false, '2020-01-01')`, p.ID); err != nil {
		t.Fatal(err)
	}
	b = expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, `agente de <a href="/otra">@otra</a>`)
	if n := strings.Count(b, `agente de <a href="/otra">@otra</a>`); n < 2 {
		t.Errorf("la cabecera y el comentario firmados por la cuenta: %d", n)
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE users SET responsible_org_id = NULL, responsible_user_id = $1 WHERE id = $2`, ana.ID, bot.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `DELETE FROM trunk_index WHERE project_id = $1 AND tx = 9001`, p.ID); err != nil {
		t.Fatal(err)
	}

	// Desde aquí, solo el nombre (sin cuenta que firme): manda la regla del carril.
	if _, err := e.pool(t).Exec(ctx, `UPDATE discussions SET author_id = NULL WHERE project_id = $1 AND number = 1`, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE conv_comments SET author_id = NULL WHERE project_id = $1 AND role = 'comment'`, p.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, de)

	// Si ese nombre ya entraba cambios antes de existir la cuenta, es un carril: registrarlo después no lo hace de nadie.
	if _, err := e.pool(t).Exec(ctx, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, motive, task, folder, files, has_notes, landed_at)
		VALUES ($1, 9001, 9000, 'land', 'robotito', 'm', 't', 'f', 1, false, '2020-01-01')`, p.ID); err != nil {
		t.Fatal(err)
	}
	if b := expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200); strings.Contains(b, "agente de <a") {
		t.Errorf("un carril sin cuenta ganó responsable al registrar su nombre")
	}
	// Un vínculo de autoría de la organización sí lo prueba (historia anterior a las cuentas); si es con otra cuenta, no.
	link := func(to uuid.UUID) {
		t.Helper()
		if _, err := e.q.DeleteNameLinks(ctx, store.DeleteNameLinksParams{OrgID: org.ID, Names: []string{"robotito"}}); err != nil {
			t.Fatal(err)
		}
		if to == uuid.Nil {
			return
		}
		if _, err := e.q.CreateNameLinks(ctx, store.CreateNameLinksParams{OrgID: org.ID, Names: []string{"robotito"}, UserID: to, CreatedBy: ana.ID}); err != nil {
			t.Fatal(err)
		}
	}
	link(bot.ID)
	expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, de)
	link(ana.ID)
	if b := expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200); strings.Contains(b, "agente de <a") {
		t.Errorf("el nombre está vinculado a otra cuenta y aun así muestra responsable")
	}
	link(uuid.Nil)

	// Un agente de fuera de la organización, sin rol aquí: que la cuenta sea anterior al primer cambio de su nombre no basta.
	if _, err := e.pool(t).Exec(ctx, `UPDATE trunk_index SET landed_at = now() + interval '1 hour' WHERE project_id = $1 AND tx = 9001`, p.ID); err != nil {
		t.Fatal(err)
	}
	carla, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE users SET responsible_user_id = $1 WHERE id = $2`, carla.ID, bot.ID); err != nil {
		t.Fatal(err)
	}
	if b := expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200); strings.Contains(b, "agente de <a") {
		t.Errorf("un agente de fuera ganó responsable solo por el nombre")
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE users SET responsible_user_id = NULL, responsible_org_id = $1 WHERE id = $2`, otra.ID, bot.ID); err != nil {
		t.Fatal(err)
	}
	if b := expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200); strings.Contains(b, "agente de <a") {
		t.Errorf("un agente de otra organización ganó responsable solo por el nombre")
	}
	// Con una propuesta abierta todavía no; unida, sí se dice de quién es.
	if _, err := e.pool(t).Exec(ctx, `INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_id, author_name, org_id)
		VALUES ($1, 1, 'x', 1, 'agent', $2, 'robotito', $3)`, p.ID, bot.ID, p.OrgID); err != nil {
		t.Fatal(err)
	}
	if b := expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200); strings.Contains(b, "agente de <a") {
		t.Errorf("abrir una propuesta bastó para ganar responsable")
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE proposals SET state = 'merged', merged_tx = 2, merged_by_id = $2 WHERE project_id = $1 AND number = 1`, p.ID, ana.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, `agente de <a href="/otra">@otra</a>`)
	if _, err := e.pool(t).Exec(ctx, `UPDATE users SET responsible_org_id = NULL, responsible_user_id = $1 WHERE id = $2`, carla.ID, bot.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, `agente de <a href="/u/carla">@carla</a>`)
	if _, err := e.pool(t).Exec(ctx, `UPDATE users SET responsible_org_id = NULL, responsible_user_id = $1 WHERE id = $2`, ana.ID, bot.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `DELETE FROM trunk_index WHERE project_id = $1 AND tx = 9001`, p.ID); err != nil {
		t.Fatal(err)
	}

	// Un responsable con el perfil oculto se nombra sin enlace a quien no puede abrirlo.
	if _, err := e.pool(t).Exec(ctx, `UPDATE users SET profile_hidden = true WHERE id = $1`, ana.ID); err != nil {
		t.Fatal(err)
	}
	b = expect(t, beto.get(t, "/equipo/jig/discusiones/1"), 200, "agente de @ana")
	if strings.Contains(b, de) {
		t.Errorf("un perfil oculto no se enlaza")
	}

	// La organización lista personas y agentes juntos, con el filtro junto a la lista.
	if _, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "delaorg", DisplayName: "De la org", ResponsibleOrgID: &org.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE users SET agent_public = true WHERE handle = 'delaorg'`); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/equipo"), 200, "Miembros", "Ocultar agentes", `agente de <a href="/equipo">@equipo</a>`)
	if b := expect(t, e.get(t, "/equipo?agentes=ocultar"), 200, "Miembros", `aria-pressed="true"`); strings.Contains(b, `href="/u/delaorg"`) {
		t.Errorf("con agentes=ocultar no salen los agentes de la organización")
	}

	// Patrocinio de la organización con su cabecera y sus pestañas.
	expect(t, e.get(t, "/orgs/equipo/patrocinio"), 200, `aria-label="Secciones de los ajustes"`, "/orgs/equipo/miembros", "Patrocinio simulado")
}
