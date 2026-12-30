#include "net/server.h"
#include "cli/args.h"
int main(int argc, char **argv) {
    CliFlags flags = parse_args(argc, argv);
    Server s = {0};
    serve_loop(&s);
    return 0;
}
