import { Config, Handler, DEFAULT_PORT } from "./types";
export class Server {
  constructor(private c: Config = { port: DEFAULT_PORT }) {}
  on(h: Handler) { h(this.c); }
}
