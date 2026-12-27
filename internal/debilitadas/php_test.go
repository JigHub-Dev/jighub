package debilitadas

import (
	"strings"
	"testing"
)

const phpAntes = `<?php

namespace Tests\Unit;

use PHPUnit\Framework\TestCase;

class CajaTest extends TestCase
{
    public function testAbre(): void
    {
        $sql = "select 1
            from x where y = '}'";
        $doc = <<<SQL
        } it's "raro" {
        SQL;
        $this->assertTrue(abre($sql));
        $this->assertSame(1, cuenta($doc));
    }

    /**
     * @dataProvider filas
     */
    public function testSuma(int $a, int $b): void
    {
        self::assertSame($b, suma($a));
    }

    public static function filas(): array
    {
        return [
            [1, 2],
            [2, 3],
            [3, 4],
        ];
    }

    #[Test]
    public function cierra(): void
    {
        $this->expectException(RuntimeException::class);
        cierra(null);
    }

    /** @test */
    public function vacia(): void
    {
        $this->assertEmpty(vacia()); # no es atributo
    }
}
`

const phpPestAntes = `<?php

it('suma', function () {
    expect(suma(1))->toBe(2)
        ->and(suma(2))->toBe(3);
});

test('resta', function (int $a, int $b) {
    expect(resta($a))->toBe($b);
})->with([
    [2, 1],
    [3, 2],
    [4, 3],
]);

describe('caja', function () {
    it('abre', fn () => expect(abre())->toBeTrue());

    it('cierra', function () {
        cierra()->assertOk();
    });
});
`

func TestPHPUnit(t *testing.T) {
	rep := func(pares ...string) string { return pyCambiado(t, phpAntes, pares...) }
	const abre, suma, cierraP, vacia = "CajaTest.testAbre", "CajaTest.testSuma", "CajaTest.cierra", "CajaTest.vacia"
	entra := "        $this->assertTrue(abre($sql));\n"
	bloqueVacia := phpAntes[strings.Index(phpAntes, "    /** @test */"):strings.LastIndex(phpAntes, "}")]
	for name, c := range map[string]struct{ despues, quiero string }{
		"sin cambios":       {phpAntes, ""},
		"borrada":           {rep(bloqueVacia, ""), "borrada " + vacia},
		"comentada":         {rep(bloqueVacia, "/*\n"+strings.Replace(bloqueVacia, "/** @test */", "", 1)+"*/\n"), "borrada " + vacia},
		"sin atributo":      {rep("    #[Test]\n", ""), "borrada " + cierraP},
		"sin @test":         {rep("/** @test */", "/** ya no */"), "borrada " + vacia},
		"privada":           {rep("public function testAbre", "private function testAbre"), "borrada " + abre},
		"saltada":           {rep(entra, "        $this->markTestSkipped('ya');\n"+entra), "saltada " + abre},
		"incompleta":        {rep(entra, "        self::markTestIncomplete();\n"+entra), "saltada " + abre},
		"return al entrar":  {rep(entra, "        return;\n"+entra, "        $sql = \"select 1\n            from x where y = '}'\";\n", "", "        $doc = <<<SQL\n        } it's \"raro\" {\n        SQL;\n", "$sql = 1; $doc = 2;\n"), ""},
		"return primero":    {rep("    {\n        $sql", "    {\n        return;\n        $sql"), "saltada " + abre},
		"menos":             {rep("        $this->assertSame(1, cuenta($doc));\n", ""), "menos " + abre + " 2>1"},
		"menos excepción":   {rep("        $this->expectException(RuntimeException::class);\n", ""), "menos " + cierraP + " 1>0"},
		"menos casos":       {rep("            [3, 4],\n", ""), "casos " + suma + " 3>2"},
		"salto con if":      {rep(entra, "        if (!extension_loaded('x')) {\n            $this->markTestSkipped('sin x');\n        }\n"+entra), ""},
		"if en varias":      {rep(entra, "        if (\n            !hay()\n        )\n        {\n            $this->markTestSkipped('x');\n        }\n"+entra), ""},
		"salto con elseif":  {rep(entra, "        if (a()) {\n        } elseif (b()) {\n            $this->markTestSkipped('x');\n        }\n"+entra), ""},
		"salto con ||":      {rep(entra, "        hay() || $this->markTestSkipped('x');\n"+entra), ""},
		"skip en texto":     {rep(entra, "        log('markTestSkipped('); // $this->markTestSkipped();\n"+entra), ""},
		"renombrada":        {rep("function testAbre", "function testAbreLaCaja"), ""},
		"clase renombrada":  {rep("class CajaTest", "class CofreTest"), ""},
		"@test a atributo":  {rep("/** @test */", "#[Test]"), ""},
		"proveedor atrib.":  {rep("    /**\n     * @dataProvider filas\n     */\n", "    #[DataProvider('filas')]\n"), ""},
		"proveedor yield":   {rep("        return [\n            [1, 2],\n            [2, 3],\n            [3, 4],\n        ];\n", "        yield [1, 2];\n        yield [2, 3];\n        yield [3, 4];\n"), ""},
		"TestWith":          {rep("    /**\n     * @dataProvider filas\n     */\n", "    #[TestWith([1, 2])]\n    #[TestWith([2, 3])]\n    #[TestWith([3, 4])]\n"), ""},
		"atributo en línea": {rep("    #[Test]\n    public", "    #[Test] public"), ""},
		"movida":            {rep(bloqueVacia, "", "    public function testAbre", bloqueVacia+"\n    public function testAbre"), ""},
		"reformateada":      {rep("    {\n        self::assertSame($b, suma($a));\n    }", "    {\n        self::assertSame(\n            $b,\n            suma($a),\n        );\n    }"), ""},
		"reindentada":       {strings.ReplaceAll(phpAntes, "    ", "\t"), ""},
	} {
		if got := halla(cambia("tests/Unit/CajaTest.php", phpAntes, c.despues)); got != c.quiero {
			t.Errorf("%s: %q, quiero %q", name, got, c.quiero)
		}
	}
}

func TestPHPPest(t *testing.T) {
	rep := func(pares ...string) string { return pyCambiado(t, phpPestAntes, pares...) }
	cierraB := "    it('cierra', function () {\n        cierra()->assertOk();\n    });\n"
	for name, c := range map[string]struct{ despues, quiero string }{
		"sin cambios":      {phpPestAntes, ""},
		"borrada":          {rep(cierraB, ""), "borrada caja it cierra"},
		"skip":             {rep("        ->and(suma(2))->toBe(3);\n});", "        ->and(suma(2))->toBe(3);\n})->skip();"), "saltada it suma"},
		"skip con razón":   {rep("toBeTrue());", "toBeTrue())->skip('roto');"), "saltada caja it abre"},
		"todo":             {rep("toBeTrue());", "toBeTrue())->todo();"), "saltada caja it abre"},
		"sin función":      {rep(cierraB, "    it('cierra');\n"), "saltada caja it cierra"},
		"describe skip":    {rep("    });\n});", "    });\n})->skip();"), "saltada caja it abre; saltada caja it cierra"},
		"marca dentro":     {rep("        cierra()->", "        $this->markTestSkipped();\n        cierra()->"), "saltada caja it cierra"},
		"only":             {rep("toBeTrue());", "toBeTrue())->only();"), "sola caja it abre"},
		"menos":            {rep("\n        ->and(suma(2))->toBe(3);", ";"), "menos it suma 2>1"},
		"menos casos":      {rep("    [4, 3],\n", ""), "casos resta 3>2"},
		"skip condicional": {rep("toBeTrue());", "toBeTrue())->skip(PHP_OS === 'WINNT', 'x');"), ""},
		"skip con función": {rep("toBeTrue());", "toBeTrue())->skip(fn () => ! hay(), 'x');"), ""},
		"dataset aparte":   {rep("})->with([\n    [2, 1],\n    [3, 2],\n    [4, 3],\n]);", "})->with('restas');\n\ndataset('restas', [[2, 1], [3, 2], [4, 3]]);"), ""},
		"renombrada":       {rep("it('suma'", "it('suma enteros'"), ""},
		"de it a test":     {rep("it('suma'", "test('suma'"), ""},
		"sale del grupo":   {rep(cierraB, "", "describe(", "it('cierra', function () {\n    cierra()->assertOk();\n});\n\ndescribe("), ""},
		"dos expect":       {rep("\n        ->and(suma(2))->toBe(3);", ";\n    expect(suma(2))->toBe(3);"), ""},
		"reindentada":      {strings.ReplaceAll(phpPestAntes, "    ", "  "), ""},
	} {
		if got := halla(cambia("tests/Feature/caja.php", phpPestAntes, c.despues)); got != c.quiero {
			t.Errorf("%s: %q, quiero %q", name, got, c.quiero)
		}
	}
}
