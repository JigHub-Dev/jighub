package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
)

func TestAPIReaccionesACambiosYComentarios(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withCommunity()
	f.withTools(t)
	f.seedTrunk(t, f.pub, 2)
	f.seedTrunk(t, f.priv, 1)
	const base = "/api/v1/projects/acme/abierto/changes/1"
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)
	agentRead := f.token(t, f.bot, f.ana, authz.ProjectRead)
	other := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)

	if code, obj, _ := f.send("POST", base+"/reactions", agentRead, `{"emoji":"+1"}`); code != http.StatusForbidden {
		t.Fatalf("un agente sin project.comment no reacciona: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", "/api/v1/projects/acme/cerrado/changes/1/reactions", other, `{"emoji":"+1"}`); code != http.StatusNotFound {
		t.Fatalf("otra cuenta no reacciona en un proyecto que no lee: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", base+"/reactions", agent, `{"emoji":"+1"}`)
	if code != http.StatusOK || obj["changed"] != true {
		t.Fatalf("un agente reacciona: %d %v", code, obj)
	}
	if code, obj, _ = f.send("POST", base+"/reactions", agent, `{"emoji":"+1"}`); code != http.StatusOK || obj["changed"] != false {
		t.Fatalf("repetir no la quita: %d %v", code, obj)
	}
	var n int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE action = 'reaction.add' AND actor_id = $1`, f.bot.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("auditoría con el agente: %d %v", n, err)
	}
	// Quitar la propia no quita la de otro.
	if code, obj, _ = f.send("DELETE", base+"/reactions?emoji=%2B1", other, ""); code != http.StatusOK || obj["changed"] != false {
		t.Fatalf("otra cuenta no quita la del agente: %d %v", code, obj)
	}

	// Un comentario se nombra dentro de su conversación: el de otro cambio no existe aquí.
	code, obj, _ = f.send("POST", base+"/comments", agent, `{"body":"hola"}`)
	if code != http.StatusCreated {
		t.Fatalf("comentar: %d %v", code, obj)
	}
	id, _ := obj["id"].(string)
	if code, obj, _ = f.send("POST", "/api/v1/projects/acme/abierto/changes/2/reactions", agent, `{"emoji":"+1","comment_id":"`+id+`"}`); code != http.StatusNotFound {
		t.Fatalf("comentario de otra conversación: %d %v", code, obj)
	}
	if code, obj, _ = f.send("POST", base+"/reactions", other, `{"emoji":"ojos","comment_id":"`+id+`"}`); code != http.StatusOK || obj["changed"] != true {
		t.Fatalf("reaccionar a un comentario: %d %v", code, obj)
	}

	// El bloqueo del proyecto vale igual que en la web.
	if _, err := f.pool.Exec(context.Background(), `INSERT INTO project_blocks (project_id, user_id) VALUES ($1, $2)`, f.pub.ID, f.beto.ID); err != nil {
		t.Fatal(err)
	}
	if code, obj, _ = f.send("POST", base+"/reactions", other, `{"emoji":"+1"}`); code != http.StatusForbidden {
		t.Fatalf("bloqueado: %d %v", code, obj)
	}
}

func TestAPIReaccionesAPropuestasSinPermiso(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withCommunity()
	f.a.SetProposals(api.ProposalTools{})
	agentRead := f.token(t, f.bot, f.ana, authz.ProjectRead)
	other := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	if code, obj, _ := f.send("POST", "/api/v1/projects/acme/abierto/proposals/1/reactions", agentRead, `{"emoji":"+1"}`); code != http.StatusForbidden {
		t.Fatalf("un agente sin project.comment: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", "/api/v1/projects/acme/cerrado/proposals/1/reactions", other, `{"emoji":"+1"}`); code != http.StatusNotFound {
		t.Fatalf("otra cuenta en un proyecto que no lee: %d %v", code, obj)
	}
}
