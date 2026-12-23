package espera

import (
	"testing"
	"time"
)

func TestPublicacionDeUnaVersion(t *testing.T) {
	hora := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		nombre string
		v      Version
		motivo string
	}{
		{"publicada", Version{State: "published"}, MotivoPublicada},
		{"programada", Version{State: "draft", PublishAt: hora}, MotivoPendiente},
		{"sin hora", Version{State: "draft"}, MotivoSinHora},
		{"no salió", Version{State: "draft", PublishError: "sin permiso"}, MotivoNoSalio},
		{"retirada", Version{State: "published", WithdrawnAt: hora}, MotivoRetirada},
	} {
		if _, motivo := Publicacion(c.v); motivo != c.motivo {
			t.Errorf("%s: %s", c.nombre, motivo)
		}
	}
	if got := HastaPublicar(hora, hora.Add(-time.Hour), 20*time.Second); got != 10*time.Minute {
		t.Errorf("tope: %v", got)
	}
	if got := HastaPublicar(hora, hora.Add(time.Hour), 20*time.Second); got != 20*time.Second {
		t.Errorf("ya pasada: %v", got)
	}
}

func TestMarcadorMovido(t *testing.T) {
	if r, m := Movido(Marcador{Kind: "moving", Tx: 7}, 5); r.Hecho == "" || m != MotivoMovido {
		t.Errorf("movido: %+v", r)
	}
	if r, m := Movido(Marcador{Kind: "moving", Tx: 5}, 5); r.Falta == "" || m != MotivoPendiente {
		t.Errorf("quieto: %+v", r)
	}
	if r, m := Movido(Marcador{Kind: "fixed", Tx: 5}, 5); r.Imposible == "" || m != MotivoMarcadorFijo {
		t.Errorf("fijo: %+v", r)
	}
}
