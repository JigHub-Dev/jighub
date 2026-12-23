package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/issues"
	"jighub/internal/subidas"
	"jighub/internal/tope"
	"jighub/internal/trunks"
)

func TestElNoPorTopeLlevaLaCifraYLaEspera(t *testing.T) {
	w := httptest.NewRecorder()
	failUploads(w)
	var body struct {
		Error struct {
			Details capDetails `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	d := body.Error.Details
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "10" || d.Resource != "concurrent_uploads" ||
		d.Limit != subidas.PorCuenta || d.RetryAfter != 10 {
		t.Fatalf("%d %q %+v", w.Code, w.Header().Get("Retry-After"), d)
	}
	if got := waitSeconds(1500 * time.Millisecond); got != 2 {
		t.Fatalf("hacia arriba: %d", got)
	}
}

func TestCadaTopeContadoLlevaCifraYSalida(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range fixedCaps {
		d, capped := capOf(c.err)
		if !capped || d.Limit <= 0 || d.How == "" || seen[d.Resource] {
			t.Errorf("%v: %+v", c.err, d)
		}
		seen[d.Resource] = true
	}
	full := &tope.Lleno{Err: issues.ErrQueueLimit, Name: "queue_held_agent", Limit: 3, Used: 3}
	if d, capped := capOf(full); !capped || d.Limit != 3 || d.Used != 3 || d.Resource != "queue_held_agent" || !errors.Is(full, issues.ErrQueueLimit) {
		t.Fatalf("%+v", d)
	}
	if _, capped := capOf(issues.ErrQueueAgent); capped {
		t.Fatal("eso no es un tope")
	}
}

func TestElNoPorTamanoDiceElTopeEnBytes(t *testing.T) {
	w := httptest.NewRecorder()
	failTooBig(w, "no cabe", "release_asset", 2048)
	var body struct {
		Error struct {
			Details capDetails `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if d := body.Error.Details; w.Code != http.StatusRequestEntityTooLarge || d.Limit != 2048 || d.Unit != "bytes" || d.Resource != "release_asset" {
		t.Fatalf("%d %+v", w.Code, d)
	}
}

func TestElNoDeTroncosTextoYAbiertosLlevaLaCifra(t *testing.T) {
	read := func(w *httptest.ResponseRecorder) capDetails {
		var body struct {
			Error struct {
				Details capDetails `json:"details"`
			} `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.Error.Details
	}
	w := httptest.NewRecorder()
	(&API{}).failTrunk(w, &trunks.Error{Msg: "lleno", Code: "TrunkLimit", Resource: "open_trunks", Limit: 8, Used: 8})
	if d := read(w); w.Code != http.StatusTooManyRequests || d.Resource != "open_trunks" || d.Limit != 8 || d.Used != 8 {
		t.Fatalf("troncos: %d %+v", w.Code, d)
	}
	w = httptest.NewRecorder()
	if !failLimit(w, &accounts.Error{Kind: accounts.KindConflict, Reason: accounts.ReasonOrgOpenCap, Msg: "lleno",
		Tope: &accounts.Tope{Resource: "open_issues", Limit: 3, Used: 3}}) {
		t.Fatal("no lo contestó")
	}
	if d := read(w); w.Code != http.StatusConflict || d.Scope != "organization" || d.Resource != "open_issues" || d.Limit != 3 {
		t.Fatalf("abiertos: %d %+v", w.Code, d)
	}
	w = httptest.NewRecorder()
	failLimit(w, &accounts.Error{Kind: accounts.KindRate, Retry: 90 * time.Second, Msg: "espera",
		Tope: &accounts.Tope{Resource: "text_writes", Limit: 60, Used: 60, Window: time.Hour}})
	if d := read(w); w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "91" || d.Window != 3600 || d.RetryAfter != 91 || d.Limit != 60 {
		t.Fatalf("texto: %d %q %+v", w.Code, w.Header().Get("Retry-After"), d)
	}
}
