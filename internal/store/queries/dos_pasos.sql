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
-- own_lock es el bloqueo que puso la reserva de ese mismo intento (el quinto), que sí puede acertar.
-- name: ConfirmTOTP :execrows
UPDATE user_totp SET confirmed_at = now(), last_step = @last_step, failed_attempts = 0, locked_until = NULL
 WHERE user_id = @user_id AND confirmed_at IS NULL
   AND (locked_until IS NULL OR locked_until <= @at::timestamptz OR locked_until = sqlc.narg(own_lock)::timestamptz);

-- Acepta el paso solo si es posterior al último aceptado (anti-repetición, atómico).
-- name: AdvanceTOTPStep :execrows
UPDATE user_totp SET last_step = @last_step, failed_attempts = 0, locked_until = NULL
 WHERE user_id = @user_id AND last_step < @last_step
   AND (locked_until IS NULL OR locked_until <= @at::timestamptz OR locked_until = sqlc.narg(own_lock)::timestamptz);

-- Gasta un intento ANTES de comparar el código: con cualquier número de peticiones a la vez no se miran más de max_attempts
-- antes del bloqueo. Sin filas, la cuenta está bloqueada. El intento que llega al tope deja el bloqueo puesto.
-- name: ReserveTOTPAttempt :one
UPDATE user_totp SET
    failed_attempts = CASE WHEN failed_attempts + 1 >= @max_attempts::int THEN 0 ELSE failed_attempts + 1 END,
    locked_until    = CASE WHEN failed_attempts + 1 >= @max_attempts::int THEN @lock_until::timestamptz ELSE locked_until END
 WHERE user_id = @user_id AND (locked_until IS NULL OR locked_until <= @at::timestamptz)
RETURNING failed_attempts, locked_until;

-- name: ClearTOTPFailures :execrows
UPDATE user_totp SET failed_attempts = 0, locked_until = NULL
 WHERE user_id = @user_id AND (locked_until IS NULL OR locked_until <= @at::timestamptz OR locked_until = sqlc.narg(own_lock)::timestamptz);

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
-- responsable persona); cuenta si es miembro de la organización y no tiene ninguna passkey ni un TOTP confirmado.
-- name: StrongAuthBlocked :one
SELECT EXISTS (
    SELECT 1
      FROM organizations o
      JOIN users a ON a.id = @user_id
      JOIN users p ON p.id = CASE WHEN a.kind = 'agent' THEN a.responsible_user_id ELSE a.id END
      JOIN org_members m ON m.org_id = o.id AND m.user_id = p.id
     WHERE o.id = @org_id AND o.require_strong_auth
       AND NOT EXISTS (SELECT 1 FROM webauthn_credentials c WHERE c.user_id = p.id)
       AND NOT EXISTS (SELECT 1 FROM user_totp t WHERE t.user_id = p.id AND t.confirmed_at IS NOT NULL)
);

-- Organizaciones con la política encendida de las que esta persona es miembro (para no dejarla sin su único factor).
-- name: StrongAuthOrgsOf :many
SELECT o.id, o.slug, o.name
  FROM organizations o JOIN org_members m ON m.org_id = o.id
 WHERE m.user_id = $1 AND o.require_strong_auth AND NOT m.unaccepted
 ORDER BY o.name;

-- Quién cumple y quién no en una organización (personas; los agentes cuelgan de su responsable).
-- name: ListOrgMembersFactors :many
SELECT u.id, u.handle, u.display_name, m.role,
       EXISTS (SELECT 1 FROM webauthn_credentials c WHERE c.user_id = u.id) AS has_passkey,
       EXISTS (SELECT 1 FROM user_totp t WHERE t.user_id = u.id AND t.confirmed_at IS NOT NULL) AS has_totp,
       m.unaccepted
  FROM org_members m JOIN users u ON u.id = m.user_id
 WHERE m.org_id = $1 AND u.kind = 'person' AND u.disabled_at IS NULL
 ORDER BY u.handle;

-- Agentes de la organización cuyo responsable persona no cumple: se bloquean con él.
-- name: CountOrgAgentsOfNonCompliant :one
SELECT count(*)
  FROM org_members m
  JOIN users a ON a.id = m.user_id AND a.kind = 'agent'
  JOIN users p ON p.id = a.responsible_user_id
 WHERE m.org_id = $1 AND a.disabled_at IS NULL
   AND NOT EXISTS (SELECT 1 FROM webauthn_credentials c WHERE c.user_id = p.id)
   AND NOT EXISTS (SELECT 1 FROM user_totp t WHERE t.user_id = p.id AND t.confirmed_at IS NOT NULL);

-- name: CountPasskeys :one
SELECT count(*) FROM webauthn_credentials WHERE user_id = $1;
