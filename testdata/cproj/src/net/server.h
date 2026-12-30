#pragma once
#include "codec.h"
typedef struct Server { int fd; Frame last; } Server;
void serve_loop(Server *s);
int accept_peer(int fd);
