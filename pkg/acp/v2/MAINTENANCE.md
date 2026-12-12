# Maintain the ACP v2 Go schema

Maintainers check [TypeScript SDK releases](https://github.com/agentclientprotocol/typescript-sdk/releases) manually and decide when to upgrade. Solax stays on the commit in [typescript/REVISION](typescript/REVISION) until a maintainer selects an update. We use the **unstable v2 schema**, which includes experimental methods. A release can change a field, a default, or a validation rule without changing the protocol major version.

Run the commands below from the Solax root. Use the Go version in [go.mod](../../../go.mod), CGO, a C compiler, Git, and Bash. The generator uses Tree-sitter in its own Go module. Only the separate TypeScript reference check needs Node.js 24 and npm. A normal Solax build uses the committed Go files.

## Inspect a release before updating

Read the release notes and choose a `v2.x.y` tag. Replace the example tag below. These commands print a comparison link and leave the working copy unchanged.

```sh
pinned=$(cat pkg/acp/v2/typescript/REVISION)
candidate=$(bash pkg/acp/v2/tools/latest.sh v2.15.0)
printf 'https://github.com/agentclientprotocol/typescript-sdk/compare/%s...%s\n' "$pinned" "$candidate"
```

If the commits match, the package already uses that release. Otherwise, check for removed methods, changed field types, new required fields, and changes to validation or replay. If the release would break a consumer, keep the current pin until you can test the required changes together.

## Update and verify the selected commit

Start on a review branch with no local edits to the snapshot or generated files. Use the commit you inspected above in the same shell.

```sh
ACP_UPSTREAM="${candidate:?Select a release first}" go generate ./pkg/acp/v2
git diff --stat -- pkg/acp/v2
git status --short -- pkg/acp/v2
node pkg/acp/v2/tools/check-zod.mjs
bash pkg/acp/v2/tools/verify.sh
```

The generator prints the selected commit. It fetches all five SDK files at that commit into a temporary directory. It parses the schema, applies the overrides, generates and formats Go, and stages changed files before replacing them. A failed download, parse, or generation leaves the working copy unchanged. A failed test leaves the candidate available for inspection. The generator owns every `*.gen.go` file at the package root and removes obsolete ones.

The Node check compares the SDK's `safeParse` results with [the reference cases](testdata/README.md). The verification script runs vet and uncached tests in three Go modules. The generator tests check for stale, missing, and obsolete output. The root tests cover the schema, runtime transcripts, daemon, server, and history migrations. The desktop tests run with CGO disabled.

## Select or check a revision

| Task | Command |
| --- | --- |
| Regenerate from local files | `go generate ./pkg/acp/v2` |
| Print the latest release commit | `bash pkg/acp/v2/tools/latest.sh` |
| Fetch and apply the latest stable v2 tag in one step | `ACP_UPSTREAM=latest go generate ./pkg/acp/v2` |
| Update to a specific tag | `ACP_UPSTREAM=v2.15.0 go generate ./pkg/acp/v2` |
| Reproduce a specific commit | `ACP_UPSTREAM=757d4abe4a7486dd60302bbd148b746ab0c99644 go generate ./pkg/acp/v2` |
| Preview unreleased changes on a separate branch | `ACP_UPSTREAM=main go generate ./pkg/acp/v2` |
| Check local Go output without writing | `go -C pkg/acp/v2/internal/cmd/schema run . -check` |
| Compare local sources and output with the latest release | `go -C pkg/acp/v2/internal/cmd/schema run . -upstream=latest -check` |

Keep `ACP_UPSTREAM` scoped to one command. With it unset, generation needs no SDK network access. The release selector sorts tags by version, skips prereleases, and resolves annotated tags to commits. A commit must have 40 lowercase hexadecimal digits. Use the recorded SHA to repeat a review even if a new release appears.

To verify the exact commit recorded in a pull request, run the following check. A mismatch stops the check without replacing files.

```sh
revision=$(cat pkg/acp/v2/typescript/REVISION)
go -C pkg/acp/v2/internal/cmd/schema run . -upstream="$revision" -check
```

## Review the change

Inspect the local changes before you stage the update.

```sh
git diff -- pkg/acp/v2/typescript
git diff -- 'pkg/acp/v2/*.gen.go'
```

| Inspect | Check | Where to make a correction |
| --- | --- | --- |
| `typescript/v2/index.ts` | Protocol version and method names | [Declaration parser](internal/cmd/schema/tsdef/parser.go) and [constant generator](internal/cmd/schema/tsgen/generate.go) |
| `typescript/v2/types.gen.ts` | Required fields, aliases, tags, variants, and new types | [Type parser](internal/cmd/schema/tsdef) and [Go generator](internal/cmd/schema/tsgen) |
| `typescript/v2/zod.gen.ts` | Defaults, integer bounds, recovery, and unknown tags | [Rule parser](internal/cmd/schema/tsdef/zod.go), [rule generator](internal/cmd/schema/tsgen/zod.go), and [Go evaluator](internal/zod) |
| `typescript/schema-deserialize.ts` | Changes to how the SDK handles malformed or missing data | The Go evaluator and reference cases. The generator does not translate this helper's implementation. |
| `typescript/LICENSE` | License and attribution changes | Keep the upstream license with the snapshot |
| [overrides.yaml](internal/cmd/schema/overrides.yaml) | Whether a patch distinguishes an omitted member, null, and a value | Add a three-state test. Use a numeric override only for a known integer width that Zod omits. |

For example, a new tool patch field may clear a value on `null` and keep it when omitted. Check the upstream semantics, record the TypeScript field name under `tristate.v2` when needed, and test [MergeToolCall](../../protocol/tool.go) with an omitted field, `null`, and an explicit zero value. The optional Rust comparison test skips when its reference checkout is absent. It cannot detect new three-state fields in a normal checkout.

Inspect the generated diff in this order.

1. Read `methods.gen.go` and `envelope.gen.go` for routing changes.
2. Read `enums.gen.go`, `types.gen.go`, and `unions.gen.go` for Go API changes. Check type switches even if Go compilation succeeds. A new variant can fall through a default case.
3. Check `zod.gen.go` against the TypeScript rules and reference results. Keep test expectations independent of generation.
4. Check [event routing](../../protocol/event.go), [agent runtimes](../../../internal/agent/runtime), [stored history](../../../internal/server/model), and [desktop rendering](../../../apps/desktop/internal/kit/transcript). Decide how a new event is delivered, replayed, and displayed. Implement a method before advertising its capability.

For example, the [v2.14.0 to v2.15.0 update](https://github.com/agentclientprotocol/typescript-sdk/compare/v2.14.0...v2.15.0) adds `AgentMethodsSessionRewind` for `session/rewind`. Generation supplies the method name, types, and validation rules. To support rewind, Solax also needs to handle the request and keep stored and displayed history consistent.

Commit the snapshot, `REVISION`, generated files, and reviewed compatibility changes together. Keep Solax-specific behavior outside generated files.

### Check the three-state fields

Use the schema version in the SDK's upstream update PR. The two repositories use different version numbers. For example, [SDK change #396](https://github.com/agentclientprotocol/typescript-sdk/pull/396) selected `schema-v2.0.0-beta.7` for SDK `v2.15.0`. Replace the tag below for another release. Run the check in a temporary copy to keep the reference checkout out of the Solax repository.

```sh
scratch=$(mktemp -d)
cp -R pkg/acp/v2 "$scratch/v2"
ref="$scratch/v2/reference/agent-client-protocol"
git clone --depth 1 --branch schema-v2.0.0-beta.7 --filter=blob:none --sparse \
  https://github.com/agentclientprotocol/agent-client-protocol.git "$ref"
git -C "$ref" sparse-checkout set agent-client-protocol-schema/src/v2
go -C "$scratch/v2/internal/cmd/schema" test -count=1 -run '^TestTristateMatchesRustSchema$' -v .
```

Check that the named test reports `PASS`. A `SKIP` means the reference path was missing. The test compares the override list with Rust's `MaybeUndefined` fields. It excludes raw JSON fields because their bytes already distinguish an omitted value from `null`.

## Pull request checks

[Verify ACP v2 schema](../../../.github/workflows/acp-upstream.yml) runs only on pull requests that change this package or the workflow. It checks the snapshot and generated files against the exact commit in the pull request, runs the TypeScript reference cases, and tests all three Go modules. It has read-only access. It never polls for releases, changes the pin, or opens a pull request.

## Handle a failed update

- **Download or schema error.** Check the SDK commit and source paths. For new TypeScript syntax or a new Zod rule, add a small failing test under `internal/cmd/schema/tsdef` or `tsgen/testdata`. Fix the parser or emitter and rerun generation with the same SHA.
- **Validation drift.** Compare TypeScript results, the previous fixtures, and the Go evaluator. Follow [the fixture procedure](testdata/README.md) only for an intended behavior change. A regenerated Go snapshot alone cannot establish SDK compatibility.
- **Consumer regression.** Reproduce the event with a recorded transcript. If a serialized value changed, test old session replay before deciding whether to migrate stored rows.
- **Interrupted file replacement.** Individual renames are atomic. The entire batch is not a filesystem transaction. Rerun the exact SHA and verify the diff.
- **Rollback.** On a review branch, regenerate with the previous full SHA. After merge, revert the reviewed update commit, including any consumer and fixture changes. Run both checks again. A Git revert does not undo a database migration.
