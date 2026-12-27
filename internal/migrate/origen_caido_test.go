package migrate_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"jighub/internal/accounts"
)

// Un origen que no contesta, que contesta raro o un servidor que no existe se le dicen a quien migra: no son un 500.
func TestUnOrigenQueFallaSeDice(t *testing.T) {
	odd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnavailableForLegalReasons) }))
	defer odd.Close()
	e := newEnv(t)
	for _, c := range []struct{ name, base, provider, server string }{
		{"contesta raro", odd.URL, "github", ""},
		{"no contesta", "http://127.0.0.1:1", "github", ""},
		{"servidor que no existe", "", "gitlab", "https://no-existe.invalid"},
	} {
		e.svc.Bases["github"] = c.base
		e.svc.Policy.Lookup = nil
		if c.server != "" {
			e.svc.Policy.Lookup = publicDNSFails
		}
		req := e.existing("labels")
		req.Provider, req.Server, req.Token = c.provider, c.server, ""
		_, err := e.svc.Start(e.ctx, e.caller(e.admin), req)
		var said *accounts.Error
		if !errors.As(err, &said) || said.Msg == "" {
			t.Errorf("%s: %T %v", c.name, err, err)
		}
	}
}

func publicDNSFails(_ context.Context, host string) ([]net.IP, error) {
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}
