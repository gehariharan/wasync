import { readFile, writeFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import { describeReleases } from "../release-data.mjs";

const source = process.argv[2];
if (!source) throw new Error("Usage: node scripts/build-release-data.mjs <github-releases.json>");

const releases = JSON.parse(await readFile(source, "utf8"));
const info = describeReleases(releases);
const destination = fileURLToPath(new URL("../public/watsagent/releases.json", import.meta.url));
await writeFile(destination, `${JSON.stringify(info, null, 2)}\n`);
