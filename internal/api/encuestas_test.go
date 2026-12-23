package api_test

import "testing"

// Sin token no se vota ni se cierra una encuesta.
func TestAPIEncuestaPideToken(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	for _, c := range [][2]string{{"PUT", "/poll/vote"}, {"DELETE", "/poll/vote"}, {"PATCH", "/poll"}} {
		code, obj, _ := f.send(c[0], "/api/v1/projects/acme/demo/discussions/1"+c[1], "", "")
		if code != 401 {
			t.Errorf("%v sin token: %d %v", c, code, obj)
		}
	}
}
