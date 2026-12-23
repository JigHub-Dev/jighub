package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"jighub/internal/labels"
)

func TestUnConflictoDiceElPasoSiguiente(t *testing.T) {
	for _, x := range []struct {
		err       error
		msg, next string
	}{
		{fmt.Errorf("al crear: %w", labels.ErrTaken), "al crear: ya hay una etiqueta con ese nombre. Usa otro nombre o cambia la etiqueta que ya está.", "Usa otro nombre o cambia la etiqueta que ya está."},
		{errors.New("algo ya está así"), "algo ya está así", ""},
	} {
		w := httptest.NewRecorder()
		failConflict(w, "conflict", x.err)
		var got struct {
			Error struct {
				Code, Message string
				Details       conflictNext
			}
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if w.Code != http.StatusConflict || got.Error.Code != "conflict" || got.Error.Message != x.msg || got.Error.Details.Next != x.next {
			t.Errorf("%d %+v", w.Code, got.Error)
		}
	}
}
