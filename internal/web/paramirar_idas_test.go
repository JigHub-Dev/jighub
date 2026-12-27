package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/web"
)

// bandejaLlena es una bandeja con un poco de todo: avisos, menciones y guardados de un proyecto público, de uno privado que ana
// lee y de uno de otra organización que no.
func bandejaLlena(t *testing.T) (b *bandeja, tx, prop, guardado store.Notification) {
	t.Helper()
	b = newBandeja(t)
	b.sql(t, `UPDATE projects SET visibility = 'public' WHERE id = $1`, b.p.ID)
	b.sql(t, `INSERT INTO organizations (slug, name, private) VALUES ('fuera', 'fuera', true)`)
	fuera, err := b.e.q.GetOrgBySlug(b.ctx, "fuera")
	if err != nil {
		t.Fatal(err)
	}
	secreto, err := b.e.q.EnsureProject(b.ctx, store.EnsureProjectParams{OrgID: fuera.ID, Slug: "secreto", Name: "secreto", JigdProject: "secreto", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	insert := func(p store.InsertNotificationParams) store.Notification {
		p.UserID, p.Urgency = b.u.ID, "inmediata"
		if p.Subject == "" {
			p.Subject = p.Title
		}
		if p.Detail == nil {
			p.Detail = []byte("{}")
		}
		n, err := b.e.q.InsertNotification(b.ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	five := int64(5)
	b.sql(t, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, model, human, motive, task, folder, files, has_notes, landed_at)
		VALUES ($1, 5, 4, 'land', 'robot', '', '', 'PROJ-12 arregla el cobro', 'PROJ-9', '', 0, false, now())`, b.p.ID)
	b.sql(t, `INSERT INTO project_autolinks (project_id, prefix, url_template) VALUES ($1, 'PROJ-', 'https://ejemplo.test/<num>')`, b.p.ID)
	tx = insert(store.InsertNotificationParams{ProjectID: &b.p.ID, Kind: "incidente", Title: "Incidente del cambio PROJ-7", Href: "/equipo/jig/cambio/5", Tx: &five})

	row, err := b.e.q.InsertProposal(b.ctx, store.InsertProposalParams{ProjectID: b.p.ID, Number: 7, Title: "Una guía nueva", Trunk: "principal", BaseTx: 1, AuthorKind: "user", AuthorName: "beto", AuthorDisplay: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	rev, err := b.e.q.InsertProposalRevision(b.ctx, store.InsertProposalRevisionParams{ProposalID: row.ID, Rev: 1, BaseTx: 1, ByName: "beto", Files: 1, Added: 3})
	if err != nil {
		t.Fatal(err)
	}
	b.sql(t, `INSERT INTO proposal_changes (revision_id, position, path, op, added) VALUES ($1, 0, 'docs/guia.md', 'add', 3)`, rev.ID)
	prop = insert(store.InsertNotificationParams{ProjectID: &b.p.ID, Kind: "propuesta", Title: "@beto propone: Una guía nueva", Href: "/propuestas/7", Detail: []byte(`{"number":7}`)})

	// El que sale en «lo que espera por mí» (una invitación sin contestar) no se repite en «Avisos».
	var invite string
	if err := b.e.pl.QueryRow(rls.Maintenance(b.ctx, "prueba"), `INSERT INTO org_member_invites (org_id, user_id, role, expires_at)
		VALUES ($1, $2, 'reader', now() + interval '7 days') RETURNING id::text`, fuera.ID, b.u.ID).Scan(&invite); err != nil {
		t.Fatal(err)
	}
	insert(store.InsertNotificationParams{Kind: "acceso", Title: "Invitación que ya espera", Subject: "acceso invitacion:" + invite, Href: "/orgs"})
	insert(store.InsertNotificationParams{ProjectID: &b.p2.ID, Kind: "incidente", Title: "Aviso de acuario", Href: "/equipo/acuario"})
	insert(store.InsertNotificationParams{ProjectID: &secreto.ID, Kind: "incidente", Title: "Oculto directo", Href: "/fuera/secreto"})
	insert(store.InsertNotificationParams{Kind: "digest-seguidos", Title: "Oculto resumen", Href: "/", Detail: []byte(`{"proyectos":["` + secreto.ID.String() + `"]}`)})
	insert(store.InsertNotificationParams{ProjectID: &secreto.ID, Kind: "seguridad", Title: "Aviso de tu cuenta", Href: "/ajustes"})
	guardado = insert(store.InsertNotificationParams{ProjectID: &b.p2.ID, Kind: "incidente", Title: "Guardado de acuario", Href: "/equipo/acuario"})
	hidden := insert(store.InsertNotificationParams{ProjectID: &secreto.ID, Kind: "incidente", Title: "Oculto guardado", Href: "/fuera/secreto"})
	b.sql(t, `UPDATE notifications SET saved_at = now() WHERE id IN ($1, $2)`, guardado.ID, hidden.ID)

	for _, d := range []struct {
		p     store.Project
		n     int
		title string
	}{{b.p, 1, "Tema visible"}, {b.p2, 2, "Tema de acuario"}, {secreto, 3, "Tema oculto"}} {
		b.sql(t, `INSERT INTO discussion_categories (project_id, slug, name) VALUES ($1, 'ideas', 'Ideas') ON CONFLICT DO NOTHING`, d.p.ID)
		b.sql(t, `INSERT INTO discussions (project_id, number, category_id, title, author_name)
			SELECT $1, $2, id, $3, 'bea' FROM discussion_categories WHERE project_id = $1 LIMIT 1`, d.p.ID, d.n, d.title)
		b.sql(t, `UPDATE projects SET discussions_on = true WHERE id = $1`, d.p.ID)
		if err := b.e.q.InsertNotice(b.ctx, store.InsertNoticeParams{RecipientUserID: &b.u.ID, ProjectID: d.p.ID, Kind: "mention",
			SubjectKind: "discussion", SubjectKey: strconv.Itoa(d.n), FromName: "bea", Excerpt: "extracto de " + d.title}); err != nil {
			t.Fatal(err)
		}
	}
	b.sql(t, `UPDATE conv_notices SET saved_at = $1 WHERE subject_key = '2'`, pgtype.Timestamptz{Time: tx.CreatedAt.Time, Valid: true})
	return b, tx, prop, guardado
}

func revisarPagina(t *testing.T, what, page string, want, not []string) {
	t.Helper()
	for _, s := range want {
		if !strings.Contains(page, s) {
			t.Errorf("%s: falta %q", what, s)
		}
	}
	for _, s := range not {
		if strings.Contains(page, s) {
			t.Errorf("%s: sobra %q", what, s)
		}
	}
}

func TestAvisosMismasRespuestasYPrivadoAlMomento(t *testing.T) {
	b, tx, prop, guardado := bandejaLlena(t)
	ocultos := []string{"Oculto directo", "Oculto resumen", "Oculto guardado", "Tema oculto"}

	revisarPagina(t, "lista", b.page(t, "?n=-"), []string{"Incidente del cambio", "Una guía nueva", "Aviso de acuario", "Aviso de tu cuenta",
		"Guardado de acuario", "la discusión «Tema visible»", "la discusión «Tema de acuario»"},
		append([]string{"Invitación que ya espera"}, ocultos...))
	// La vista previa del cambio: motivo, referencias automáticas en título y motivo.
	revisarPagina(t, "cambio", b.page(t, "?n="+key(tx)), []string{"arregla el cobro", `href="https://ejemplo.test/12"`, `href="https://ejemplo.test/7"`}, ocultos)
	revisarPagina(t, "propuesta", b.page(t, "?n="+key(prop)), []string{"#7 Una guía nueva", "docs/guia.md", `href="/equipo/jig/propuestas/7"`}, ocultos)
	revisarPagina(t, "guardados", b.page(t, "?tipo=guardados"), []string{"Guardado de acuario", "la discusión «Tema de acuario»"},
		append([]string{"Aviso de acuario", "Tema visible"}, ocultos...))

	// Deja de ser de la organización: lo del proyecto privado no sale ni un momento más; lo público y lo de la cuenta, sí.
	b.sql(t, `DELETE FROM org_members WHERE user_id = $1`, b.u.ID)
	privado := append([]string{"Aviso de acuario", "Guardado de acuario", "Tema de acuario"}, ocultos...)
	for _, q := range []string{"?n=-", "?n=" + key(guardado), "?tipo=guardados", "?hechas=1"} {
		revisarPagina(t, "sin acceso "+q, b.page(t, q), nil, privado)
	}
	revisarPagina(t, "lo público", b.page(t, "?n=-"), []string{"Incidente del cambio", "la discusión «Tema visible»", "Aviso de tu cuenta"}, nil)
}

var cuentaCabecera = regexp.MustCompile(`id="nc-parami"[^>]*>[^<]*<`)

// Abrir «Avisos» con un poco de todo va a la base en pocas idas: la lista, «Guardados» y sus permisos se piden una vez.
func TestAvisosVaALaBaseEnPocasIdas(t *testing.T) {
	b, tx, prop, _ := bandejaLlena(t)
	pool, count := dbtest.Contado(t, b.e.pl)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(context.Background(), cfg, pool, fakeVivo(t))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	h := srv.Handler()
	for _, c := range []struct {
		path string
		tope int
	}{{"/avisos?n=-", 9}, {"/avisos?n=" + key(tx), 13}, {"/avisos?n=" + key(prop), 14}, {"/avisos?tipo=guardados&n=-", 9}} {
		var cabeceras []string
		for _, visita := range []string{"primera", "segunda"} {
			count.Tomar("")
			r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+c.path, nil)
			r.AddCookie(b.e.cookie)
			r.Header.Set("Accept", "text/html") // como el navegador: con cabecera
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			idas := count.Idas()
			var names []string
			for _, q := range count.Tomar("") {
				line, _, _ := strings.Cut(strings.TrimSpace(q), "\n")
				line, _, _ = strings.Cut(strings.TrimPrefix(line, "-- name: "), " :")
				names = append(names, line)
			}
			t.Logf("%s %s: %d consultas en %d idas: %s", c.path, visita, len(names), idas, strings.Join(names, ", "))
			cabeceras = append(cabeceras, cuentaCabecera.FindString(w.Body.String()))
			if w.Code != http.StatusOK || visita == "segunda" && idas > c.tope {
				t.Errorf("%s: %d con %d idas, y su tope es %d", c.path, w.Code, idas, c.tope)
			}
		}
		// La cabecera viaja con la lista, y aun así la primera visita, que marca visto, pinta ya la cuenta de después.
		if cabeceras[0] == "" || cabeceras[0] != cabeceras[1] {
			t.Errorf("%s: la cabecera dice %q y al volver %q", c.path, cabeceras[0], cabeceras[1])
		}
	}
}

// Marcar, guardar o posponer no pierde lo que se había pedido ver con «Ver más».
func TestAvisosAccionesConservanVerMas(t *testing.T) {
	b := newBandeja(t)
	var last store.Notification
	for i := range 40 {
		last = b.add(t, b.p, "incidente", "Aviso número "+strconv.Itoa(i)+".")
	}
	if strings.Contains(b.page(t, ""), `name="ver"`) {
		t.Error("sin «Ver más» el formulario no lleva cuántas filas")
	}
	if !strings.Contains(b.page(t, "?ver=40"), `name="ver" value="40"`) {
		t.Fatal("los formularios llevan cuántas filas se habían pedido ver")
	}
	for path, form := range map[string]string{"/guardar": "guardar=1&ver=40", "/posponer": "hasta=manana&ver=40", "/hecho": "ver=40"} {
		w := post(t, b.e, "/avisos/"+key(last)+path, form)
		if to := w.Header().Get("Location"); w.Code != http.StatusSeeOther || !strings.HasSuffix(to, "ver=40") {
			t.Errorf("%s: %d %q", path, w.Code, to)
		}
	}
	for form, want := range map[string]string{"": "/avisos", "ver=40&tipo=incidente": "/avisos?tipo=incidente&ver=40", "ver=x": "/avisos", "ver=999999": "/avisos"} {
		if to := post(t, b.e, "/avisos/todo-hecho", form).Header().Get("Location"); to != want {
			t.Errorf("con %q vuelve a %q, quiero %q", form, to, want)
		}
	}
}
