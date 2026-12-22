package jigd

import (
	"context"
	"testing"
)

// Las copias de proyectos borrados se piden de una vez; un jigd que exige `project` o no manda el campo no las informa.
func TestDeleteBackups(t *testing.T) {
	for name, c := range map[string]struct {
		res   any
		err   *Error
		known bool
		n     int
	}{
		"las da":     {res: map[string]any{"delete_backups": []any{map[string]any{"project": "a", "bytes": 1, "created_ms": 1, "expires_ms": nil}}}, known: true, n: 1},
		"ninguna":    {res: map[string]any{"delete_backups": []any{}}, known: true},
		"sin campo":  {res: map[string]any{}},
		"jigd viejo": {err: &Error{Code: "InvalidArgument", Message: "falta el argumento 'project'"}},
	} {
		client := fakeJigd(t, func(op string, args map[string]any) (any, *Error) {
			if op != "usage" || len(args) != 0 {
				t.Errorf("%s: %s %v", name, op, args)
			}
			return c.res, c.err
		})
		got, known, err := client.DeleteBackups(context.Background())
		if err != nil || known != c.known || len(got) != c.n {
			t.Errorf("%s: %v %v %v", name, got, known, err)
		}
	}
}
