#include "server.h"
int accept_peer(int fd) { return fd; }
void serve_loop(Server *s) {
    Frame f;
    decode_frame((StrSlice){0}, &f);
    accept_peer(s->fd);
}
