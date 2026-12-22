-- +goose Up
-- Reserva del nombre y de la plaza de un proyecto en su organización mientras jig lo escribe (crear y derivar). Primero la base y
-- después jig: si la base va a rechazar el alta (RLS, cuota, nombre), lo hace antes de que jig copie nada, y jig no tiene borrado
-- de proyectos. Vive en tabla aparte para que ninguna lista de proyectos tenga que filtrar proyectos a medias.
-- Vencida (proceso caído) no cuenta, no bloquea el nombre y la borra quien lo pida después; hasta entonces recuerda que jig puede
-- tener una copia de ese origen que el reintento registra sin volver a copiar (internal/reservas).
CREATE TABLE project_reservations (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id            uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    slug              text NOT NULL,
    jigd_project      text NOT NULL,
    requested_by      uuid REFERENCES users (id) ON DELETE SET NULL,
    origin_project_id uuid REFERENCES projects (id) ON DELETE SET NULL,
    expires_at        timestamptz NOT NULL,
    created_at        timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX project_reservations_slug_key ON project_reservations (org_id, slug);
CREATE UNIQUE INDEX project_reservations_jigd_key ON project_reservations (jigd_project);
SELECT jighub_rls_aplicar('project_reservations', NULL, NULL, 'estricta');

-- +goose Down
DROP TABLE project_reservations;
