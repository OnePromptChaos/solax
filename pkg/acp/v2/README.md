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

Review the [TypeScript SDK releases](https://github.com/agentclientprotocol/typescript-sdk/releases) when you need an update. Choose a tag and run the command below from the Solax root. Replace the example tag with the release you reviewed.

```sh
ACP_UPSTREAM=v2.15.0 go generate ./pkg/acp/v2
```

With `ACP_UPSTREAM` unset, `go generate ./pkg/acp/v2` reads the checked-in snapshot. Its commit is in [typescript/REVISION](typescript/REVISION). The SDK's `src/v2/unstable/schema` includes experimental methods.

See the [maintenance guide](MAINTENANCE.md) for release comparison, local verification, review steps, and recovery.

The Go generator and runtime helpers derive from [ironpark/acp-go at f515481](https://github.com/ironpark/acp-go/tree/f515481). The Go code and the TypeScript inputs retain their respective licenses in `LICENSE` and `typescript/LICENSE`.
