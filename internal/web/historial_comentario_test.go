package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// El historial de un comentario vuelve a donde está el comentario: issue, discusión o cambio, no siempre a un cambio.
func TestHistorialDeComentarioVuelveASuSitio(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	idRe := regexp.MustCompile(`/comentarios/([0-9a-f-]{36})/historial`)
	comID := regexp.MustCompile(`<article [^>]*id="c-([0-9a-f-]{36})"`)

	if w := e.post(t, "/equipo/jig/issues", url.Values{"titulo": {"Subasta lenta"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear issue: %d", w.Code)
	}
	for _, c := range []struct{ base, volver string }{
		{"/equipo/jig/issues/1", "Volver al issue"},
		{"/equipo/jig/cambio/2", "Volver al cambio"},
	} {
		if w := e.post(t, c.base+"/comentarios", url.Values{"body": {"Lo reproduzco"}}, nil); w.Code >= 400 {
			t.Fatalf("comentar en %s: %d", c.base, w.Code)
		}
		page := body(e.get(t, c.base))
		m := comID.FindStringSubmatch(page)
		if m == nil {
			m = idRe.FindStringSubmatch(page)
		}
		if m == nil {
			t.Fatalf("%s no muestra el comentario", c.base)
		}
		h := body(e.get(t, "/equipo/jig/comentarios/"+m[1]+"/historial"))
		if !strings.Contains(h, `href="`+c.base+`#c-`+m[1]+`"`) || !strings.Contains(h, c.volver) {
			t.Errorf("el historial de un comentario de %s no vuelve ahí", c.base)
		}
	}
}

// El texto de un comentario borrado, con todas sus versiones, solo lo leen su autor y quien modera; el de uno oculto por
// moderación, borrado o no, solo quien modera. Vale en el historial, el hilo, la API, la búsqueda y los avisos.
func TestTextoDeUnComentarioBorradoYOculto(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	anon := &env{srv: m.srv, h: m.h, q: m.q, service: m.service, pl: m.pl}
	caro, err := m.q.CreateUser(ctx, store.CreateUserParams{Handle: "caro", DisplayName: "Caro"})
	if err != nil {
		t.Fatal(err)
	}
	third := &env{srv: m.srv, h: m.h, q: m.q, service: m.service, pl: m.pl}
	third.sessionFor(t, caro.ID)

	viewers := []struct {
		name string
		e    *env
	}{{"anónimo", anon}, {"tercero", third}, {"agente", m.agent}, {"autor", m.other}, {"modera", m.owner}}
	cases := []struct {
		name            string
		deleted, hidden bool
		reads           map[string]bool
	}{
		{"borrado", true, false, map[string]bool{"autor": true, "modera": true}},
		{"oculto", false, true, map[string]bool{"modera": true}},
		{"ambos", true, true, map[string]bool{"modera": true}},
	}
	for n, c := range cases {
		m.other.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"asunto " + c.name}, "body": {"cuerpo"}})
		num := strconv.Itoa(n + 1)
		page := "/equipo/jig/issues/" + num
		v1, v2 := "zzprimera"+strconv.Itoa(n), "zzsegunda"+strconv.Itoa(n)
		loc := m.other.cpost(t, page+"/comentarios", url.Values{"body": {"@ana " + v1}}).Header().Get("Location")
		i := strings.Index(loc, "#c-")
		if i < 0 {
			t.Fatalf("%s: beto comenta: %s", c.name, loc)
		}
		base := "/equipo/jig/comentarios/" + loc[i+3:]
		expect(t, m.owner.get(t, "/avisos"), 200, v1)
		expect(t, m.other.cpost(t, base+"/editar", url.Values{"body": {"@ana " + v2}}), 303)
		if c.hidden {
			expect(t, m.owner.cpost(t, base+"/ocultar", url.Values{"motivo": {"abuso"}}), 303)
		}
		if c.deleted {
			by := m.other
			if c.hidden {
				by = m.owner
			}
			expect(t, by.cpost(t, base+"/borrar", url.Values{}), 303)
		}
		leaks := func(where, got string) {
			t.Helper()
			if strings.Contains(got, v1) || strings.Contains(got, v2) {
				t.Errorf("%s, %s: enseña el texto", c.name, where)
			}
		}
		for _, who := range viewers {
			w := who.e.get(t, base+"/historial")
			got := body(w)
			switch {
			case c.reads[who.name]:
				if w.Code != 200 || !strings.Contains(got, v1) || !strings.Contains(got, v2) && c.deleted {
					t.Errorf("%s, %s: no lee el historial: %d", c.name, who.name, w.Code)
				}
			case c.hidden:
				if w.Code != http.StatusNotFound {
					t.Errorf("%s, %s: historial %d, se esperaba 404", c.name, who.name, w.Code)
				}
				leaks("historial de "+who.name, got)
			default:
				if w.Code != 200 || !strings.Contains(got, "Lo borró beto") {
					t.Errorf("%s, %s: no dice quién borró: %d", c.name, who.name, w.Code)
				}
				leaks("historial de "+who.name, got)
			}
			if c.deleted || !c.reads[who.name] {
				shown := body(who.e.get(t, page))
				leaks("el issue visto por "+who.name, shown)
				if c.deleted && strings.Contains(shown, "Ver el texto en el historial") != c.reads[who.name] {
					t.Errorf("%s, %s: el enlace al historial no va con quien puede leerlo", c.name, who.name)
				}
			}
		}
		// La API no lo da a nadie, ni la búsqueda lo encuentra, ni el aviso de otra persona lo conserva.
		w := m.owner.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"api" + num}, "dias": {"30"}, "permiso": {"project.read"}, "alcance": {"todos"}})
		for _, tok := range []string{"", tokenRe.FindString(body(w))} {
			code, obj := anon.api(t, "/api/v1/projects/equipo/jig/issues/"+num, tok)
			raw, _ := json.Marshal(obj)
			if code != 200 {
				t.Errorf("%s: API %d", c.name, code)
			}
			leaks("la API", string(raw))
			for _, word := range []string{v1, v2} {
				_, found := anon.api(t, "/api/v1/projects/equipo/jig/issues?q="+word, tok)
				if list, _ := found["data"].([]any); len(list) != 0 {
					t.Errorf("%s: la búsqueda de la API encuentra %s", c.name, word)
				}
			}
		}
		for _, who := range viewers {
			if got := body(who.e.get(t, "/equipo/jig/issues?q="+v2)); strings.Contains(got, "asunto "+c.name) {
				t.Errorf("%s, %s: la búsqueda lo encuentra", c.name, who.name)
			}
		}
		leaks("los avisos de ana", body(m.owner.get(t, "/avisos")))
		leaks("para mirar de ana", body(m.owner.get(t, "/avisos")))
	}
}

// Las versiones anteriores de un texto editado (comentario, descripción o título) solo las ven quien lo escribió y quienes
// tienen un rol en el proyecto, aunque sea el de la organización; poder leer un proyecto público no basta. Los demás saben
// que se editó y cuándo, y la búsqueda no encuentra lo reemplazado.
func TestVersionesAnterioresSoloAutorYRoles(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	anon := &env{srv: m.srv, h: m.h, q: m.q, service: m.service, pl: m.pl}
	person := func(handle string) (*env, store.User) {
		u, err := m.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		x := &env{srv: m.srv, h: m.h, q: m.q, service: m.service, pl: m.pl}
		x.sessionFor(t, u.ID)
		return x, u
	}
	third, _ := person("caro")
	member, dora := person("dora")
	if err := m.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: m.proj.OrgID, UserID: dora.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	page := "/equipo/jig/issues/1"
	expect(t, m.other.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"zztitulouno"}, "body": {"zzdescuno"}}), 303)
	loc := m.other.cpost(t, page+"/comentarios", url.Values{"body": {"@ana zzcomuno"}}).Header().Get("Location")
	i := strings.Index(loc, "#c-")
	if i < 0 {
		t.Fatalf("beto comenta: %s", loc)
	}
	com := "/equipo/jig/comentarios/" + loc[i+3:]
	expect(t, m.owner.get(t, "/avisos"), 200, "zzcomuno")
	expect(t, m.other.cpost(t, com+"/editar", url.Values{"body": {"@ana zzcomdos"}}), 303)
	expect(t, m.other.cpost(t, page+"/descripcion", url.Values{"body": {"zzdescdos"}}), 303)
	expect(t, m.other.cpost(t, page+"/titulo", url.Values{"titulo": {"zztitulodos"}}), 303)
	shown := body(anon.get(t, page))
	desc := regexp.MustCompile(`/equipo/jig/comentarios/([0-9a-f-]{36})/historial`).FindStringSubmatch(body(m.owner.get(t, page)))
	if desc == nil {
		t.Fatal("quien tiene rol no ve el enlace al historial")
	}
	d, err := m.q.GetComment(ctx, uuid.MustParse(loc[i+3:]))
	if err != nil || !d.EditedAt.Valid {
		t.Fatal("el comentario no quedó editado", err)
	}
	var descID uuid.UUID
	if err := m.pool(t).QueryRow(ctx, `SELECT id FROM conv_comments WHERE project_id=$1 AND subject_kind='issue' AND subject_key='1' AND role='description'`, m.proj.ID).Scan(&descID); err != nil {
		t.Fatal(err)
	}
	if regexp.MustCompile(`/comentarios/[0-9a-f-]{36}/historial`).MatchString(shown) {
		t.Error("anónimo tiene enlace al historial")
	}

	for _, who := range []struct {
		name  string
		e     *env
		reads bool
	}{{"anónimo", anon, false}, {"tercero sin rol", third, false}, {"con rol de la organización", member, true}, {"autor", m.other, true}, {"modera", m.owner, true}} {
		for _, c := range []struct{ name, url, old string }{
			{"comentario", com + "/historial", "zzcomuno"},
			{"descripción", "/equipo/jig/comentarios/" + descID.String() + "/historial", "zzdescuno"},
		} {
			w := who.e.get(t, c.url)
			got := body(w)
			if w.Code != 200 || strings.Contains(got, c.old) != who.reads {
				t.Errorf("%s, historial de %s: %d, lee=%v", who.name, c.name, w.Code, strings.Contains(got, c.old))
			}
			if !who.reads && !strings.Contains(got, "Se editó") {
				t.Errorf("%s, historial de %s: no dice que se editó", who.name, c.name)
			}
		}
		view := body(who.e.get(t, page))
		if strings.Contains(view, "zztitulouno") != who.reads {
			t.Errorf("%s: título anterior a la vista = %v", who.name, !who.reads)
		}
		if !strings.Contains(view, "editad") || strings.Contains(view, "zzcomuno") || strings.Contains(view, "zzdescuno") {
			t.Errorf("%s: la página del issue no marca la edición o enseña texto reemplazado", who.name)
		}
		for _, old := range []string{"zzcomuno", "zzdescuno", "zztitulouno"} {
			if got := body(who.e.get(t, "/equipo/jig/issues?q="+old)); strings.Contains(got, `href="`+page+`"`) {
				t.Errorf("%s: la búsqueda encuentra %s", who.name, old)
			}
		}
	}
	// El aviso guardado antes de la edición ya no repite el texto reemplazado.
	for _, where := range []string{"/avisos", "/avisos"} {
		if strings.Contains(body(m.owner.get(t, where)), "zzcomuno") {
			t.Errorf("%s conserva el texto de antes de la edición", where)
		}
	}
}
