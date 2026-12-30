#pragma once
#include "../core/str.h"
typedef struct Frame { StrSlice body; } Frame;
extern unsigned CrcTable[256];
int encode_frame(Frame *f);
int decode_frame(StrSlice raw, Frame *out);
