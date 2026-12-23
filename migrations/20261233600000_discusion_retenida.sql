-- +goose Up
-- La cola de primera contribución retenida (/ayuda/comunidad) admite también discusiones nuevas: como lo demás que espera,
-- no está en discussions (no toma número ni se ve) hasta que alguien la aprueba.
-- jighub:compatible: solo admite más valores.
ALTER TABLE held_contributions DROP CONSTRAINT held_contributions_kind_check;
-- jighub:compatible: solo admite más valores; todo lo que la versión anterior escribe sigue entrando. Una discusión en espera
-- que lea la versión anterior no la puede publicar (contesta que ya no está en la cola) y sí la puede rechazar.
ALTER TABLE held_contributions ADD CONSTRAINT held_contributions_kind_check CHECK (kind IN ('issue', 'comment', 'discussion'));

-- +goose Down
DELETE FROM held_contributions WHERE kind = 'discussion';
ALTER TABLE held_contributions DROP CONSTRAINT held_contributions_kind_check;
ALTER TABLE held_contributions ADD CONSTRAINT held_contributions_kind_check CHECK (kind IN ('issue', 'comment'));
