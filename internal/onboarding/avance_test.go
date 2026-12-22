package onboarding

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/jigd"
)

type estadoFalso struct {
	Jigd
	states []string
}

func (e *estadoFalso) ImportStatus(context.Context, string) (jigd.ImportStatus, error) {
	st := jigd.ImportStatus{State: e.states[0]}
	e.states = e.states[1:]
	if st.State == "failed" {
		st.Error = &struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}{Code: "InvalidArgument", Message: "rama vacía"}
	}
	return st, nil
}

// Cuando jig contesta Busy a `git_import`, se espera al que ya está en marcha.
func TestAwaitImport(t *testing.T) {
	busy := &jigd.Error{Op: "git_import", Code: "Busy"}
	for _, c := range []struct {
		states []string
		want   string
	}{{[]string{"importing", "done"}, ""}, {[]string{"failed"}, "InvalidArgument"}, {[]string{"unknown"}, "Busy"}} {
		s := &Service{JD: &estadoFalso{states: c.states}}
		err := s.awaitImport(context.Background(), "demo", busy)
		var je *jigd.Error
		if c.want == "" && err != nil || c.want != "" && (!errors.As(err, &je) || je.Code != c.want) {
			t.Errorf("%v: %v", c.states, err)
		}
	}
}
