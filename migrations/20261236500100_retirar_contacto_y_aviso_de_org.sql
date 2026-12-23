-- +goose Up
-- Retirar la página de una organización alcanza también el contacto y el aviso a sus miembros.
-- jighub:compatible: un disparador más con la función que ya existe; solo pesa con una acción vigente.
CREATE TRIGGER org_contacts_pagina_retirada BEFORE INSERT OR UPDATE ON org_contacts FOR EACH ROW EXECUTE FUNCTION jighub_pagina_org_imagen();

-- +goose Down
DROP TRIGGER org_contacts_pagina_retirada ON org_contacts;
