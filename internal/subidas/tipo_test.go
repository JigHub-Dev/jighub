package subidas

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSoloElTipoDeMedioExacto(t *testing.T) {
	const form = "application/x-www-form-urlencoded"
	for _, c := range []struct {
		values []string
		ok     bool
	}{
		{[]string{form}, true},
		{[]string{form + "; charset=UTF-8"}, true},
		{[]string{"Application/X-WWW-Form-Urlencoded"}, true},
		{nil, false},
		{[]string{""}, false},
		{[]string{form + "X"}, false},
		{[]string{form + ";;="}, false},
		{[]string{form, form}, false},
		{[]string{form, "multipart/form-data; boundary=a"}, false},
		{[]string{"multipart/form-data; boundary=a"}, false},
		{[]string{"text/plain, " + form}, false},
	} {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		for _, v := range c.values {
			r.Header.Add("Content-Type", v)
		}
		if got := OnlyType(r, form); got != c.ok {
			t.Errorf("%q: %v", c.values, got)
		}
	}
}
