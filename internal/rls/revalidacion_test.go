package rls_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/dbtest"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// orgPropia son las tablas con org_id que no lo copian de una fila padre: lo escribe quien inserta y lo vigila la política. Una
// tabla nueva con org_id que cuelgue de otra va con jighub_rls_aplicar y su columna padre; solo si de verdad no cuelga, aquí.
var orgPropia = strings.Fields(`
	account_imports api_token_org_cuts api_usage app_installations audit_events audit_stream_queue audit_streams board_numbers
	boards collections deleted_backups invoices issue_types issue_types_seeded jig_name_links labels labels_seeded migrations
	oauth_org_apps oauth_org_requests oauth_org_settings org_access_requests org_access_reviews org_announcements org_autolinks org_blocks org_contacts org_custom_roles org_deletion_grace org_design_images org_designs org_discussions
	org_domains org_duties org_first_contribution_holds org_former_members org_images org_interaction_limits oauth_grant_org_approvals oauth_grant_org_cuts org_invitation_uses org_invitations org_links org_member_invites org_member_readmes org_member_privileges org_members org_networks org_new_project_settings org_open_caps
	org_properties org_quota_overrides org_rules org_subscriptions org_agent_ceiling org_token_approval_policy org_token_approvals org_token_policy_since org_usage_days org_usage_months package_numbers project_deploy_keys
	project_import_writes project_imports project_lists project_mirrors project_push_mirrors project_redirects
	project_reservations project_roles project_transfer_requests projects runners scim_bajas scim_group_rest scim_resources scim_team_pending
	scim_tokens shared_replies snippet_comments snippet_versions snippets sponsor_profiles sso_connections sso_group_rules sso_saml_assertions
	sso_token_authorizations storage_holds team_join_requests team_members teams trash_entries trust_policies trust_policy_org_approvals trust_policy_org_cuts trust_token_uses webhooks`)

// hija es una tabla que copia org_id de su fila padre.
type hija struct{ tabla, padre, columna string }

func hijas(t *testing.T, admin *pgxpool.Pool) []hija {
	t.Helper()
	rows, err := admin.Query(context.Background(), `
		SELECT c.relname::text, m.p[1], m.p[2]
		FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid JOIN pg_proc f ON f.oid = t.tgfoid
		CROSS JOIN LATERAL (SELECT regexp_match(f.prosrc, 'FROM\s+(\w+)\s+WHERE\s+id\s*=\s*NEW\.(\w+)') AS p) m
		WHERE t.tgname = 'a_org_id' AND NOT c.relispartition AND c.relnamespace = current_schema()::regnamespace
		ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (h hija, err error) {
		return h, r.Scan(&h.tabla, &h.padre, &h.columna)
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// sinRevalidar recorre el catálogo: toda tabla con org_id o lo vuelve a mirar al insertar y al cambiar, o está en orgPropia.
func sinRevalidar(t *testing.T, admin *pgxpool.Pool) []string {
	t.Helper()
	// tgtype: 1 por fila, 2 antes, 4 al insertar, 16 al cambiar.
	rows, err := admin.Query(context.Background(), `
		SELECT c.relname::text,
		       i.oid IS NOT NULL,
		       coalesce(i.tgtype = 7 AND i.tgenabled = 'O', false),
		       coalesce(u.tgtype = 19 AND u.tgenabled = 'O' AND u.tgfoid = i.tgfoid AND (
		           SELECT array_agg(a.attname::text ORDER BY a.attname::text) FROM unnest(u.tgattr::int2[]) n
		           JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = n
		       ) = (SELECT array_agg(x ORDER BY x) FROM unnest(ARRAY['org_id',
		           (regexp_match(f.prosrc, 'FROM\s+\w+\s+WHERE\s+id\s*=\s*NEW\.(\w+)'))[1]]) x), false)
		FROM pg_class c
		LEFT JOIN pg_trigger i ON i.tgrelid = c.oid AND i.tgname = 'a_org_id'
		LEFT JOIN pg_proc f ON f.oid = i.tgfoid
		LEFT JOIN pg_trigger u ON u.tgrelid = c.oid AND u.tgname = 'a_org_id_al_cambiar'
		WHERE c.relnamespace = current_schema()::regnamespace AND c.relkind IN ('r', 'p') AND NOT c.relispartition
		  AND EXISTS (SELECT 1 FROM pg_attribute a WHERE a.attrelid = c.oid AND a.attname = 'org_id' AND NOT a.attisdropped)
		ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var bad []string
	seen := map[string]bool{}
	for rows.Next() {
		var table string
		var derived, onInsert, onUpdate bool
		if err := rows.Scan(&table, &derived, &onInsert, &onUpdate); err != nil {
			t.Fatal(err)
		}
		own := slices.Contains(orgPropia, table)
		seen[table] = true
		switch {
		case derived && own:
			bad = append(bad, table+": copia org_id del padre y además está en orgPropia")
		case derived && !(onInsert && onUpdate):
			bad = append(bad, fmt.Sprintf("%s: no revisa org_id al insertar (%v) o al cambiar (%v)", table, onInsert, onUpdate))
		case !derived && !own:
			bad = append(bad, table+": tiene org_id y ni lo copia de un padre (jighub_rls_aplicar) ni está en orgPropia")
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, table := range orgPropia {
		if !seen[table] {
			bad = append(bad, table+": está en orgPropia y no existe o no tiene org_id")
		}
	}
	return bad
}

func TestTodaTablaConOrgIDRevalida(t *testing.T) {
	admin := dbtest.Pool(t)
	ctx := context.Background()
	for _, p := range sinRevalidar(t, admin) {
		t.Error(p)
	}
	for _, q := range []string{
		`CREATE TABLE futura_hija (id uuid PRIMARY KEY DEFAULT gen_random_uuid(), project_id uuid NOT NULL)`,
		`SELECT jighub_rls_aplicar('futura_hija', 'project_id', 'projects', 'estricta')`,
	} {
		if _, err := admin.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if bad := sinRevalidar(t, admin); len(bad) != 0 {
		t.Fatalf("una tabla nueva con jighub_rls_aplicar debía quedar protegida: %v", bad)
	}
	// Las dos formas de olvidarlo: un org_id puesto a mano y un disparador solo al insertar.
	if _, err := admin.Exec(ctx, `CREATE TABLE futura_suelta (org_id uuid, project_id uuid); DROP TRIGGER a_org_id_al_cambiar ON futura_hija`); err != nil {
		t.Fatal(err)
	}
	if bad := strings.Join(sinRevalidar(t, admin), "\n"); !strings.Contains(bad, "futura_suelta") || !strings.Contains(bad, "futura_hija") {
		t.Fatalf("el recorrido del catálogo debía señalar las dos: %q", bad)
	}
	if _, err := admin.Exec(ctx, `SELECT jighub_rls_quitar('futura_hija')`); err != nil {
		t.Fatal(err)
	}
}

// arbol es, sobre el esquema sin claves ni CHECK (prepararEsquema), una fila de cada tabla hija colgando de una fila de su padre
// de la organización a, y una fila padre igual de la organización b.
type arbol struct {
	admin      *pgxpool.Pool
	a, b       uuid.UUID
	list       []hija
	filaA      map[string]string // tabla padre → id de su fila de a
	filaB      map[string]string
	tipoPadres map[string]string // tabla padre → tipo de su id
}

func sembrarArbol(t *testing.T) arbol {
	t.Helper()
	ctx := context.Background()
	ar := arbol{admin: dbtest.Pool(t), a: uuid.New(), b: uuid.New(), filaA: map[string]string{}, filaB: map[string]string{}, tipoPadres: map[string]string{}}
	ar.list = hijas(t, ar.admin)
	if len(ar.list) < 170 {
		t.Fatalf("solo %d tablas hijas: el recorrido del catálogo no las ve", len(ar.list))
	}
	prepararEsquema(t, ar.admin)
	// Las filas primero, con los disparadores apagados; los de org_id se encienden después.
	for _, h := range ar.list {
		if _, ok := ar.filaA[h.padre]; ok {
			continue
		}
		for _, o := range []struct {
			org uuid.UUID
			to  map[string]string
		}{{ar.a, ar.filaA}, {ar.b, ar.filaB}} {
			id, udt, err := insertar(ctx, ar.admin, h.padre, o.org, "", "")
			if err != nil {
				t.Fatalf("padre %s: %v", h.padre, err)
			}
			o.to[h.padre], ar.tipoPadres[h.padre] = id, udt
		}
	}
	for _, h := range ar.list {
		if _, _, err := insertar(ctx, ar.admin, h.tabla, ar.a, h.columna, "'"+ar.filaA[h.padre]+"'::"+ar.tipoPadres[h.padre]); err != nil {
			t.Fatalf("hija %s: %v", h.tabla, err)
		}
	}
	for _, h := range ar.list {
		for _, tr := range []string{"a_org_id", "a_org_id_al_cambiar"} {
			if _, err := ar.admin.Exec(ctx, "ALTER TABLE "+h.tabla+" ENABLE TRIGGER "+tr); err != nil {
				t.Fatalf("%s: %v", h.tabla, err)
			}
		}
	}
	return ar
}

// insertar mete una fila de relleno; col, si no está vacía, con ese valor. Devuelve el id (si la tabla tiene) y su tipo.
func insertar(ctx context.Context, admin *pgxpool.Pool, table string, org uuid.UUID, col, val string) (id, udt string, err error) {
	cs, err := columnasDe(ctx, admin, table)
	if err != nil {
		return "", "", err
	}
	var cols, vals []string
	for _, c := range cs {
		v := ""
		switch {
		case c.name == "org_id":
			v = "'" + org.String() + "'::uuid"
		case c.name == col:
			v = val
		case c.name == "id":
			udt = c.udt
			if c.generated || c.hasDef {
				continue
			}
		case c.generated || c.hasDef || !c.notNull:
			continue
		}
		if v == "" {
			if v, err = muestra(ctx, admin, c.udt); err != nil {
				return "", "", err
			}
		}
		cols, vals = append(cols, c.name), append(vals, v)
	}
	q := fmt.Sprintf("INSERT INTO %s (%s) SELECT %s", table, strings.Join(cols, ", "), strings.Join(vals, ", "))
	if udt == "" {
		_, err = admin.Exec(ctx, q)
		return "", "", err
	}
	err = admin.QueryRow(ctx, q+" RETURNING id::text").Scan(&id)
	return id, udt, err
}

func codigo(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return fmt.Sprint(err)
}

// En cada tabla hija, desde la organización a: colgar su fila de algo de b falla, y ponerle la organización b no la mueve.
func TestCambiarDePadreNoConservaLaOrganizacion(t *testing.T) {
	ar := sembrarArbol(t)
	ctx := context.Background()
	app := dbtest.CloudPool(t, ar.admin)
	enA, enB := rls.WithOrg(ctx, ar.a), rls.WithOrg(ctx, ar.b)
	for _, h := range ar.list {
		// Solo la fila que cuelga: las que hacen de padre de otras tablas tienen su columna padre de relleno.
		hung := fmt.Sprintf(" WHERE %s = '%s'", h.columna, ar.filaA[h.padre])
		set := fmt.Sprintf("UPDATE %s SET %s = $1::%s", h.tabla, h.columna, ar.tipoPadres[h.padre])
		tag, err := app.Exec(enA, set+hung, ar.filaB[h.padre])
		if codigo(err) != "23503" {
			t.Errorf("%s: colgarla de %s de otra organización debía fallar (23503), dio %v (%d filas)", h.tabla, h.padre, err, tag.RowsAffected())
		}
		if _, err := app.Exec(enA, "UPDATE "+h.tabla+" SET org_id = $1"+hung, ar.b); err != nil {
			t.Errorf("%s: cambiar org_id a mano: %v", h.tabla, err)
		}
		var mine, theirs int
		if err := app.QueryRow(enA, "SELECT count(*) FROM "+h.tabla+hung+" AND org_id = $1", ar.a).Scan(&mine); err != nil {
			t.Fatalf("%s: %v", h.tabla, err)
		}
		moved := fmt.Sprintf("SELECT count(*) FROM %s WHERE %s = '%s' AND org_id = $1", h.tabla, h.columna, ar.filaB[h.padre])
		if err := app.QueryRow(enB, moved, ar.b).Scan(&theirs); err != nil {
			t.Fatalf("%s: %v", h.tabla, err)
		}
		if mine != 1 || theirs != 0 {
			t.Errorf("%s: la fila debía seguir en su organización (a: %d, b: %d)", h.tabla, mine, theirs)
		}
		// Con las dos organizaciones en el contexto sí se mueve, y org_id sigue al padre.
		if _, err := app.Exec(rls.WithOrgs(ctx, ar.a, ar.b), set+hung, ar.filaB[h.padre]); err != nil {
			t.Errorf("%s: moverla viendo las dos organizaciones: %v", h.tabla, err)
		}
		if err := app.QueryRow(enB, moved, ar.b).Scan(&theirs); err != nil || theirs != 1 {
			t.Errorf("%s: al moverla debía quedar en la organización del padre: %d %v", h.tabla, theirs, err)
		}
	}
}

// El corazón del traspaso de un proyecto (jighub_mover_filas) sigue llevando toda la cadena de hijas con los disparadores nuevos.
func TestElTraspasoMueveTodaFilaHija(t *testing.T) {
	ar := sembrarArbol(t)
	ctx := context.Background()
	app := dbtest.CloudPool(t, ar.admin)
	// Colgar cada padre intermedio de la cadena que sale de projects: la fila de a de cada tabla que es padre pasa a ser la hija.
	under := map[string]bool{"projects": true}
	for changed := true; changed; {
		changed = false
		for _, h := range ar.list {
			if under[h.tabla] || !under[h.padre] {
				continue
			}
			under[h.tabla], changed = true, true
			if id, ok := ar.filaA[h.tabla]; ok {
				q := fmt.Sprintf("UPDATE %s SET %s = $1::%s WHERE id::text = $2", h.tabla, h.columna, ar.tipoPadres[h.padre])
				if _, err := ar.admin.Exec(ctx, q, ar.filaA[h.padre], id); err != nil {
					t.Fatalf("%s: %v", h.tabla, err)
				}
			}
		}
	}
	all := rls.Maintenance(ctx, "prueba: traspaso")
	project := ar.filaA["projects"]
	if _, err := app.Exec(all, "UPDATE projects SET org_id = $1 WHERE id::text = $2", ar.b, project); err != nil {
		t.Fatal(err)
	}
	before, err := db.Descuadres(ctx, app)
	if err != nil || len(before) == 0 {
		t.Fatalf("antes de mover las hijas debían salir descuadradas: %v %v", before, err)
	}
	if _, err := app.Exec(all, "SELECT jighub_mover_filas($1::uuid, $2)", project, ar.b); err != nil {
		t.Fatal(err)
	}
	after, err := db.Descuadres(ctx, app)
	if err != nil || len(after) != 0 {
		t.Fatalf("quedan filas con la organización de antes: %v %v", after, err)
	}
}

// Los traspasos de verdad, por los servicios y con la política puesta: el de un proyecto lleva todo lo suyo y la organización de
// antes no ve ni puede tocar nada; el de un issue a otra organización no existe.
func TestTraspasosConLaPoliticaPuesta(t *testing.T) {
	admin := dbtest.Pool(t)
	app := dbtest.CloudPool(t, admin)
	bg := context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	q, aq := store.New(admin), store.New(db.Joined{Pool: app})
	user, err := q.CreateUser(bg, store.CreateUserParams{Handle: "duena", DisplayName: "duena"})
	check(err)
	check(q.SetInstanceAdmin(bg, store.SetInstanceAdminParams{ID: user.ID, IsInstanceAdmin: true}))
	user, err = q.GetUser(bg, user.ID)
	check(err)
	caller := accounts.Caller{Actor: authz.ActorOf(user), IP: "203.0.113.7"}
	setup := accounts.New(admin, authz.New(q))
	org := map[string]store.Organization{}
	for _, slug := range []string{"norte", "sur"} {
		o, err := setup.CreateOrg(bg, caller, slug, slug, false)
		check(err)
		org[slug] = o
	}
	proj := map[string]conv.Project{}
	rows := map[string]store.Project{}
	for _, d := range [][2]string{{"norte", "plaza"}, {"norte", "bodega"}, {"sur", "muelle"}} {
		p, err := setup.CreateProject(bg, caller, org[d[0]], d[1], d[1], "", d[1], authz.VisPrivate)
		check(err)
		rows[d[1]], proj[d[1]] = p, conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: d[0], Slug: d[1]}
	}
	cv := conv.New(app, aq)
	isv := issues.New(app, aq, cv, labels.New(aq, cv))
	actor := conv.User(user.ID, "duena")
	norte, sur := rls.WithOrg(bg, org["norte"].ID), rls.WithOrg(bg, org["sur"].ID)
	var numbers []int
	for _, name := range []string{"plaza", "bodega"} {
		i, err := isv.Create(norte, proj[name], actor, issues.CreateInput{Title: "uno", Body: "ver bodega#1 y plaza#1"})
		check(err)
		numbers = append(numbers, i.Number)
		sub := conv.Subject{Project: proj[name], Kind: "issue", Key: fmt.Sprint(i.Number)}
		_, err = cv.AddComment(norte, sub, actor, conv.CommentInput{Body: "un comentario"})
		check(err)
	}

	// Un issue a un proyecto de otra organización: no, ni viendo las dos.
	both := rls.WithOrgs(bg, org["norte"].ID, org["sur"].ID)
	if _, err := isv.Transfer(both, proj["plaza"], numbers[0], proj["muelle"], actor); !errors.Is(err, issues.ErrTransferProject) {
		t.Fatalf("transferir un issue a otra organización: %v", err)
	}
	if _, err := app.Exec(norte, "UPDATE issues SET project_id = $1 WHERE project_id = $2", proj["muelle"].ID, proj["plaza"].ID); codigo(err) != "23503" {
		t.Fatalf("con SQL a mano tampoco: %v", err)
	}
	// Dentro de la organización sí.
	_, err = isv.Transfer(norte, proj["bodega"], numbers[1], proj["plaza"], actor)
	check(err)

	count := func(ctx context.Context, table, where string, args ...any) (n int) {
		t.Helper()
		check(app.QueryRow(ctx, "SELECT count(*) FROM "+table+" WHERE "+where, args...).Scan(&n))
		return n
	}
	plaza := proj["plaza"].ID
	tables := []string{}
	for _, h := range hijas(t, admin) {
		if h.columna == "project_id" && h.padre == "projects" {
			tables = append(tables, h.tabla)
		}
	}
	filled := []string{}
	for _, table := range tables {
		if count(norte, table, "project_id = $1", plaza) > 0 {
			filled = append(filled, table)
		}
	}
	t.Logf("tablas con filas del proyecto antes del traspaso: %v", filled)
	if len(filled) < 4 {
		t.Fatalf("la prueba no siembra lo bastante: %v", filled)
	}
	// Lo que tiene organización propia y apunta al proyecto, escrito como lo hace la aplicación.
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := admin.Exec(bg, sql, args...)
		check(err)
	}
	old := org["norte"].ID
	_, err = labels.New(aq, cv).Create(norte, proj["plaza"], false, labels.Input{Name: "propia", Color: "#aa0000"})
	check(err)
	_, err = q.InsertWebhook(bg, store.InsertWebhookParams{OrgID: old, ProjectID: &plaza, Name: "aviso", Format: "json", Events: []string{},
		SecretSealed: []byte{1}, SecretHint: "abcd", Labels: []string{}, Paths: []string{}})
	check(err)
	_, err = q.CreatePushMirror(bg, store.CreatePushMirrorParams{ID: uuid.New(), OrgID: old, ProjectID: plaza, Url: "https://ejemplo.test/r.git",
		Branch: "main", TokenSealed: []byte{1}, Status: "activo"})
	check(err)
	check(q.CreateDeployKey(bg, store.CreateDeployKeyParams{ProjectID: plaza, OrgID: old, PublicKey: "ssh-ed25519 AAAA", KeySealed: []byte{1}}))
	check(q.UpsertOrgDiscussions(bg, store.UpsertOrgDiscussionsParams{OrgID: old, ProjectID: plaza, UpdatedBy: &user.ID}))
	_, err = q.CreateMigration(bg, store.CreateMigrationParams{ID: uuid.New(), OrgID: old, ProjectID: &plaza, RequestedBy: &user.ID, Provider: "github",
		Source: "github.com", Repo: "a/b", Pieces: []string{"issues"}, Target: "existing", Slug: "plaza", Name: "plaza", Visibility: "private"})
	check(err)
	exec("UPDATE migrations SET state = 'done'")
	_, _, err = setup.CreateProjectInvitation(bg, caller, rows["plaza"], authz.RoleReader, "")
	check(err)
	var board uuid.UUID
	check(admin.QueryRow(bg, "INSERT INTO boards (org_id, number, title, created_by_name) VALUES ($1, 1, 'plan', 'duena') RETURNING id", old).Scan(&board))
	number := int32(numbers[0])
	_, err = q.InsertBoardIssueItem(bg, store.InsertBoardIssueItemParams{BoardID: board, ProjectID: &plaza, IssueNumber: &number, Position: 1, AddedBy: "duena"})
	check(err)
	_, err = q.CreateSharedReply(norte, store.CreateSharedReplyParams{OrgID: old, ProjectID: &plaza, Title: "gracias", Body: "gracias", MaxTotal: 1})
	check(err)
	own := []string{"labels", "webhooks", "project_push_mirrors", "project_deploy_keys", "org_discussions", "migrations", "org_invitations", "board_items", "shared_replies"}
	for _, table := range own {
		if count(norte, table, "project_id = $1", plaza) != 1 {
			t.Fatalf("%s: la prueba no dejó su fila", table)
		}
	}

	acc := accounts.New(app, authz.New(aq))
	_, err = acc.TransferProject(norte, caller, rows["plaza"], org["sur"], "plaza")
	check(err)

	// Lo que se mueve con el proyecto, lo que se borra y lo que queda como historia en la organización de antes.
	for _, table := range []string{"labels", "migrations", "shared_replies"} {
		if n := count(sur, table, "project_id = $1", plaza); n != 1 {
			t.Errorf("%s debía irse con el proyecto: %d", table, n)
		}
	}
	for _, table := range []string{"webhooks", "project_push_mirrors", "project_deploy_keys", "org_discussions", "board_items"} {
		if n := count(rls.Maintenance(bg, "prueba"), table, "project_id = $1", plaza); n != 0 {
			t.Errorf("%s debía borrarse en el traspaso: %d", table, n)
		}
	}
	if n := count(norte, "org_invitations", "project_id = $1 AND revoked_at IS NOT NULL", plaza); n != 1 {
		t.Errorf("la invitación debía quedar anulada en la organización de antes: %d", n)
	}

	d, err := db.Descuadres(bg, app)
	check(err)
	if len(d) != 0 {
		t.Fatalf("tras el traspaso quedan filas descuadradas: %v", d)
	}
	for _, table := range tables {
		if n := count(norte, table, "project_id = $1", plaza); n != 0 {
			t.Errorf("%s: la organización de antes todavía ve %d filas", table, n)
		}
		if n := count(rls.Maintenance(bg, "prueba"), table, "project_id = $1 AND org_id = $2", plaza, org["norte"].ID); n != 0 {
			t.Errorf("%s: quedan %d filas a nombre de la organización de antes", table, n)
		}
	}
	for _, table := range filled {
		tag, err := app.Exec(norte, "UPDATE "+table+" SET project_id = project_id WHERE project_id = $1", plaza)
		if err != nil || tag.RowsAffected() != 0 {
			t.Errorf("%s: la organización de antes todavía escribe: %d %v", table, tag.RowsAffected(), err)
		}
		if n := count(sur, table, "project_id = $1", plaza); n == 0 && table != "events" && table != "notifications" {
			t.Logf("%s: el traspaso borró sus filas", table)
		}
	}
}

// La migración sobre una base con filas ya descuadradas: pasa, las dice (tabla y cuántas) y no las toca.
func TestLaMigracionDiceLosDescuadresSinTocarlos(t *testing.T) {
	ar := sembrarArbol(t)
	ctx := context.Background()
	// Como antes de la migración: sin revisar al cambiar, una fila queda con su organización colgando de un padre de otra.
	broken := []hija{}
	for _, h := range ar.list {
		if h.tabla == "issues" || h.tabla == "conv_comments" {
			broken = append(broken, h)
		}
	}
	for _, h := range broken {
		for _, q := range []string{
			"DROP TRIGGER a_org_id_al_cambiar ON " + h.tabla,
			fmt.Sprintf("UPDATE %s SET %s = '%s' WHERE %s = '%s'", h.tabla, h.columna, ar.filaB[h.padre], h.columna, ar.filaA[h.padre]),
		} {
			if _, err := ar.admin.Exec(ctx, q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
	}
	if _, err := ar.admin.Exec(ctx, "DELETE FROM goose_db_version WHERE version_id = 20261231887200"); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(old)
	if err := db.Migrate(ctx, ar.admin); err != nil {
		t.Fatal(err)
	}
	for _, h := range broken {
		var org uuid.UUID
		var triggers int
		if err := ar.admin.QueryRow(ctx, "SELECT org_id FROM "+h.tabla+" WHERE "+h.columna+"::text = $1 AND org_id = $2", ar.filaB[h.padre], ar.a).Scan(&org); err != nil {
			t.Fatal(err)
		}
		if err := ar.admin.QueryRow(ctx, "SELECT count(*) FROM pg_trigger WHERE tgrelid = $1::regclass AND tgname = 'a_org_id_al_cambiar'", h.tabla).Scan(&triggers); err != nil {
			t.Fatal(err)
		}
		if org != ar.a || triggers != 1 {
			t.Errorf("%s: la fila debía seguir como estaba (%v) y el disparador puesto (%d)", h.tabla, org == ar.a, triggers)
		}
		if want := "tabla=" + h.tabla + " filas=1"; !strings.Contains(log.String(), want) {
			t.Errorf("el registro no dice %q: %s", want, log.String())
		}
	}
	if strings.Contains(log.String(), ar.a.String()) || strings.Contains(log.String(), ar.b.String()) {
		t.Errorf("el aviso no debe llevar contenido: %s", log.String())
	}
}
