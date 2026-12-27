package debilitadas

import (
	"strings"
	"testing"
)

const csharpAntes = `using Xunit;

namespace App.Tests;

public class CalcTests
{
    [Fact]
    public void Suma()
    {
        var r = Calc.Suma(2, 2);
        Assert.Equal(4, r);
        Assert.True(r > 0, @"ruta C:\x\");
    }

    [Theory]
    [InlineData(1, 1, 2)]
    [InlineData(2, 3, 5)]
    [InlineData(4, 4, 8)]
    public async Task Tabla(int a, int b, int w)
    {
        var nombre = $"{mapa["}"]} {a}";
        (await Calc.SumaAsync(a, b)).Should().Be(w);
    }
}
`

func TestCSharpXunit(t *testing.T) {
	tabla := csharpAntes[strings.Index(csharpAntes, "    [Theory]"):strings.LastIndex(csharpAntes, "}")]
	jvmPrueba(t, "App.Tests/CalcTests.cs", csharpAntes, map[string]jvmCaso{
		"borrada":         {tabla, "", "borrada Tabla"},
		"comentada":       {tabla, "/*\n" + tabla + "*/\n", "borrada Tabla"},
		"#if false":       {tabla, "#if false\n" + tabla + "#endif\n", "borrada Tabla"},
		"#if de algo":     {tabla, "#if NET8_0\n" + tabla + "#endif\n", ""},
		"sin [Fact]":      {"    [Fact]\n", "", "borrada Suma"},
		"Skip":            {"[Fact]", `[Fact(Skip = "roto")]`, "saltada Suma"},
		"Skip de teoría":  {"[Theory]", `[Theory(Skip = SkipReasons.Lenta)]`, "saltada Tabla"},
		"Skip nulo":       {"[Fact]", "[Fact(Skip = null)]", ""},
		"Assert.Skip":     {"var r", "Assert.Skip(\"roto\");\n        var r", "saltada Suma"},
		"Skip si algo":    {"var r", "if (!HayRed)\n            Assert.Skip(\"sin red\");\n        var r", ""},
		"una fila menos":  {"    [InlineData(4, 4, 8)]\n", "", "casos Tabla 3>2"},
		"fila saltada":    {"[InlineData(4, 4, 8)]", `[InlineData(4, 4, 8, Skip = "x")]`, "casos Tabla 3>2"},
		"filas juntas":    {"[InlineData(1, 1, 2)]\n    [InlineData(2, 3, 5)]", "[InlineData(1, 1, 2), InlineData(2, 3, 5)]", ""},
		"filas de fuera":  {"[InlineData(1, 1, 2)]\n    [InlineData(2, 3, 5)]\n    [InlineData(4, 4, 8)]", "[MemberData(nameof(Filas))]", ""},
		"menos":           {"        Assert.Equal(4, r);\n", "", "menos Suma 2>1"},
		"menos fluida":    {".Should().Be(w)", "", "menos Tabla 1>0"},
		"renombrada":      {"void Suma()", "void SumaDeDos()", ""},
		"otra clase":      {"class CalcTests", "class CalculadoraTests", ""},
		"con otro rasgo":  {"[Fact]", `[Xunit.Fact, Trait("tipo", "unidad")]`, ""},
		"reformateada":    {"Assert.Equal(4, r);", "Assert.Equal(\n            4,\n            r);", ""},
		"agrupadas":       {"Assert.Equal(4, r);", "Assert.Multiple(() =>\n        {\n            Assert.Equal(4, r);\n        });", ""},
		"a una expresión": {"public void Suma()\n    {\n        var r = Calc.Suma(2, 2);\n        Assert.Equal(4, r);\n        Assert.True(r > 0, @\"ruta C:\\x\\\");\n    }", "public void Suma() => Comprobar(Calc.Suma(2, 2));\n\n    static void Comprobar(int r)\n    {\n        Assert.Equal(4, r);\n        Assert.True(r > 0);\n    }", ""},
	})
	if got := halla(cambia("App.Tests/CalcTests.cs", csharpAntes, strings.ReplaceAll(csharpAntes, "    ", "\t"))); got != "" {
		t.Errorf("reindentada: %s", got)
	}
}

func TestCSharpNUnitYMSTest(t *testing.T) {
	const nunit = `[TestFixture]
public class Pruebas
{
    [TestCase(1)]
    [TestCase(2)]
    public void Filas(int n)
    {
        Assert.That(n, Is.Positive);
    }

    [Test]
    public void Sola()
    {
        mock.Verify(m => m.Lee(), Times.Once);
    }

    [TestMethod]
    public void Ms()
    {
        Assert.IsTrue(true);
    }
}
`
	jvmPrueba(t, "Pruebas.cs", nunit, map[string]jvmCaso{
		"[Ignore]":      {"[Test]", `[Test, Ignore("x")]`, "saltada Sola"},
		"[Explicit]":    {"[TestMethod]", "[TestMethod]\n    [Explicit]", "saltada Ms"},
		"clase apagada": {"[TestFixture]", "[TestFixture]\n[Ignore(\"x\")]", "saltada Filas; saltada Sola; saltada Ms"},
		"Inconclusive":  {"Assert.IsTrue(true);", "Assert.Inconclusive();\n        Assert.IsTrue(true);", "saltada Ms"},
		"fila ignorada": {"[TestCase(2)]", `[TestCase(2, Ignore = "x")]`, "casos Filas 2>1"},
		"sin verificar": {"mock.Verify(m => m.Lee(), Times.Once);", "", "menos Sola 1>0"},
		"fuente aparte": {"[TestCase(1)]\n    [TestCase(2)]", "[TestCaseSource(nameof(N))]", ""},
	})
}

func TestCSharpCodigo(t *testing.T) {
	const antes = `class Calc
{
    public int Suma(int a, int b)
    {
        Debug.Assert(a > 0);
        return a + b;
    }
}
`
	const prueba = "class T\n{\n    [Fact]\n    public void Usa()\n    {\n        var r = c.Suma(1, 2);\n        Assert.Equal(3, r);\n    }\n}\n"
	despues := strings.Replace(antes, "        Debug.Assert(a > 0);\n", "", 1)
	if got := halla(cambia("src/Calc.cs", antes, despues), cambia("t/TTests.cs", prueba, prueba+"\n")); got != "" {
		t.Errorf("quitar un assert del código: %s", got)
	}
}
