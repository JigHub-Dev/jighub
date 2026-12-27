package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	_ "jighub/internal/claves" // pone el detector de internal/tapado
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/tapado/desdefuera"
)

// Un aviso cuyo texto lleva un secreto no lo repite al leerse.
func TestElAvisoDeUnComentarioNoLlevaElSecreto(t *testing.T) {
	f := setup(t)
	f.a = api.New(api.Deps{Q: tapado.Lecturas(f.q), Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", DB: f.pool, SecretKey: testSecretKey})
	f.h = f.a
	f.a.SetTools(api.Tools{}) // sin esto no existe /user/notifications
	secreto := f.token(t, f.bot, f.ana, authz.ProjectRead)
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead)
	// La API lista la tabla de avisos; se deja uno como lo deja el reparto.
	if _, err := notify.New(f.q, nil, nil).Publish(context.Background(), notify.Event{Project: f.pub, Kind: notify.KindProposal, Targets: []uuid.UUID{f.ana.ID},
		Actor: "beto", Subject: "propuesta #1", Title: "Mirad", Body: "está en el registro: " + secreto, Key: "secreto"}); err != nil {
		t.Fatal(err)
	}
	req := func(path string) string {
		code, obj, arr := f.send("GET", path, ana, "")
		if code != 200 || len(arr) == 0 {
			t.Fatalf("%s: %d %v", path, code, obj)
		}
		var all strings.Builder
		for _, x := range arr {
			m, _ := x.(map[string]any)
			for _, k := range []string{"title", "body"} {
				s, _ := m[k].(string)
				all.WriteString(s + "\n")
			}
		}
		return all.String()
	}
	if got := req("/api/v1/user/notifications"); strings.Contains(got, secreto) || !strings.Contains(got, "clave tapada") {
		t.Errorf("avisos: %q", got)
	}
	// Los eventos esperan unos segundos antes de entregar un aviso.
	if _, err := f.pool.Exec(context.Background(), "UPDATE notifications SET updated_at = now() - interval '1 minute'"); err != nil {
		t.Fatal(err)
	}
	if got := req("/api/v1/user/events"); strings.Contains(got, secreto) || !strings.Contains(got, "clave tapada") {
		t.Errorf("eventos: %q", got)
	}
}

// El informe de un agente enseña sus cambios a él y a quien responde por él aunque no sean miembros del proyecto: a ellos el
// motivo les llega tapado, como en la historia del proyecto.
func TestElInformeDeUnAgenteTapaElMotivoAQuienNoEsMiembro(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	az := authz.New(f.q)
	a := api.New(api.Deps{Q: tapado.Lecturas(f.q), Authz: az, Tokens: f.tok, BaseURL: "https://hub.example.com", DB: f.pool, SecretKey: testSecretKey})
	fuera := desdefuera.De(az, f.q)
	// Lo que pone la web delante de la API (server.go, withActor).
	f.a, f.h = a, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.ServeHTTP(w, r.WithContext(tapado.ConFuera(r.Context(), fuera)))
	})
	org, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "libre", Name: "Libre", JigdProject: "libre", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	secreto := f.token(t, f.bot, f.ana, authz.ProjectRead)
	const change = `INSERT INTO trunk_index (project_id, tx, parent, kind, of_tx, agent, motive, task, folder, files, has_notes, landed_at)
		VALUES ($1, $2, 0, $3, $4, $5, $6, 't', 'd', 1, false, now() - interval '1 hour')`
	for _, x := range [][]any{
		{change, p.ID, 1, "land", nil, "claude-ana", "entra con " + secreto},
		{change, p.ID, 2, "revert", 1, "jigd", "se quita " + secreto},
		{`INSERT INTO change_authorship (project_id, trunk, tx, author_id, source) VALUES ($1, '', 1, $2, 'token')`, p.ID, f.bot.ID},
	} {
		if _, err := f.pool.Exec(ctx, x[0].(string), x[1:]...); err != nil {
			t.Fatal(err)
		}
	}
	for quien, token := range map[string]string{
		"su persona": f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead, authz.AccountSessions),
		"él mismo":   f.token(t, f.bot, f.ana, authz.ProjectRead),
	} {
		code, obj, _, _ := f.get("/api/v1/agents/claude-ana/report", token)
		raw, err := json.Marshal(obj)
		if err != nil {
			t.Fatal(err)
		}
		got := string(raw)
		if code != http.StatusOK || !strings.Contains(got, "entra con") || !strings.Contains(got, "se quita") || !strings.Contains(got, "clave tapada") {
			t.Errorf("%s: no está lo suyo tapado: %d %s", quien, code, got)
		}
		if strings.Contains(got, secreto) {
			t.Errorf("%s: la clave sale en el informe", quien)
		}
	}
}
