-- +goose Up
-- Un paquete se puede denunciar como lo demás. La lista lleva también los fragmentos (`snippet`, `snippet-comment`), que entran
-- por su propia migración: esta reemplaza la restricción entera y no puede dejarlos fuera.

-- jighub:compatible: solo amplía los valores admitidos
ALTER TABLE reports DROP CONSTRAINT reports_target_kind_check;
-- jighub:compatible: solo amplía los valores admitidos
ALTER TABLE reports ADD CONSTRAINT reports_target_kind_check CHECK (target_kind IN ('user', 'project', 'discussion', 'comment', 'issue', 'proposal', 'org', 'app', 'attachment', 'url', 'snippet', 'snippet-comment', 'package')) NOT VALID;
ALTER TABLE reports VALIDATE CONSTRAINT reports_target_kind_check;

-- +goose Down
DELETE FROM reports WHERE target_kind = 'package';
ALTER TABLE reports DROP CONSTRAINT reports_target_kind_check;
ALTER TABLE reports ADD CONSTRAINT reports_target_kind_check CHECK (target_kind IN ('user', 'project', 'discussion', 'comment', 'issue', 'proposal', 'org', 'app', 'attachment', 'url', 'snippet', 'snippet-comment'));
