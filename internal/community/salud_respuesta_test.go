package community_test

import (
	"strings"
	"testing"
	"time"

	"jighub/internal/community"
	"jighub/internal/store"
)

// La primera respuesta de una persona y la de un agente se cuentan aparte, lo que contesta un agente de quien abrió no vale, y
// lo nuevo que volvió es lo escrito un día o más después.
func TestSaludDeRespuesta(t *testing.T) {
	e := newEnv(t)
	p := e.publico(t, "respuesta")
	now := time.Now()
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	issue := func(n int, u store.User, kind string, at time.Time) {
		t.Helper()
		if _, err := e.pool.Exec(e.ctx, `INSERT INTO issues (project_id, number, title, author_kind, author_id, author_name, kind, created_at)
			VALUES ($1, $2, 'algo', 'user', $3, $4, $5, $6)`, p.ID, n, u.ID, u.Handle, kind, at); err != nil {
			t.Fatal(err)
		}
	}
	say := func(n int, u store.User, at time.Time) {
		t.Helper()
		kind := "user" // conv_comments llama «user» a la persona; users.kind, «human»
		if u.Kind == "agent" {
			kind = "agent"
		}
		if _, err := e.pool.Exec(e.ctx, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_id, author_name, body, created_at)
			VALUES ($1, 'issue', $2::integer::text, $3, $4, $5, 'x', $6)`, p.ID, n, kind, u.ID, u.Handle, at); err != nil {
			t.Fatal(err)
		}
	}
	issue(1, e.beto, "pregunta", ago(72*time.Hour))
	say(1, e.bot, ago(71*time.Hour))
	say(1, e.ana, ago(69*time.Hour))
	say(1, e.beto, ago(24*time.Hour))
	issue(2, e.ana, "issue", ago(48*time.Hour))
	say(2, e.bot, ago(47*time.Hour)) // su propio agente: sigue sin responder

	got, err := e.svc.ResponseHealthOf(e.ctx, []store.Project{p}, ago(7*24*time.Hour), now)
	if err != nil {
		t.Fatal(err)
	}
	c := got.Current
	if c.Total.Opened != 2 || c.Total.Answered != 1 || c.Total.Unanswered != 1 {
		t.Errorf("abiertos, respondidos y sin responder: %+v", c.Total)
	}
	if c.Total.ByAgent.Count != 1 || c.Total.ByPerson.Count != 0 || c.Total.AgentsOnly != 0 {
		t.Errorf("la primera fue de un agente: %+v", c.Total)
	}
	if s := c.Total.ByAgent.MedianSeconds; s == nil || *s < 3599 || *s > 3601 {
		t.Errorf("mediana: %v", s)
	}
	if c.Questions.Asked != 1 || c.Questions.Resolved != 0 {
		t.Errorf("preguntas: %+v", c.Questions)
	}
	if c.Newcomers.People != 2 || c.Newcomers.PeopleReturned != 1 || c.Newcomers.Agents != 1 {
		t.Errorf("nuevas: %+v", c.Newcomers)
	}
	if got.Previous.Total.Opened != 0 {
		t.Errorf("periodo anterior: %+v", got.Previous.Total)
	}

	var csv strings.Builder
	if err := community.WriteResponseCSV(&csv, got); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"cifra,periodo,periodo_anterior", "total_abiertos,2,0", "total_sin_responder,1,0"} {
		if !strings.Contains(csv.String(), line) {
			t.Errorf("falta %q en:\n%s", line, csv.String())
		}
	}
}
