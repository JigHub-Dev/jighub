use std::sync::OnceLock;

use tree_sitter::{Language, Query};

/// A supported language. `Header` is a `.h` file: C or C++, decided by content.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
pub enum Lang {
    Rust,
    Go,
    C,
    Cpp,
    Header,
    Python,
    JavaScript,
    TypeScript,
    Tsx,
    Java,
    CSharp,
    Ruby,
    Php,
    Bash,
    Lua,
    Zig,
    Kotlin,
    Swift,
    Templ,
}

const GRAMMARS: usize = 19;

impl Lang {
    /// Guesses the language from the file name, then from a `#!` first line.
    pub fn of(path: &str, first_line: &[u8]) -> Option<Lang> {
        let file = path.rsplit('/').next().unwrap_or(path);
        let ext = file.rsplit_once('.').map(|(_, e)| e);
        let by_ext = ext.and_then(|e| {
            Some(match e {
                "rs" => Lang::Rust,
                "go" => Lang::Go,
                "c" => Lang::C,
                "h" => Lang::Header,
                "cc" | "cpp" | "cxx" | "c++" | "C" | "hh" | "hpp" | "hxx" | "h++" | "ipp" | "tpp"
                | "inl" => Lang::Cpp,
                "py" | "pyi" | "pyw" => Lang::Python,
                "js" | "mjs" | "cjs" | "jsx" => Lang::JavaScript,
                "ts" | "mts" | "cts" => Lang::TypeScript,
                "tsx" => Lang::Tsx,
                "java" => Lang::Java,
                "cs" => Lang::CSharp,
                "rb" | "rake" | "gemspec" => Lang::Ruby,
                "php" | "phtml" => Lang::Php,
                "sh" | "bash" | "zsh" => Lang::Bash,
                "lua" => Lang::Lua,
                "zig" => Lang::Zig,
                "kt" | "kts" => Lang::Kotlin,
                "swift" => Lang::Swift,
                "templ" => Lang::Templ,
                _ => return None,
            })
        });
        by_ext.or_else(|| match file {
            "Rakefile" | "Gemfile" => Some(Lang::Ruby),
            ".bashrc" | ".bash_profile" | ".profile" | ".zshrc" => Some(Lang::Bash),
            _ => Lang::of_shebang(first_line),
        })
    }

    fn of_shebang(line: &[u8]) -> Option<Lang> {
        let line = line.strip_prefix(b"#!")?;
        let line = std::str::from_utf8(&line[..line.len().min(128)]).ok()?;
        let mut words = line.split_ascii_whitespace();
        let mut prog = words.next()?.rsplit('/').next()?;
        if prog == "env" {
            prog = words.find(|w| !w.starts_with('-') && !w.contains('='))?;
        }
        Some(match prog.trim_end_matches(|c: char| c.is_ascii_digit() || c == '.') {
            "sh" | "bash" | "zsh" | "dash" | "ksh" => Lang::Bash,
            "python" => Lang::Python,
            "ruby" => Lang::Ruby,
            "node" | "nodejs" => Lang::JavaScript,
            "php" => Lang::Php,
            "lua" => Lang::Lua,
            _ => return None,
        })
    }

    /// Picks C or C++ for a `.h` file; other languages are returned as is.
    pub(crate) fn resolve(self, content: &[u8]) -> Lang {
        if self != Lang::Header {
            return self;
        }
        let cpp = content.split(|&b| b == b'\n').any(|l| {
            let l = l.trim_ascii_start();
            [&b"class "[..], b"namespace ", b"template<", b"template <", b"public:", b"private:"]
                .iter()
                .any(|p| l.starts_with(p))
        });
        if cpp { Lang::Cpp } else { Lang::C }
    }

    pub(crate) fn grammar(self) -> Language {
        match self {
            Lang::Rust => tree_sitter_rust::LANGUAGE.into(),
            Lang::Go => tree_sitter_go::LANGUAGE.into(),
            Lang::C | Lang::Header => tree_sitter_c::LANGUAGE.into(),
            Lang::Cpp => tree_sitter_cpp::LANGUAGE.into(),
            Lang::Python => tree_sitter_python::LANGUAGE.into(),
            Lang::JavaScript => tree_sitter_javascript::LANGUAGE.into(),
            Lang::TypeScript => tree_sitter_typescript::LANGUAGE_TYPESCRIPT.into(),
            Lang::Tsx => tree_sitter_typescript::LANGUAGE_TSX.into(),
            Lang::Java => tree_sitter_java::LANGUAGE.into(),
            Lang::CSharp => tree_sitter_c_sharp::LANGUAGE.into(),
            Lang::Ruby => tree_sitter_ruby::LANGUAGE.into(),
            Lang::Php => tree_sitter_php::LANGUAGE_PHP.into(),
            Lang::Bash => tree_sitter_bash::LANGUAGE.into(),
            Lang::Lua => tree_sitter_lua::LANGUAGE.into(),
            Lang::Zig => tree_sitter_zig::LANGUAGE.into(),
            Lang::Kotlin => tree_sitter_kotlin_sg::LANGUAGE.into(),
            Lang::Swift => tree_sitter_swift::LANGUAGE.into(),
            Lang::Templ => tree_sitter_templ::LANGUAGE.into(),
        }
    }

    /// Upstream `tags.scm` files first, then ours: later patterns win.
    fn query_sources(self) -> &'static [&'static str] {
        macro_rules! ours {
            ($f:literal) => {
                include_str!(concat!("../queries/", $f, ".scm"))
            };
        }
        match self {
            Lang::Rust => &[tree_sitter_rust::TAGS_QUERY, ours!("rust")],
            Lang::Go => &[tree_sitter_go::TAGS_QUERY, ours!("go")],
            Lang::C | Lang::Header => &[tree_sitter_c::TAGS_QUERY, ours!("c")],
            Lang::Cpp => &[tree_sitter_cpp::TAGS_QUERY, ours!("c"), ours!("cpp")],
            Lang::Python => &[tree_sitter_python::TAGS_QUERY, ours!("python")],
            Lang::JavaScript => &[tree_sitter_javascript::TAGS_QUERY, ours!("javascript")],
            Lang::TypeScript | Lang::Tsx => &[
                tree_sitter_javascript::TAGS_QUERY,
                tree_sitter_typescript::TAGS_QUERY,
                ours!("javascript"),
                ours!("typescript"),
            ],
            Lang::Java => &[tree_sitter_java::TAGS_QUERY, ours!("java")],
            Lang::CSharp => &[tree_sitter_c_sharp::TAGS_QUERY, ours!("c-sharp")],
            Lang::Ruby => &[tree_sitter_ruby::TAGS_QUERY, ours!("ruby")],
            Lang::Php => &[tree_sitter_php::TAGS_QUERY, ours!("php")],
            Lang::Bash => &[ours!("bash")],
            Lang::Lua => &[tree_sitter_lua::TAGS_QUERY],
            Lang::Zig => &[ours!("zig")],
            Lang::Kotlin => &[ours!("kotlin")],
            // Its `tags.scm` calls classes methods and lists local variables.
            Lang::Swift => &[ours!("swift")],
            // Its grammar extends Go's.
            Lang::Templ => &[tree_sitter_go::TAGS_QUERY, ours!("go"), ours!("templ")],
        }
    }

    /// Which node kinds are comments, attributes or decorators: asking a node
    /// for its kind's name on every step of the walk is slow.
    pub(crate) fn doc_kinds(self) -> &'static [bool] {
        static CACHE: [OnceLock<Vec<bool>>; GRAMMARS] = [const { OnceLock::new() }; GRAMMARS];
        CACHE[self as usize].get_or_init(|| {
            let grammar = self.grammar();
            (0..grammar.node_kind_count() as u16)
                .map(|id| {
                    grammar.node_kind_for_id(id).is_some_and(|k| {
                        k.contains("comment") || matches!(k, "attribute_item" | "decorator")
                    })
                })
                .collect()
        })
    }

    /// The compiled query, built once per process.
    pub(crate) fn query(self) -> &'static Query {
        static CACHE: [OnceLock<Query>; GRAMMARS] = [const { OnceLock::new() }; GRAMMARS];
        CACHE[self as usize].get_or_init(|| {
            let source = self.query_sources().join("\n");
            let mut query = Query::new(&self.grammar(), &source)
                .unwrap_or_else(|e| panic!("bad query for {self:?}: {e}"));
            // Drop references, and the comment-quantified patterns that ours replace.
            for i in 0..query.pattern_count() {
                let text = &source[query.start_byte_for_pattern(i)..query.end_byte_for_pattern(i)];
                if !text.contains("@definition.") || text.contains("@doc") {
                    query.disable_pattern(i);
                }
            }
            query
        })
    }
}
