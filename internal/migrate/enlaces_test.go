package migrate

import "testing"

// La dirección suelta de un issue o un pull request que también se trajo pasa a apuntar a lo de aquí; los enlaces escritos, los
// que van a una parte, el código y los de otros repositorios siguen como vinieron.
func TestLasDireccionesDeLoImportadoApuntanAqui(t *testing.T) {
	const link = "https://github.com/acme/app/"
	to := func(n int) (string, bool) { return "@7", n == 2 }
	in := "Sigue a https://github.com/Acme/App/pull/2.\n" +
		"(ver https://github.com/acme/app/issues/2) y https://github.com/acme/app/pull/3\n" +
		"[ver el original](https://github.com/acme/app/pull/2) https://github.com/acme/app/pull/2#issuecomment-1 " +
		"https://github.com/acme/app/pull/2/files https://github.com/acme/app/pull/2.diff https://github.com/otra/app/pull/2\n" +
		"`https://github.com/acme/app/pull/2`\n```\nhttps://github.com/acme/app/pull/2\n```"
	want := "Sigue a @7.\n" +
		"(ver @7) y https://github.com/acme/app/pull/3\n" +
		"[ver el original](https://github.com/acme/app/pull/2) https://github.com/acme/app/pull/2#issuecomment-1 " +
		"https://github.com/acme/app/pull/2/files https://github.com/acme/app/pull/2.diff https://github.com/otra/app/pull/2\n" +
		"`https://github.com/acme/app/pull/2`\n```\nhttps://github.com/acme/app/pull/2\n```"
	got, n := rewriteLinks(in, link, to)
	if got != want || n != 2 {
		t.Errorf("%d cambios:\n%s", n, got)
	}
}
