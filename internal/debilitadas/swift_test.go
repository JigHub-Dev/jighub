package debilitadas

import (
	"strings"
	"testing"
)

const swiftAntes = `import XCTest
@testable import App

final class CalcTests: XCTestCase {
    func testSuma() {
        let r = suma(2, 2)
        XCTAssertEqual(r, 4, "suma \(nombres["}"]) {")
        XCTAssertTrue(r > 0)
    }

    func testResta() throws {
        XCTAssertEqual(resta(3, 1), 2)
    }
}
`

const swiftNuevo = `import Testing

@Suite struct Tabla {
    static let filas = [(1, 1), (2, 3), (4, 4)]

    @Test("suma de pares", arguments: [(1, 1), (2, 3), (4, 4)])
    func pares(a: Int, b: Int) {
        let j = """
        { "a": 1
        """
        #expect(suma(a, b) == a + b)
    }

    @Test func nada() throws {
        let v = try #require(valor())
        #expect(v == 1)
    }
}
`

func TestSwiftXCTest(t *testing.T) {
	resta := swiftAntes[strings.Index(swiftAntes, "    func testResta"):strings.LastIndex(swiftAntes, "}")]
	jvmPrueba(t, "Tests/AppTests/CalcTests.swift", swiftAntes, map[string]jvmCaso{
		"borrada":            {resta, "", "borrada testResta"},
		"comentario anidado": {resta, "/* /* a */\n" + resta + "*/\n", "borrada testResta"},
		"sin el test":        {"func testResta", "func desactivada_testResta", "borrada testResta"},
		"XCTSkip":            {"let r", "throw XCTSkip(\"roto\")\n        let r", "saltada testSuma"},
		"XCTSkipIf true":     {"let r", "try XCTSkipIf(true)\n        let r", "saltada testSuma"},
		"XCTSkipUnless no":   {"let r", "try XCTSkipUnless(false, \"x\")\n        let r", "saltada testSuma"},
		"XCTSkipIf algo":     {"let r", "try XCTSkipIf(sinRed)\n        let r", ""},
		"guard":              {"let r", "guard hayRed else { throw XCTSkip(\"x\") }\n        let r", ""},
		"setUp que salta": {"    func testSuma", "    override func setUpWithError() throws {\n        throw XCTSkip(\"x\")\n    }\n\n    func testSuma",
			"saltada testSuma; saltada testResta"},
		"menos":                {"        XCTAssertTrue(r > 0)\n", "", "menos testSuma 2>1"},
		"renombrada":           {"func testResta", "func testRestaEnteros", ""},
		"otra clase":           {"class CalcTests", "class CalculadoraTests", ""},
		"reformateada":         {"XCTAssertEqual(resta(3, 1), 2)", "XCTAssertEqual(\n            resta(3, 1),\n            2\n        )", ""},
		"a swift-testing":      {"func testResta() throws {\n        XCTAssertEqual(resta(3, 1), 2)", "@Test func testResta() throws {\n        #expect(resta(3, 1) == 2)", ""},
		"expectation no es":    {"let r", "let e = expectation(description: \"x\")\n        let r", ""},
		"sacada a una función": {"XCTAssertEqual(resta(3, 1), 2)\n    }\n", "mira()\n    }\n\n    private func mira() {\n        XCTAssertEqual(resta(3, 1), 2)\n    }\n", ""},
	})
}

func TestSwiftTesting(t *testing.T) {
	nada := swiftNuevo[strings.Index(swiftNuevo, "    @Test func nada"):strings.LastIndex(swiftNuevo, "}")]
	const lista = "arguments: [(1, 1), (2, 3), (4, 4)]"
	jvmPrueba(t, "Tests/AppTests/TablaTests.swift", swiftNuevo, map[string]jvmCaso{
		"borrada":          {nada, "", "borrada nada"},
		"sin @Test":        {"@Test func nada", "func nada", "borrada nada"},
		"disabled":         {"@Test func", "@Test(.disabled(\"roto\")) func", "saltada nada"},
		"disabled vacío":   {"@Test func", "@Test(.disabled())\n    func", "saltada nada"},
		"disabled si":      {"@Test func", "@Test(.disabled(if: sinRed)) func", ""},
		"disabled cierre":  {"@Test func", "@Test(.disabled(\"x\") { await caido() }) func", ""},
		"enabled si":       {"@Test func", "@Test(.enabled(if: hayRed)) func", ""},
		"suite apagada":    {"@Suite struct", "@Suite(.disabled(\"x\")) struct", "saltada pares; saltada nada"},
		"menos":            {"        #expect(v == 1)\n", "", "menos nada 2>1"},
		"un caso menos":    {lista, "arguments: [(1, 1), (2, 3)]", "casos pares 3>2"},
		"lista con nombre": {lista, "arguments: filas", ""},
		"lista de fuera":   {lista, "arguments: Caso.allCases", ""},
		"zip de fuera":     {lista, "arguments: zip(Caso.allCases, [1, 2])", ""},
		"rango":            {lista, "arguments: 0..<2", "casos pares 3>2"},
		"dos listas":       {lista, "arguments: [1, 2], [3, 4]", ""},
		"renombrada":       {"func nada", "func elValor", ""},
	})
	fuera := strings.Replace(swiftNuevo, lista, "arguments: Caso.allCases", 1)
	if got := halla(cambia("Tests/AppTests/TablaTests.swift", fuera, swiftNuevo)); got != "" {
		t.Errorf("de una lista de fuera a una escrita: %s", got)
	}
	if got := halla(cambia("Tests/AppTests/TablaTests.swift", swiftNuevo, strings.ReplaceAll(swiftNuevo, "    ", "  "))); got != "" {
		t.Errorf("reindentada: %s", got)
	}
}
