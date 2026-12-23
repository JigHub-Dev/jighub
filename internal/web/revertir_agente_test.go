package web_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/store"
)

// Revertir lo de un agente: todo lo suyo que sigue en pie, más de lo que cabe en el informe, por tandas hacia «revertir
// varios»; solo una persona, y sin escribir nada.
func TestAgentRevertList(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot-noche", DisplayName: "Bot", ResponsibleUserID: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	for tx := 901; tx <= 935; tx++ {
		e.sql(t, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, motive, task, folder, files, has_notes, landed_at)
			SELECT id, $1::int, $1::int - 1, 'land', 'bot-noche', 'cambio ' || $1::int::text, 't', 'd', 1, false, now() - interval '2 hour' + ($1::int - 900) * interval '1 minute'
			FROM projects WHERE slug = 'jig'`, tx)
		e.sql(t, `INSERT INTO change_authorship (project_id, trunk, tx, author_id, source) SELECT id, '', $1::int, $2, 'token' FROM projects WHERE slug = 'jig'`, tx, bot.ID)
	}
	e.sql(t, `INSERT INTO trunk_index (project_id, tx, parent, kind, of_tx, agent, motive, task, folder, files, has_notes, landed_at)
		SELECT id, 936, 935, 'revert', 935, 'ana', 'fuera', 't', 'd', 1, false, now() FROM projects WHERE slug = 'jig'`)

	const page = "/agentes/bot-noche/revertir"
	expect(t, e.get(t, "/agentes/bot-noche/informe"), http.StatusOK, page, "Revertir lo suyo")
	b := expect(t, e.get(t, page), http.StatusOK, "Revertir lo de @bot-noche", "Tanda 1", "al revertir 20 cambios", "del @934 al @915",
		"Tanda 2", "al revertir 14 cambios", "del @914 al @901", "/equipo/jig/revertir-varios?cambios=")
	notContain(t, "lo ya revertido no se ofrece", b, "@935")

	// Quien ve el proyecto y no puede revertir ni ve el enlace ni las tandas.
	vera, _ := e.conRol(t, "vera", "jig", "reader")
	notContain(t, "sin permiso de revertir no hay enlace", expect(t, vera.get(t, "/agentes/bot-noche/informe"), http.StatusOK), page)
	got := expect(t, vera.get(t, page), http.StatusOK, "hoy no puedes revertir")
	notContain(t, "sin permiso de revertir no hay tandas", got, "Tanda 1")
	nora, _ := e.account(t, "nora", "", "")
	if w := nora.get(t, page); w.Code != http.StatusNotFound {
		t.Errorf("alguien de fuera: %d", w.Code)
	}
	// Un agente no pide revertir lo suyo ni lo de otro, ni con sesión.
	other, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot-otro", DisplayName: "Otro", ResponsibleUserID: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	owner := e.cookie
	for _, who := range []store.User{bot, other} {
		e.sessionFor(t, who.ID)
		if w := e.get(t, page); w.Code == http.StatusOK {
			t.Errorf("@%s vio la lista para revertir: %d", who.Handle, w.Code)
		}
	}
	e.cookie = owner
}
