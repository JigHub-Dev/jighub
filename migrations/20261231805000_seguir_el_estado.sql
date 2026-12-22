-- +goose Up
-- Seguir el estado del servicio por correo. Son de la instalación entera: sin organización y sin RLS. De quien se apunta solo
-- queda la dirección que confirmó (el id es lo que firma su enlace de baja). Solo tablas nuevas: la versión anterior no las conoce.
CREATE TABLE status_subscribers (
    id    uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email text NOT NULL UNIQUE CHECK (email <> '')
);

-- Peticiones sin confirmar: caducan y se borran. Del enlace solo queda su SHA-256, que nace al enviar el correo.
CREATE TABLE status_subscription_requests (
    email      text        PRIMARY KEY CHECK (email <> ''),
    token_hash bytea       UNIQUE,
    sent_at    timestamptz,
    expires_at timestamptz NOT NULL
);

-- Novedades que aún no salieron hacia cada dirección.
CREATE TABLE status_mail_queue (
    subscriber_id uuid   NOT NULL REFERENCES status_subscribers (id) ON DELETE CASCADE,
    update_id     bigint NOT NULL REFERENCES service_incident_updates (id) ON DELETE CASCADE,
    PRIMARY KEY (subscriber_id, update_id)
);
CREATE INDEX status_mail_queue_update_idx ON status_mail_queue (update_id);

-- +goose Down
DROP TABLE status_mail_queue;
DROP TABLE status_subscription_requests;
DROP TABLE status_subscribers;
