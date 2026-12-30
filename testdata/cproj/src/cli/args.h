#pragma once
#include "../core/str.h"
typedef struct CliFlags { StrSlice host; int port; } CliFlags;
CliFlags parse_args(int argc, char **argv);
