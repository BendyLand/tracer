export interface Config { port: number }
export type Handler = (c: Config) => void;
export const DEFAULT_PORT = 8080;
