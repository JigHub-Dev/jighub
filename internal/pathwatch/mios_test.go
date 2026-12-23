package pathwatch

import (
	"testing"

	"github.com/google/uuid"
)

func TestDeLoQueYaNoSeLeeSoloQuedaElIdentificador(t *testing.T) {
	mine, gone := uuid.New(), uuid.New()
	got := Named([]Item{
		{ID: "a", Project: mine, Kind: ItemPath, Path: "src"},
		{ID: "b", Project: gone, Kind: ItemSymbol, Path: "secreto.go", Symbol: "Clave", From: 3, To: 9},
	}, map[uuid.UUID]string{mine: "o/p"})
	if got[0].Name != "o/p" || got[0].Path != "src" || got[0].Hidden {
		t.Fatalf("%+v", got[0])
	}
	if got[1] != (Item{ID: "b", Kind: ItemSymbol, Hidden: true}) {
		t.Fatalf("se escapa algo: %+v", got[1])
	}
}
