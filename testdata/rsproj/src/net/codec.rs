// lifetimes shouldn't confuse the lexer: 'a
pub struct Frame<'a> { pub data: &'a [u8] }
pub fn decode<'a>(b: &'a [u8]) -> Frame<'a> { Frame { data: b } }
