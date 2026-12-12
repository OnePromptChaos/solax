# Zod reference fixtures

`zod-v2.json` contains reference results captured from the TypeScript SDK
at commit `6b84c6da9430a1e4aba9c87c0b45f8b43a6aea9a`, using **Zod 4.6.7** (the SDK lockfile
version when captured) and Node.js 26. Each entry is the result of
`schema.safeParse(input)` using the named export from that version's `zod.gen.ts`.
Successful `output` values are serialized with `JSON.stringify`, so JavaScript
`undefined` properties are omitted.

The cases cover defaults, missing versus null, required fields, numeric bounds,
lenient fields/arrays, pattern and format checks, reserved union tags and custom
payload preservation. They run in the normal Go suite without Node.js. Additional
synthetic fixtures under `internal/cmd/schema/tsgen/testdata` test code generation
and combinations not present in the pinned SDK.

Use Node.js 24 and npm from the repository root to compare these results with
the SDK at `typescript/REVISION`. The script reads the Zod version and integrity
hash from the upstream lockfile. It installs Zod in a temporary directory and
runs the checked-in TypeScript there. The Go tests use the same cases.

```sh
node pkg/acp/v2/tools/check-zod.mjs
```

To review a change, save the new results separately. An exit code of 1 from
`diff` means that the files differ.

```sh
candidate=$(mktemp)
node pkg/acp/v2/tools/check-zod.mjs --print > "$candidate"
diff -u pkg/acp/v2/testdata/zod-v2.json "$candidate"
```

Check the changed cases against the upstream source. Add cases for new
behavior and update the capture revision above if you replace the results.
Run the TypeScript check and the Go tests again. The generator leaves both
fixture files unchanged.

## Evaluator snapshots

`zod-snapshot-v2.json.gz` records
what the Go evaluator produced for a corpus derived from every rule (a sample per schema and
per tagged variant, plus mutations that drop, null or retype each property), so a refactor of
`internal/zod` or of the generated rules shows every changed result. Each is gzipped JSON with
one case per line; `zcat` it to read or diff. `TestZodSnapshot` checks them;
`-update-zod-snapshot` rewrites them from the current code, which is right only for an
intended change.
