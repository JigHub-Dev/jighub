-- Borrar la propia cuenta (internal/accounts/baja.go), continuación de baja.sql. La fila de la cuenta no se borra, así que
-- ningún ON DELETE CASCADE hacia users salta: cada tabla con datos de una persona se trata aquí o en baja.sql
-- (internal/web/baja_tablas_test.go lo exige).

-- name: BajaResto :exec
-- Lo que la persona y sus agentes dejaron puesto o esperando. `ids` son ellos; `orgs`, las organizaciones que quedan vacías.
WITH re AS (DELETE FROM conv_reactions WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     -- sus votos: volver a registrarse no permite votar dos veces
     dv AS (DELETE FROM discussion_votes WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     pv AS (DELETE FROM discussion_poll_votes WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     pk AS (DELETE FROM discussion_poll_picks WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     -- permisos sueltos y topes
     fp AS (DELETE FROM freeze_passes WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     al AS (DELETE FROM agent_limits WHERE agent_id = ANY(sqlc.arg(ids)::uuid[])),
     -- a quién avisar cuando se decida una tarea que pidieron: la marca lleva la cuenta en `kind`
     tp AS (DELETE FROM task_marks m USING users u WHERE u.id = ANY(sqlc.arg(ids)::uuid[]) AND m.kind = 'pide:' || u.id::text),
     -- cuentas de ritmo: solo dicen a quién escribió y cuándo
     mi AS (DELETE FROM member_invites_sent WHERE user_id = ANY(sqlc.arg(ids)::uuid[])),
     tm AS (DELETE FROM team_mention_sends WHERE account = ANY(sqlc.arg(ids)::uuid[])),
     ns AS (DELETE FROM notice_sends WHERE account = ANY(sqlc.arg(ids)::uuid[]) OR recipient = ANY(sqlc.arg(ids)::uuid[])),
     -- lo que actuaría por ella más tarde
     am AS (DELETE FROM proposal_auto_merges WHERE requested_by = ANY(sqlc.arg(ids)::uuid[])),
     pb AS (DELETE FROM proposal_backports WHERE requested_by = ANY(sqlc.arg(ids)::uuid[])),
     -- los recados que mandó y los que esperaban a sus agentes: llevan su nombre y no le sirven a nadie más
     re2 AS (DELETE FROM agent_errands WHERE author = ANY(sqlc.arg(ids)::uuid[]) OR account = ANY(sqlc.arg(ids)::uuid[])),
     -- lo que ella y sus agentes decían de en qué iban
     apr AS (DELETE FROM agent_progress WHERE account = ANY(sqlc.arg(ids)::uuid[])),
     tr AS (UPDATE project_transfer_requests SET outcome = 'cancelled', closed_at = now()
            WHERE requested_by = ANY(sqlc.arg(ids)::uuid[]) AND outcome IS NULL),
     inv AS (UPDATE org_member_invites SET outcome = 'revoked', closed_at = now()
             WHERE user_id = ANY(sqlc.arg(ids)::uuid[]) AND outcome IS NULL),
     cola AS (UPDATE issue_queue SET holder = '', holder_user = NULL, holder_owner = NULL, holder_assigned = false, taken_at = NULL,
                     expires_at = NULL, released_by = '', release_reason = 'cuenta borrada', released_at = now(),
                     progress_done = '', progress_remaining = '', progress_where = '', progress_hidden = false, progress_at = NULL
              WHERE holder <> '' AND (holder_user = ANY(sqlc.arg(ids)::uuid[]) OR holder_owner = ANY(sqlc.arg(ids)::uuid[]))),
     preg AS (UPDATE agent_questions SET state = 'withdrawn', closed_at = now()
              WHERE state = 'waiting' AND (asker = ANY(sqlc.arg(ids)::uuid[]) OR owner = ANY(sqlc.arg(ids)::uuid[])
                    OR owner = ANY(sqlc.arg(orgs)::uuid[]))),
     reglas AS (UPDATE automation_rules SET enabled = false, disabled_reason = 'permiso'
                WHERE assignee_user_id = ANY(sqlc.arg(ids)::uuid[]) AND enabled),
     -- los archivos que pidió preparar o subió: vencidos, el barrido los quita del disco
     pex AS (UPDATE project_exports SET state = 'expired' WHERE requested_by = ANY(sqlc.arg(ids)::uuid[]) AND state <> 'expired'),
     iex AS (UPDATE issue_exports SET state = 'expired' WHERE requested_by = ANY(sqlc.arg(ids)::uuid[]) AND state <> 'expired'),
     ifi AS (UPDATE issue_file_imports SET state = 'expired'
             WHERE requested_by = ANY(sqlc.arg(ids)::uuid[]) AND state IN ('uploaded', 'checked', 'confirmed')),
     ai AS (UPDATE account_imports SET state = CASE WHEN state IN ('draft', 'running') THEN 'canceled' ELSE state END,
                   token_sealed = NULL, token_expires_at = NULL, updated_at = now()
            WHERE requested_by = ANY(sqlc.arg(ids)::uuid[])),
     -- una organización que queda vacía no sigue mandando su auditoría a ninguna parte
     au AS (DELETE FROM audit_streams WHERE org_id = ANY(sqlc.arg(orgs)::uuid[]))
SELECT 1;

-- name: BajaRestoFirmas :exec
-- Como BajaFirmas: los nombres copiados junto al identificador de la cuenta.
WITH rs AS (UPDATE security_reports SET reporter_name = sqlc.arg(nuevo)::text,
                   advisory_credit = CASE WHEN advisory_credit = reporter_name THEN sqlc.arg(nuevo)::text ELSE advisory_credit END
            WHERE reporter_id = sqlc.arg(user_id)::uuid),
     rsm AS (UPDATE security_report_messages SET author_name = sqlc.arg(nuevo)::text WHERE author_id = sqlc.arg(user_id)::uuid),
     sv AS (UPDATE snippet_versions SET by_name = sqlc.arg(nuevo)::text WHERE by_id = sqlc.arg(user_id)::uuid),
     sn AS (UPDATE snippets SET created_by_name = sqlc.arg(nuevo)::text WHERE created_by = sqlc.arg(user_id)::uuid),
     ra AS (UPDATE release_attachments SET uploaded_by = sqlc.arg(nuevo)::text WHERE uploaded_by_id = sqlc.arg(user_id)::uuid),
     -- el nombre con que trabajaba, solo donde la misma fila dice que la nota o la pregunta son de esta cuenta y el nombre es
     -- uno que la cuenta tuvo (el que una persona pone a un carril suyo no se toca)
     iqa AS (UPDATE issue_queue_attempts a SET agent = sqlc.arg(nuevo)::text
             WHERE a.written_by = sqlc.arg(user_id)::uuid AND EXISTS (SELECT 1 FROM user_handles n
                 WHERE n.user_id = sqlc.arg(user_id)::uuid AND lower(n.handle) = lower(a.agent))),
     iqd AS (UPDATE issue_queue_done d SET holder = sqlc.arg(nuevo)::text
             WHERE d.holder_user = sqlc.arg(user_id)::uuid AND EXISTS (SELECT 1 FROM user_handles n
                 WHERE n.user_id = sqlc.arg(user_id)::uuid AND lower(n.handle) = lower(d.holder))),
     aq AS (UPDATE agent_questions g SET agent = sqlc.arg(nuevo)::text
            WHERE g.asker = sqlc.arg(user_id)::uuid AND EXISTS (SELECT 1 FROM user_handles n
                WHERE n.user_id = sqlc.arg(user_id)::uuid AND lower(n.handle) = lower(g.agent))),
     swa AS (UPDATE swarm_notes SET author_name = sqlc.arg(nuevo)::text,
                 agent = CASE WHEN EXISTS (SELECT 1 FROM user_handles n
                     WHERE n.user_id = sqlc.arg(user_id)::uuid AND lower(n.handle) = lower(swarm_notes.agent)) THEN sqlc.arg(nuevo)::text ELSE agent END
             WHERE author = sqlc.arg(user_id)::uuid),
     two AS (UPDATE trunk_owners SET owner_name = sqlc.arg(nuevo)::text WHERE owner_id = sqlc.arg(user_id)::uuid),
     -- quién asignó a otra persona a un issue o a una propuesta: solo consta por su nombre
     ias AS (UPDATE issue_assignees a SET assigned_by = sqlc.arg(nuevo)::text WHERE EXISTS (SELECT 1 FROM user_handles n
                 WHERE n.user_id = sqlc.arg(user_id)::uuid AND a.assigned_by = n.handle
                   AND a.assigned_at >= n.desde AND (n.hasta IS NULL OR a.assigned_at < n.hasta))),
     pas AS (UPDATE proposal_assignees a SET assigned_by = sqlc.arg(nuevo)::text WHERE EXISTS (SELECT 1 FROM user_handles n
                 WHERE n.user_id = sqlc.arg(user_id)::uuid AND a.assigned_by = n.handle
                   AND a.assigned_at >= n.desde AND (n.hasta IS NULL OR a.assigned_at < n.hasta)))
SELECT 1;
