//! From text to grams, and from a regular expression to the grams its matches must contain. They are trigrams, and
//! windows of the shape of the text.
//!
//! The rule everything rests on: if a line matches the query, the grams `plan` asks for are among the grams
//! `doc_grams` returned for the document. False positives are fine (the text is checked); a false negative is a bug.

mod extract;
mod fold;
mod plan;
mod shapes;
mod windows;

pub use extract::{Scratch, doc_grams, gram_set, text_grams};
pub use fold::fold;
pub(crate) use plan::{and, or};
pub use plan::{plan, union_plans};

/// Three bytes of a folded line, as stored in the index: the low 24 bits. Those of shapes are above.
pub type Gram = u32;

/// What a document must contain to be able to match.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Plan {
    /// Nothing can be required: every document is a candidate.
    All,
    /// No document can match.
    Nothing,
    /// The document has this gram.
    Gram(Gram),
    /// All of them.
    And(Vec<Plan>),
    /// At least one.
    Or(Vec<Plan>),
}

impl Plan {
    /// Grams named by the plan, repeats in different branches included.
    pub fn gram_count(&self) -> usize {
        match self {
            Plan::All | Plan::Nothing => 0,
            Plan::Gram(_) => 1,
            Plan::And(parts) | Plan::Or(parts) => parts.iter().map(Plan::gram_count).sum(),
        }
    }
}
