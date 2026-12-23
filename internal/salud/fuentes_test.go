package salud

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMemoria(t *testing.T) {
	got, err := memoria(strings.NewReader("MemTotal:       1000 kB\nMemFree:          10 kB\nMemAvailable:     40 kB\n"))
	if err != nil || got != 4 {
		t.Fatalf("%d %v", got, err)
	}
	if _, err := memoria(strings.NewReader("")); err == nil {
		t.Fatal("sin datos es un error, no un 0 %")
	}
}

func TestCertificadoSoloConHTTPSFueraDeLaMaquina(t *testing.T) {
	for _, base := range []string{"http://hub.ejemplo.test", "https://localhost:8080", "https://127.0.0.1", "https://jighub.localhost"} {
		if CertificadoDe(base) != nil {
			t.Errorf("%s no se mira", base)
		}
	}
	if CertificadoDe("https://jighub.internal") == nil {
		t.Error("un nombre de red interna también vence")
	}
}

func TestWebhookNoRepiteLaDireccionEnElError(t *testing.T) {
	var got map[string]string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(status)
	}))
	send := Webhook(srv.URL + "/token-secreto")
	if err := send(context.Background(), Disco, "título", "cuerpo"); err != nil {
		t.Fatal(err)
	}
	if got["key"] != Disco || got["title"] != "título" || got["text"] != "título\n\ncuerpo" {
		t.Fatalf("llegó %v", got)
	}
	status = http.StatusInternalServerError
	if err := send(context.Background(), Disco, "t", "c"); err == nil || strings.Contains(err.Error(), "token-secreto") {
		t.Fatalf("error: %v", err)
	}
	srv.Close()
	if err := send(context.Background(), Disco, "t", "c"); err == nil || strings.Contains(err.Error(), "token-secreto") {
		t.Fatalf("error: %v", err)
	}
}

func TestMetricasSoloDeLoQueSePuedeMedir(t *testing.T) {
	v := &Vigia{Disco: func() (int, error) { return 85, nil }, Memoria: func() (int, error) { return 0, errors.New("no es Linux") }}
	got := v.Gauges(context.Background())
	if len(got) != 1 || got[0].Name != "jighub_disk_used_ratio" || got[0].Value != 0.85 {
		t.Fatalf("series: %+v", got)
	}
}
