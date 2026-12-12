# ACP v2 schema

Import `github.com/austiecodes/solax/pkg/acp/v2` for ACP v2 request, response, and session update types. Use `encoding/json/v2` to encode and decode the generated unions. Solax builds the checked-in Go files without Node.js, a C compiler, or a separate ACP SDK.

## Use a tagged union

Each tagged union is a Go interface. Assign a struct value to it. The decoder also returns struct values, so the same type assertions work for local and received updates.

```go
func isRunning(update acp.SessionUpdate) bool {
	state, ok := update.(acp.SessionUpdateStateUpdate)
	if !ok {
		return false
	}
	_, running := state.Value.(acp.StateUpdateRunning)
	return running
}
```

Generated structs such as `acp.UpdateSessionNotification` decode their own union fields. For a bare union or a union field in your own struct, pass `json.WithUnmarshalers(acp.Unmarshalers())` to `json.Unmarshal` from `encoding/json/v2`. Use `acp.Decode[acp.SessionUpdate](data)` to apply the SDK validation rules and defaults.

For patch fields of type `optional.Value`, an omitted field keeps the previous value, `null` clears it, and a value replaces it.

Untagged unions such as `acp.RequestID` keep the raw JSON. Use `acp.NewRequestID` to create an ID and `id.As[string]()` to read a string ID.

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
