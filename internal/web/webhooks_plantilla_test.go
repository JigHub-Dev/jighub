package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"
)

func TestPlantillaDeWebhookDesdeLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/ajustes/webhooks"
	expect(t, e.get(t, base), 200, "Plantilla del cuerpo", "Vista previa", "Evento de muestra")
	// La vista previa escapa lo que pinta y no guarda nada.
	b := expect(t, e.cpost(t, base+"/vista-previa", url.Values{"plantilla": {`{"a":"<script>x</script>","n":{{data.tx}}}`}, "muestra": {"land.created"}}), 200, "No se ha enviado nada", "142")
	if strings.Contains(b, "<script>x") {
		t.Fatal("la vista previa no escapa la plantilla")
	}
	expect(t, e.cpost(t, base+"/vista-previa", url.Values{"plantilla": {`{{nope}}`}}), 200, "no existe")
	expect(t, e.get(t, base), 200, "Todavía no hay webhooks")
	form := url.Values{"nombre": {"propio"}, "url": {"https://ejemplo.com/x"}, "formato": {"json"}, "alcance": {"todos"}, "plantilla": {`{"tipo":"{{type}}"}`}}
	b = expect(t, e.cpost(t, base, form), 200, "whsec_")
	id := hookIDRe.FindStringSubmatch(b)[1]
	expect(t, e.get(t, base+"/"+id), 200, "{{type}}")
	// Quien no es dueño de la organización no llega a la vista previa de sus webhooks.
	ctx := context.Background()
	u, err := e.q.CreateUser(ctx, createUser("beto"))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, addMember(mustOrg(t, e).ID, u.ID, "maintainer")); err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, u.ID)
	expect(t, e.cpost(t, "/orgs/equipo/webhooks/vista-previa", url.Values{"plantilla": {`{}`}}), 403, "dueños")
}
