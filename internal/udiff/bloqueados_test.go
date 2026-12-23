package udiff

import "testing"

func TestNombresQueJigNoDejaEntrar(t *testing.T) {
	for _, p := range []string{".env", "a/.env.local", "A/.ENV", "k/x.pem", "c.key", "c.p12", "c.pfx", "c.keystore", "id_rsa", "id_ed25519", "id_ecdsa", ".npmrc", ".netrc", ".pgpass", ".aws/credentials", "h/.aws/credentials"} {
		if !BlockedName(p) {
			t.Errorf("%q no se bloquea", p)
		}
	}
	for _, p := range []string{".env.example", "env.go", "id_dsa", "credentials.json", "credentials", "aws/credentials", "key.go", "x.env"} {
		if BlockedName(p) {
			t.Errorf("%q se bloquea", p)
		}
	}
}
