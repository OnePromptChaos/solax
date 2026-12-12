# ACP v2 schema

Import `github.com/austiecodes/solax/pkg/acp/v2` for ACP v2 request, response, and session update types. Use `encoding/json/v2` to encode and decode the generated unions. Solax builds the checked-in Go files without Node.js, a C compiler, or a separate ACP SDK.

## Update the schema

The input is the official TypeScript SDK's `src/v2/unstable/schema` view. It includes experimental methods. The exact upstream commit is in `typescript/REVISION`. Run these commands from the Solax root with Go 1.27.4 and a C compiler.

```sh
revision=$(bash pkg/acp/v2/tools/latest.sh)
bash pkg/acp/v2/update.sh "$revision"
go generate ./pkg/acp/v2
go -C pkg/acp/v2/internal/cmd/schema test ./...
go test ./pkg/acp/v2/... ./pkg/protocol ./internal/agent/runtime/{pi,codex}
```

The scheduled workflow opens a pull request when the generated schema or source snapshot changes. Review the upstream field semantics, especially the difference between a missing field and an explicit null. Record those fields in `internal/cmd/schema/overrides.yaml`. See [validation fixtures](testdata/README.md) before updating a snapshot.

The Go generator and runtime helpers derive from [ironpark/acp-go at f515481](https://github.com/ironpark/acp-go/tree/f515481). The Go code and the TypeScript inputs retain their respective licenses in `LICENSE` and `typescript/LICENSE`.
