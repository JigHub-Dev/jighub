package onboarding

// El servidor ya no importa código ni trae espejos. Lo que una versión anterior dejó pendiente o a medias se cierra al
// arrancar y se avisa a quien lo pidió, sin que haya que vaciar nada antes de actualizar. Las filas se quedan: cambian de
// estado y se borran sus secretos (purgeInboundSecrets), también los de lo terminado. Todo va en una transacción y cada cambio
// mira lo que cambia, así que arrancar otra vez, o dos instancias a la vez, no avisa dos veces.

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/textos"
)

const (
	// KindImportRetired es el aviso de que algo de importar o del espejo entrante se canceló al actualizar.
	KindImportRetired = "importacion-retirada"
	retiredDetail     = "Cancelada al actualizar jighub: el servidor ya no trae código." // idioma: no (se guarda)
)

type retiredNotice struct {
	user          *uuid.UUID
	project       *uuid.UUID
	subject, href string
	title, body   textos.EntregaAFrase
}

// howToUpload dice cómo seguir. Sin jigdProject todavía no hay proyecto; sin remote falta la dirección de jig para la red.
func howToUpload(remote, jigdProject string) (body textos.EntregaAFrase, href string) {
	say := func(rest func(context.Context) string) textos.EntregaAFrase {
		return func(ctx context.Context) string { return textos.EntregaCRetiradaYaNoTrae.T(ctx) + rest(ctx) }
	}
	switch {
	case remote == "":
		return say(func(ctx context.Context) string {
			return textos.EntregaCRetiradaSube.T(ctx) + textos.EntregaCRetiradaFaltaDireccion.T(ctx)
		}), "/ayuda"
	case jigdProject == "":
		return say(textos.EntregaCRetiradaCrea.T), "/nuevo"
	}
	return say(func(ctx context.Context) string {
		return textos.EntregaCRetiradaTraer.T(ctx, UploadStep(remote, jigdProject).Command)
	}), "/ayuda/traer-repositorio"
}

// RetireImports cancela lo pendiente de importar y de espejo entrante y deja el aviso. `remote` es la dirección de jigd para
// otras máquinas (vacía si no está abierto).
func (s *Service) RetireImports(ctx context.Context, remote string) error {
	ctx = rls.Maintenance(ctx, "cerrar las importaciones y espejos entrantes que ya no siguen") // idioma: no (rls y errores del registro)
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var notices []retiredNotice

	// Los trabajos de tipos que ya no existen: River los reintentaría sin nadie que los haga.
	jobs, err := tx.Exec(ctx, `UPDATE river_job SET state = 'cancelled', finalized_at = now()
		WHERE kind IN ('import_project', 'mirror_sync', 'mirror_tick', 'bring_account')
		AND state IN ('available', 'pending', 'running', 'retryable', 'scheduled')`)
	if err != nil {
		return fmt.Errorf("trabajos: %w", err)
	}

	rows, err := tx.Query(ctx, `UPDATE project_imports SET state = 'canceled', detail = $1, error_code = 'retirada', cancel_requested = true,
		finished_at = now(), updated_at = now()
		WHERE state IN ('awaiting_key', 'queued', 'cloning', 'importing', 'registering')
		RETURNING id, requested_by, project_id, jigd_project, name`, retiredDetail)
	if err != nil {
		return fmt.Errorf("importaciones: %w", err)
	}
	var id uuid.UUID
	var user, project *uuid.UUID
	var jigdProject, name string
	if _, err := pgx.ForEachRow(rows, []any{&id, &user, &project, &jigdProject, &name}, func() error {
		upload := ""
		if project != nil {
			upload = jigdProject
		}
		body, href := howToUpload(remote, upload)
		of := name
		title := func(ctx context.Context) string { return textos.EntregaCRetiradaImportacion.T(ctx, of) }
		notices = append(notices, retiredNotice{user, project, "importacion:" + id.String(), href, title, body})
		return nil
	}); err != nil {
		return fmt.Errorf("importaciones: %w", err)
	}

	rows, err = tx.Query(ctx, `UPDATE account_imports SET state = 'canceled', detail = $1, updated_at = now()
		WHERE state IN ('draft', 'running') RETURNING id, requested_by, account`, retiredDetail)
	if err != nil {
		return fmt.Errorf("cuentas: %w", err)
	}
	var batches []uuid.UUID
	if _, err := pgx.ForEachRow(rows, []any{&id, &user, &name}, func() error {
		batches = append(batches, id)
		body, href := howToUpload(remote, "")
		of := name
		title := func(ctx context.Context) string { return textos.EntregaCRetiradaCuenta.T(ctx, of) }
		notices = append(notices, retiredNotice{user, nil, "cuenta:" + id.String(), href, title, body})
		return nil
	}); err != nil {
		return fmt.Errorf("cuentas: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE account_import_repos SET state = 'canceled', updated_at = now()
		WHERE batch_id = ANY($1) AND selected AND state IN ('pending', 'running')`, batches); err != nil {
		return fmt.Errorf("repositorios de cuenta: %w", err) // idioma: no (rls y errores del registro)
	}

	// Las migraciones sin proyecto esperaban a que se importara el código. Si la importación o la tanda ya avisan, no se repite.
	rows, err = tx.Query(ctx, `UPDATE migrations m SET state = 'canceled', detail = $1, error_code = 'retirada', cancel_requested = true, wait_until = NULL,
		finished_at = now(), updated_at = now()
		WHERE m.state IN ('queued', 'running', 'waiting') AND m.project_id IS NULL
		RETURNING m.id, m.requested_by, m.name,
			EXISTS (SELECT 1 FROM project_imports i WHERE i.id = m.import_id AND i.error_code = 'retirada')
			OR EXISTS (SELECT 1 FROM account_import_repos r WHERE r.migration_id = m.id)`, retiredDetail)
	if err != nil {
		return fmt.Errorf("migraciones: %w", err)
	}
	var told bool
	if _, err := pgx.ForEachRow(rows, []any{&id, &user, &name, &told}, func() error {
		if told {
			return nil
		}
		body, href := howToUpload(remote, "")
		of := name
		title := func(ctx context.Context) string { return textos.EntregaCRetiradaMigracion.T(ctx, of) }
		more := func(ctx context.Context) string { return body(ctx) + textos.EntregaCRetiradaLoDemas.T(ctx) }
		notices = append(notices, retiredNotice{user, nil, "migracion:" + id.String(), href, title, more})
		return nil
	}); err != nil {
		return fmt.Errorf("migraciones: %w", err)
	}

	// Un espejo no tiene estado «cancelado»: queda pausado con su motivo.
	rows, err = tx.Query(ctx, `UPDATE project_mirrors m SET status = 'pausado', pause_reason = 'retirado', error = '', running_since = NULL, updated_at = now()
		FROM projects p WHERE p.id = m.project_id AND m.pause_reason <> 'retirado'
		RETURNING m.id, m.created_by, m.project_id, p.jigd_project, p.name`)
	if err != nil {
		return fmt.Errorf("espejos: %w", err)
	}
	if _, err := pgx.ForEachRow(rows, []any{&id, &user, &project, &jigdProject, &name}, func() error {
		body, href := howToUpload(remote, jigdProject)
		of := name
		title := func(ctx context.Context) string { return textos.EntregaCRetiradaEspejo.T(ctx, of) }
		more := func(ctx context.Context) string { return textos.EntregaCRetiradaYaNoRecibe.T(ctx) + body(ctx) }
		notices = append(notices, retiredNotice{user, project, "espejo:" + id.String(), href, title, more})
		return nil
	}); err != nil {
		return fmt.Errorf("espejos: %w", err)
	}

	secrets, err := purgeInboundSecrets(ctx, tx)
	if err != nil {
		return fmt.Errorf("secretos: %w", err)
	}

	for _, n := range notices {
		if n.user == nil { // la cuenta que lo pidió ya no existe
			continue
		}
		u, err := s.Q.WithTx(tx).GetUser(ctx, *n.user)
		if err != nil {
			return fmt.Errorf("aviso: %w", err)
		}
		said := idioma.Con(ctx, u.Language)
		if _, err := tx.Exec(ctx, `INSERT INTO notifications (user_id, project_id, kind, urgency, subject, title, body, href)
			VALUES ($1, $2, $3, 'inmediata', $4, $5, $6, $7)`, *n.user, n.project, KindImportRetired, n.subject, n.title(said), n.body(said), n.href); err != nil {
			return fmt.Errorf("aviso: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if len(notices) > 0 || jobs.RowsAffected() > 0 {
		slog.Info("importaciones y espejos entrantes cancelados", "avisos", len(notices), "trabajos", jobs.RowsAffected())
	}
	if secrets > 0 { // solo cuántas: ni de quién ni cuáles
		slog.Info("secretos de importaciones y espejos entrantes borrados", "filas", secrets)
	}
	return nil
}

// inboundSecrets borra lo cifrado que quedó de importar y de espejar hacia dentro, esté como esté la fila. Los envíos a fuera
// (project_push_mirrors) no se tocan. La llave ssh de un proyecto (project_deploy_keys) la comparten: la importación la dejaba
// ahí y el envío por ssh la usa. Solo se vacía la que consta que es de entrada y de la que no consta ningún envío por ssh,
// encendido, pausado o apagado: apagar borra la fila del envío, y lo que queda es su alta en la auditoría. Para conservarla
// basta con que esa alta pueda ser suya (su identificador o cualquier nombre que haya tenido); para vaciarla por un alta
// de entrada tiene que constar que es suya (jighub_audit_proyecto_de: un nombre pudo ser antes de otro proyecto). Ante la duda
// se queda. Vacía vale como que no hay (GetDeployKey).
var inboundSecrets = []string{
	`UPDATE project_imports SET token_sealed = NULL, token_expires_at = NULL, ssh_key_sealed = NULL
		WHERE token_sealed IS NOT NULL OR ssh_key_sealed IS NOT NULL`,
	`UPDATE account_imports SET token_sealed = NULL, token_expires_at = NULL WHERE token_sealed IS NOT NULL`,
	// Las migraciones vivas siguen trayendo issues y lo demás: conservan su token.
	`UPDATE migrations SET token_sealed = NULL, token_expires_at = NULL
		WHERE token_sealed IS NOT NULL AND state IN ('done', 'failed', 'canceled')`,
	`UPDATE project_mirrors SET token_sealed = NULL, hook_sealed = NULL WHERE token_sealed IS NOT NULL OR hook_sealed IS NOT NULL`,
	`WITH sshkey AS (
			SELECT a.org_id, a.at, a.action, a.project_id, a.resource_kind, a.resource_id, a.detail FROM audit_events a
			WHERE a.action IN ('project.mirror.enabled', 'project.push_mirror.enabled') AND a.detail->>'con_llave' = 'true'),
		names AS (
			SELECT id AS project_id, slug FROM projects
			UNION SELECT project_id, slug FROM project_redirects WHERE project_id IS NOT NULL
			UNION SELECT subject, slug FROM renamed_names WHERE kind = 'project'),
		pushed AS (
			SELECT n.project_id FROM sshkey s JOIN names n ON jighub_clave(n.slug) = jighub_clave(s.resource_id)
			JOIN projects p ON p.id = n.project_id AND p.org_id = s.org_id
			WHERE s.action = 'project.push_mirror.enabled'
			UNION SELECT s.project_id FROM sshkey s WHERE s.action = 'project.push_mirror.enabled' AND s.project_id IS NOT NULL),
		inbound AS (
			SELECT jighub_audit_proyecto_de(s.org_id, s.at, s.project_id, s.resource_kind, s.resource_id, s.detail) AS project_id
			FROM sshkey s WHERE s.action = 'project.mirror.enabled')
		UPDATE project_deploy_keys k SET key_sealed = ''::bytea WHERE octet_length(k.key_sealed) > 0
		AND (EXISTS (SELECT 1 FROM project_imports i WHERE i.project_id = k.project_id AND i.ssh_public_key = k.public_key)
			OR EXISTS (SELECT 1 FROM project_mirrors m WHERE m.project_id = k.project_id AND m.url NOT LIKE 'http%')
			OR EXISTS (SELECT 1 FROM inbound i WHERE i.project_id = k.project_id))
		AND NOT EXISTS (SELECT 1 FROM project_push_mirrors e WHERE e.project_id = k.project_id AND e.url NOT LIKE 'http%')
		AND NOT EXISTS (SELECT 1 FROM pushed u WHERE u.project_id = k.project_id)`,
}

// purgeInboundSecrets devuelve cuántas filas limpió.
func purgeInboundSecrets(ctx context.Context, tx pgx.Tx) (n int64, err error) {
	for _, sql := range inboundSecrets {
		tag, err := tx.Exec(ctx, sql)
		if err != nil {
			return 0, err
		}
		n += tag.RowsAffected()
	}
	return n, nil
}
