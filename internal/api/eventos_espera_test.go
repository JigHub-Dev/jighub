package api_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// lateEvent anota un evento del proyecto público cuando la petición ya está aguardando.
func (f *fixture) lateEvent(t *testing.T, key string) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		time.Sleep(300 * time.Millisecond)
		if _, err := f.q.InsertHubEvent(context.Background(), store.InsertHubEventParams{ProjectID: &f.pub.ID, Kind: "land", Title: key, Data: []byte("{}"), DedupeKey: f.pub.Slug + ":" + key}); err != nil {
			t.Error(err)
		}
	}()
	return done
}

func TestEventsWaitReturnsWhatArrives(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead)
	_, _, cursor := f.poll(t, eventsPath+"?start=now", ana)

	done := f.lateEvent(t, "llegó")
	begin := time.Now()
	got, _, next := f.poll(t, eventsPath+"?wait=20&cursor="+cursor, ana)
	<-done
	if strings.Join(got, ",") != "llegó" || next == cursor {
		t.Fatalf("espera: %v %q", got, next)
	}
	if d := time.Since(begin); d > 10*time.Second {
		t.Fatalf("contestó tarde: %v", d)
	}

	// Sin nada nuevo, aguarda hasta que vence y contesta como siempre, con el mismo cursor.
	begin = time.Now()
	code, obj, arr, h := f.get(eventsPath+"?wait=1&cursor="+next, ana)
	if code != 200 || len(arr) != 0 || obj["next_cursor"] != next || h.Get(api.WaitedHeader) == "" {
		t.Fatalf("plazo: %d %v %v", code, obj, h)
	}
	if d := time.Since(begin); d < time.Second {
		t.Fatalf("no aguardó: %v", d)
	}

	if code, obj, _ := f.send("GET", eventsPath+"?wait=pronto", ana, ""); code != 400 {
		t.Fatalf("wait que no es un número: %d %v", code, obj)
	}
}

// Sin token, o mientras el proceso se apaga, contesta sin aguardar.
func TestEventsWaitDoesNotHoldEveryone(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead)
	quick := func(name, token string) {
		t.Helper()
		begin := time.Now()
		code, obj, _, h := f.get(eventsPath+"?wait=20", token)
		if code != 200 || h.Get(api.WaitedHeader) != "" || time.Since(begin) > 10*time.Second {
			t.Fatalf("%s: %d %v %v", name, code, obj, time.Since(begin))
		}
	}
	quick("anónimo", "")
	stopping, stop := context.WithCancel(context.Background())
	stop()
	f.a.SetStopping(stopping)
	quick("apagándose", ana)
}

// Quien pierde el token mientras aguarda no recibe lo que llegó.
func TestEventsWaitChecksTheTokenAgain(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead)
	_, _, cursor := f.poll(t, eventsPath+"?start=now", ana)
	list, err := f.tok.List(context.Background(), f.caller(f.ana), f.ana)
	if err != nil || len(list) != 1 {
		t.Fatal(err, len(list))
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		time.Sleep(300 * time.Millisecond)
		if err := f.tok.Revoke(context.Background(), f.caller(f.ana), list[0].ID); err != nil {
			t.Error(err)
		}
		<-f.lateEvent(t, "tarde")
	}()
	code, obj, _ := f.send("GET", eventsPath+"?wait=20&cursor="+cursor, ana, "")
	<-done
	if code != 401 || errCode(obj) != "invalid_token" {
		t.Fatalf("revocado mientras aguardaba: %d %v", code, obj)
	}
}

func TestMyEventsWait(t *testing.T) {
	f := setup(t)
	f.a.SetTools(api.Tools{}) // /user/events
	ana := f.token(t, f.ana, f.ana, authz.UserRead)
	begin := time.Now()
	code, obj, arr, h := f.get("/api/v1/user/events?wait=1", ana)
	if code != 200 || len(arr) != 0 || obj["next_cursor"] == nil || h.Get(api.WaitedHeader) == "" {
		t.Fatalf("lo mío: %d %v %v", code, obj, h)
	}
	if d := time.Since(begin); d < time.Second {
		t.Fatalf("no aguardó: %v", d)
	}
}
