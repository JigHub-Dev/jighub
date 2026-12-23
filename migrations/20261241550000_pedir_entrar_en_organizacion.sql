-- +goose Up
-- Pedir entrar en una organización que ya se ve (internal/accounts/org_peticiones.go). Una tabla y un disparador nuevos: la
-- versión anterior no conoce la tabla, y el disparador solo escribe en ella. Las resueltas se quedan para el tope diario.
CREATE TABLE org_access_requests (
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id     uuid        NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    note       text        NOT NULL DEFAULT '',
    status     text        NOT NULL DEFAULT 'pendiente' CHECK (status IN ('pendiente', 'aceptada', 'rechazada', 'anulada', 'vencida')),
    decided_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    decided_at timestamptz
);
CREATE UNIQUE INDEX org_access_requests_pending_key ON org_access_requests (org_id, user_id) WHERE status = 'pendiente';
CREATE INDEX org_access_requests_user_idx ON org_access_requests (user_id, created_at);
SELECT jighub_rls_aplicar('org_access_requests', NULL, NULL, 'estricta');

-- Quien entra, por el camino que sea, deja de estar pidiéndolo: si no, al salir reaparecería la petición.
-- +goose StatementBegin
CREATE FUNCTION jighub_org_access_request_done() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE org_access_requests SET status = 'aceptada', decided_at = now()
    WHERE org_id = NEW.org_id AND user_id = NEW.user_id AND status = 'pendiente';
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER z_org_access_request_done AFTER INSERT ON org_members FOR EACH ROW EXECUTE FUNCTION jighub_org_access_request_done();

-- +goose Down
DROP TRIGGER z_org_access_request_done ON org_members;
DROP FUNCTION jighub_org_access_request_done();
DROP TABLE org_access_requests;
