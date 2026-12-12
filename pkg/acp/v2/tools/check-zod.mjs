import { execFileSync } from "node:child_process";
import { mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { isDeepStrictEqual } from "node:util";

const read = (name) => readFile(new URL("../" + name, import.meta.url), "utf8");
const revision = (await read("typescript/REVISION")).trim();
if (!/^[0-9a-f]{40}$/.test(revision)) throw new Error("Invalid SDK commit");
const url = `https://raw.githubusercontent.com/agentclientprotocol/typescript-sdk/${revision}/package-lock.json`;
const response = await fetch(url, { signal: AbortSignal.timeout(30000) });
if (!response.ok) throw new Error(`Cannot read ${url} (HTTP ${response.status})`);
const lock = await response.json();
const { version, integrity } = lock.packages["node_modules/zod"];
if (!/^\d+\.\d+\.\d+$/.test(version) || !integrity) throw new Error("Invalid Zod lock entry");

const dir = await mkdtemp(join(tmpdir(), "solax-zod-"));
try {
  const pkg = { type: "module", dependencies: { zod: version } };
  const packages = { "": pkg, "node_modules/zod": { version, integrity } };
  await writeFile(join(dir, "package.json"), JSON.stringify(pkg));
  await writeFile(join(dir, "package-lock.json"), JSON.stringify({ lockfileVersion: 3, packages }));
  execFileSync("npm", ["ci", "--ignore-scripts", "--no-audit", "--no-fund"], { cwd: dir });

  const source = await read("typescript/v2/zod.gen.ts");
  await writeFile(join(dir, "schema-deserialize.ts"), await read("typescript/schema-deserialize.ts"));
  await writeFile(join(dir, "zod.gen.ts"), source.replace("../../../core/schema-deserialize.js", "./schema-deserialize.ts"));
  const rules = await import(pathToFileURL(join(dir, "zod.gen.ts")));
  const cases = JSON.parse(await read("testdata/zod-v2.json"));
  const results = cases.map(({ schema, input }) => {
    const parsed = rules[schema].safeParse(input);
    return { schema, input, success: parsed.success, output: parsed.data };
  });
  const json = JSON.stringify(results, null, 2);
  if (process.argv.includes("--print")) {
    console.log(json);
  } else {
    const actual = JSON.parse(json);
    for (const [i, expected] of cases.entries()) {
      if (!isDeepStrictEqual(expected, actual[i])) {
        console.error(`Case ${i + 1} (${expected.schema}) differs`, { expected, actual: actual[i] });
        process.exitCode = 1;
      }
    }
    console.log(`Checked ${cases.length} cases against SDK ${revision} with Zod ${version}`);
  }
} finally {
  await rm(dir, { recursive: true, force: true });
}
