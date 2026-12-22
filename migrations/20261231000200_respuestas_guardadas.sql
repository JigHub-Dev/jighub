-- +goose Up
-- Respuestas guardadas (docs/ISSUES.md, «Respuestas guardadas»): textos que una persona reutiliza al comentar en issues y propuestas.
-- Son de la persona, no de una organización: sin org_id ni jighub_rls_aplicar; van en rls.Global y en docs/diseno/RLS-INVENTARIO.md.
-- La versión es mayor que 20261231000100, como pide «Tabla nueva» en docs/CUENTAS-Y-PERMISOS.md. El tope de 50 por persona
-- lo aplica internal/replies al insertar; los 4000 caracteres y el título, aquí.
CREATE TABLE saved_replies (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    title      text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 60),
    body       text NOT NULL CHECK (char_length(body) BETWEEN 1 AND 4000),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
-- Un título por persona (sin mirar mayúsculas): en el selector se distinguen por él.
CREATE UNIQUE INDEX saved_replies_user_title_idx ON saved_replies (user_id, lower(title));

-- +goose Down
DROP TABLE saved_replies;
