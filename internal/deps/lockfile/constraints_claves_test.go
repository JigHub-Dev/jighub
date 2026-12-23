package lockfile

import "testing"

// Lo que un manifiesto pide a un repositorio privado sale sin la clave que lleve en la dirección.
func TestConstraintsSinCredenciales(t *testing.T) {
	for spec, want := range map[string]string{
		"git+https://x-access-token:abc123@github.com/a/b.git": "git+https://••••••@github.com/a/b.git",
		"https://abc123@host/p.tgz":                            "https://••••••@host/p.tgz",
		"git+ssh://git@github.com/a/b.git":                     "git+ssh://git@github.com/a/b.git",
		"https://host/p.tgz?access_token=abc123&x=1":           "https://host/p.tgz?access_token=••••••&x=1",
		"^1.2.3": "^1.2.3",
	} {
		if got := sinCredenciales(spec); got != want {
			t.Errorf("%q: %q, se esperaba %q", spec, got, want)
		}
	}
}
