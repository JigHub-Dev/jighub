package api_test

import (
	"context"
	"strconv"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

// Un agente edita lo que abrió él y nada de lo que abrió otro; la categoría y las conversiones son de quien mantiene, persona o
// agente.
func TestAPIEditarDiscusiones(t *testing.T) {
	f := setup(t)
	f.withIssues()
	svc := f.withCommunity()
	ctx := context.Background()
	if _, err := svc.OpenDiscussion(ctx, community.NewDiscussion{Project: f.pub, Author: f.ana, Category: "general", Title: "La de ana", IsMaintainer: true}); err != nil {
		t.Fatal(err)
	}
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/projects/acme/abierto/discussions"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectSettings)
	other := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)
	readOnly := f.token(t, f.bot, f.ana, authz.ProjectRead)

	code, obj, _ := f.send("POST", base, agent, `{"category":"general","title":"La del agente","body":"texto"}`)
	if code != 201 || obj["number"] != float64(2) {
		t.Fatalf("el agente abre la suya: %d %v", code, obj)
	}
	code, obj, _ = f.send("GET", base+"/2", agent, "")
	mark, _ := obj["text_version"].(string)
	if code != 200 || mark == "" {
		t.Fatalf("la ficha trae la marca: %d %v", code, obj)
	}

	// Sin permiso de comentar, o lo de otro: no.
	if code, obj, _ := f.send("PATCH", base+"/2", readOnly, `{"title":"No"}`); code != 403 {
		t.Fatalf("sin project.comment: %d %v", code, obj)
	}
	for _, token := range []string{agent, other} {
		if code, obj, _ := f.send("PATCH", base+"/1", token, `{"title":"Cambiada"}`); code != 403 {
			t.Fatalf("lo de otro no se edita: %d %v", code, obj)
		}
	}
	if code, obj, _ := f.send("PATCH", base+"/2", other, `{"body":"pisado"}`); code != 403 {
		t.Fatalf("la del agente no la edita otra cuenta: %d %v", code, obj)
	}

	// La suya sí, con la marca; una marca vieja no escribe.
	code, obj, _ = f.send("PATCH", base+"/2", agent, `{"title":"Nuevo título","body":"otro texto","text_version":"`+mark+`"}`)
	if code != 200 || obj["title"] != "Nuevo título" {
		t.Fatalf("el agente edita la suya: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", base+"/2", agent, `{"title":"Tarde","text_version":"`+mark+`"}`); code != 409 || errCode(obj) != "text_changed" {
		t.Fatalf("marca vieja: %d %v", code, obj)
	}
	var audited int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'discussion.edit'`).Scan(&audited); err != nil || audited != 1 {
		t.Fatalf("la edición queda en la auditoría: %d %v", audited, err)
	}

	// Categoría y conversiones: quien no mantiene, no, sea persona o agente.
	if code, obj, _ := f.send("POST", "/api/v1/projects/acme/abierto/issues", maint, `{"title":"Un issue"}`); code != 201 {
		t.Fatalf("issue: %d %v", code, obj)
	}
	issue := "/api/v1/projects/acme/abierto/issues/1/convert"
	// Con el permiso en el token no le basta al agente: su responsable tiene que mantener, y el de otro dueño no alcanza.
	sinRol := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectSettings)
	for _, token := range []string{agent, other, sinRol, f.otroAgente(t)} {
		for _, req := range [][3]string{
			{"PATCH", base + "/2", `{"category":"ideas"}`},
			{"POST", base + "/2/convert", `{}`},
			{"POST", issue, `{"category":"ideas"}`},
		} {
			if code, obj, _ := f.send(req[0], req[1], token, req[2]); code != 403 {
				t.Fatalf("%s %s: %d %v", req[0], req[1], code, obj)
			}
		}
	}
	if code, obj, _ := f.send("PATCH", base+"/2", maint, `{"category":"ideas"}`); code != 200 || obj["category"] != "ideas" {
		t.Fatalf("quien mantiene cambia la categoría: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/2/convert", maint, `{}`); code != 201 {
		t.Fatalf("convertir en issue: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", issue, maint, `{"category":"ideas"}`); code != 201 {
		t.Fatalf("convertir en discusión: %d %v", code, obj)
	}

	// El agente con el permiso, si quien responde por él mantiene: cambia la categoría de la de otro y convierte.
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	code, obj, _ = f.send("POST", base, maint, `{"category":"general","title":"Otra de ana","body":"texto"}`)
	if code != 201 {
		t.Fatalf("otra: %d %v", code, obj)
	}
	otra := base + "/" + strconv.Itoa(int(obj["number"].(float64)))
	if code, obj, _ := f.send("PATCH", otra, sinRol, `{"title":"No","category":"ideas"}`); code != 403 {
		t.Fatalf("lo de otro no se edita con la categoría: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", otra, sinRol, `{"category":"ideas"}`); code != 200 || obj["category"] != "ideas" {
		t.Fatalf("el agente cambia la categoría: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", otra+"/convert", sinRol, `{}`); code != 201 {
		t.Fatalf("el agente convierte en issue: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", "/api/v1/projects/acme/abierto/issues", maint, `{"title":"Otro issue"}`); code != 201 {
		t.Fatalf("issue: %d %v", code, obj)
	} else if code, got, _ := f.send("POST", "/api/v1/projects/acme/abierto/issues/"+strconv.Itoa(int(obj["number"].(float64)))+"/convert", sinRol, `{"category":"ideas"}`); code != 201 {
		t.Fatalf("el agente convierte en discusión: %d %v", code, got)
	}
}
