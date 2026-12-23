package api_test

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/proposals"
)

func TestAPIEnlazarCambioConIssue(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.a.SetCommunity(api.CommunityTools{}) // registra los enlaces y las citas
	f.seedTrunk(t, f.pub, 2)
	const changes = "/api/v1/projects/acme/abierto/changes/1/links"
	f.maintains(t, f.ana, f.pub)
	f.maintains(t, f.bot, f.pub) // con la persona que responde por él, para poder entrar cambios
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand)
	agentNoLand := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)
	other := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectLand)
	if code, obj, _ := f.send("POST", "/api/v1/projects/acme/abierto/issues", maint, `{"title":"Fallo"}`); code != http.StatusCreated {
		t.Fatalf("issue: %d %v", code, obj)
	}

	if code, obj, _ := f.send("POST", changes, agentNoLand, `{"target":"#1"}`); code != http.StatusForbidden {
		t.Fatalf("un agente sin project.land no enlaza: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", "/api/v1/projects/acme/cerrado/changes/1/links", other, `{"target":"#1"}`); code != http.StatusNotFound {
		t.Fatalf("otra cuenta en un proyecto que no lee: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", changes, agent, `{"target":"#1","rel":"fixes"}`)
	links, _ := obj["links"].([]any)
	if code != http.StatusOK || len(links) != 1 {
		t.Fatalf("enlazar: %d %v", code, obj)
	}
	var n int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE action = 'link.add' AND actor_id = $1`, f.bot.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("auditoría con el agente: %d %v", n, err)
	}
	if code, obj, _ = f.send("POST", changes, agent, `{"target":"#99"}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("destino que no existe: %d %v", code, obj)
	}
	id := int(links[0].(map[string]any)["id"].(float64))
	if code, obj, _ = f.send("DELETE", changes+"/"+strconv.Itoa(id), agentNoLand, ""); code != http.StatusForbidden {
		t.Fatalf("un agente sin project.land no quita: %d %v", code, obj)
	}
	// Desde el issue entra pero no sale de él.
	if code, obj, _ = f.send("DELETE", "/api/v1/projects/acme/abierto/issues/1/links/"+strconv.Itoa(id), maint, ""); code != http.StatusNotFound {
		t.Fatalf("quitar desde el otro lado: %d %v", code, obj)
	}
	if code, obj, _ = f.send("DELETE", changes+"/"+strconv.Itoa(id), agent, ""); code != http.StatusOK {
		t.Fatalf("quitar: %d %v", code, obj)
	}
}

// Los enlaces que salen de una propuesta: como en la web, ponerlos pide project.land.
func TestAPIEnlazarPropuesta(t *testing.T) {
	f := setup(t)
	c := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, c, nil)
	c.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	l := labels.New(f.q, c)
	f.a.SetIssues(api.IssueTools{Issues: issues.New(f.pool, f.q, c, l), Conv: c, Labels: l})
	f.a.SetTools(api.Tools{Conv: c})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	f.a.SetCommunity(api.CommunityTools{})
	f.maintains(t, f.ana, f.pub)
	f.maintains(t, f.bot, f.pub)
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.ProjectPropose)
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand)
	agentNoLand := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose)
	const base = "/api/v1/projects/acme/abierto"
	if code, obj, _ := f.send("POST", base+"/issues", maint, `{"title":"Fallo"}`); code != http.StatusCreated {
		t.Fatalf("issue: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", base+"/proposals", maint, `{"title":"Una guía","files":[{"path":"docs/guia.md","content":"x\n"}]}`)
	if code != http.StatusCreated {
		t.Fatalf("propuesta: %d %v", code, obj)
	}
	// El número sale de la respuesta: las propuestas comparten numeración con los issues.
	links := base + "/proposals/" + strconv.Itoa(int(obj["number"].(float64))) + "/links"
	if code, obj, _ := f.send("POST", links, agentNoLand, `{"target":"#1"}`); code != http.StatusForbidden {
		t.Fatalf("un agente sin project.land no enlaza: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/proposals/9/links", agent, `{"target":"#1"}`); code != http.StatusNotFound {
		t.Fatalf("una propuesta que no existe: %d %v", code, obj)
	}
	code, obj, _ = f.send("POST", links, agent, `{"target":"#1","rel":"fixes"}`)
	list, _ := obj["links"].([]any)
	if code != http.StatusOK || len(list) != 1 {
		t.Fatalf("enlazar: %d %v", code, obj)
	}
	id := int(list[0].(map[string]any)["id"].(float64))
	if code, obj, _ = f.send("DELETE", links+"/"+strconv.Itoa(id), agent, ""); code != http.StatusOK {
		t.Fatalf("quitar: %d %v", code, obj)
	}
}

// «Citado desde»: la cita que llega de un proyecto privado la ve quien lo lee; para los demás no hay ni nombre ni recuento.
func TestAPICitadoDesde(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.a.SetCommunity(api.CommunityTools{})
	f.maintains(t, f.ana, f.pub)
	f.maintains(t, f.ana, f.priv)
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead)
	for _, x := range [][2]string{{"abierto", `{"title":"Fallo"}`}, {"cerrado", `{"title":"Interno","body":"ver abierto#1 y acme/abierto#1"}`}} {
		if code, obj, _ := f.send("POST", "/api/v1/projects/acme/"+x[0]+"/issues", ana, x[1]); code != http.StatusCreated {
			t.Fatalf("issue: %d %v", code, obj)
		}
	}
	const cited = "/api/v1/projects/acme/abierto/issues/1/cited-by"
	for who, want := range map[string]int{ana: 1, beto: 0, "": 0} {
		code, obj, _, _ := f.get(cited, who)
		list, _ := obj["cited_by"].([]any)
		if code != http.StatusOK || len(list) != want {
			t.Fatalf("citas: %d %v (esperaba %d)", code, obj, want)
		}
		if raw := fmt.Sprint(obj); want == 0 && strings.Contains(raw, "cerrado") {
			t.Fatalf("delata el proyecto: %s", raw)
		}
	}
}
