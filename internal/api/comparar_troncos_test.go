package api

import (
	"net/http/httptest"
	"testing"
)

func TestLadosDeCompararTroncos(t *testing.T) {
	for _, c := range []struct {
		url  string
		a, b uint64
		want string
	}{
		{"/compare?from=1&to=2", 1, 2, "principal@1..principal@2"},
		{"/compare?from=1&to=2&trunk=v1", 1, 2, "v1@1..v1@2"},
		{"/compare?from=12&to=3&from_trunk=v1&to_trunk=v2", 12, 3, "v1@12..v2@3"},
		{"/compare?from=70&to=12&to_trunk=v1", 70, 12, "principal@70..v1@12"},
		{"/compare?from=1&to=2&trunk=v1&to_trunk=principal", 1, 2, "v1@1..principal@2"},
	} {
		from, to := compareSides(httptest.NewRequest("GET", c.url, nil))
		if got := crossSpec(from, c.a, to, c.b); got != c.want {
			t.Errorf("%s: %s, quería %s", c.url, got, c.want)
		}
	}
}
