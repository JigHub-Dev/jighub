package intentos_test

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/fuentes"
	"jighub/internal/intentos"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/tapado/desdefuera"
)

// retenidas contesta por proyecto de jig: preguntar por otro trae lo de otro.
type retenidas map[string][]jigd.Held

func (r retenidas) VerifyFull(_ context.Context, project string) (jigd.VerifyFull, error) {
	return jigd.VerifyFull{Held: r[project]}, nil
}

type escena struct {
	t     *testing.T
	pool  *pgxpool.Pool
	q     *store.Queries
	az    *authz.Authorizer
	org   store.Organization
	dueno store.User
	jd    retenidas
	start time.Time
}

func nuevaEscena(t *testing.T) *escena {
	t.Helper()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	e := &escena{t: t, pool: pool, q: q, az: authz.New(q), jd: retenidas{}, start: time.Now().Add(-48 * time.Hour)}
	org, err := q.CreateOrg(context.Background(), store.CreateOrgParams{Slug: "acme", Name: "Acme"})
	e.must(err)
	e.org = org
	e.dueno = e.persona("ana")
	e.must(q.AddOrgMember(context.Background(), store.AddOrgMemberParams{OrgID: org.ID, UserID: e.dueno.ID, Role: "owner"}))
	return e
}

func (e *escena) must(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *escena) exec(sql string, args ...any) {
	e.t.Helper()
	tag, err := e.pool.Exec(context.Background(), sql, args...)
	e.must(err)
	if tag.RowsAffected() == 0 {
		e.t.Fatalf("no tocó ninguna fila: %s", sql)
	}
}

func (e *escena) persona(handle string) store.User {
	e.t.Helper()
	u, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: handle, DisplayName: handle})
	e.must(err)
	return u
}

func (e *escena) proyecto(slug, visibility string) store.Project {
	e.t.Helper()
	p, err := e.q.CreateProject(context.Background(), store.CreateProjectParams{OrgID: e.org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: visibility})
	e.must(err)
	return p
}

func (e *escena) cambio(p store.Project, tx int64, kind string, of int64, motive, task string, landed time.Time, paths ...string) {
	e.t.Helper()
	var ofTx *int64
	if of != 0 {
		ofTx = &of
	}
	ctx := context.Background()
	e.must(e.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: kind, OfTx: ofTx,
		Agent: "bot", Motive: motive, Task: task, Files: int32(len(paths)), LandedAt: pgtype.Timestamptz{Time: landed, Valid: true}}))
	touches := make([]string, len(paths))
	for i, path := range paths {
		touches[i] = `{"path":"` + path + `","op":"modify","size":1}`
	}
	e.must(e.q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: p.ID, Tx: tx, Touches: []byte("[" + strings.Join(touches, ",") + "]")}))
}

func (e *escena) antes(tx int64) time.Time { return e.start.Add(time.Duration(tx) * time.Minute) }

func (e *escena) propuesta(p store.Project, number int32, title, path string) store.Proposal {
	e.t.Helper()
	ctx := context.Background()
	pr, err := e.q.InsertProposal(ctx, store.InsertProposalParams{ProjectID: p.ID, Number: number, Title: title, Trunk: "principal", BaseTx: 9,
		AuthorKind: "user", AuthorID: &e.dueno.ID, AuthorName: e.dueno.Handle})
	e.must(err)
	rev, err := e.q.InsertProposalRevision(ctx, store.InsertProposalRevisionParams{ProposalID: pr.ID, Rev: 1, BaseTx: 9, ByName: e.dueno.Handle, Files: 1})
	e.must(err)
	e.must(e.q.InsertProposalChange(ctx, store.InsertProposalChangeParams{RevisionID: rev.ID, Path: path, Op: "modify"}))
	return pr
}

func (e *escena) cerrar(p store.Project, number int32) {
	e.t.Helper()
	reason, by := "manual", e.dueno.Handle
	_, err := e.q.CloseProposal(context.Background(), store.CloseProposalParams{ProjectID: p.ID, Number: number, ClosedBy: &by, CloseReason: &reason})
	e.must(err)
}

// objecion es un «pide cambios» de quien revisa, con su comentario en la línea de un archivo.
func (e *escena) objecion(p store.Project, pr store.Proposal, quien store.User, body string) (comment, verdict uuid.UUID) {
	e.t.Helper()
	ctx := context.Background()
	path, side, line := "a.go", "new", int32(1)
	c, err := e.q.InsertComment(ctx, store.InsertCommentParams{ProjectID: p.ID, SubjectKind: "proposal", SubjectKey: strconv.Itoa(int(pr.Number)), Role: "comment",
		AuthorKind: "user", AuthorID: &quien.ID, AuthorName: quien.Handle, Body: body, AnchorPath: &path, AnchorSide: &side, AnchorLine: &line})
	e.must(err)
	v, err := e.q.InsertProposalVerdict(ctx, store.InsertProposalVerdictParams{ProjectID: p.ID, ProposalID: pr.ID, ReviewerID: quien.ID, Rev: 1,
		Verdict: "request_changes", CommentID: &c.ID})
	e.must(err)
	return c.ID, v.ID
}

// llenar deja en p un intento de cada clase: #1 cerrada, @17 señalado y @10 revertido.
func (e *escena) llenar(p store.Project) {
	e.t.Helper()
	e.cambio(p, 10, "land", 0, "cache de autoría", "", e.antes(10), "a.go")
	e.cambio(p, 11, "revert", 10, "daba líneas viejas", "", e.antes(11), "a.go")
	e.cambio(p, 17, "land", 0, "señalado por las pruebas", "", e.antes(17), "b.go")
	e.propuesta(p, 1, "autoría en memoria", "a.go")
	e.cerrar(p, 1)
	e.jd[p.JigdProject] = []jigd.Held{{Tx: 17, Agent: "bot", Said: []string{"falla TestX"}, TimeMs: e.antes(17).UnixMilli()}}
}

const deTodo = "rechazado #1, retenido @17, revertido @10"

// preguntar hace lo que el servidor: el actor en el contexto y, con él, a quién se le tapa.
func (e *escena) preguntar(ctx context.Context, q store.Querier, p store.Project, as authz.Actor, tema string) []fuentes.Intento {
	e.t.Helper()
	ctx = tapado.ConFuera(authz.WithActor(ctx, func() authz.Actor { return as }), desdefuera.De(e.az, e.q))
	got, err := intentos.Fuente{Q: q, Authz: e.az, JD: e.jd}.En(ctx, fuentes.ConsultaIntentos{Project: p, Viewer: as, Tema: tema})
	e.must(err)
	return got
}

func (e *escena) ver(ctx context.Context, p store.Project, as authz.Actor) []fuentes.Intento {
	e.t.Helper()
	return e.preguntar(ctx, tapado.Lecturas(e.q), p, as, "")
}

// clave con pinta de verdad: con menos de cinco signos distintos el detector la da por inventada y no la tapa.
func clave(c string) string { return "ghp_" + strings.Repeat(c+"7Kq9Zp2X", 4) }

// cuales no mira el orden.
func cuales(list []fuentes.Intento) string {
	out := make([]string, len(list))
	for i, it := range list {
		out[i] = it.Clase + " " + it.Ref
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

func todoElTexto(list []fuentes.Intento) string {
	var b strings.Builder
	for _, it := range list {
		fmt.Fprintln(&b, it.Clase, it.Ref, it.Titulo, it.Motivo, it.Autor, it.Paths, it.URL)
	}
	return b.String()
}

func conToken(u store.User, perm authz.Action, projects ...uuid.UUID) authz.Actor {
	only := map[uuid.UUID]bool{}
	for _, id := range projects {
		only[id] = true
	}
	return authz.ActorOf(u).WithToken(authz.TokenScope{ID: uuid.New(), Permissions: map[authz.Action]bool{perm: true}, ProjectIDs: only})
}

func (e *escena) comentario(p store.Project, number int32, role string, quien store.User, body string) {
	e.t.Helper()
	_, err := e.q.InsertComment(context.Background(), store.InsertCommentParams{ProjectID: p.ID, SubjectKind: "proposal", SubjectKey: strconv.Itoa(int(number)),
		Role: role, AuthorKind: "user", AuthorID: &quien.ID, AuthorName: quien.Handle, Body: body})
	e.must(err)
}

// Lo que decide si alguien encuentra un intento antes de repetirlo y entiende por qué no quedó: el motivo con que se cerró, lo
// devuelto a la cola (solo de miembros), las tildes, las rutas como tema y que el spam no salga.
func TestPorQueNoQuedoYBusqueda(t *testing.T) {
	e := nuevaEscena(t)
	ctx := context.Background()
	p := e.proyecto("abierto", "public")
	e.cambio(p, 10, "land", 0, "quitar tildes", "", e.antes(10), "internal/buscador/plegar.go")
	e.cambio(p, 11, "revert", 10, "no salía nada (revierte @10)", "", e.antes(11), "internal/buscador/plegar.go")
	// La del verificador de jig: sin lo que rodea al fallo, que es lo que hay que leer.
	e.cambio(p, 12, "land", 0, "total entero", "", e.antes(12), "total.go")
	e.cambio(p, 13, "revert", 12, "revertido: FAIL TestTotal (quería 20) (@12: total entero)", "", e.antes(13), "total.go")
	e.propuesta(p, 1, "lotes en una transacción", "precio.go")
	bea := e.persona("bea")
	e.comentario(p, 1, "description", e.dueno, "actualiza el catálogo entero")
	e.comentario(p, 1, "comment", bea, "charla de otra persona")
	e.comentario(p, 1, "comment", e.dueno, "Se descarta: bloqueaba la tabla 4 s")
	e.cerrar(p, 1)
	e.propuesta(p, 2, "compre barato", "spam.go")
	e.exec(`UPDATE proposals SET state = 'closed', closed_by = 'ana', close_reason = 'spam', closed_at = now() WHERE project_id = $1 AND number = 2`, p.ID)
	e.exec(`INSERT INTO issues (project_id, number, title, author_kind, author_name) VALUES ($1, 7, 'Acelerar el pago', 'user', 'ana')`, p.ID)
	for _, a := range []struct {
		outcome, tried string
		relay          bool
	}{{"soltado", "guardé los totales en memoria", false}, {"soltado", "un relevo a medias", true}, {"revertido", "sale por su cambio", false}} {
		e.exec(`INSERT INTO issue_queue_attempts (project_id, issue_id, agent, outcome, tried, why, relay, ended_at)
SELECT project_id, id, 'rapido-bot', $2, $3, 'quedaban viejos', $4, now() FROM issues WHERE project_id = $1 AND number = 7`, p.ID, a.outcome, a.tried, a.relay)
	}

	ana := authz.ActorOf(e.dueno)
	all := e.ver(ctx, p, ana)
	if got := cuales(all); got != "rechazado #1, revertido @10, revertido @12, soltado #7" {
		t.Fatalf("todo: %s", got)
	}
	text := todoElTexto(all)
	for _, want := range []string{"FAIL TestTotal (quería 20)", "bloqueaba la tabla 4 s", "guardé los totales en memoria", "quedaban viejos", "/acme/abierto/issues/7"} {
		if !strings.Contains(text, want) {
			t.Errorf("falta %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "(revierte") || strings.Contains(text, "(@12:") {
		t.Errorf("el motivo repite lo que ya dice la referencia:\n%s", text)
	}
	if strings.Contains(text, "charla de otra persona") {
		t.Errorf("lo de quien no la cerró no es su motivo:\n%s", text)
	}
	for tema, want := range map[string]string{
		"TRANSACCION": "rechazado #1", "bloqueaba tabla": "rechazado #1", "catalogo": "rechazado #1", "precio.go": "rechazado #1",
		"plegar": "revertido @10", "tildes salia": "revertido @10", "acelerar memoria": "soltado #7", "charla": "",
	} {
		if got := cuales(e.preguntar(ctx, tapado.Lecturas(e.q), p, ana, tema)); got != want {
			t.Errorf("buscando %q: %q; se esperaba %q", tema, got, want)
		}
	}
	for _, as := range []authz.Actor{authz.Anonymous(), authz.ActorOf(e.persona("fuera"))} {
		if got := e.ver(ctx, p, as); strings.Contains(todoElTexto(got), "totales en memoria") || cuales(got) != "rechazado #1, revertido @10, revertido @12" {
			t.Errorf("%q no es miembro y la cola no es suya: %s", as.Handle, cuales(got))
		}
	}
}

func TestPermisosDeQuienPregunta(t *testing.T) {
	e := nuevaEscena(t)
	ctx := context.Background()
	cerrado, abierto, otro := e.proyecto("cerrado", "private"), e.proyecto("abierto", "public"), e.proyecto("otro", "private")
	e.llenar(cerrado)
	e.llenar(abierto)
	fuera := e.persona("fuera")
	baja := authz.ActorOf(e.dueno)
	baja.Disabled = true
	sso := func(org uuid.UUID) context.Context {
		return authz.WithSSOSession(ctx, authz.SSOSession{UserID: e.dueno.ID, OrgID: org, Open: true, Narrow: true})
	}
	for _, c := range []struct {
		name string
		ctx  context.Context
		p    store.Project
		as   authz.Actor
		want string
	}{
		{"la dueña", ctx, cerrado, authz.ActorOf(e.dueno), deTodo},
		{"anónimo en privado", ctx, cerrado, authz.Anonymous(), ""},
		{"alguien de fuera en privado", ctx, cerrado, authz.ActorOf(fuera), ""},
		{"cuenta desactivada", ctx, cerrado, baja, ""},
		{"token de lectura de este proyecto", ctx, cerrado, conToken(e.dueno, authz.ProjectRead, cerrado.ID), deTodo},
		{"token sin permiso de lectura", ctx, cerrado, conToken(e.dueno, authz.UserRead, cerrado.ID), ""},
		{"token de otro proyecto", ctx, cerrado, conToken(e.dueno, authz.ProjectRead, otro.ID), ""},
		{"anónimo en público", ctx, abierto, authz.Anonymous(), deTodo},
		{"token de otro proyecto en público", ctx, abierto, conToken(e.dueno, authz.ProjectRead, otro.ID), ""},
		{"sesión SSO de esta organización", sso(e.org.ID), cerrado, authz.ActorOf(e.dueno), deTodo},
		{"sesión SSO de otra organización", sso(uuid.New()), cerrado, authz.ActorOf(e.dueno), ""},
	} {
		if got := cuales(e.ver(c.ctx, c.p, c.as)); got != c.want {
			t.Errorf("%s: %q; se esperaba %q", c.name, got, c.want)
		}
	}
}

func TestPermisosProyectoApartado(t *testing.T) {
	e := nuevaEscena(t)
	ctx := context.Background()
	lectora := e.persona("lectora")
	e.must(e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: e.org.ID, UserID: lectora.ID, Role: "reader"}))
	fuera := e.persona("fuera")
	for _, c := range []struct {
		slug, set string
		dueno     string // en duda, sus dueños entran a decidir
	}{
		{"en-duda", "jigd_doubt_ms = 1", deTodo},
		{"en-cuarentena", "quarantined_at = now()", ""},
		{"cerrado-al-restaurar", "restore_closed_at = now()", ""},
	} {
		p := e.proyecto(c.slug, "public")
		e.llenar(p)
		if got := cuales(e.ver(ctx, p, authz.Anonymous())); got != deTodo {
			t.Fatalf("%s, antes de apartarlo: %q", c.slug, got)
		}
		e.exec("UPDATE projects SET "+c.set+" WHERE id = $1", p.ID)
		p, err := e.q.GetProjectByID(ctx, p.ID)
		e.must(err)
		if !authz.Hidden(p) {
			t.Fatalf("%s no quedó apartado", c.slug)
		}
		for _, as := range []authz.Actor{authz.Anonymous(), authz.ActorOf(fuera), authz.ActorOf(lectora)} {
			if got := cuales(e.ver(ctx, p, as)); got != "" {
				t.Errorf("%s, %q: %q", c.slug, as.Handle, got)
			}
		}
		if got := cuales(e.ver(ctx, p, authz.ActorOf(e.dueno))); got != c.dueno {
			t.Errorf("%s, la dueña: %q; se esperaba %q", c.slug, got, c.dueno)
		}
	}
}

func TestPermisosOrganizacionConSSO(t *testing.T) {
	e := nuevaEscena(t)
	ctx := context.Background()
	cerrado, abierto := e.proyecto("cerrado", "private"), e.proyecto("abierto", "public")
	e.llenar(cerrado)
	e.llenar(abierto)
	secret := clave("s")
	e.cambio(abierto, 20, "land", 0, "con clave "+secret, "", e.antes(20), "c.go")
	e.cambio(abierto, 21, "revert", 20, "fuera", "", e.antes(21), "c.go")
	ana := authz.ActorOf(e.dueno)
	token := conToken(e.dueno, authz.ProjectRead)
	if got := cuales(e.ver(ctx, cerrado, token)); got != deTodo {
		t.Fatalf("el token antes de exigir SSO: %q", got)
	}

	var conn uuid.UUID
	e.must(e.pool.QueryRow(ctx, `INSERT INTO sso_connections (org_id, issuer, client_id, client_secret_sealed, state)
VALUES ($1, 'https://idp.example.com', 'c', '\x00', 'active') RETURNING id`, e.org.ID).Scan(&conn))
	e.exec(`INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ('normal', $1, now() + interval '1 hour')`, e.dueno.ID)
	e.exec(`INSERT INTO sessions (token_hash, user_id, expires_at, sso_connection_id, sso_at) VALUES ('sso', $1, now() + interval '1 hour', $2, now())`,
		e.dueno.ID, conn)
	e.must(e.q.SetOrgRequireSSO(ctx, store.SetOrgRequireSSOParams{ID: e.org.ID, RequireSso: true}))
	normal, conSSO := authz.WithSession(ctx, []byte("normal")), authz.WithSession(ctx, []byte("sso"))

	if got := cuales(e.ver(conSSO, cerrado, ana)); got != deTodo {
		t.Errorf("con la sesión SSO: %q", got)
	}
	if got := cuales(e.ver(normal, cerrado, ana)); got != "" {
		t.Errorf("sin SSO en privado: %q", got)
	}
	if got := cuales(e.ver(ctx, cerrado, token)); got != "" {
		t.Errorf("token sin autorizar con SSO: %q", got)
	}
	// Tampoco lo público de la organización se abre con una sesión sin SSO.
	if got := todoElTexto(e.ver(conSSO, abierto, ana)); !strings.Contains(got, secret) {
		t.Fatalf("con SSO la miembro lee la clave: %s", got)
	}
	if got := cuales(e.ver(normal, abierto, ana)); got != "" {
		t.Errorf("sin SSO en público: %q", got)
	}
	// El token sin autorizar cuenta allí como nadie: lee lo público, con las claves tapadas.
	got := todoElTexto(e.ver(ctx, abierto, token))
	if strings.Contains(got, secret) || !strings.Contains(got, "clave tapada") {
		t.Errorf("token sin autorizar en público, tapada: %s", got)
	}
}

func TestPermisosClavesEnPublico(t *testing.T) {
	if !tapado.Puesto() {
		t.Fatal("sin detector de claves la prueba no dice nada")
	}
	e := nuevaEscena(t)
	ctx := context.Background()
	p := e.proyecto("abierto", "public")
	revertido, vuelta, despues := clave("a"), clave("b"), clave("c")
	tarea, titulo, objecion := clave("d"), clave("e"), clave("f")
	senalado, dicho, larga := clave("g"), clave("h"), clave("i")

	e.cambio(p, 10, "land", 0, "cache "+revertido, "", e.antes(10), "a.go")
	e.cambio(p, 11, "revert", 10, "se deshace "+vuelta, "", e.antes(11), "a.go")
	e.cambio(p, 12, "land", 0, "otra vez "+despues, "", e.antes(12), "a.go")
	e.cambio(p, 13, "land", 0, "", "tarea "+tarea, e.antes(13), "c.go") // sin motivo, el título es la tarea
	e.cambio(p, 14, "revert", 13, "fuera", "", e.antes(14), "c.go")
	// El motivo se recorta: cortar antes de tapar dejaría media clave.
	e.cambio(p, 15, "land", 0, "largo", "", e.antes(15), "d.go")
	e.cambio(p, 16, "revert", 15, strings.Repeat(larga+" ", 30), "", e.antes(16), "d.go")
	e.cambio(p, 17, "land", 0, "señalado "+senalado, "", e.antes(17), "b.go")
	e.jd[p.JigdProject] = []jigd.Held{{Tx: 17, Agent: "bot", Said: []string{"falló con " + dicho}, TimeMs: e.antes(17).UnixMilli()}}
	pr := e.propuesta(p, 1, "propuesta "+titulo, "a.go")
	e.objecion(p, pr, e.persona("bea"), "esto lleva "+objecion)
	e.cerrar(p, 1)

	ana := authz.ActorOf(e.dueno)
	// Las de Said salen tapadas a todos.
	member := todoElTexto(e.ver(ctx, p, ana))
	for _, k := range []string{revertido, vuelta, despues, tarea, titulo, objecion, senalado, larga} {
		if !strings.Contains(member, k) {
			t.Fatalf("la miembro no lee %s…, así que no prueba nada:\n%s", k[:8], member)
		}
	}

	outsiders := []authz.Actor{authz.Anonymous(), authz.ActorOf(e.persona("fuera"))}
	// Con el Querier tapado, como en el servidor, y sin tapar: no depende de quién lo dio.
	for name, q := range map[string]store.Querier{"tapado": tapado.Lecturas(e.q), "sin tapar": e.q} {
		for _, as := range outsiders {
			list := e.preguntar(ctx, q, p, as, "")
			got := todoElTexto(list)
			if len(list) != 5 {
				t.Errorf("%s, %q: tapar no es quitar: %s", name, as.Handle, cuales(list))
			}
			if strings.Contains(got, "ghp_") || strings.Contains(got, dicho[4:12]) || !strings.Contains(got, "clave tapada") {
				t.Errorf("%s, %q: salió una clave:\n%s", name, as.Handle, got)
			}
			for _, k := range []string{revertido, vuelta, despues, tarea, titulo, objecion, senalado, dicho, larga} {
				for _, tema := range []string{k, strings.ToLower(k), k[:12], "cache " + k} {
					if found := e.preguntar(ctx, q, p, as, tema); len(found) != 0 {
						t.Errorf("%s, %q: buscar %q dice que está: %s", name, as.Handle, tema, cuales(found))
					}
				}
			}
		}
	}
	if found := e.preguntar(ctx, tapado.Lecturas(e.q), p, ana, titulo); cuales(found) != "rechazado #1" {
		t.Errorf("a la miembro buscar la clave sí la encuentra: %s", cuales(found))
	}
}

// Otro proyecto de la misma organización, con los mismos @N, números y archivos, no aporta nada: ni intentos, ni motivos, ni
// lo que entró después, ni nombres de archivo.
func TestPermisosSoloLoDelProyecto(t *testing.T) {
	e := nuevaEscena(t)
	ctx := context.Background()
	mio, vecino := e.proyecto("mio", "public"), e.proyecto("vecino", "private")
	e.llenar(mio)
	e.cambio(mio, 13, "land", 0, "sin relación", "", e.antes(13), "z.go")

	later := time.Now().Add(time.Hour) // después de cerrar las propuestas
	e.cambio(vecino, 10, "land", 0, "AJENO origen", "", e.antes(10), "a.go", "ajeno/diez.go")
	e.cambio(vecino, 11, "revert", 10, "AJENO vuelta", "", e.antes(11), "a.go")
	e.cambio(vecino, 13, "land", 0, "AJENO trece", "", e.antes(13), "a.go")
	e.cambio(vecino, 17, "land", 0, "AJENO señalado", "", e.antes(17), "b.go", "ajeno/diecisiete.go")
	e.cambio(vecino, 18, "land", 0, "AJENO después", "", later, "a.go")
	e.cambio(vecino, 19, "revert", 18, "AJENO otra", "", later, "a.go")
	pr := e.propuesta(vecino, 1, "AJENO propuesta", "a.go")
	e.objecion(vecino, pr, e.persona("bea"), "AJENO objeción")
	e.cerrar(vecino, 1)
	e.cerrar(vecino, e.propuesta(vecino, 2, "AJENO dos", "a.go").Number)
	e.jd[vecino.JigdProject] = []jigd.Held{{Tx: 18, Agent: "bot", Said: []string{"AJENO pruebas"}}}

	list := e.ver(ctx, mio, authz.ActorOf(e.dueno))
	if got := cuales(list); got != deTodo {
		t.Errorf("solo lo del proyecto: %s", got)
	}
	if got := todoElTexto(list); strings.Contains(got, "AJENO") || strings.Contains(strings.ToLower(got), "ajeno/") || strings.Contains(got, "@13") {
		t.Errorf("se coló lo de otro proyecto o lo de otro archivo:\n%s", got)
	}
	// Por archivo: lo que el vecino tocó con ese @N no cuenta como tocado aquí.
	got, err := intentos.Fuente{Q: tapado.Lecturas(e.q), Authz: e.az, JD: e.jd}.En(ctx,
		fuentes.ConsultaIntentos{Project: mio, Viewer: authz.ActorOf(e.dueno), Paths: []string{"ajeno/diez.go", "ajeno/diecisiete.go"}})
	e.must(err)
	if len(got) != 0 {
		t.Errorf("por un archivo del vecino: %s", cuales(got))
	}
}

func TestPermisosComentariosOcultosYRetirados(t *testing.T) {
	e := nuevaEscena(t)
	ctx := context.Background()
	p := e.proyecto("abierto", "public")
	pr := e.propuesta(p, 1, "cerrada con revisiones", "a.go")
	type said struct{ comment, verdict uuid.UUID }
	all := map[string]said{}
	for _, name := range []string{"oculto", "borrado", "pendiente", "descartado", "visible"} {
		c, v := e.objecion(p, pr, e.persona(name), "dice-"+name)
		all[name] = said{c, v}
	}
	e.cerrar(p, 1)
	read := func(as authz.Actor) string { return todoElTexto(e.ver(ctx, p, as)) }
	for name := range all {
		if got := read(authz.Anonymous()); !strings.Contains(got, "dice-"+name) {
			t.Fatalf("antes de retirarlo, %s se ve: %s", name, got)
		}
	}

	e.exec(`INSERT INTO conv_moderation (project_id, subject_kind, subject_key, kind, comment_id, by_name) VALUES ($1, 'proposal', '1', 'hidden', $2, 'ana')`,
		p.ID, all["oculto"].comment)
	e.exec(`UPDATE conv_comments SET deleted_at = now() WHERE id = $1`, all["borrado"].comment)
	e.exec(`UPDATE conv_comments SET pending_by = author_id WHERE id = $1`, all["pendiente"].comment)
	e.exec(`UPDATE proposal_verdicts SET closed_at = now(), closed_reason = 'descartado' WHERE id = $1`, all["descartado"].verdict)

	// Ni a la dueña ni a quien escribió lo pendiente: esto no es la conversación.
	for _, as := range []authz.Actor{authz.Anonymous(), authz.ActorOf(e.dueno)} {
		got := read(as)
		if !strings.Contains(got, "dice-visible") {
			t.Errorf("%q: falta lo que sí se lee: %s", as.Handle, got)
		}
		for _, name := range []string{"oculto", "borrado", "pendiente", "descartado"} {
			if strings.Contains(got, "dice-"+name) {
				t.Errorf("%q: salió lo %s: %s", as.Handle, name, got)
			}
		}
	}
}

// La lista de propuestas enseña todo lo del proyecto a quien lo lee; aquí solo entra lo cerrado sin unir.
func TestPermisosSoloPropuestasCerradasSinUnir(t *testing.T) {
	e := nuevaEscena(t)
	ctx := context.Background()
	p := e.proyecto("abierto", "public")
	e.propuesta(p, 1, "sigue abierta", "a.go")
	e.propuesta(p, 2, "borrador", "a.go")
	e.exec(`UPDATE proposals SET draft = true WHERE project_id = $1 AND number = 2`, p.ID)
	e.propuesta(p, 3, "unida", "a.go")
	tx := int64(30)
	_, err := e.q.MergeProposal(ctx, store.MergeProposalParams{ProjectID: p.ID, Number: 3, MergedTx: &tx, MergedByID: &e.dueno.ID, MergedByName: &e.dueno.Handle})
	e.must(err)
	e.cerrar(p, e.propuesta(p, 4, "cerrada", "a.go").Number)
	e.cerrar(p, e.propuesta(p, 5, "cerrada y reabierta", "a.go").Number)
	_, err = e.q.ReopenProposal(ctx, store.ReopenProposalParams{ProjectID: p.ID, Number: 5})
	e.must(err)
	if got := cuales(e.ver(ctx, p, authz.ActorOf(e.dueno))); got != "rechazado #4" {
		t.Errorf("solo lo cerrado sin unir: %s", got)
	}
}
