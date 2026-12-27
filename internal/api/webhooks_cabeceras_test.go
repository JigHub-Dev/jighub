package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/webhooks"
)

// La entrega enseña las cabeceras enviadas (con la firma, sin el secreto) y las de la respuesta; la lista no.
func TestUnaEntregaEnsenaSusCabeceras(t *testing.T) {
	f := setup(t)
	wh := f.withTools(t)
	wh.Inline = true
	rcv := newRecv()
	defer rcv.srv.Close()
	owner := f.ownerToken(t, authz.OrgWebhooks)
	code, obj, _ := f.send("POST", orgHooks, owner, `{"name":"h","url":"`+rcv.srv.URL+`/h","events":["issue.opened"]}`)
	if code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	one, secret := orgHooks+"/"+obj["id"].(string), obj["secret"].(string)
	wh.Emit(context.Background(), webhooks.Event{Org: f.org, Project: f.pub, Type: webhooks.IssueOpened, Actor: "ana", Data: map[string]any{"number": 1, "title": "x"}})
	code, _, arr := f.send("GET", one+"/deliveries", owner, "")
	if code != 200 || len(arr) != 1 {
		t.Fatalf("entregas: %d %v", code, arr)
	}
	listed := arr[0].(map[string]any)
	if listed["request_headers"] != nil || listed["response_headers"] != nil {
		t.Fatalf("la lista no las lleva: %v", listed)
	}
	code, obj, _ = f.send("GET", one+"/deliveries/"+listed["id"].(string), owner, "")
	sent, _ := obj["request_headers"].(map[string]any)
	reply, _ := obj["response_headers"].(map[string]any)
	if code != 200 || len(reply) == 0 {
		t.Fatalf("detalle: %d %v", code, obj)
	}
	if sig, _ := sent[webhooks.HeaderSignature].(string); !strings.HasPrefix(sig, "t=") {
		t.Fatalf("la firma va: %v", sent)
	}
	if sent["Content-Length"] == nil {
		t.Fatalf("falta el tamaño del cuerpo: %v", sent)
	}
	for _, v := range sent {
		if strings.Contains(v.(string), secret) {
			t.Fatalf("el secreto no sale: %v", sent)
		}
	}
}
