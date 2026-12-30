use super::codec::{decode, Frame};
pub struct Server;
impl Server {
    pub fn new() -> Self { Server }
    pub fn next(&self) -> Frame<'static> { decode(&[]) }
}
