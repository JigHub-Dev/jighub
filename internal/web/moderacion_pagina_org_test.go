package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Retirar la imagen y la descripción de una organización es solo de quien administra la instalación; mientras dura no se
// ponen otras, y deshacer las devuelve.
func TestRetirarImagenYDescripcionDeUnaOrganizacion(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	admin, zoe := e.account(t, "zoe", "", "")
	if err := e.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: zoe.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	other, _ := e.account(t, "lia", "", "")
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := e.pl.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	const addImage = `INSERT INTO org_images (org_id, hash, content_type, large, small) VALUES ($1, $2, 'image/png', 'g', 'p')`
	exec(`UPDATE organizations SET description = 'descripción de antes' WHERE id = $1`, org.ID)
	exec(addImage, org.ID, "antes")
	const addLink = `INSERT INTO org_links (org_id, position, label, url) VALUES ($1, 0, $2, 'https://ejemplo.test')`
	const addReadme = `INSERT INTO org_member_readmes (org_id, readme) VALUES ($1, $2) ON CONFLICT (org_id) DO UPDATE SET readme = excluded.readme`
	exec(`UPDATE organizations SET name = 'Nombre de antes', website = 'https://antes.test', profile_readme = 'presentación de antes' WHERE id = $1`, org.ID)
	exec(addLink, org.ID, "enlace de antes")
	exec(addReadme, org.ID, "para miembros de antes")
	texts := func() (got string) {
		t.Helper()
		if err := e.pl.QueryRow(ctx, `SELECT concat_ws('|', o.name, o.website, o.profile_readme,
			(SELECT label FROM org_links WHERE org_id = o.id), (SELECT readme FROM org_member_readmes WHERE org_id = o.id))
			FROM organizations o WHERE o.id = $1`, org.ID).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	before := texts()
	const addContact = `INSERT INTO org_contacts (org_id, location, contact_email) VALUES ($1, $2, '') ON CONFLICT (org_id) DO UPDATE SET location = excluded.location`
	exec(addContact, org.ID, "lugar de antes")
	exec(`INSERT INTO org_announcements (org_id, body, starts_at, ends_at) VALUES ($1, 'aviso de antes', now(), now() + interval '1 day')`, org.ID)
	members := func() (got string) {
		t.Helper()
		if err := e.pl.QueryRow(ctx, `SELECT concat_ws('|', (SELECT location FROM org_contacts WHERE org_id = $1),
			(SELECT body FROM org_announcements WHERE org_id = $1))`, org.ID).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	page := func() (description, image string) {
		t.Helper()
		if err := e.pl.QueryRow(ctx, `SELECT o.description, coalesce(i.hash, '') FROM organizations o LEFT JOIN org_images i ON i.org_id = o.id WHERE o.id = $1`,
			org.ID).Scan(&description, &image); err != nil {
			t.Fatal(err)
		}
		return description, image
	}
	form := url.Values{"organizacion": {"equipo"}, "motivo": {"abuso"}}

	other.cpost(t, "/moderacion/vaciar-pagina-org", form)
	if d, i := page(); d != "descripción de antes" || i != "antes" {
		t.Fatalf("otra cuenta retiró: %q %q", d, i)
	}
	if got := texts(); got != before {
		t.Fatalf("otra cuenta retiró los textos: %q", got)
	}
	if w := admin.cpost(t, "/moderacion/vaciar-pagina-org", form); w.Code != http.StatusSeeOther {
		t.Fatalf("retirar: %d %s", w.Code, body(w))
	}
	exec(`UPDATE organizations SET description = 'otra vez' WHERE id = $1`, org.ID)
	exec(addImage, org.ID, "nueva")
	if d, i := page(); d != "" || i != "" {
		t.Errorf("retirada: %q %q", d, i)
	}
	exec(`UPDATE organizations SET name = 'Otro nombre', website = 'https://otra.test', profile_readme = 'otra' WHERE id = $1`, org.ID)
	exec(addLink, org.ID, "enlace nuevo")
	exec(addReadme, org.ID, "otra para miembros")
	exec(addContact, org.ID, "lugar nuevo")
	if got := members(); got != "" {
		t.Errorf("retirados el contacto y el aviso: %q", got)
	}
	if got := texts(); got != "equipo||" {
		t.Errorf("retirados los textos: %q", got)
	}
	var id uuid.UUID
	if err := e.pl.QueryRow(ctx, `SELECT id FROM moderation_actions WHERE page_org_id IS NOT NULL AND undone_at IS NULL`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if w := admin.cpost(t, "/moderacion/acciones/"+id.String()+"/deshacer", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("deshacer: %d %s", w.Code, body(w))
	}
	if d, i := page(); d != "descripción de antes" || i != "antes" {
		t.Errorf("no volvió: %q %q", d, i)
	}
	if got := texts(); got != before {
		t.Errorf("no volvieron los textos: %q, antes %q", got, before)
	}
	if got := members(); got != "lugar de antes|aviso de antes" {
		t.Errorf("no volvieron el contacto y el aviso: %q", got)
	}
}
