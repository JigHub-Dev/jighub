package jighub

import (
	"context"
	"fmt"
	"net/http"
	"testing"
)

func TestCreationKeepsItsKeyAcrossRetries(t *testing.T) {
	var keys []string
	c, waits := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		switch len(keys) {
		case 1:
			panic(http.ErrAbortHandler) // corta la conexión sin contestar
		case 2:
			w.Header().Set("Retry-After", "5")
			w.WriteHeader(http.StatusConflict)
			fmt.Fprint(w, `{"error":{"code":"request_in_progress","message":"espera"}}`)
		case 3:
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			w.WriteHeader(http.StatusCreated)
			fmt.Fprint(w, `{}`)
		}
	}, WithToken("jh_pat_x"))

	if _, err := c.Issues.Create(context.Background(), "acme", "api", IssueNewInput{}); err != nil {
		t.Fatal(err)
	}
	if len(keys) != 4 || keys[0] == "" || keys[1] != keys[0] || keys[2] != keys[0] || keys[3] != keys[0] {
		t.Fatalf("claves %q", keys)
	}
	if fmt.Sprint(*waits) != "[1s 5s 1s]" {
		t.Fatalf("esperas %v", *waits)
	}

	if _, err := c.Issues.Create(context.Background(), "acme", "api", IssueNewInput{}); err != nil {
		t.Fatal(err)
	}
	if keys[4] == "" || keys[4] == keys[0] {
		t.Fatalf("otra llamada, otra clave: %q", keys)
	}
}

func TestCallerKeyWins(t *testing.T) {
	var sent []string
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		sent = r.Header.Values("Idempotency-Key")
		fmt.Fprint(w, `{}`)
	})
	if _, err := c.Issues.Create(context.Background(), "acme", "api", IssueNewInput{}, WithHeader("idempotency-key", "mia")); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(sent) != "[mia]" {
		t.Fatalf("claves %q", sent)
	}
}

// Sin clave no se repite: ni tras un corte ni ante un 409.
func TestOtherPostsAreNotKeyedNorRepeated(t *testing.T) {
	calls := 0
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if k := r.Header.Get("Idempotency-Key"); k != "" {
			t.Errorf("clave de más: %q", k)
		}
		panic(http.ErrAbortHandler)
	})
	if err := c.do(context.Background(), http.MethodPost, "/api/v1/projects/acme/api/proposals/1/merge", nil, nil, nil, nil); err == nil {
		t.Fatal("se esperaba el corte")
	}
	if calls != 1 {
		t.Fatalf("peticiones: %d", calls)
	}
}

func TestCreationWithoutRetriesFailsOnCut(t *testing.T) {
	calls := 0
	c, _ := newTest(t, func(http.ResponseWriter, *http.Request) {
		calls++
		panic(http.ErrAbortHandler)
	}, WithMaxRetries(0))
	if _, err := c.Issues.Create(context.Background(), "acme", "api", IssueNewInput{}); err == nil || calls != 1 {
		t.Fatalf("err %v, peticiones %d", err, calls)
	}
}

func TestIsCreation(t *testing.T) {
	for path, want := range map[string]bool{
		"/api/v1/projects/o/p/issues":                    true,
		"/api/v1/projects/o/p/issues/7/comments":         true,
		"/api/v1/projects/o/p/releases/v%2F1/discussion": true,
		"/api/v1/orgs/o/freezes":                         true,
		"/api/v1/projects/o/p/issues/bulk":               false,
		"/api/v1/projects/o/p/proposals/1/merge":         false,
		"/api/v1/user/token/rotate":                      false,
	} {
		if got := isCreation(http.MethodPost, path); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
	if isCreation(http.MethodGet, "/api/v1/projects/o/p/issues") {
		t.Error("un GET no crea")
	}
}
