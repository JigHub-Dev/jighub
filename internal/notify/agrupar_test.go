package notify_test

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/notify"
	"jighub/internal/store"
)

func filaDeAviso(kind, category, title, por string) store.ListPendingEmailRow {
	project, org, slug := uuid.New(), "equipo", "jig"
	return store.ListPendingEmailRow{Kind: kind, Urgency: "inmediata", Category: category, Title: title, Href: "/equipo/jig/x",
		Detail: []byte(`{"por":"` + por + `"}`), ProjectID: &project, OrgSlug: &org, ProjectSlug: &slug, DisplayName: "Ana"}
}

func escribir(rows []store.ListPendingEmailRow) (subject, body string) {
	m := &notify.Mailer{Cfg: notify.MailConfig{BaseURL: "https://hub.test", UnsubKey: claveBaja}}
	subject, body, _ = notify.ComposeForTest(m, rows)
	return subject, body
}

// Doce agentes preguntando son una entrada, delante de lo que solo cuenta algo.
func TestLasPreguntasSeJuntan(t *testing.T) {
	rows := []store.ListPendingEmailRow{filaDeAviso("filtro", "proyecto", "Entraron 2 issues en tu filtro", "")}
	for i := range 12 {
		n := strconv.Itoa(i + 1)
		title := "bot" + n + " pregunta: duda " + n
		if i == 11 {
			title = "bot12 pregunta (está parado): duda 12"
		}
		rows = append(rows, filaDeAviso("pregunta", notify.CatReply, title, "bot"+n))
	}
	subject, body := escribir(rows)
	for _, want := range []string{"equipo/jig · 12 agentes preguntan", "- bot12 pregunta (está parado)", "y 9 más", "https://hub.test/equipo/jig/preguntas?de_aviso=1"} {
		if !strings.Contains(body, want) {
			t.Errorf("falta %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "duda 7") || strings.Index(body, "12 agentes preguntan") > strings.Index(body, "Entraron 2 issues") {
		t.Errorf("lo agrupado no se detalla entero y va delante:\n%s", body)
	}
	if subject != "equipo/jig: 13 avisos para ti" {
		t.Errorf("asunto %q", subject)
	}
	if subject, _ = escribir(rows[1:]); subject != "equipo/jig: 12 agentes preguntan" {
		t.Errorf("asunto de un solo grupo %q", subject)
	}
}

// Hasta tres se leen sueltos.
func TestPocasPreguntasVanSueltas(t *testing.T) {
	var rows []store.ListPendingEmailRow
	for _, bot := range []string{"a", "b", "c"} {
		rows = append(rows, filaDeAviso("pregunta", notify.CatReply, bot+" pregunta: ¿sigo?", bot))
	}
	if _, body := escribir(rows); strings.Contains(body, "agentes preguntan") || !strings.Contains(body, "a pregunta: ¿sigo?") {
		t.Errorf("tres no se juntan:\n%s", body)
	}
}

func TestLaFraseDeUnGrupo(t *testing.T) {
	for want, got := range map[string]string{
		"2 agentes preguntan":                 notify.GroupTitle(context.Background(), "pregunta", 2, []string{"a", "b"}),
		"4 preguntas de a":                    notify.GroupTitle(context.Background(), "pregunta", 4, []string{"a", "a", "a", "a"}),
		"4 preguntas de 2 agentes":            notify.GroupTitle(context.Background(), "pregunta", 4, []string{"a", "b", "a", "b"}),
		"5 agentes dicen que están atascados": notify.GroupTitle(context.Background(), "agente-atascado", 5, nil),
		"6 reversiones de lo tuyo":            notify.GroupTitle(context.Background(), "reversion", 6, nil),
	} {
		if got != want {
			t.Errorf("%q, quería %q", got, want)
		}
	}
	if notify.Groupable("pregunta", "") || notify.Groupable("seguridad", "x") || notify.Groupable("incidente", "x") || notify.Groupable("mencion", "x") {
		t.Error("ni respuestas a un agente, ni seguridad, incidentes o menciones se juntan")
	}
}

// Lo que no cabe se resume, sin darlo por perdido.
func TestLoQueNoCabeSeResume(t *testing.T) {
	var rows []store.ListPendingEmailRow
	for i := range 30 {
		rows = append(rows, filaDeAviso("mencion", notify.CatMention, "te mencionaron "+strconv.Itoa(i), ""))
	}
	_, body := escribir(rows)
	for _, want := range []string{"Y 5 más: https://hub.test/avisos", "equipo/jig: 5 (te piden algo: 5)"} {
		if !strings.Contains(body, want) {
			t.Errorf("falta %q:\n%s", want, body)
		}
	}
}

// Lo que sobra manda a donde está: preguntas y reportes a Inicio, menciones a Avisos, y mezclado a los dos.
func TestLoQueNoCabeEnviaADondeEsta(t *testing.T) {
	resto := func(kinds ...string) string {
		var rows []store.ListPendingEmailRow
		for i := range 30 {
			rows = append(rows, filaDeAviso(kinds[i%len(kinds)], notify.CatMention, "aviso "+strconv.Itoa(i), ""))
		}
		_, body := escribir(rows)
		return body
	}
	for want, kinds := range map[string][]string{
		"Y 5 más: https://hub.test/\n":                           {"reporte"},
		"Y 5 más: https://hub.test/ · https://hub.test/avisos\n": {"reporte", "mencion"},
	} {
		if body := resto(kinds...); !strings.Contains(body, want) {
			t.Errorf("%v: falta %q:\n%s", kinds, want, body)
		}
	}
}

// Como mucho PerHour correos de avisos por persona y hora; lo que no sale queda pendiente.
func TestTopeDeCorreosPorHora(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	ana := users[1]
	conCorreo(t, ctx, q, ana)
	var out []correo
	m := buzon(q, &out)
	m.Cfg.PerHour = 2
	aviso(t, ctx, q, p, ana, "mention", "1", "uno")
	enviar(t, ctx, m, 1)
	aviso(t, ctx, q, p, ana, "reply", "2", "dos")
	enviar(t, ctx, m, 1)
	aviso(t, ctx, q, p, ana, "mention", "3", "tres")
	enviar(t, ctx, m, 0)
	enviar(t, ctx, m, 0) // probar otra vez no gasta
	if !strings.Contains(out[1].body, "2 correos de avisos por hora") {
		t.Errorf("el que llega al tope lo dice:\n%s", out[1].body)
	}
	m.Cfg.PerHour = 3
	enviar(t, ctx, m, 1)
	if !strings.Contains(out[2].body, "tres") {
		t.Errorf("lo retenido sale después:\n%s", out[2].body)
	}
}

// El último hueco de la hora es para lo que pide algo.
func TestElUltimoCorreoDeLaHoraEsParaLoQuePideAlgo(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	bea := users[2]
	conCorreo(t, ctx, q, bea)
	var out []correo
	m := buzon(q, &out)
	m.Cfg.PerHour = 2
	aviso(t, ctx, q, p, bea, "answer_accepted", "1", "aceptada")
	enviar(t, ctx, m, 1)
	aviso(t, ctx, q, p, bea, "answer_accepted", "2", "otra")
	enviar(t, ctx, m, 0)
	aviso(t, ctx, q, p, bea, "mention", "3", "te necesito")
	enviar(t, ctx, m, 1)
	if len(out) != 2 || !strings.Contains(out[1].body, "otra") || strings.Index(out[1].body, "te necesito") > strings.Index(out[1].body, "otra") {
		t.Fatalf("correos: %+v", out)
	}
}
