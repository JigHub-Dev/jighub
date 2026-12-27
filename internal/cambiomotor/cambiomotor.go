// Package cambiomotor cambia el proyecto de jig que hay detrás de un proyecto de jighub sin cambiar su dirección: para volver a
// subir su historia. Lo que jighub guarda del proyecto (issues, wiki, estrellas, roles, visibilidad, ajustes) se queda; lo que
// leyó del tronco anterior se vacía. El proyecto de jig anterior no se borra: queda apartado y privado, y la misma operación al
// revés vuelve a él. Solo lo hace la administración del servidor (`jighub admin proyecto motor`).
//
// El nombre nuevo puede ser el de otro proyecto privado de la misma organización, donde se subió la historia (en la nube solo se
// sube a un proyecto registrado): entonces los dos se intercambian, y ese otro se queda con el proyecto de jig anterior.
package cambiomotor

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/politica"
	"jighub/internal/rls"
	"jighub/internal/scope"
	"jighub/internal/store"
)

// Jig es lo que hace falta de jigd. *jigd.Client lo cumple.
type Jig interface {
	ProjectInfo(ctx context.Context, project string) (jigd.Info, error)
	ProjectCreate(ctx context.Context, project string, files map[string]string, human, agent string) (jigd.Created, error)
	Tree(ctx context.Context, project string, tx uint64, path string) (jigd.Tree, error)
	Trunks(ctx context.Context, project string) (jigd.TrunksResult, error)
}

// Count es cuánto hay de algo.
type Count struct {
	Name string
	N    int
}

// Plan es lo que se haría, o lo que se hizo.
type Plan struct {
	ID                     uuid.UUID // la fila del proyecto
	Org, Project, Old, New string
	Exists                 bool   // el proyecto nuevo ya estaba en jig
	Swap                   string // el proyecto de jighub que hoy tiene ese nombre y se queda con el anterior; "": ninguno
	Tip                    uint64
	Visibility             string
	Exposed                bool    // es público y el proyecto de jig de destino ya trae contenido, que nadie ha revisado
	Blocking               []Count // atado a un @N: si hay algo, no se cambia nada
	Kept                   []Count // se conserva y sigue nombrando @N del proyecto anterior
	Emptied                []Count
	Mirrors                int      // espejos que se pausan
	Warnings               []string // lo que jig no confirmó
	Done                   bool
}

// ErrBlocked: hay comentarios, revisiones o propuestas atados a @N del tronco anterior.
var ErrBlocked = errors.New("hay comentarios, revisiones o propuestas atados a cambios del proyecto de jig actual: no se cambió nada") // idioma: no (terminal del servidor)

var blocking = []struct{ name, sql string }{
	{"propuestas", `SELECT count(*) FROM proposals WHERE project_id = $1 OR source_project_id = $1`},
	{"comentarios en cambios o líneas", `SELECT count(*) FROM conv_comments WHERE project_id = $1 AND deleted_at IS NULL
		AND (anchor_tx IS NOT NULL OR subject_kind = 'land')`},
	{"revisiones de cambios", `SELECT count(*) FROM land_reviews WHERE project_id = $1`},
	{"archivos dejados en cambios", `SELECT count(*) FROM request_files WHERE project_id = $1 AND change_tx IS NOT NULL AND removed_at IS NULL`},
	{"pruebas de pedidos con cambios", `SELECT count(*) FROM request_proofs WHERE project_id = $1 AND (change_tx IS NOT NULL OR changes <> '{}') AND removed_at IS NULL`},
}

var kept = []struct{ name, sql string }{
	{"versiones", `SELECT count(*) FROM releases WHERE project_id = $1`},
	{"derivados", `SELECT count(*) FROM projects WHERE origin_project_id = $1`},
}

// derived es lo que se borra además de lo que ya quita accounts.PurgeReplaced: tabla y condición sobre el proyecto `$1`.
var derived = []struct{ table, where string }{
	{"trunk_index", ""}, {"code_file", ""}, {"symbol_def", ""}, {"change_authorship", ""}, {"verify_runs", ""},
	{"deployments", ""}, {"events", "project_id = $1 AND tx IS NOT NULL"}, // estas las vacía también PurgeReplaced: aquí se cuentan
	{"blame_cache", ""}, {"move_diff_cache", ""}, {"path_touch", ""}, {"trunk_counts", ""}, {"project_now", ""}, {"project_figures", ""},
	{"project_storage", ""}, {"code_search_state", ""}, {"code_search_counts", ""}, {"issue_land_links", ""},
	{"land_diary_cursor", ""}, {"secret_scan_state", ""}, {"leaked_secrets", ""}, {"analysis_report", ""}, {"test_report", ""},
	{"change_checks", ""}, {"change_marks", ""}, {"land_check_skips", ""}, {"file_views", ""}, {"change_seen", ""}, {"source_commits", ""},
	{"upstream_pulls", ""}, {"task_runs", ""}, {"task_marks", ""}, {"incident_owners", ""}, {"incident_issues", ""},
	{"stall_watch", ""}, {"review_requests", ""},
	{"request_files", "project_id = $1 AND change_tx IS NOT NULL"},                       // con archivos a la vista no se llega aquí: quedan los quitados
	{"request_proofs", "project_id = $1 AND (change_tx IS NOT NULL OR changes <> '{}')"}, // igual: solo las quitadas
	{"notifications", "project_id = $1 AND tx IS NOT NULL"},
	{"conv_events", "project_id = $1 AND subject_kind = 'land'"},
	{"conv_notices", "project_id = $1 AND subject_kind = 'land'"},
	{"conv_subscriptions", "project_id = $1 AND subject_kind = 'land'"},
	{"label_applications", "project_id = $1 AND subject_kind = 'land'"},
	{"conv_refs", "(project_id = $1 AND source_kind = 'land') OR (target_project_id = $1 AND target_kind = 'land')"},
}

func where(w string) string {
	if w == "" {
		return "project_id = $1"
	}
	return w
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func counts(ctx context.Context, db querier, id uuid.UUID, list []struct{ name, sql string }) ([]Count, error) {
	var out []Count
	for _, c := range list {
		var n int
		if err := db.QueryRow(ctx, c.sql, id).Scan(&n); err != nil {
			return nil, fmt.Errorf("contando %s: %w", c.name, err)
		}
		if n > 0 {
			out = append(out, Count{c.name, n})
		}
	}
	return out, nil
}

func (p *Plan) read(ctx context.Context, db querier, id uuid.UUID, other *store.Project) (err error) {
	if p.Blocking, err = counts(ctx, db, id, blocking); err != nil {
		return err
	}
	if other != nil { // el que se queda con el anterior tampoco puede tener nada atado a los @N del nuevo
		more, err := counts(ctx, db, other.ID, blocking)
		if err != nil {
			return err
		}
		for _, c := range more {
			p.Blocking = append(p.Blocking, Count{c.Name + " en " + p.Org + "/" + other.Slug, c.N})
		}
	}
	if p.Kept, err = counts(ctx, db, id, kept); err != nil {
		return err
	}
	p.Emptied = nil
	for _, d := range derived {
		var n int
		if err := db.QueryRow(ctx, "SELECT count(*) FROM "+d.table+" WHERE "+where(d.where), id).Scan(&n); err != nil {
			return fmt.Errorf("contando %s: %w", d.table, err)
		}
		if n > 0 {
			p.Emptied = append(p.Emptied, Count{d.table, n})
		}
	}
	return db.QueryRow(ctx, `SELECT (SELECT count(*) FROM project_mirrors WHERE project_id = $1)
		+ (SELECT count(*) FROM project_push_mirrors WHERE project_id = $1)`, id).Scan(&p.Mirrors)
}

// hasContent dice si en el proyecto de jig name hay algo que ver: más que el @1 en que nace, archivos en él o cambios en otro
// tronco. Si jig no lo dice se da por hecho que sí: de esto solo cuelga un aviso, que no frena nada.
func hasContent(ctx context.Context, jig Jig, name string, tip uint64) bool {
	if tip > 1 {
		return true
	}
	tree, err := jig.Tree(ctx, name, tip, "")
	if err != nil || len(tree.Entries) > 0 {
		return true
	}
	trunks, err := jig.Trunks(ctx, name)
	return err != nil || slices.ContainsFunc(trunks.Trunks, func(t jigd.TrunkInfo) bool { return t.Name != jigd.Principal && t.Tip > 1 })
}

// Replace prepara (sin confirm) o hace (con confirm) el cambio de proyecto de jig de `org`/`project` a `name`. Sin confirm no
// escribe ni en la base ni en jig. sink es por donde se escribe en jig la visibilidad de los dos. Si el plan queda Exposed, con o
// sin confirm se llama a warn antes de cambiar nada.
func Replace(ctx context.Context, pool *pgxpool.Pool, jig Jig, sink accounts.VisibilitySink, org, project, name string, confirm bool, warn func(Plan)) (Plan, error) {
	ctx = authz.AsSystem(rls.Maintenance(ctx, "cambiar el proyecto de jig de un proyecto, desde la terminal del servidor")) // idioma: no (terminal del servidor)
	plan := Plan{Org: org, Project: project, New: name}
	var id uuid.UUID
	err := pool.QueryRow(ctx, `SELECT p.id FROM projects p JOIN organizations o ON o.id = p.org_id
		WHERE o.slug = $1 AND jighub_clave(p.slug) = jighub_clave($2)`, org, project).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return plan, fmt.Errorf("no hay ningún proyecto %s/%s", org, project) // idioma: no (terminal del servidor)
	}
	if err != nil {
		return plan, err
	}
	plan.ID = id
	q := store.New(pool)
	p, err := q.GetProjectByID(ctx, id)
	if err != nil {
		return plan, err
	}
	var other *store.Project
	plan.Old, plan.Visibility = p.JigdProject, p.Visibility
	switch {
	case !scope.ValidProject(name) || accounts.Replaced(name):
		return plan, fmt.Errorf("«%s» no vale como nombre de proyecto en jig", name) // idioma: no (terminal del servidor)
	case name == p.JigdProject:
		return plan, fmt.Errorf("%s/%s ya está en el proyecto de jig «%s»", org, project, name) // idioma: no (terminal del servidor)
	case unsettled(p):
		return plan, errors.New("el proyecto está en duda, desligado, cerrado al restaurar o en cuarentena: resuélvelo antes") // idioma: no (terminal del servidor)
	}
	holder, err := holderOf(ctx, pool, p, name)
	if err != nil {
		return plan, err
	}
	var old jigd.Info
	if holder != uuid.Nil {
		h, err := q.GetProjectByID(ctx, holder)
		if err != nil {
			return plan, err
		}
		if h.Visibility != authz.VisPrivate || unsettled(h) {
			return plan, fmt.Errorf("«%s» es el proyecto de jig de %s/%s: para intercambiarlos tiene que ser privado y no estar en duda ni en cuarentena", name, org, h.Slug) // idioma: no (terminal del servidor)
		}
		other, plan.Swap = &h, h.Slug
		if old, err = jig.ProjectInfo(ctx, p.JigdProject); err != nil {
			return plan, fmt.Errorf("jig no da la ficha de «%s», que pasaría a %s/%s: %w", p.JigdProject, org, h.Slug, err) // idioma: no (terminal del servidor)
		}
	}
	info, err := jig.ProjectInfo(ctx, name)
	switch {
	case jigd.IsNotFound(err):
	case err != nil:
		return plan, fmt.Errorf("jig no dice si tiene «%s»: %w", name, err) // idioma: no (terminal del servidor)
	default:
		plan.Exists, plan.Tip = true, info.Tip
	}
	if other != nil && !plan.Exists {
		return plan, fmt.Errorf("jig no tiene «%s», el proyecto de jig de %s/%s: no se intercambia", name, org, other.Slug) // idioma: no (terminal del servidor)
	}
	if err := plan.read(ctx, pool, p.ID, other); err != nil {
		return plan, err
	}
	if len(plan.Blocking) > 0 {
		return plan, ErrBlocked
	}
	plan.Exposed = p.Visibility == authz.VisPublic && plan.Exists && hasContent(ctx, jig, name, plan.Tip)
	if plan.Exposed {
		warn(plan)
	}
	if !confirm {
		return plan, nil
	}

	if !plan.Exists {
		if _, err := jig.ProjectCreate(ctx, name, nil, "", ""); err != nil {
			return plan, fmt.Errorf("jig no creó «%s»: %w", name, err) // idioma: no (terminal del servidor)
		}
		if info, err = jig.ProjectInfo(ctx, name); err != nil {
			return plan, fmt.Errorf("«%s» quedó creado en jig y vacío, sin usar: jig no da su ficha: %w", name, err) // idioma: no (terminal del servidor)
		}
		plan.Tip = info.Tip
	}
	public, err := write(ctx, pool, &plan, p, info, other, old)
	if err != nil {
		return plan, err
	}
	plan.Done = true

	// Lo que jig no confirme aquí lo corrige el servidor: el anterior queda apuntado como cierre pendiente.
	if public == 0 {
		if err := sink.SetPublic(ctx, "", plan.Old, false); err != nil {
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("jig no confirmó que «%s» quede privado (%v): el servidor lo reintenta", plan.Old, err)) // idioma: no (terminal del servidor)
		}
	}
	reads, err := politica.PublicReads(ctx, q)
	if err == nil {
		err = sink.SetPublic(ctx, "", name, reads && p.Visibility == authz.VisPublic)
	}
	if err != nil {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("jig no aceptó la visibilidad de «%s» (%v): se corrige al reiniciar jighub", name, err)) // idioma: no (terminal del servidor)
	}
	return plan, nil
}

func unsettled(p store.Project) bool {
	return p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil || p.RestoreClosedAt.Valid || p.QuarantinedAt.Valid
}

// holderOf es el proyecto de la organización de p que hoy tiene ese nombre de jig (uuid.Nil: ninguno). Falla si lo tiene otra
// organización o si hay una reserva o un alta en marcha.
func holderOf(ctx context.Context, db querier, p store.Project, name string) (uuid.UUID, error) {
	var holder uuid.UUID
	var elsewhere bool
	err := db.QueryRow(ctx, `SELECT COALESCE((SELECT id FROM projects WHERE jigd_project = $1 AND org_id = $2), $3),
		EXISTS (SELECT 1 FROM projects WHERE jigd_project = $1 AND org_id <> $2)
		OR EXISTS (SELECT 1 FROM project_reservations WHERE jigd_project = $1 AND expires_at > now())
		OR EXISTS (SELECT 1 FROM project_imports WHERE jigd_project = $1 AND state <> 'done')`, name, p.OrgID, uuid.Nil).Scan(&holder, &elsewhere)
	if err == nil && elsewhere {
		err = fmt.Errorf("el proyecto de jig «%s» está registrado en otra organización, reservado o a medio importar", name) // idioma: no (terminal del servidor)
	}
	return holder, err
}

// write es el cambio, en una sola transacción. Con other, ese proyecto se queda con el de jig anterior (old). public: cuántas
// filas públicas siguen registrando el anterior.
func write(ctx context.Context, pool *pgxpool.Pool, plan *Plan, p store.Project, info jigd.Info, other *store.Project, old jigd.Info) (public int, err error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var now string
	if err := tx.QueryRow(ctx, `SELECT jigd_project FROM projects WHERE id = $1 FOR UPDATE`, p.ID).Scan(&now); err != nil {
		return 0, err
	}
	holder, err := holderOf(ctx, tx, p, plan.New)
	if err != nil {
		return 0, err
	}
	if now != plan.Old || (other == nil) != (holder == uuid.Nil) || other != nil && holder != other.ID {
		return 0, errors.New("otra persona cambió el proyecto mientras tanto: no se cambió nada") // idioma: no (terminal del servidor)
	}
	if err := plan.read(ctx, tx, p.ID, other); err != nil {
		return 0, err
	}
	if len(plan.Blocking) > 0 {
		return 0, ErrBlocked
	}
	q := store.New(tx)
	if other != nil { // el nombre es único en la organización: el otro lo suelta antes de que p lo tome
		if _, err := tx.Exec(ctx, `UPDATE projects SET jigd_project = 'intercambio-' || id::text WHERE id = $1`, other.ID); err != nil {
			return 0, err
		}
	}
	if err := move(ctx, tx, q, p, plan.New, info); err != nil {
		return 0, err
	}
	rows := []store.Project{p}
	if other != nil {
		if err := move(ctx, tx, q, *other, plan.Old, old); err != nil {
			return 0, err
		}
		rows = append(rows, *other)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO jig_pending_closes (jigd_project) VALUES ($1)
		ON CONFLICT (jigd_project) DO UPDATE SET confirm_only = false, version = EXCLUDED.version`, plan.Old); err != nil {
		return 0, err
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM projects WHERE jigd_project = $1 AND visibility = 'public'`, plan.Old).Scan(&public); err != nil {
		return 0, err
	}
	for i, row := range rows {
		from, to := plan.Old, plan.New
		if i == 1 {
			from, to = to, from
		}
		if err := audit.Write(ctx, q, audit.Event{OrgID: &row.OrgID, ActorKind: "person", Action: audit.ProjectJigReplaced,
			ResourceKind: "project", ResourceID: row.Slug,
			Detail: map[string]any{"por": "administración del servidor", "antes": from, "después": to}}); err != nil { // idioma: no (terminal del servidor)
			return 0, err
		}
	}
	return public, tx.Commit(ctx)
}

// move deja la fila p en el proyecto de jig name, sin nada de lo leído del anterior.
func move(ctx context.Context, tx pgx.Tx, q *store.Queries, p store.Project, name string, info jigd.Info) (err error) {
	exec := func(sql string, args ...any) {
		if err == nil {
			_, err = tx.Exec(ctx, sql, args...)
		}
	}
	// La huella de jig de una fila no se cambia (jighub_jig_para_siempre) salvo que esta transacción nombre la fila.
	exec(`SELECT set_config('jighub.reemplazo_motor', $1, true)`, p.ID.String())
	exec(`UPDATE projects SET jigd_project = $2, jigd_project_id = NULLIF($3, ''), jigd_created_ms = NULLIF($4::bigint, 0),
		jig_org = NULL WHERE id = $1`, p.ID, name, info.ProjectID, info.CreatedUnixMs)
	if err != nil {
		return err
	}
	if err = accounts.PurgeReplaced(ctx, q, p.ID); err != nil {
		return err
	}
	for _, d := range derived {
		exec("DELETE FROM "+d.table+" WHERE "+where(d.where), p.ID)
	}
	// Lo que sigue un @N continúa desde la punta nueva: su historia no vuelve a cerrar issues ni a avisar.
	tip := int64(info.Tip)
	exec(`INSERT INTO issue_scan_state (project_id, scanned_tx) VALUES ($1, $2)
		ON CONFLICT (project_id) DO UPDATE SET scanned_tx = EXCLUDED.scanned_tx, unread = '{}'`, p.ID, tip)
	exec(`UPDATE path_watches SET tx = $2 WHERE project_id = $1`, p.ID, tip)
	exec(`UPDATE code_watches SET tx = $2 WHERE project_id = $1`, p.ID, tip)
	exec(`UPDATE issues SET closed_by_tx = NULL WHERE closed_by_tx IS NOT NULL AND COALESCE(closed_by_project_id, project_id) = $1`, p.ID)
	for _, t := range []string{"project_mirrors", "project_push_mirrors"} {
		exec(`UPDATE `+t+` SET status = 'pausado', pause_reason = 'enlace', running_since = NULL, last_tx = 0, last_head = '',
			error = 'Cambió el proyecto de jig. Revísalo antes de reanudarlo.', updated_at = now() WHERE project_id = $1`, p.ID)
	}
	// Las ventanas de congelación se vuelven a poner en el proyecto nuevo.
	exec(`UPDATE freeze_windows SET jig_id = NULL, jig_exempt = '{}', jig_removing = false, jig_error = '' WHERE project_id = $1`, p.ID)
	return err
}
