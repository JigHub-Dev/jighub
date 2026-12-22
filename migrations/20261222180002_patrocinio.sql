-- +goose Up
-- Patrocinio (docs/diseno/COMUNIDAD.md §5 lo dejó fuera «hasta que haya demanda; exige pagos a terceros»): aquí solo el modelo y
-- la interfaz. El único proveedor es el de pruebas: registra el compromiso y NO mueve dinero, así que todo compromiso queda en
-- estado `simulado`. Nada de tarjetas ni datos de pago en ninguna tabla. Un agente no patrocina ni recibe patrocinio: lo
-- recibe su responsable, por eso las páginas son de una persona (kind person) o de una organización.

CREATE TABLE sponsor_profiles (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    uuid UNIQUE REFERENCES users (id) ON DELETE CASCADE,
    org_id     uuid UNIQUE REFERENCES organizations (id) ON DELETE CASCADE,
    active     boolean NOT NULL DEFAULT false,
    headline   text NOT NULL DEFAULT '' CHECK (char_length(headline) <= 120),
    body       text NOT NULL DEFAULT '' CHECK (char_length(body) <= 2000),
    currency   text NOT NULL DEFAULT 'USD' CHECK (currency ~ '^[A-Z]{3}$'),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT sponsor_profiles_one_owner CHECK (num_nonnulls(user_id, org_id) = 1)
);

-- Niveles con nombre y monto sugerido, en unidades menores de la moneda del perfil (centavos).
CREATE TABLE sponsor_tiers (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    profile_id   uuid NOT NULL REFERENCES sponsor_profiles (id) ON DELETE CASCADE,
    position     integer NOT NULL DEFAULT 0,
    name         text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 40),
    description  text NOT NULL DEFAULT '' CHECK (char_length(description) <= 300),
    amount_minor bigint NOT NULL CHECK (amount_minor > 0 AND amount_minor <= 100000000)
);
CREATE INDEX sponsor_tiers_profile_idx ON sponsor_tiers (profile_id, position);

-- Un compromiso. Copia el nombre y el monto del nivel en el momento de comprometerse (el nivel puede cambiar o borrarse).
CREATE TABLE sponsorships (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    sponsor_id   uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    profile_id   uuid NOT NULL REFERENCES sponsor_profiles (id) ON DELETE CASCADE,
    tier_id      uuid REFERENCES sponsor_tiers (id) ON DELETE SET NULL,
    tier_name    text NOT NULL DEFAULT '',
    amount_minor bigint NOT NULL CHECK (amount_minor > 0 AND amount_minor <= 100000000),
    currency     text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    period       text NOT NULL CHECK (period IN ('unica', 'mensual', 'anual')),
    privacy      text NOT NULL DEFAULT 'publico' CHECK (privacy IN ('publico', 'anonimo')),
    message      text NOT NULL DEFAULT '' CHECK (char_length(message) <= 280),
    state        text NOT NULL CHECK (state IN ('simulado', 'cancelado')),
    provider     text NOT NULL,
    provider_ref text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    cancelled_at timestamptz
);
-- Un compromiso vigente por persona y página; cambiarlo cancela el anterior.
CREATE UNIQUE INDEX sponsorships_one_live_key ON sponsorships (sponsor_id, profile_id) WHERE state = 'simulado';
CREATE INDEX sponsorships_profile_idx ON sponsorships (profile_id, created_at DESC) WHERE state = 'simulado';
CREATE INDEX sponsorships_sponsor_idx ON sponsorships (sponsor_id, created_at DESC);

-- +goose Down
DROP TABLE sponsorships;
DROP TABLE sponsor_tiers;
DROP TABLE sponsor_profiles;
