#include "codec.h"
#include "server.h"
unsigned CrcTable[256];
int encode_frame(Frame *f) { return CrcTable[0]; }
int decode_frame(StrSlice raw, Frame *out) {
    // codec should not need the server... but it does:
    accept_peer(0);
    return str_eq(raw, raw);
}
