use std::io::{self, Read, Write};

fn main() -> io::Result<()> {
    let mut data = Vec::new();
    io::stdin().read_to_end(&mut data)?;
    for x in &mut data {
        *x = match *x & 7 { 1 | 5 => b'1', 7 => b'2', _ => b'0' };
    }
    io::stdout().write_all(&data)
}
