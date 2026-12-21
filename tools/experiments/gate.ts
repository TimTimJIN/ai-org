import {readFileSync} from "node:fs";
const data: Buffer = readFileSync(0);
process.stdout.write(data.map((x: number) => !(x & 1) ? 48 : !(x & 2) ? 49 : (x & 4) ? 50 : 48));
