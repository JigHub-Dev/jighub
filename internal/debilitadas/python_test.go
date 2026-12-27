package debilitadas

import (
	"strings"
	"testing"
)

const pyAntes = `import pytest
import unittest


def test_suma():
    """Suma dos."""
    got = suma(2, 2)
    assert got == 4
    assert suma(0, 0) == 0, "cero # no es comentario"


@pytest.mark.parametrize("a,b,quiero", [
    (3, 1, 2),
    (1, 1, 0),
    (5, 2, 3),
])
def test_resta(a, b, quiero):
    assert resta(a, b) == quiero


class TestCaja(unittest.TestCase):
    def test_abre(self):
        sql = """
select 1
"""
        self.assertEqual(abre(sql), 1)
        with self.assertRaises(ValueError):
            abre(None)

    def test_cierra(self):
        m = Mock()
        cierra(m)
        m.close.assert_called_once()
`

// pyCambiado aplica un reemplazo a pyAntes y falla si el texto no está.
func pyCambiado(t *testing.T, base string, pares ...string) string {
	t.Helper()
	for i := 0; i < len(pares); i += 2 {
		if !strings.Contains(base, pares[i]) {
			t.Fatalf("no está %q", pares[i])
		}
		base = strings.Replace(base, pares[i], pares[i+1], 1)
	}
	return base
}

func TestPythonAvisos(t *testing.T) {
	const todas = "saltada test_suma; saltada test_resta; saltada TestCaja.test_abre; saltada TestCaja.test_cierra"
	const caja = "saltada TestCaja.test_abre; saltada TestCaja.test_cierra"
	rep := func(pares ...string) string { return pyCambiado(t, pyAntes, pares...) }
	entra := "    got = suma(2, 2)"
	resta := pyAntes[strings.Index(pyAntes, "@pytest.mark.parametrize"):strings.Index(pyAntes, "class TestCaja")]
	for name, c := range map[string]struct{ despues, quiero string }{
		"sin cambios":      {pyAntes, ""},
		"borrada":          {rep(resta, ""), "borrada test_resta"},
		"comentada":        {rep("    def test_cierra(self):\n        m = Mock()\n        cierra(m)\n        m.close.assert_called_once()\n", "#    def test_cierra(self):\n"), "borrada TestCaja.test_cierra"},
		"sin el prefijo":   {rep("def test_cierra(", "def _test_cierra("), "borrada TestCaja.test_cierra"},
		"skip":             {rep("def test_suma", "@pytest.mark.skip\ndef test_suma"), "saltada test_suma"},
		"skip con razón":   {rep("def test_suma", "@pytest.mark.skip(reason=\"ya\")\ndef test_suma"), "saltada test_suma"},
		"unittest.skip":    {rep("    def test_abre", "    @unittest.skip(\"ya\")\n    def test_abre"), "saltada TestCaja.test_abre"},
		"skip importado":   {rep("import unittest\n", "import unittest\nfrom unittest import skip\n", "    def test_abre", "    @skip(\"ya\")\n    def test_abre"), "saltada TestCaja.test_abre"},
		"skip de clase":    {rep("class TestCaja", "@unittest.skip(\"ya\")\nclass TestCaja"), caja},
		"marca de clase":   {rep("class TestCaja(unittest.TestCase):\n", "class TestCaja(unittest.TestCase):\n    pytestmark = pytest.mark.skip\n\n"), caja},
		"marca de módulo":  {rep("import unittest\n", "import unittest\n\npytestmark = [pytest.mark.skip(reason=\"ya\")]\n"), todas},
		"salto de módulo":  {rep("import unittest\n", "import unittest\npytest.skip(\"ya\", allow_module_level=True)\n"), todas},
		"pytest.skip":      {rep(entra, "    pytest.skip(\"luego\")\n"+entra), "saltada test_suma"},
		"skipTest":         {rep("        m = Mock()", "        self.skipTest(\"ya\")\n        m = Mock()"), "saltada TestCaja.test_cierra"},
		"raise SkipTest":   {rep("        m = Mock()", "        raise unittest.SkipTest(\"ya\")\n        m = Mock()"), "saltada TestCaja.test_cierra"},
		"return al entrar": {rep(entra, "    return\n"+entra), "saltada test_suma"},
		"skipif": {rep("def test_suma", "@pytest.mark.skipif(sys.platform == \"win32\", reason=\"x\")\ndef test_suma",
			"    def test_abre", "    @unittest.skipIf(WIN, \"x\")\n    @unittest.skipUnless(LINUX, \"y\")\n    def test_abre"), ""},
		"marca condicional":    {rep("import unittest\n", "import unittest\npytestmark = pytest.mark.skip if WIN else []\n"), ""},
		"salto con if":         {rep(entra, "    if not hay():\n        pytest.skip(\"sin eso\")\n"+entra), ""},
		"salto if varias":      {rep(entra, "    if (a and\n            b):\n        pytest.skip(\"x\")\n"+entra), ""},
		"salto en except":      {rep(entra, "    try:\n        import eso\n    except ImportError:\n        pytest.skip(\"sin eso\")\n"+entra), ""},
		"salto en una línea":   {rep(entra, "    if not hay(): pytest.skip(\"sin eso\")\n"+entra), ""},
		"salto tras return":    {rep(entra, "    if hay():\n        return\n    pytest.skip(\"sin eso\")\n"+entra), ""},
		"return en un if":      {rep(entra, "    if not hay():\n        return\n"+entra), ""},
		"skip en un texto":     {rep(entra, "    log(\"pytest.skip()\")  # pytest.skip()\n"+entra), ""},
		"menos":                {rep("    assert suma(0, 0) == 0, \"cero # no es comentario\"\n", ""), "menos test_suma 2>1"},
		"menos raises":         {rep("        with self.assertRaises(ValueError):\n            abre(None)\n", ""), "menos TestCaja.test_abre 2>1"},
		"menos mock":           {rep("m.close.assert_called_once()", "pass"), "menos TestCaja.test_cierra 1>0"},
		"menos casos":          {rep("    (5, 2, 3),\n", ""), "casos test_resta 3>2"},
		"caso comentado":       {rep("    (5, 2, 3),\n", "    # (5, 2, 3),\n"), "casos test_resta 3>2"},
		"más casos":            {rep("    (5, 2, 3),\n", "    (5, 2, 3),\n    (9, 9, 0),\n"), ""},
		"filas a una variable": {rep("[\n    (3, 1, 2),\n    (1, 1, 0),\n    (5, 2, 3),\n])", "FILAS)", "@pytest.mark.parametrize", "FILAS = [(3, 1, 2), (1, 1, 0), (5, 2, 3)]\n\n\n"+"@pytest.mark.parametrize"), ""},
		"renombrada":           {rep("def test_suma(", "def test_suma_enteros("), ""},
		"clase renombrada":     {rep("class TestCaja", "class TestCofre"), ""},
		"movida de sitio":      {rep(resta, "") + "\n\n" + resta, ""},
		"reformateada":         {rep("    assert got == 4\n", "    assert (\n        got\n== 4\n    )\n", "def test_resta(a, b, quiero):", "def test_resta(\n    a,\n    b,\n    quiero,\n):"), ""},
		"reindentada":          {strings.ReplaceAll(pyAntes, "    ", "  "), ""},
		"sacada a una función": {rep("    got = suma(2, 2)\n    assert got == 4\n    assert suma(0, 0) == 0, \"cero # no es comentario\"\n", "    comprueba(suma(2, 2), suma(0, 0))\n\n\ndef comprueba(x, y):\n    assert x == 4\n    assert y == 0\n"), ""},
		"assert por assert":    {rep("self.assertEqual(abre(sql), 1)", "assert abre(sql) == 1", "with self.assertRaises(ValueError):", "with pytest.raises(ValueError):"), ""},
	} {
		if got := halla(cambia("tests/caja.py", pyAntes, c.despues)); got != c.quiero {
			t.Errorf("%s: %q, quiero %q", name, got, c.quiero)
		}
	}
}

func TestPythonRutas(t *testing.T) {
	for p, quiero := range map[string]bool{
		"test_x.py": true, "a/x_test.py": true, "tests/a/x.py": true, "app/tests.py": true,
		"x.py": false, "tests/conftest.py": false, "contest_x.py": false, "latest.py": false,
	} {
		if Mira(p) != quiero {
			t.Errorf("%s: %v, quiero %v", p, !quiero, quiero)
		}
	}
}
