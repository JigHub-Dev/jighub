package debilitadas

import (
	"strings"
	"testing"
)

const jvmAntes = `package x;

import org.junit.jupiter.api.*;

class CalcTest {
    @Test
    void suma() {
        int r = calc.suma(2, 2);
        assertEquals(4, r, "suma de { dos");
        assertTrue(r > 0);
    }

    @ParameterizedTest
    @CsvSource({
        "1, 1, 2",
        "2, 3, 5",
        "4, 4, 8"
    })
    void tabla(int a, int b, int w) {
        assertEquals(w, calc.suma(a, b));
    }
}
`

const jvmRutaPrueba = "src/test/java/x/CalcTest.java"

// jvmCaso es el texto de antes con un reemplazo, y lo que tiene que avisar.
type jvmCaso struct{ viejo, nuevo, quiero string }

func jvmPrueba(t *testing.T, ruta, antes string, casos map[string]jvmCaso) {
	t.Helper()
	if got := halla(cambia(ruta, antes, antes)); got != "" {
		t.Errorf("sin tocar nada avisa: %s", got)
	}
	for name, c := range casos {
		if !strings.Contains(antes, c.viejo) {
			t.Errorf("%s: no está %q", name, c.viejo)
			continue
		}
		if got := halla(cambia(ruta, antes, strings.Replace(antes, c.viejo, c.nuevo, 1))); got != c.quiero {
			t.Errorf("%s: %q, quiero %q", name, got, c.quiero)
		}
	}
}

func TestJVMJava(t *testing.T) {
	tabla := jvmAntes[strings.Index(jvmAntes, "    @ParameterizedTest"):strings.LastIndex(jvmAntes, "}")]
	jvmPrueba(t, jvmRutaPrueba, jvmAntes, map[string]jvmCaso{
		"borrada":            {tabla, "", "borrada tabla"},
		"comentada":          {tabla, "/*\n" + tabla + "*/\n", "borrada tabla"},
		"sin @Test":          {"    @Test\n", "", "borrada suma"},
		"@Disabled":          {"@Test\n", "@Test\n    @Disabled(\"luego\")\n", "saltada suma"},
		"@Ignore completo":   {"@Test\n", "@org.junit.Ignore\n    @org.junit.jupiter.api.Test\n", "saltada suma"},
		"clase apagada":      {"class CalcTest", "@Disabled\nclass CalcTest", "saltada suma; saltada tabla"},
		"solo en un sistema": {"@Test\n", "@Test\n    @DisabledOnOs(OS.WINDOWS)\n", ""},
		"con condición":      {"@Test\n", "@Test\n    @DisabledIf(\"lento\")\n", ""},
		"enabled=false":      {"@Test\n", "@Test(enabled = false)\n", "saltada suma"},
		"assume falso":       {"int r", "assumeTrue(false);\n        int r", "saltada suma"},
		"assume con motivo":  {"int r", "Assumptions.assumeFalse(true, \"roto\");\n        int r", "saltada suma"},
		"assume de algo":     {"int r", "assumeTrue(hayRed());\n        int r", ""},
		"assume dentro if":   {"int r", "if (lento) {\n            assumeTrue(false);\n        }\n        int r", ""},
		"if sin llaves":      {"int r", "if (lento)\n            assumeTrue(false);\n        int r", ""},
		"return al entrar":   {"int r", "return;\n        // int r", "saltada suma"},
		"menos":              {"        assertTrue(r > 0);\n", "", "menos suma 2>1"},
		"assert comentado":   {"assertTrue(r > 0);", "// assertTrue(r > 0);", "menos suma 2>1"},
		"menos casos":        {",\n        \"4, 4, 8\"", "", "casos tabla 3>2"},
		"más casos":          {"\"4, 4, 8\"", "\"4, 4, 8\",\n        \"5, 5, 10\"", ""},
		"casos en una línea": {"{\n        \"1, 1, 2\",\n        \"2, 3, 5\",\n        \"4, 4, 8\"\n    }", `{"1, 1, 2", "2, 3, 5", "4, 4, 8"}`, ""},
		"bloque de texto":    {"{\n        \"1, 1, 2\",\n        \"2, 3, 5\",\n        \"4, 4, 8\"\n    }", "textBlock = \"\"\"\n        1, 1, 2\n        2, 3, 5\n        \"\"\"", "casos tabla 3>2"},
		"casos de un método": {"@CsvSource({\n        \"1, 1, 2\",\n        \"2, 3, 5\",\n        \"4, 4, 8\"\n    })", `@MethodSource("filas")`, ""},
		"clase renombrada":   {"class CalcTest", "class CalculadoraTest", ""},
		"renombrada":         {"void suma()", "void sumaDeDos()", ""},
		"a una clase @Nested": {"    @Test\n    void suma() {\n        int r = calc.suma(2, 2);\n        assertEquals(4, r, \"suma de { dos\");\n        assertTrue(r > 0);\n    }\n",
			"    @Nested\n    class Sumas {\n        @Test\n        void suma() {\n            int r = calc.suma(2, 2);\n            assertEquals(4, r, \"suma de { dos\");\n            assertTrue(r > 0);\n        }\n    }\n", ""},
		"reformateada": {"assertEquals(4, r, \"suma de { dos\");", "assertEquals(\n            4,\n            r,\n            \"suma de { dos\"\n        );", ""},
		"agrupadas":    {"assertEquals(4, r, \"suma de { dos\");\n        assertTrue(r > 0);", "assertAll(\n            () -> assertEquals(4, r),\n            () -> assertTrue(r > 0));", ""},
		"sacadas a una función": {"        assertEquals(4, r, \"suma de { dos\");\n        assertTrue(r > 0);\n    }\n",
			"        comprobar(r);\n    }\n\n    private void comprobar(int r) {\n        assertEquals(4, r, \"suma de { dos\");\n        assertTrue(r > 0);\n    }\n", ""},
	})
	if got := halla(cambia(jvmRutaPrueba, jvmAntes, strings.ReplaceAll(jvmAntes, "    ", "\t"))); got != "" {
		t.Errorf("reindentada: %s", got)
	}
	sin := strings.Replace(jvmAntes, tabla, "", 1)
	movida := "class TablaTest {\n" + tabla + "}\n"
	if got := halla(cambia(jvmRutaPrueba, jvmAntes, sin), cambia("src/test/java/x/TablaTest.java", "", movida)); got != "" {
		t.Errorf("movida: %s", got)
	}
}

func TestJVMAnotaciones(t *testing.T) {
	const antes = `class ATest {
    @ParameterizedTest
    @NullSource
    @ValueSource(strings = {"a", "b", "c"})
    void valores(String s) {
        assertNotNull(s);
    }
}
`
	jvmPrueba(t, "ATest.java", antes, map[string]jvmCaso{
		"un valor menos": {`, "c"`, "", "casos valores 4>3"},
		"sin el null":    {"    @NullSource\n", "", "casos valores 4>3"},
		"de un método":   {`@ValueSource(strings = {"a", "b", "c"})`, `@MethodSource("x")`, ""},
		"otro orden":     {"    @NullSource\n    @ValueSource(strings = {\"a\", \"b\", \"c\"})\n", "    @ValueSource(strings = {\"a\", \"b\", \"c\"})\n    @NullSource\n", ""},
	})
	const ng = `@Test
public class NgTest {
    public NgTest() {
        super();
    }

    public void uno() {
        Assert.assertEquals(1, uno.valor());
    }
}
`
	jvmPrueba(t, "NgTest.java", ng, map[string]jvmCaso{
		"clase apagada": {"@Test\n", "@Test(enabled = false)\n", "saltada uno"},
		"por método": {"@Test\npublic class NgTest {\n    public NgTest() {\n        super();\n    }\n\n    public void",
			"public class NgTest {\n    public NgTest() {\n        super();\n    }\n\n    @Test\n    public void", ""},
		"sin comprobar": {"Assert.assertEquals(1, uno.valor());", "uno.valor();", "menos uno 1>0"},
	})
}

var jvmKotlin = strings.ReplaceAll(`package x

class CalcTest {
    @Test
    fun ~suma de dos (doesn't break)~() {
        val r = calc.suma(2, 2)
        assertEquals(4, r, "vale ${mapa["}"]}")
        assertTrue(r > 0)
    }

    @Test
    fun corutina() = runTest {
        val x = carga()
        x shouldBe 1
        verify(exactly = 1) { repo.lee() }
    }

    @Test
    fun corta() = assertEquals(1, uno())
}
`, "~", "`")

func TestJVMKotlin(t *testing.T) {
	corutina := jvmKotlin[strings.Index(jvmKotlin, "    @Test\n    fun corutina"):strings.Index(jvmKotlin, "    @Test\n    fun corta")]
	jvmPrueba(t, "src/test/kotlin/CalcTest.kt", jvmKotlin, map[string]jvmCaso{
		"borrada":            {corutina, "", "borrada corutina"},
		"comentario anidado": {corutina, "/* /* antes */\n" + corutina + "*/\n", "borrada corutina"},
		"@Ignore":            {"@Test\n    fun corutina", "@Ignore\n    @Test\n    fun corutina", "saltada corutina"},
		"menos":              {"        assertTrue(r > 0)\n", "", "menos suma de dos (doesn't break) 2>1"},
		"assert comentado":   {"assertTrue(r > 0)", "/* /* antes */ assertTrue(r > 0) */", "menos suma de dos (doesn't break) 2>1"},
		"menos en corutina":  {"        x shouldBe 1\n", "", "menos corutina 2>1"},
		"expresión vacía":    {"= assertEquals(1, uno())", "= Unit", "menos corta 1>0"},
		"expresión a bloque": {"= assertEquals(1, uno())", "{\n        assertEquals(1, uno())\n    }", ""},
		"renombrada":         {"fun corutina()", "fun `lee una vez`()", ""},
		"ayuda local":        {"        assertTrue(r > 0)\n", "        fun positivo(v: Int) {\n            assertTrue(v > 0)\n        }\n        positivo(r)\n", ""},
	})
	java := "class CalcTest {\n    @Test\n    void corta() {\n        assertEquals(1, uno());\n    }\n}\n"
	kotlin := "class CalcTest {\n    @Test\n    fun corta() {\n        assertEquals(1, uno())\n    }\n}\n"
	if got := halla(cambia("src/test/java/CalcTest.java", java, ""), cambia("src/test/kotlin/CalcTest.kt", "", kotlin)); got != "" {
		t.Errorf("de Java a Kotlin: %s", got)
	}
}
