-- +goose Up
-- jighub:compatible: la misma función de disparador con más columnas y dos disparadores; solo pesan con una acción vigente.
-- Retirar la página de una organización alcanza, además de la imagen y la descripción, al nombre visible (queda el nombre
-- corto), el sitio, los enlaces y las presentaciones.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_pagina_org_descripcion() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF jighub_pagina_org_retirada(NEW.id) THEN
        NEW.name := NEW.slug;
        NEW.description := '';
        NEW.website := '';
        NEW.profile_readme := '';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
-- Descartan la fila, como la imagen: la función solo mira org_id.
CREATE TRIGGER org_links_pagina_retirada BEFORE INSERT OR UPDATE ON org_links FOR EACH ROW EXECUTE FUNCTION jighub_pagina_org_imagen();
CREATE TRIGGER org_member_readmes_pagina_retirada BEFORE INSERT OR UPDATE ON org_member_readmes FOR EACH ROW EXECUTE FUNCTION jighub_pagina_org_imagen();

-- +goose Down
DROP TRIGGER org_member_readmes_pagina_retirada ON org_member_readmes;
DROP TRIGGER org_links_pagina_retirada ON org_links;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_pagina_org_descripcion() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF jighub_pagina_org_retirada(NEW.id) THEN
        NEW.description := '';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
