package debilitadas

import (
	"strings"
	"testing"
)

const rustAntes = `pub fn suma(a: i32, b: i32) -> i32 {
    debug_assert!(a < 100);
    a + b
}

#[cfg(test)]
mod tests {
    use super::*;

    fn comprueba<'a>(x: &'a str, y: &'a str) {
        assert_eq!(x, y);
    }

    #[test]
    fn sumas() {
        let j = r#"{"a": "}"}"#;
        assert_eq!(suma(2, 2), 4);
        assert!(matches!(suma(0, 0), 0), "cero {}", '}');
    }

    #[tokio::test]
    async fn asincrona() {
        assert_ne!(suma(1, 1), 3);
    }

    #[rstest]
    #[case(1, 2)]
    #[case::dos(2, 3)]
    #[case(3, 4)]
    fn tabla(#[case] a: i32, #[case] b: i32) {
        assert!(a < b);
    }

    #[test]
    #[should_panic(expected = "x")]
    fn explota() {
        estalla();
    }
}
`

func TestRust(t *testing.T) {
	asincrona := rustAntes[strings.Index(rustAntes, "    #[tokio::test]"):strings.Index(rustAntes, "    #[rstest]")]
	jvmPrueba(t, "src/lib.rs", rustAntes, map[string]jvmCaso{
		"borrada":               {asincrona, "", "borrada asincrona"},
		"comentario anidado":    {asincrona, "/* /* antes */\n" + asincrona + "*/\n", "borrada asincrona"},
		"sin #[test]":           {"    #[tokio::test]\n", "", "borrada asincrona"},
		"#[ignore]":             {"#[tokio::test]", "#[tokio::test]\n    #[ignore]", "saltada asincrona"},
		"ignore con motivo":     {"#[tokio::test]", "#[ignore = \"lenta\"]\n    #[tokio::test]", "saltada asincrona"},
		"cfg(any())":            {"#[tokio::test]", "#[cfg(any())]\n    #[tokio::test]", "saltada asincrona"},
		"módulo apagado":        {"#[cfg(test)]", "#[cfg(test)]\n#[cfg(any())]", "saltada sumas; saltada asincrona; saltada tabla; saltada explota"},
		"ignore en un entorno":  {"#[tokio::test]", "#[tokio::test]\n    #[cfg_attr(miri, ignore)]", ""},
		"cfg de un sistema":     {"#[tokio::test]", "#[cfg(unix)]\n    #[tokio::test]", ""},
		"return al entrar":      {"assert_ne!", "return;\n        assert_ne!", "saltada asincrona"},
		"menos":                 {"        assert_eq!(suma(2, 2), 4);\n", "", "menos sumas 2>1"},
		"assert_matches":        {`assert!(matches!(suma(0, 0), 0), "cero {}", '}');`, "assert_matches!(suma(0, 0), 0);", ""},
		"un caso menos":         {"    #[case(3, 4)]\n", "", "casos tabla 3>2"},
		"casos reordenados":     {"#[case(1, 2)]\n    #[case::dos(2, 3)]", "#[case::dos(2, 3)]\n    #[case(1, 2)]", ""},
		"sin should_panic":      {"    #[should_panic(expected = \"x\")]\n", "", "menos explota 1>0"},
		"should_panic arriba":   {"#[test]\n    #[should_panic(expected = \"x\")]", "#[should_panic(expected = \"x\")]\n    #[test]", ""},
		"renombrada":            {"fn sumas()", "fn sumas_basicas()", ""},
		"módulo renombrado":     {"mod tests {", "mod pruebas {", ""},
		"reformateada":          {"assert_eq!(suma(2, 2), 4);", "assert_eq!(\n            suma(2, 2),\n            4,\n        );", ""},
		"sacada a una función":  {"assert_ne!(suma(1, 1), 3);\n    }\n", "distinta();\n    }\n\n    fn distinta() {\n        assert_ne!(suma(1, 1), 3);\n    }\n", ""},
		"assert del código":     {"    debug_assert!(a < 100);\n", "", ""},
		"assert comentado":      {"assert_eq!(suma(2, 2), 4);", "/* /* antes */ assert_eq!(suma(2, 2), 4); */", "menos sumas 2>1"},
		"assert en una cadena":  {"let j", "let s = \"\n        assert!(x)\n        \";\n        let j", ""},
		"cadena de dos líneas":  {"let j", "let s = \"una {\n        #[ignore] dos\";\n        let j", ""},
		"cadena cruda con test": {"let j", "let s = r##\"\n#[ignore]\nfn x() {\"##;\n        let j", ""},
	})
	if got := halla(cambia("src/lib.rs", rustAntes, strings.ReplaceAll(rustAntes, "    ", "  "))); got != "" {
		t.Errorf("reindentada: %s", got)
	}
}

func TestRustMovidaYValores(t *testing.T) {
	sumas := rustAntes[strings.Index(rustAntes, "    #[test]\n    fn sumas"):strings.Index(rustAntes, "    #[tokio::test]")]
	sin := strings.Replace(rustAntes, sumas, "", 1)
	if got := halla(cambia("src/lib.rs", rustAntes, sin), cambia("tests/sumas.rs", "", "use x::suma;\n\n"+sumas)); got != "" {
		t.Errorf("movida a tests/: %s", got)
	}
	const valores = "#[rstest]\nfn v(#[values(1, 2, 3)] a: i32, #[values(4, 5)] b: i32) {\n    assert!(a < b);\n}\n"
	jvmPrueba(t, "tests/v.rs", valores, map[string]jvmCaso{
		"un valor menos": {"1, 2, 3", "1, 2", "casos v 6>4"},
	})
	if got := halla(cambia("src/a.rs", "fn f() {\n    assert!(true);\n}\n", "fn f() {}\n")); got != "" {
		t.Errorf("código sin pruebas: %s", got)
	}
}
