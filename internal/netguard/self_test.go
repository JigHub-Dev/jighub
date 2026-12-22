package netguard

import (
	"context"
	"errors"
	"net"
	"testing"
)

// fakeSelf pone las interfaces y la resolución de la prueba y deja todo como estaba.
func fakeSelf(t *testing.T, addrs []net.Addr, resolve func() ([]net.IPAddr, error)) {
	t.Helper()
	oldAddrs, oldLookup := interfaceAddrs, lookupIP
	t.Cleanup(func() {
		interfaceAddrs, lookupIP = oldAddrs, oldLookup
		SetPublicURL("")
	})
	interfaceAddrs = func() ([]net.Addr, error) { return addrs, nil }
	lookupIP = func(context.Context, string) ([]net.IPAddr, error) { return resolve() }
}

func resolvesTo(ips ...string) func() ([]net.IPAddr, error) {
	return func() ([]net.IPAddr, error) {
		out := make([]net.IPAddr, 0, len(ips))
		for _, ip := range ips {
			out = append(out, net.IPAddr{IP: net.ParseIP(ip)})
		}
		return out, nil
	}
}

// Las direcciones públicas de la propia instalación no se alcanzan, salvo que se permitan las redes privadas.
func TestOwnPublicAddressesAreInternal(t *testing.T) {
	fakeSelf(t, []net.Addr{
		&net.IPNet{IP: net.ParseIP("203.0.113.7"), Mask: net.CIDRMask(24, 32)},
		&net.IPNet{IP: net.ParseIP("2001:db8::7"), Mask: net.CIDRMask(64, 128)},
	}, resolvesTo("198.51.100.9", "2001:db8:1::9"))
	SetPublicURL("https://hub.example:8443/")

	for _, raw := range []string{"203.0.113.7", "::ffff:203.0.113.7", "2001:db8::7", "198.51.100.9", "2001:db8:1::9", "64:ff9b::cb00:7107", "2002:c633:6409::1"} {
		ip := net.ParseIP(raw)
		if !Internal(ip) || Allowed(ip, false) {
			t.Errorf("%s es de esta máquina", raw)
		}
		if !Allowed(ip, true) {
			t.Errorf("%s: la instalación que permite redes privadas también se permite a sí misma", raw)
		}
	}
	// La vecina de la misma red no es esta máquina.
	for _, raw := range []string{"203.0.113.8", "2001:db8::8", "1.1.1.1"} {
		if Internal(net.ParseIP(raw)) {
			t.Errorf("%s no es de esta máquina", raw)
		}
	}
	// El control al conectar, que es el que usan el cliente HTTP y el proxy de git.
	for _, addr := range []string{"203.0.113.7:22", "198.51.100.9:5432", "[2001:db8::7]:443"} {
		if err := Dialer(false).Control("tcp", addr, nil); !errors.Is(err, ErrBlocked) {
			t.Errorf("%s: %v", addr, err)
		}
		if err := Dialer(true).Control("tcp", addr, nil); err != nil {
			t.Errorf("%s con redes privadas: %v", addr, err)
		}
	}
}

// Una URL pública escrita como IP no necesita resolver, y un fallo al resolver no olvida lo que ya se sabía.
func TestPublicURLKeepsWhatItKnew(t *testing.T) {
	answer := resolvesTo("198.51.100.9")
	fakeSelf(t, nil, func() ([]net.IPAddr, error) { return answer() })
	SetPublicURL("https://hub.example")

	answer = func() ([]net.IPAddr, error) { return nil, errors.New("sin DNS") }
	refreshPublic()
	if !Internal(net.ParseIP("198.51.100.9")) {
		t.Error("tras un fallo de DNS se olvidó la dirección")
	}
	answer = resolvesTo("198.51.100.10")
	refreshPublic()
	if Internal(net.ParseIP("198.51.100.9")) || !Internal(net.ParseIP("198.51.100.10")) {
		t.Error("no siguió el cambio de dirección")
	}
	SetPublicURL("http://203.0.113.20:8080")
	if !Internal(net.ParseIP("203.0.113.20")) || Internal(net.ParseIP("198.51.100.10")) {
		t.Error("URL pública con IP literal")
	}
}

// Si el nombre no resolvía al arrancar, la primera conexión lo vuelve a intentar antes de decidir.
func TestPublicURLFailedAtStart(t *testing.T) {
	answer := func() ([]net.IPAddr, error) { return nil, errors.New("sin DNS") }
	fakeSelf(t, nil, func() ([]net.IPAddr, error) { return answer() })
	SetPublicURL("https://hub.example")
	answer = resolvesTo("198.51.100.9")
	if !Internal(net.ParseIP("198.51.100.9")) {
		t.Error("salió con la lista vacía")
	}
}
