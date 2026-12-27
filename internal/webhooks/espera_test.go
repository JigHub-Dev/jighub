package webhooks

import (
	"net/http"
	"testing"
	"time"
)

func TestRetryAfterEnSegundosOFecha(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 500_000_000, time.UTC)
	for header, want := range map[string]time.Duration{
		"120": 2 * time.Minute,
		now.Add(90 * time.Second).Format(http.TimeFormat): 90 * time.Second,
		now.Add(-time.Hour).Format(http.TimeFormat):       0,
		"":       0,
		"pronto": 0,
		"-5":     0,
	} {
		if got := retryAfter(header, now); got != want {
			t.Errorf("%q: %v, quiero %v", header, got, want)
		}
	}
}

// Pida lo que pida el destino, ningún intento sale antes que sin pedirlo, ninguno después del último de siempre y ninguna
// espera pasa del escalón más largo.
func TestLaEsperaPedidaNoAlargaLaVida(t *testing.T) {
	var usual []time.Duration // cuándo sale cada reintento sin pedir nada
	var life time.Duration
	for n := 1; n < MaxAttempts; n++ {
		life += Backoff(n)
		usual = append(usual, life)
	}
	for _, asked := range []time.Duration{0, time.Second, time.Minute, time.Hour, 2 * time.Hour, 24 * time.Hour} {
		var at time.Duration
		for n := 1; n < MaxAttempts; n++ {
			wait := nextWait(at, n, MaxAttempts, asked)
			if wait == 0 {
				if at != life {
					t.Fatalf("pidiendo %v se deja de reintentar a las %v", asked, at)
				}
				break
			}
			at += wait
			if wait > Backoff(MaxAttempts-1) || at < usual[n-1] || at > life {
				t.Fatalf("pidiendo %v, reintento %d: espera %v, sale a las %v (lo de siempre %v)", asked, n, wait, at, usual[n-1])
			}
		}
	}
	if got := nextWait(0, 1, MaxAttempts, 10*time.Minute); got != 10*time.Minute {
		t.Fatalf("lo pedido: %v", got)
	}
}
