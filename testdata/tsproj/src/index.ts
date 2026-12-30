import { Server } from "./lib/server";
import type { Config } from "@/lib/types";
const s = new Server({ port: 1 } as Config);
