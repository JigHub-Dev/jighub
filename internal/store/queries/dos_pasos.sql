-- Verificación en dos pasos y política «exigir 2FA o passkey» (internal/twofactor, internal/auth, internal/authz).

-- name: GetUserTOTP :one
SELECT * FROM user_totp WHERE user_id = $1;

-- name: HasConfirmedTOTP :one
SELECT EXISTS (SELECT 1 FROM user_totp WHERE user_id = $1 AND confirmed_at IS NOT NULL);

-- Empieza (o reempieza) un alta: solo si todavía no hay un TOTP confirmado.
-- name: UpsertPendingTOTP :execrows
INSERT INTO user_totp (user_id, secret_sealed) VALUES ($1, $2)
ON CONFLICT (user_id) DO UPDATE
   SET secret_sealed = EXCLUDED.secret_sealed, created_at = now(), last_step = 0
 WHERE user_totp.confirmed_at IS NULL;

-- El bloqueo vale en las tres escrituras de un acierto: con la cuenta bloqueada no entra nada ni se borra el bloqueo.
-- own_lock es el bloqueo que puso la reserva de ese mismo intento, que sí puede acertar.
-- name: ConfirmTOTP :execrows
UPDATE user_totp SET confirmed_at = now(), last_step = @last_step, failed_attempts = 0, locked_until = NULL, day_failures = 0, day_started_at = NULL
 WHERE user_id = @user_id AND confirmed_at IS NULL
   AND (locked_until IS NULL OR locked_until <= @at::timestamptz OR locked_until = sqlc.narg(own_lock)::timestamptz);

-- Acepta el paso solo si es posterior al último aceptado (anti-repetición, atómico). Un acierto devuelve su propio intento a
-- la cuenta del día, pero no borra los fallos que ya hubo.
-- name: AdvanceTOTPStep :execrows
UPDATE user_totp SET last_step = @last_step, failed_attempts = 0, locked_until = NULL, day_failures = GREATEST(day_failures - 1, 0)
 WHERE user_id = @user_id AND last_step < @last_step
   AND (locked_until IS NULL OR locked_until <= @at::timestamptz OR locked_until = sqlc.narg(own_lock)::timestamptz);

-- Gasta un intento ANTES de comparar el código: la fila queda tomada hasta que se anota (SetTOTPAttempts), así que con
-- cualquier número de peticiones a la vez no se miran más códigos de los que deja la regla (internal/twofactor).
-- name: LockUserTOTP :one
SELECT * FROM user_totp WHERE user_id = $1 FOR UPDATE;

-- name: SetTOTPAttempts :exec
UPDATE user_totp SET failed_attempts = @failed_attempts, locked_until = @locked_until, day_failures = @day_failures, day_started_at = @day_started_at
 WHERE user_id = @user_id;

-- Marca que se va a avisar de un bloqueo. Sin filas, ya se avisó después de since.
-- name: MarkTOTPAlert :execrows
UPDATE user_totp SET alerted_at = @at::timestamptz
 WHERE user_id = @user_id AND (alerted_at IS NULL OR alerted_at <= @since::timestamptz);

-- name: DeleteUserTOTP :execrows
DELETE FROM user_totp WHERE user_id = $1;

-- name: InsertRecoveryCode :exec
INSERT INTO recovery_codes (user_id, code_hash) VALUES ($1, $2);

-- name: DeleteRecoveryCodes :exec
DELETE FROM recovery_codes WHERE user_id = $1;

-- name: UseRecoveryCode :execrows
UPDATE recovery_codes SET used_at = now() WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL;

-- name: CountRecoveryCodesLeft :one
SELECT count(*) FROM recovery_codes WHERE user_id = $1 AND used_at IS NULL;

-- Retos de segundo factor al entrar.
-- name: CreateSecondFactorChallenge :one
INSERT INTO second_factor_challenges (user_id, via, expires_at) VALUES ($1, $2, $3) RETURNING id;

-- name: GetSecondFactorChallenge :one
SELECT * FROM second_factor_challenges WHERE id = $1 AND expires_at > now();

-- name: TakeSecondFactorChallenge :one
DELETE FROM second_factor_challenges WHERE id = $1 AND expires_at > now() RETURNING *;

-- name: DeleteSecondFactorChallenge :exec
DELETE FROM second_factor_challenges WHERE id = $1;

-- name: PurgeSecondFactorChallenges :execrows
DELETE FROM second_factor_challenges WHERE expires_at <= now();

-- Política de la organización.
-- name: SetOrgStrongAuth :exec
UPDATE organizations SET require_strong_auth = $2 WHERE id = $1;

-- ¿Esta cuenta está bloqueada por la política de esta organización? El sujeto es la persona (o, si es un agente, su
-- responsable persona); cuenta si es miembro de la organización o colaboradora externa (un rol vigente a su nombre en un
-- proyecto de ella) y no tiene ninguna passkey ni un TOTP confirmado.
-- name: StrongAuthBlocked :one
SELECT EXISTS (
    SELECT 1
      FROM organizations o
      JOIN users a ON a.id = @user_id
      JOIN users p ON p.id = CASE WHEN a.kind = 'agent' THEN a.responsible_user_id ELSE a.id END
     WHERE o.id = @org_id AND o.require_strong_auth
       AND (EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = o.id AND m.user_id = p.id)
            OR EXISTS (SELECT 1 FROM project_roles_live r WHERE r.org_id = o.id AND r.user_id = p.id))
       AND NOT EXISTS (SELECT 1 FROM webauthn_credentials c WHERE c.user_id = p.id)
       AND NOT EXISTS (SELECT 1 FROM user_totp t WHERE t.user_id = p.id AND t.confirmed_at IS NOT NULL)
);

-- ¿Tiene la persona una passkey o los dos pasos confirmados? Para quien va a entrar en una organización que lo exige y
-- todavía no tiene nada en ella (StrongAuthBlocked solo mira a miembros y colaboradores externos).
-- name: HasStrongAuth :one
SELECT (EXISTS (SELECT 1 FROM webauthn_credentials c WHERE c.user_id = sqlc.arg(user_id)::uuid)
    OR EXISTS (SELECT 1 FROM user_totp t WHERE t.user_id = sqlc.arg(user_id)::uuid AND t.confirmed_at IS NOT NULL))::boolean AS tiene;

-- Organizaciones con la política encendida de las que esta persona es miembro o colaboradora externa (para no dejarla sin
-- su único factor). A quien sumaron sin que aceptara (unaccepted) no le cuenta, tampoco por sus roles en proyectos.
-- name: StrongAuthOrgsOf :many
SELECT o.id, o.slug, o.name
  FROM organizations o
 WHERE o.require_strong_auth
   AND (EXISTS (SELECT 1 FROM org_members m
                 WHERE m.org_id = o.id AND m.user_id = sqlc.arg(user_id)::uuid AND NOT m.unaccepted)
        OR (EXISTS (SELECT 1 FROM project_roles_live r WHERE r.org_id = o.id AND r.user_id = sqlc.arg(user_id)::uuid)
            AND NOT EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = o.id AND m.user_id = sqlc.arg(user_id)::uuid)))
 ORDER BY o.name;

-- Quién cumple entre los colaboradores externos: personas con un rol a su nombre en proyectos de la organización sin ser
-- miembros.
-- name: ListOrgOutsideFactors :many
SELECT u.id, u.handle, u.display_name,
       EXISTS (SELECT 1 FROM webauthn_credentials c WHERE c.user_id = u.id) AS has_passkey,
       EXISTS (SELECT 1 FROM user_totp t WHERE t.user_id = u.id AND t.confirmed_at IS NOT NULL) AS has_totp
  FROM users u
 WHERE u.kind = 'person' AND u.disabled_at IS NULL AND u.deleted_at IS NULL
   AND EXISTS (SELECT 1 FROM project_roles_live r WHERE r.org_id = sqlc.arg(org_id)::uuid AND r.user_id = u.id)
   AND NOT EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = sqlc.arg(org_id)::uuid AND m.user_id = u.id)
 ORDER BY u.handle;

-- Quién cumple y quién no en una organización (personas; los agentes cuelgan de su responsable).
-- name: ListOrgMembersFactors :many
SELECT u.id, u.handle, u.display_name, m.role,
       EXISTS (SELECT 1 FROM webauthn_credentials c WHERE c.user_id = u.id) AS has_passkey,
       EXISTS (SELECT 1 FROM user_totp t WHERE t.user_id = u.id AND t.confirmed_at IS NOT NULL) AS has_totp,
       m.unaccepted
  FROM org_members m JOIN users u ON u.id = m.user_id
 WHERE m.org_id = $1 AND u.kind = 'person' AND u.disabled_at IS NULL
 ORDER BY u.handle;

-- Agentes con acceso a la organización cuyo responsable persona no cumple y es miembro o colaborador externo: se bloquean
-- con él.
-- name: CountOrgAgentsOfNonCompliant :one
SELECT count(*)
  FROM users a
  JOIN users p ON p.id = a.responsible_user_id
 WHERE a.kind = 'agent' AND a.disabled_at IS NULL
   AND (EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = sqlc.arg(org_id)::uuid AND m.user_id = a.id)
        OR EXISTS (SELECT 1 FROM project_roles_live r WHERE r.org_id = sqlc.arg(org_id)::uuid AND r.user_id = a.id))
   AND (EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = sqlc.arg(org_id)::uuid AND m.user_id = p.id)
        OR EXISTS (SELECT 1 FROM project_roles_live r WHERE r.org_id = sqlc.arg(org_id)::uuid AND r.user_id = p.id))
   AND NOT EXISTS (SELECT 1 FROM webauthn_credentials c WHERE c.user_id = p.id)
   AND NOT EXISTS (SELECT 1 FROM user_totp t WHERE t.user_id = p.id AND t.confirmed_at IS NOT NULL);

-- name: CountPasskeys :one
SELECT count(*) FROM webauthn_credentials WHERE user_id = $1;

-- name: DeletePendingTOTP :exec
-- El alta sin confirmar, para que no la herede la sesión siguiente. Un TOTP ya activo no se toca.
DELETE FROM user_totp WHERE user_id = $1 AND confirmed_at IS NULL;
