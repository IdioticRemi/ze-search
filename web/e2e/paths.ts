import { resolve } from "node:path";

export const root = resolve(import.meta.dirname, "../..");
const exe = process.platform === "win32" ? ".exe" : "";
export const serverBin = resolve(root, `bin/ze-search-e2e${exe}`);
export const devBin = resolve(root, `bin/ze-dev${exe}`);
