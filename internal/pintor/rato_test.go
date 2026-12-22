package pintor

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

// tardia es un resultado al que le faltó algo por tiempo; N dice en qué pintada salió.
type tardia struct{ N int64 }

func (tardia) Lasts() time.Duration { return transient }

func init() {
	Register("prueba.tardia", func([]byte, string) (tardia, error) { return tardia{time.Now().UnixNano()}, nil })
}

// Lo que salió a medias por tiempo se recuerda un rato y después se vuelve a pintar.
func TestARatoSeOlvida(t *testing.T) {
	p := start(1, cpuLimit, os.Args[0])
	p.wall = time.Minute
	Install(p)
	defer func() { Install(nil); p.Close() }()
	paint := func() int64 {
		r, err := Do(context.Background(), "prueba.tardia", []byte("x"), "", func() (tardia, error) { return tardia{}, nil })
		if err != nil {
			t.Fatal(err)
		}
		return r.N
	}
	first := paint()
	if first == 0 || paint() != first {
		t.Fatal("no se recordó ni un rato")
	}
	p.mu.Lock()
	for _, el := range p.items {
		e := el.Value.(*entry)
		if e.until.IsZero() || e.until.After(time.Now().Add(transient)) {
			t.Error("se recuerda de más")
		}
		e.until = time.Now().Add(-time.Second)
	}
	p.mu.Unlock()
	if paint() == first {
		t.Fatal("pasado el rato no se volvió a pintar")
	}
}

// El corte por procesador se recuerda una hora, no para siempre.
func TestCorteDeProcesadorCaduca(t *testing.T) {
	p := start(1, cpuLimit, os.Args[0])
	p.wall = time.Minute
	Install(p)
	defer func() { Install(nil); p.Close() }()
	if _, err := Do(context.Background(), "prueba.cpu", []byte("x"), "", func() (string, error) { return "", nil }); !errors.Is(err, ErrNotPainted) {
		t.Fatal(err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.items) != 1 {
		t.Fatalf("recordados: %d", len(p.items))
	}
	for _, el := range p.items {
		if e := el.Value.(*entry); !e.failed || e.until.IsZero() || e.until.After(time.Now().Add(cpuKept)) {
			t.Errorf("no caduca a la hora: %v %v", e.failed, e.until)
		}
	}
}
