-- Las claves derivadas de JIGHUB_SECRET_KEY que tienen algo de fuera atado a ellas (avisos del teléfono, huellas de claves
-- filtradas, enlaces de baja) se guardan cifradas, para que cambiar la maestra no las cambie (internal/llaves). De la
-- instalación, sin organización. La versión anterior no la conoce y sigue derivando.
-- +goose Up
CREATE TABLE installation_keys (
    name       text PRIMARY KEY CHECK (length(name) BETWEEN 1 AND 40),
    sealed     bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE installation_keys;
