package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"slices"
	"testing"

	"jighub/internal/tokens"
)

func TestListEventsPasaLaEspera(t *testing.T) {
	var asked []string
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[],"next_cursor":"abc"}`)
	})
	s := &session{d: Deps{API: api, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: context.Background()}
	for _, seconds := range []int{0, 5, 120} {
		if _, err := s.listEvents(context.Background(), eventListInput{Wait: seconds}); err != nil {
			t.Fatal(seconds, err)
		}
	}
	if want := []string{"limit=50", "limit=50&wait=5", "limit=50&wait=30"}; !slices.Equal(asked, want) {
		t.Errorf("peticiones: %q", asked)
	}
	if _, err := s.listEvents(context.Background(), eventListInput{Wait: -1}); err == nil {
		t.Error("una espera negativa no vale")
	}
}
