-- Patrocinio simulado (internal/sponsors).

-- name: GetSponsorProfile :one
SELECT * FROM sponsor_profiles WHERE id = $1;

-- name: GetSponsorProfileOfUser :one
SELECT * FROM sponsor_profiles WHERE user_id = $1;

-- name: GetSponsorProfileOfOrg :one
SELECT * FROM sponsor_profiles WHERE org_id = $1;

-- name: UpsertSponsorProfileOfUser :one
INSERT INTO sponsor_profiles (user_id, active, headline, body, currency) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (user_id) DO UPDATE SET active = EXCLUDED.active, headline = EXCLUDED.headline, body = EXCLUDED.body, currency = EXCLUDED.currency, updated_at = now()
RETURNING *;

-- name: UpsertSponsorProfileOfOrg :one
INSERT INTO sponsor_profiles (org_id, active, headline, body, currency) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (org_id) DO UPDATE SET active = EXCLUDED.active, headline = EXCLUDED.headline, body = EXCLUDED.body, currency = EXCLUDED.currency, updated_at = now()
RETURNING *;

-- name: ListSponsorTiers :many
SELECT * FROM sponsor_tiers WHERE profile_id = $1 ORDER BY position, amount_minor;

-- name: DeleteSponsorTiers :exec
DELETE FROM sponsor_tiers WHERE profile_id = $1;

-- name: InsertSponsorTier :one
INSERT INTO sponsor_tiers (profile_id, position, name, description, amount_minor) VALUES ($1, $2, $3, $4, $5) RETURNING *;

-- name: CreateSponsorship :one
INSERT INTO sponsorships (sponsor_id, profile_id, tier_id, tier_name, amount_minor, currency, period, privacy, message, state, provider, provider_ref)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'simulado', $10, $11)
RETURNING *;

-- name: GetSponsorship :one
SELECT * FROM sponsorships WHERE id = $1;

-- name: GetLiveSponsorship :one
SELECT * FROM sponsorships WHERE sponsor_id = $1 AND profile_id = $2 AND state = 'simulado';

-- name: CancelSponsorship :one
UPDATE sponsorships SET state = 'cancelado', cancelled_at = now() WHERE id = $1 AND state = 'simulado' RETURNING *;

-- name: ListSponsorshipsMade :many
-- Lo que una persona se comprometió a dar, con el nombre de a quién.
SELECT s.*, sp.user_id AS target_user_id, sp.org_id AS target_org_id,
       COALESCE(tu.handle, '') AS target_handle, COALESCE(tu.display_name, '') AS target_user_name,
       COALESCE(o.slug, '') AS target_org_slug, COALESCE(o.name, '') AS target_org_name
FROM sponsorships s
JOIN sponsor_profiles sp ON sp.id = s.profile_id
LEFT JOIN users tu ON tu.id = sp.user_id
LEFT JOIN organizations o ON o.id = sp.org_id
WHERE s.sponsor_id = $1
ORDER BY (s.state = 'simulado') DESC, s.created_at DESC
LIMIT $2;

-- name: ListSponsorshipsReceived :many
-- Quien patrocina una página (la ve quien la gestiona, también las anónimas).
SELECT s.*, u.handle AS sponsor_handle, u.display_name AS sponsor_name, u.profile_hidden AS sponsor_hidden
FROM sponsorships s JOIN users u ON u.id = s.sponsor_id
WHERE s.profile_id = $1 AND s.state = 'simulado' AND u.disabled_at IS NULL
ORDER BY s.created_at DESC
LIMIT $2;

-- name: CountLiveSponsorships :one
SELECT count(*) FROM sponsorships WHERE profile_id = $1 AND state = 'simulado';
