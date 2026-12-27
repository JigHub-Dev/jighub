package web

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/notify"
	"jighub/internal/web/vistas/vrevision"
)

// Cada tipo con interruptor tiene su frase en los ajustes y su nombre en «Avisos».
func TestCadaTipoDeAvisoTieneNombre(t *testing.T) {
	for _, k := range notify.MailKinds {
		if mailKindLabels[k] == "" {
			t.Errorf("%s: sin frase en los ajustes", k)
		}
		if label, _ := vrevision.KindLabel(context.Background(), string(k)); label == string(k) {
			t.Errorf("%s: sin nombre en «Avisos»", k)
		}
	}
}

// El aviso de los topes es también el de la parada que hace una persona y el de una pausa: su rótulo no puede decir que fue un tope.
func TestLaParadaDeUnaPersonaNoSeRotulaComoTope(t *testing.T) {
	if label, _ := vrevision.KindLabel(context.Background(), string(notify.KindAgentLimit)); strings.Contains(label, "tope") {
		t.Errorf("rótulo: %q", label)
	}
	if got := mailKindLabels[notify.KindAgentLimit]; !strings.Contains(got, "persona") {
		t.Errorf("ajuste: %q", got)
	}
	for _, x := range conv.NoticeTypes {
		if x.Key == string(notify.KindAgentLimit) && strings.Contains(x.Label, "Tope") {
			t.Errorf("filtro: %q", x.Label)
		}
	}
}

// Lo repetido queda en una fila que dice cuántos son; lo elegido y lo de otro proyecto siguen sueltos.
func TestLoRepetidoSePliega(t *testing.T) {
	var items []vrevision.InboxItem
	for i := range 6 {
		n := strconv.Itoa(i)
		items = append(items, vrevision.InboxItem{Key: "a" + n, Kind: "pregunta", Group: "pregunta", Project: "equipo/jig", Title: "bot" + n + " pregunta: " + n,
			Detail: map[string]any{"por": "bot" + n}})
	}
	items = append(items, vrevision.InboxItem{Key: "a9", Kind: "pregunta", Project: "equipo/otro", Title: "suelta", Detail: map[string]any{"por": "z"}},
		vrevision.InboxItem{Key: "a10", Kind: "incidente", Project: "equipo/jig", Title: "Incidente"})
	got := foldRepeated(context.Background(), items, "a3")
	var keys []string
	for _, it := range got {
		keys = append(keys, it.Key)
	}
	if strings.Join(keys, " ") != "a0 a3 a9 a10" {
		t.Fatalf("filas: %v", keys)
	}
	if got[0].Title != "6 agentes preguntan · bot0 pregunta: 0" || got[0].More != 5 || got[0].MoreHref != "/avisos?proyecto=equipo%2Fjig&tipo=pregunta" {
		t.Errorf("la fila del grupo: %+v", got[0])
	}
	if got[1].More != 0 || got[1].Title != "bot3 pregunta: 3" {
		t.Errorf("la elegida va tal cual: %+v", got[1])
	}
}
