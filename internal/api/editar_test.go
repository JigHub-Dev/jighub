package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/proposals"
)

// Editar sin pisar: `text_version` en el PATCH y poner y quitar sin reemplazar listas (issues y propuestas).

func TestEditarIssueSinPisarYListas(t *testing.T) {
	f := setup(t)
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	f.a.SetIssues(api.IssueTools{Issues: issues.New(f.pool, f.q, c, l), Conv: c, Labels: l})
	cp := conv.Project{ID: f.pub.ID, OrgID: f.org.ID, OrgSlug: f.org.Slug, Slug: f.pub.Slug}
	for _, name := range []string{"fallo", "urgente"} {
		if _, err := l.Create(context.Background(), cp, false, labels.Input{Name: name, Color: "cc0000"}); err != nil {
			t.Fatal(err)
		}
	}
	base := "/api/v1/projects/acme/abierto/issues"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	if code, o, _ := f.send("POST", base, maint, `{"title":"Uno","body":"texto"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, o)
	}
	_, o, _ := f.send("GET", base+"/1", "", "")
	seen, _ := o["text_version"].(string)
	if seen == "" {
		t.Fatalf("el detalle trae la marca: %v", o)
	}
	if code, o, _ := f.send("PATCH", base+"/1", maint, `{"title":"Dos","text_version":"`+seen+`"}`); code != 200 || o["title"] != "Dos" {
		t.Fatalf("con la marca de ahora: %d %v", code, o)
	}
	// La marca de antes ya no vale: ni el título ni el texto se tocan.
	if code, o, _ := f.send("PATCH", base+"/1", maint, `{"title":"Tres","body":"pisado","text_version":"`+seen+`"}`); code != 409 || errCode(o) != "text_changed" {
		t.Fatalf("marca vieja: %d %v", code, o)
	}
	if _, o, _ := f.send("GET", base+"/1", "", ""); o["title"] != "Dos" || o["body"] != "texto" {
		t.Fatalf("no cambió nada: %v", o)
	}
	// Poner y quitar uno a uno: lo demás se queda.
	if code, o, _ := f.send("PATCH", base+"/1", maint, `{"add_labels":["fallo"],"add_assignees":["ana"]}`); code != 200 {
		t.Fatalf("poner: %d %v", code, o)
	}
	code, o, _ := f.send("PATCH", base+"/1", maint, `{"add_labels":["urgente"],"add_assignees":["beto"]}`)
	if code != 200 || len(o["labels"].([]any)) != 2 || len(o["assignees"].([]any)) != 2 {
		t.Fatalf("se suman: %d %v", code, o)
	}
	code, o, _ = f.send("PATCH", base+"/1", maint, `{"remove_labels":["fallo"],"remove_assignees":["ana"]}`)
	if code != 200 || len(o["labels"].([]any)) != 1 || len(o["assignees"].([]any)) != 1 {
		t.Fatalf("quitar solo lo dicho: %d %v", code, o)
	}
	// Una etiqueta que no existe no deja el issue a medias.
	if code, _, _ := f.send("PATCH", base+"/1", maint, `{"title":"Cuatro","add_labels":["no-existe"]}`); code != 422 {
		t.Fatalf("etiqueta que no existe: %d", code)
	}
	if _, o, _ := f.send("GET", base+"/1", "", ""); o["title"] != "Dos" {
		t.Fatalf("a medias: %v", o)
	}
	if code, _, _ := f.send("PATCH", base+"/1", maint, `{"labels":[],"add_labels":["fallo"]}`); code != 400 {
		t.Fatalf("reemplazar y sumar a la vez: %d", code)
	}
	comment := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	if code, _, _ := f.send("PATCH", base+"/1", comment, `{"add_labels":["fallo"]}`); code != 403 {
		t.Fatalf("etiquetar sin project.land: %d", code)
	}
}

func TestEditarPropuestaSinPisarYEtiquetas(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	l := labels.New(f.q, cs)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs, Labels: l})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	cp := conv.Project{ID: f.pub.ID, OrgID: f.org.ID, OrgSlug: f.org.Slug, Slug: f.pub.Slug}
	if _, err := l.Create(context.Background(), cp, false, labels.Input{Name: "fallo", Color: "cc0000"}); err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/projects/acme/abierto/proposals"
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose, authz.ProjectLand)
	if code, o, _ := f.send("POST", base, tok, `{"title":"Una","body":"texto","files":[{"path":"a.txt","content":"a"}]}`); code != 201 {
		t.Fatalf("crear: %d %v", code, o)
	}
	_, o, _ := f.send("GET", base+"/1", "", "")
	seen, _ := o["text_version"].(string)
	if seen == "" {
		t.Fatalf("el detalle trae la marca: %v", o)
	}
	if code, o, _ := f.send("PATCH", base+"/1", tok, `{"body":"otro texto","text_version":"`+seen+`"}`); code != 200 {
		t.Fatalf("con la marca de ahora: %d %v", code, o)
	}
	if code, o, _ := f.send("PATCH", base+"/1", tok, `{"title":"Pisado","text_version":"`+seen+`"}`); code != 409 || errCode(o) != "text_changed" {
		t.Fatalf("marca vieja: %d %v", code, o)
	}
	if _, o, _ := f.send("GET", base+"/1", "", ""); o["title"] != "Una" || o["body"] != "otro texto" {
		t.Fatalf("no cambió nada: %v", o)
	}
	if code, o, _ := f.send("PUT", base+"/1/labels/fallo", tok, ""); code != 204 {
		t.Fatalf("poner: %d %v", code, o)
	}
	if _, o, _ := f.send("GET", base+"/1", "", ""); len(o["labels"].([]any)) != 1 {
		t.Fatalf("el detalle trae las etiquetas: %v", o)
	}
	if code, _, _ := f.send("PUT", base+"/1/labels/no-existe", tok, ""); code != 404 {
		t.Fatalf("etiqueta que no existe: %d", code)
	}
	noLand := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose)
	if code, _, _ := f.send("DELETE", base+"/1/labels/fallo", noLand, ""); code != 403 {
		t.Fatalf("quitar sin project.land: %d", code)
	}
	if code, _, _ := f.send("DELETE", base+"/1/labels/fallo", tok, ""); code != 204 {
		t.Fatalf("quitar: %d", code)
	}
}
