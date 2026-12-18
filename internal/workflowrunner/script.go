package workflowrunner

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/austiecodes/solax/internal/js"
	"github.com/austiecodes/solax/pkg/protocol"
)

//go:embed prelude.js
var preludeSource string

const entrySource = `import * as script from "solax:script";
import { makeWf } from "solax:prelude";

export function meta() {
  return script.meta === undefined ? null : script.meta;
}

export async function main(host, args) {
  if (typeof script.run !== "function") {
    throw new Error("the script must export: async function run(wf, args)");
  }
  return await script.run(makeWf(host), args);
}
`

func load(ctx context.Context, source string) (*js.VM, protocol.WorkflowMeta, error) {
	var meta protocol.WorkflowMeta
	script, err := js.Compile(ctx, "script.ts", source, js.DefaultLimits)
	if err != nil {
		return nil, meta, err
	}
	prelude, err := js.Compile(ctx, "solax:prelude", preludeSource, js.Limits{})
	if err != nil {
		return nil, meta, fmt.Errorf("prelude: %w", err)
	}
	entry, err := js.Compile(ctx, "solax:entry", entrySource, js.Limits{})
	if err != nil {
		return nil, meta, fmt.Errorf("entry: %w", err)
	}
	mod, err := js.Link(entry, map[string]*js.Module{"solax:script": script, "solax:prelude": prelude})
	if err != nil {
		return nil, meta, err
	}
	vm, err := js.New(ctx, mod, js.DefaultLimits)
	if err != nil {
		return nil, meta, err
	}
	out, err := vm.Call(ctx, "meta")
	if err == nil {
		err = json.Unmarshal(out, &meta)
	}
	if err != nil {
		vm.Close()
		return nil, meta, fmt.Errorf("meta: %w", err)
	}
	return vm, meta, nil
}

func scriptError(err error) string {
	var e *js.Error
	if !errors.As(err, &e) || e.Stack == "" {
		return err.Error()
	}
	const limit = 2000
	if len(e.Stack) <= limit {
		return e.Stack
	}
	return strings.ToValidUTF8(e.Stack[:limit], "") + "…"
}
