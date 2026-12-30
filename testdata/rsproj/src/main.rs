mod net;
use crate::net::{server::Server, codec::Frame};
fn main() { let s = Server::new(); let _f: Frame = s.next(); }
