package agy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/austiecodes/solax/internal/agent/framing"
	"github.com/austiecodes/solax/internal/agent/proc"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	acpProbeTimeout       = 12 * time.Second
	acpInitTimeout        = 5 * time.Second
	acpSwitchTimeout      = 2 * time.Second
	acpCloseTimeout       = 1 * time.Second
	modelsFallbackTimeout = 8 * time.Second
	maxModelsOutputBytes  = 4 << 20
)

var (
	multiSpace      = regexp.MustCompile(`\s{2,}`)
	agyEffortLevels = protocol.KindAgy.EffortLevels()
	errACPClosed    = errors.New("agy: acp peer closed")

	stagedGeminiFiles = []string{
		filepath.Join("antigravity-cli", "settings.json"),
		filepath.Join("config", "config.json"),
		"antigravity-unified-session",
		"antigravity-oauth-token",
		"antigravity-oauth-token-unified",
	}

	agyHyphenSuffixes = []struct{ word, level string }{
		{"extra-high", "xhigh"},
		{"extra-low", "minimal"},
		{"xhigh", "xhigh"},
		{"minimal", "minimal"},
		{"low", "low"},
		{"medium", "medium"},
		{"high", "high"},
	}

	agyColonSuffixes = []struct{ word, level string }{
		{"extra-high", "xhigh"},
		{"extra-low", "minimal"},
		{"xhigh", "xhigh"},
		{"minimal", "minimal"},
		{"none", "none"},
		{"low", "low"},
		{"medium", "medium"},
		{"high", "high"},
		{"max", "max"},
	}
)

type rawAgyModel struct {
	id          string
	name        string
	description string
}

type concreteModelRef struct {
	family string
	effort string
}

type agyModelCatalog struct {
	models           []protocol.ModelInfo
	hyphenFamilies   map[string]bool
	variants         map[string]map[string]string
	concreteToFamily map[string]concreteModelRef
}

func agyEnv(env proc.Env) proc.Env {
	vars := make(map[string]string, len(env.Vars)+1)
	maps.Copy(vars, env.Vars)
	vars["AGY_CLI_DISABLE_AUTO_UPDATE"] = "true"
	return proc.Env{
		Bypass: slices.Clone(env.Bypass),
		Vars:   vars,
	}
}

func catalogCacheKey(binaryPath, fingerprint, version string, env proc.Env) [32]byte {
	h := sha256.New()
	writeHashString(h, binaryPath)
	writeHashString(h, "\x00fp")
	writeHashString(h, fingerprint)
	writeHashString(h, "\x00ver")
	writeHashString(h, version)
	writeHashString(h, "\x00bypass")
	for _, b := range env.Bypass {
		writeHashString(h, b)
	}
	writeHashString(h, "\x00vars")
	for _, k := range slices.Sorted(maps.Keys(env.Vars)) {
		writeHashString(h, k)
		writeHashString(h, env.Vars[k])
	}
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}

func geminiFingerprintPaths(env proc.Env) []string {
	home := probeHomeDir(env)
	paths := make([]string, 0, len(stagedGeminiFiles))
	for _, rel := range stagedGeminiFiles {
		if home != "" {
			paths = append(paths, filepath.Join(home, ".gemini", rel))
		} else {
			paths = append(paths, filepath.Join("~/.gemini", rel))
		}
	}
	return paths
}

func writeHashString(h hash.Hash, s string) {
	var lenBuf [8]byte
	binary.LittleEndian.PutUint64(lenBuf[:], uint64(len(s)))
	_, _ = h.Write(lenBuf[:])
	_, _ = h.Write([]byte(s))
}

func discoverModelCatalog(ctx context.Context, binary string, env proc.Env) agyModelCatalog {
	env = agyEnv(env)
	if cat, ok := discoverModelCatalogACP(ctx, binary, env); ok {
		return cat
	}
	if ctx.Err() != nil {
		return agyModelCatalog{}
	}
	return discoverModelCatalogCLI(ctx, binary, env)
}

func probeHomeDir(env proc.Env) string {
	if h := strings.TrimSpace(env.Vars["HOME"]); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

func stageProbeDirs(env proc.Env) (workdir, geminiDir string, cleanup func(), err error) {
	tmpRoot, err := os.MkdirTemp("", "solax-agy-probe-*")
	if err != nil {
		return "", "", func() {}, err
	}
	if real, err := filepath.EvalSymlinks(tmpRoot); err == nil && real != "" {
		tmpRoot = real
	}
	cleanup = func() { _ = os.RemoveAll(tmpRoot) }

	workdir = filepath.Join(tmpRoot, "workdir")
	geminiDir = filepath.Join(tmpRoot, "gemini")
	if err := os.MkdirAll(workdir, 0o700); err != nil {
		cleanup()
		return "", "", func() {}, err
	}
	if err := os.MkdirAll(geminiDir, 0o700); err != nil {
		cleanup()
		return "", "", func() {}, err
	}

	if home := probeHomeDir(env); home != "" {
		srcGemini := filepath.Join(home, ".gemini")
		for _, rel := range stagedGeminiFiles {
			src := filepath.Join(srcGemini, rel)
			st, err := os.Stat(src)
			if err != nil || !st.Mode().IsRegular() {
				continue
			}
			data, err := os.ReadFile(src)
			if err != nil {
				continue
			}
			dst := filepath.Join(geminiDir, rel)
			if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
				continue
			}
			_ = os.WriteFile(dst, data, 0o600)
		}
	}
	return workdir, geminiDir, cleanup, nil
}

type acpRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *acpRPCError) Error() string {
	return e.Message
}

type acpRPCMessage struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *acpRPCError    `json:"error,omitempty"`
}

type acpProbeClient struct {
	r       *framing.Reader
	w       *framing.Writer
	next    atomic.Int64
	mu      sync.Mutex
	pending map[string]chan acpRPCMessage
	closed  bool
}

func newACPProbeClient(r io.Reader, w io.Writer) *acpProbeClient {
	c := &acpProbeClient{
		r:       framing.NewReader(r),
		w:       framing.NewWriter(w),
		pending: make(map[string]chan acpRPCMessage),
	}
	go c.readLoop()
	return c
}

func (c *acpProbeClient) readLoop() {
	defer c.closeAll()
	for {
		rec, err := c.r.Next()
		if err != nil {
			return
		}
		var msg acpRPCMessage
		if json.Unmarshal(rec, &msg) != nil {
			continue
		}
		if msg.Method != "" || len(msg.ID) == 0 {
			continue
		}
		key := rpcIDKey(msg.ID)
		c.mu.Lock()
		ch, ok := c.pending[key]
		delete(c.pending, key)
		c.mu.Unlock()
		if ok {
			ch <- msg
		}
	}
}

func (c *acpProbeClient) closeAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	for k, ch := range c.pending {
		close(ch)
		delete(c.pending, k)
	}
}

func (c *acpProbeClient) drop(key string) {
	c.mu.Lock()
	delete(c.pending, key)
	c.mu.Unlock()
}

func (c *acpProbeClient) call(ctx context.Context, method string, params, out any) error {
	n := c.next.Add(1)
	key := strconv.FormatInt(n, 10)
	ch := make(chan acpRPCMessage, 1)

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errACPClosed
	}
	c.pending[key] = ch
	c.mu.Unlock()

	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      n,
		"method":  method,
	}
	if params != nil {
		req["params"] = params
	}
	if err := c.w.Write(req); err != nil {
		c.drop(key)
		return err
	}

	select {
	case <-ctx.Done():
		c.drop(key)
		return ctx.Err()
	case msg, ok := <-ch:
		if !ok {
			return errACPClosed
		}
		if msg.Error != nil {
			return msg.Error
		}
		if out != nil && len(msg.Result) > 0 {
			return json.Unmarshal(msg.Result, out)
		}
		return nil
	}
}

func rpcIDKey(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	var s string
	if json.Unmarshal([]byte(trimmed), &s) == nil {
		return s
	}
	return trimmed
}

type acpSessionCaps struct {
	Delete json.RawMessage `json:"delete"`
	Close  json.RawMessage `json:"close"`
}

type acpInitializeResult struct {
	AgentCapabilities struct {
		SessionCapabilities      *acpSessionCaps `json:"sessionCapabilities"`
		SessionCapabilitiesSnake *acpSessionCaps `json:"session_capabilities"`
	} `json:"agentCapabilities"`
	SessionCapabilities      *acpSessionCaps `json:"sessionCapabilities"`
	SessionCapabilitiesSnake *acpSessionCaps `json:"session_capabilities"`
}

func (r acpInitializeResult) sessionCaps() *acpSessionCaps {
	switch {
	case r.AgentCapabilities.SessionCapabilities != nil:
		return r.AgentCapabilities.SessionCapabilities
	case r.AgentCapabilities.SessionCapabilitiesSnake != nil:
		return r.AgentCapabilities.SessionCapabilitiesSnake
	case r.SessionCapabilities != nil:
		return r.SessionCapabilities
	default:
		return r.SessionCapabilitiesSnake
	}
}

func acpCapEnabled(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s != "" && s != "null" && s != "false"
}

type acpSelectChoice struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type acpSelectEntry struct {
	Value       string            `json:"value"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Group       string            `json:"group"`
	Options     []acpSelectChoice `json:"options"`
}

type acpConfigOption struct {
	ID           string           `json:"id"`
	Name         string           `json:"name"`
	Description  string           `json:"description"`
	Category     string           `json:"category"`
	Type         string           `json:"type"`
	CurrentValue json.RawMessage  `json:"currentValue"`
	Options      []acpSelectEntry `json:"options"`
}

type acpLegacyModel struct {
	ModelID     string `json:"modelId"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type acpLegacyModels struct {
	CurrentModelID  string           `json:"currentModelId"`
	AvailableModels []acpLegacyModel `json:"availableModels"`
}

type acpSessionNewResult struct {
	SessionID     string            `json:"sessionId"`
	ConfigOptions []acpConfigOption `json:"configOptions"`
	Models        *acpLegacyModels  `json:"models"`
}

type acpSetConfigResult struct {
	ConfigOptions []acpConfigOption `json:"configOptions"`
}

func rawJSONString(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	return ""
}

func flattenSelectOptions(entries []acpSelectEntry) []acpSelectChoice {
	out := make([]acpSelectChoice, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	add := func(ch acpSelectChoice) {
		ch.Value = strings.TrimSpace(ch.Value)
		if ch.Value == "" || seen[ch.Value] {
			return
		}
		seen[ch.Value] = true
		ch.Name = strings.TrimSpace(ch.Name)
		ch.Description = strings.TrimSpace(ch.Description)
		out = append(out, ch)
	}
	for _, entry := range entries {
		if entry.Group != "" || len(entry.Options) > 0 {
			for _, child := range entry.Options {
				add(child)
			}
			continue
		}
		add(acpSelectChoice{
			Value:       entry.Value,
			Name:        entry.Name,
			Description: entry.Description,
		})
	}
	return out
}

func findSelectConfigOption(opts []acpConfigOption, category string) (acpConfigOption, bool) {
	for _, opt := range opts {
		if opt.Category == category && (opt.Type == "" || opt.Type == "select") {
			return opt, true
		}
	}
	return acpConfigOption{}, false
}

func extractThoughtLevel(opts []acpConfigOption) (efforts []string, defaultEffort string, noEffort bool) {
	thoughtOpt, ok := findSelectConfigOption(opts, "thought_level")
	if !ok {
		return nil, "", true
	}
	choices := flattenSelectOptions(thoughtOpt.Options)
	if len(choices) == 0 {
		return nil, "", true
	}
	levels := make([]string, 0, len(choices))
	for _, ch := range choices {
		levels = append(levels, ch.Value)
	}
	ordered := protocol.OrderEfforts(levels)
	def := rawJSONString(thoughtOpt.CurrentValue)
	if def != "" && !slices.Contains(ordered, def) {
		def = ""
	}
	return ordered, def, false
}

func discoverModelCatalogACP(ctx context.Context, binary string, env proc.Env) (agyModelCatalog, bool) {
	workdir, geminiDir, cleanup, err := stageProbeDirs(env)
	if err != nil {
		return agyModelCatalog{}, false
	}
	defer cleanup()

	runCtx, runCancel := context.WithTimeout(ctx, acpProbeTimeout+acpCloseTimeout)
	defer runCancel()
	acpCtx, acpCancel := context.WithTimeout(runCtx, acpProbeTimeout)
	defer acpCancel()

	var cat agyModelCatalog
	args := []string{
		"acp",
		"--stdio",
		"--process-per-session",
		"--disable-telemetry",
		"--include-default-customizations=false",
		"--gemini-dir", geminiDir,
	}
	err = proc.Run(runCtx, proc.Config{
		Binary:  binary,
		Args:    args,
		Dir:     workdir,
		BaseEnv: env,
	}, func(p *proc.Proc) {
		client := newACPProbeClient(p.Stdout, p.Stdin)

		initCtx, initCancel := context.WithTimeout(acpCtx, acpInitTimeout)
		var initRes acpInitializeResult
		err := client.call(initCtx, "initialize", map[string]any{
			"protocolVersion":    1,
			"clientCapabilities": map[string]any{},
		}, &initRes)
		initCancel()
		if err != nil {
			_ = p.Stdin.Close()
			return
		}

		var supportsDelete, supportsClose bool
		if caps := initRes.sessionCaps(); caps != nil {
			supportsDelete = acpCapEnabled(caps.Delete)
			supportsClose = acpCapEnabled(caps.Close)
		}

		var sn acpSessionNewResult
		if err := client.call(acpCtx, "session/new", map[string]any{
			"cwd":        workdir,
			"mcpServers": []any{},
		}, &sn); err != nil {
			_ = p.Stdin.Close()
			return
		}

		defer func() {
			if sn.SessionID != "" && ctx.Err() == nil {
				method := ""
				if supportsDelete {
					method = "session/delete"
				} else if supportsClose {
					method = "session/close"
				}
				if method != "" {
					closeCtx, closeCancel := context.WithTimeout(runCtx, acpCloseTimeout)
					_ = client.call(closeCtx, method, map[string]any{"sessionId": sn.SessionID}, nil)
					closeCancel()
				}
			}
			_ = p.Stdin.Close()
		}()

		cat = buildCatalogFromACPSession(acpCtx, client, sn)
	})
	if err != nil || len(cat.models) == 0 {
		return agyModelCatalog{}, false
	}
	return cat, true
}

func buildCatalogFromACPSession(ctx context.Context, client *acpProbeClient, sn acpSessionNewResult) agyModelCatalog {
	modelOpt, hasModelOpt := findSelectConfigOption(sn.ConfigOptions, "model")
	choices := flattenSelectOptions(modelOpt.Options)
	if hasModelOpt && len(choices) > 0 {
		return buildCatalogFromACPConfigOptions(ctx, client, sn, modelOpt, choices)
	}
	if sn.Models != nil && len(sn.Models.AvailableModels) > 0 {
		return buildCatalogFromACPLegacyModels(*sn.Models)
	}
	return agyModelCatalog{}
}

func buildCatalogFromACPConfigOptions(
	ctx context.Context,
	client *acpProbeClient,
	sn acpSessionNewResult,
	modelOpt acpConfigOption,
	choices []acpSelectChoice,
) agyModelCatalog {
	defaultModel := rawJSONString(modelOpt.CurrentValue)
	models := make([]protocol.ModelInfo, 0, len(choices))
	idxByID := make(map[string]int, len(choices))
	for _, ch := range choices {
		idxByID[ch.Value] = len(models)
		models = append(models, protocol.ModelInfo{
			ID:          ch.Value,
			Name:        ch.Name,
			Description: ch.Description,
			Default:     defaultModel != "" && ch.Value == defaultModel,
		})
	}

	if initIdx, ok := idxByID[defaultModel]; ok {
		efforts, defEffort, noEffort := extractThoughtLevel(sn.ConfigOptions)
		models[initIdx].Efforts = efforts
		models[initIdx].DefaultEffort = defEffort
		models[initIdx].NoEffort = noEffort
	}

	if sn.SessionID != "" && modelOpt.ID != "" {
		for i, ch := range choices {
			if ch.Value == defaultModel {
				continue
			}
			sctx, scancel := context.WithTimeout(ctx, acpSwitchTimeout)
			var res acpSetConfigResult
			err := client.call(sctx, "session/set_config_option", map[string]any{
				"sessionId": sn.SessionID,
				"configId":  modelOpt.ID,
				"value":     ch.Value,
			}, &res)
			scancel()
			if err != nil {
				if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || errors.Is(err, errACPClosed) {
					break
				}
				continue
			}
			retModel, ok := findSelectConfigOption(res.ConfigOptions, "model")
			if !ok || rawJSONString(retModel.CurrentValue) != ch.Value {
				continue
			}
			efforts, defEffort, noEffort := extractThoughtLevel(res.ConfigOptions)
			models[i].Efforts = efforts
			models[i].DefaultEffort = defEffort
			models[i].NoEffort = noEffort
		}
	}

	cat := agyModelCatalog{
		models:           models,
		hyphenFamilies:   make(map[string]bool),
		variants:         make(map[string]map[string]string),
		concreteToFamily: make(map[string]concreteModelRef),
	}

	if sn.Models != nil && len(sn.Models.AvailableModels) > 0 {
		indexACPConcreteModels(&cat, idxByID, sn.Models.AvailableModels)
		if defaultModel == "" {
			if cur := strings.TrimSpace(sn.Models.CurrentModelID); cur != "" {
				defFamily, _ := cat.normalizeReported(cur, "")
				if idx, ok := idxByID[defFamily]; ok {
					cat.models[idx].Default = true
				}
			}
		}
	}

	dedupeDisplayNames(cat.models)
	return cat
}

func indexACPConcreteModels(cat *agyModelCatalog, idxByID map[string]int, avail []acpLegacyModel) {
	raw := make([]rawAgyModel, 0, len(avail))
	seen := make(map[string]bool, len(avail))
	descByID := make(map[string]string, len(avail))
	for _, m := range avail {
		id := strings.TrimSpace(m.ModelID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		desc := strings.TrimSpace(m.Description)
		if desc != "" {
			descByID[id] = desc
		}
		raw = append(raw, rawAgyModel{
			id:          id,
			name:        strings.TrimSpace(m.Name),
			description: desc,
		})
	}

	collapsed := collapseAgyModels(raw)
	for family, variants := range collapsed.variants {
		if _, ok := idxByID[family]; !ok {
			continue
		}
		cat.variants[family] = maps.Clone(variants)
		if collapsed.hyphenFamilies[family] {
			cat.hyphenFamilies[family] = true
		}
	}
	for concrete, ref := range collapsed.concreteToFamily {
		if _, ok := idxByID[ref.family]; !ok {
			continue
		}
		cat.concreteToFamily[concrete] = ref
	}

	for _, entry := range raw {
		if _, indexed := cat.concreteToFamily[entry.id]; indexed {
			continue
		}
		family, sep, suffixLevel, ok := parseLevelModelID(entry.id)
		if !ok {
			continue
		}
		if _, known := idxByID[family]; !known {
			continue
		}
		level := suffixLevel
		if _, named := parseNameEffort(entry.name); named != "" {
			level = named
		}
		if cat.variants[family] == nil {
			cat.variants[family] = make(map[string]string)
		}
		if _, exists := cat.variants[family][level]; !exists {
			cat.variants[family][level] = entry.id
		}
		cat.concreteToFamily[entry.id] = concreteModelRef{family: family, effort: level}
		if sep == '-' {
			cat.hyphenFamilies[family] = true
		}
	}

	for id, idx := range idxByID {
		if cat.models[idx].Description == "" {
			if desc := descByID[id]; desc != "" {
				cat.models[idx].Description = desc
			}
		}
	}
}

func buildCatalogFromACPLegacyModels(legacy acpLegacyModels) agyModelCatalog {
	raw := make([]rawAgyModel, 0, len(legacy.AvailableModels))
	seen := make(map[string]bool, len(legacy.AvailableModels))
	for _, m := range legacy.AvailableModels {
		id := strings.TrimSpace(m.ModelID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		raw = append(raw, rawAgyModel{
			id:          id,
			name:        strings.TrimSpace(m.Name),
			description: strings.TrimSpace(m.Description),
		})
	}
	cat := collapseAgyModels(raw)
	if cur := strings.TrimSpace(legacy.CurrentModelID); cur != "" {
		defFamily, defEffort := cat.normalizeReported(cur, "")
		for i := range cat.models {
			if cat.models[i].ID == defFamily || strings.EqualFold(cat.models[i].ID, defFamily) {
				cat.models[i].Default = true
				if defEffort != "" && !cat.models[i].NoEffort && cat.models[i].DefaultEffort == "" {
					if len(cat.models[i].Efforts) == 0 || slices.Contains(cat.models[i].Efforts, defEffort) {
						cat.models[i].DefaultEffort = defEffort
					}
				}
				break
			}
		}
	}
	return cat
}

func discoverModelCatalogCLI(ctx context.Context, binary string, env proc.Env) agyModelCatalog {
	cliCtx, cancel := context.WithTimeout(ctx, modelsFallbackTimeout)
	defer cancel()

	p, err := proc.Start(proc.Config{
		Binary:  binary,
		Args:    []string{"models"},
		BaseEnv: env,
	})
	if err != nil {
		return agyModelCatalog{}
	}
	_ = p.Stdin.Close()

	done := make(chan struct{})
	stopDone := make(chan struct{})
	go func() {
		defer close(stopDone)
		select {
		case <-cliCtx.Done():
			stopCtx, stopCancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
			_ = p.Stop(stopCtx, 150*time.Millisecond)
			stopCancel()
		case <-done:
		}
	}()

	var out bytes.Buffer
	var readErr error
	n, err := io.Copy(&out, io.LimitReader(p.Stdout, maxModelsOutputBytes))
	if err != nil {
		readErr = err
	} else if n == maxModelsOutputBytes {
		_, readErr = io.Copy(io.Discard, p.Stdout)
	}
	exitCode, waitErr := p.Wait()
	close(done)
	<-stopDone
	if cliCtx.Err() != nil || readErr != nil || waitErr != nil || exitCode != 0 {
		return agyModelCatalog{}
	}
	return parseAgyModelCatalog(out.Bytes())
}

func parseAgyModelCatalog(out []byte) agyModelCatalog {
	lines := strings.Split(string(out), "\n")
	raw := make([]rawAgyModel, 0, len(lines))
	seen := make(map[string]bool, len(lines))
	for _, line := range lines {
		line = strings.TrimRight(line, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(strings.ToLower(trimmed), "fetching ") {
			continue
		}
		var id, name string
		if left, right, ok := strings.Cut(line, "\t"); ok {
			id, name = strings.TrimSpace(left), strings.TrimSpace(right)
		} else if loc := multiSpace.FindStringIndex(trimmed); loc != nil {
			id, name = strings.TrimSpace(trimmed[:loc[0]]), strings.TrimSpace(trimmed[loc[1]:])
		} else {
			continue
		}
		if id == "" || strings.ContainsAny(id, " \t") || seen[id] {
			continue
		}
		seen[id] = true
		raw = append(raw, rawAgyModel{id: id, name: name})
	}
	return collapseAgyModels(raw)
}

func parseLevelModelID(id string) (family string, sep byte, level string, ok bool) {
	for _, s := range agyColonSuffixes {
		n := len(id) - len(s.word) - 1
		if n > 0 && id[n] == ':' && id[n+1:] == s.word {
			return id[:n], ':', s.level, true
		}
	}
	for _, s := range agyHyphenSuffixes {
		n := len(id) - len(s.word) - 1
		if n > 0 && id[n] == '-' && id[n+1:] == s.word {
			return id[:n], '-', s.level, true
		}
	}
	return "", 0, "", false
}

func parseNameEffort(name string) (baseName, level string) {
	trimmed := strings.TrimSpace(name)
	open := strings.LastIndex(trimmed, " (")
	if open <= 0 || !strings.HasSuffix(trimmed, ")") {
		return trimmed, ""
	}
	inner := strings.TrimSpace(trimmed[open+2 : len(trimmed)-1])
	switch strings.ToLower(inner) {
	case "none", "off":
		level = "none"
	case "minimal", "extra low", "extra-low":
		level = "minimal"
	case "low":
		level = "low"
	case "medium":
		level = "medium"
	case "high":
		level = "high"
	case "xhigh", "extra high", "extra-high", "extra":
		level = "xhigh"
	case "max":
		level = "max"
	default:
		return trimmed, ""
	}
	return strings.TrimSpace(trimmed[:open]), level
}

func stripColonLabel(name, id string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return ""
	}
	if _, sep, _, ok := parseLevelModelID(id); ok && sep == ':' {
		if idx := strings.LastIndexByte(id, ':'); idx > 0 {
			suffix := id[idx:]
			if base, cut := strings.CutSuffix(trimmed, suffix); cut && base != "" {
				return base
			}
		}
	}
	return trimmed
}

type agyFamilyGroup struct {
	id       string
	colon    bool
	variants []rawAgyModel
	idLevels []string
}

func collapseAgyModels(raw []rawAgyModel) agyModelCatalog {
	if len(raw) == 0 {
		return agyModelCatalog{}
	}

	rawByID := make(map[string]rawAgyModel, len(raw))
	colonCount := make(map[string]int)
	for _, entry := range raw {
		rawByID[entry.id] = entry
		if family, sep, _, ok := parseLevelModelID(entry.id); ok && sep == ':' {
			colonCount[family]++
		}
	}

	isColonFamily := make(map[string]bool)
	for family, count := range colonCount {
		if count >= 2 {
			isColonFamily[family] = true
		} else if count == 1 {
			if _, hasBase := rawByID[family]; hasBase {
				isColonFamily[family] = true
			}
		}
	}

	var groups []*agyFamilyGroup
	groupByKey := make(map[string]*agyFamilyGroup, len(raw))
	addToGroup := func(key string, colon bool, entry rawAgyModel, idLevel string) {
		g := groupByKey[key]
		if g == nil {
			g = &agyFamilyGroup{id: key, colon: colon}
			groupByKey[key] = g
			groups = append(groups, g)
		}
		g.variants = append(g.variants, entry)
		g.idLevels = append(g.idLevels, idLevel)
	}

	for _, entry := range raw {
		if isColonFamily[entry.id] {
			addToGroup(entry.id, true, entry, "")
			continue
		}
		if family, sep, level, ok := parseLevelModelID(entry.id); ok {
			if sep == ':' && isColonFamily[family] {
				addToGroup(family, true, entry, level)
				continue
			}
			if sep == '-' {
				addToGroup(family, false, entry, level)
				continue
			}
		}
		addToGroup(entry.id, false, entry, "")
	}

	models := make([]protocol.ModelInfo, 0, len(groups))
	hyphenFamilies := make(map[string]bool)
	variants := make(map[string]map[string]string)
	concreteToFamily := make(map[string]concreteModelRef)

	for _, g := range groups {
		if len(g.variants) == 1 {
			v := g.variants[0]
			models = append(models, protocol.ModelInfo{
				ID:          v.id,
				Name:        v.name,
				Description: v.description,
				NoEffort:    true,
			})
			continue
		}

		seenNamed := make(map[string]bool, len(g.variants))
		seenLeveledNamed := make(map[string]bool, len(g.variants))
		allVariantsNamed := true
		allLeveledNamed := true
		bareUnnamed := false
		leveledCount := 0
		for _, v := range g.variants {
			_, lv := parseNameEffort(v.name)
			if lv == "" || seenNamed[lv] {
				allVariantsNamed = false
			} else {
				seenNamed[lv] = true
			}
			if v.id == g.id {
				bareUnnamed = lv == ""
			} else {
				leveledCount++
				if lv == "" || seenLeveledNamed[lv] {
					allLeveledNamed = false
				} else {
					seenLeveledNamed[lv] = true
				}
			}
		}
		useAllNameEfforts := allVariantsNamed
		useLeveledNameEfforts := !useAllNameEfforts && bareUnnamed && leveledCount > 0 && allLeveledNamed

		efforts := make([]string, 0, len(g.variants))
		vmap := make(map[string]string, len(g.variants))
		var bareEntry *rawAgyModel
		var highEntry *rawAgyModel

		for i, v := range g.variants {
			lv := g.idLevels[i]
			if useAllNameEfforts {
				_, lv = parseNameEffort(v.name)
			} else if useLeveledNameEfforts {
				if v.id == g.id {
					lv = ""
				} else {
					_, lv = parseNameEffort(v.name)
				}
			}
			if v.id == g.id {
				e := v
				bareEntry = &e
			}
			if lv == "high" && highEntry == nil {
				e := v
				highEntry = &e
			}
			if lv != "" {
				efforts = append(efforts, lv)
				if _, exists := vmap[lv]; !exists {
					vmap[lv] = v.id
				}
				if v.id != g.id {
					concreteToFamily[v.id] = concreteModelRef{family: g.id, effort: lv}
				}
			}
		}

		labelSource := g.variants[0]
		if bareEntry != nil {
			labelSource = *bareEntry
		} else if highEntry != nil {
			labelSource = *highEntry
		}
		name, _ := parseNameEffort(labelSource.name)
		if g.colon {
			name = stripColonLabel(name, labelSource.id)
		}
		desc := labelSource.description
		if desc == "" {
			for _, v := range g.variants {
				if v.description != "" {
					desc = v.description
					break
				}
			}
		}

		ordered := protocol.OrderEfforts(efforts)
		if len(vmap) > 0 {
			variants[g.id] = vmap
		}
		if !g.colon {
			hyphenFamilies[g.id] = true
		}
		models = append(models, protocol.ModelInfo{
			ID:          g.id,
			Name:        name,
			Description: desc,
			Efforts:     ordered,
			NoEffort:    len(ordered) == 0,
		})
	}

	byID := make(map[string]protocol.ModelInfo, len(models))
	for _, m := range models {
		byID[m.ID] = m
	}
	for i, m := range models {
		baseID, tiered := strings.CutSuffix(m.ID, "-tiered")
		if !tiered {
			continue
		}
		base, ok := byID[baseID]
		if !ok {
			continue
		}
		if len(m.Efforts) == 0 && len(base.Efforts) > 0 {
			models[i].Efforts = slices.Clone(base.Efforts)
			models[i].NoEffort = false
		}
		if (m.Name == "" || m.Name == m.ID) && base.Name != "" && base.Name != baseID {
			models[i].Name = base.Name + " (Tiered)"
		}
	}

	dedupeDisplayNames(models)

	return agyModelCatalog{
		models:           models,
		hyphenFamilies:   hyphenFamilies,
		variants:         variants,
		concreteToFamily: concreteToFamily,
	}
}

func normalizeModelTokens(s string) string {
	var b strings.Builder
	needSep := false
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if needSep && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			needSep = false
		} else {
			needSep = true
		}
	}
	return b.String()
}

func nameMatchesModelID(name, id string) bool {
	base, _ := parseNameEffort(name)
	nt := normalizeModelTokens(base)
	if nt == "" {
		return false
	}
	family := id
	if f, sep, _, ok := parseLevelModelID(id); ok && sep == '-' {
		family = f
	}
	return nt == normalizeModelTokens(family)
}

func idDisplayLabel(id string) string {
	if strings.ContainsAny(id, "/:") {
		return id
	}
	parts := strings.Split(id, "-")
	for i, p := range parts {
		if p == "" {
			continue
		}
		parts[i] = strings.ToUpper(p[:1]) + p[1:]
	}
	return strings.Join(parts, " ")
}

func dedupeDisplayNames(models []protocol.ModelInfo) {
	byName := make(map[string][]int, len(models))
	for i, m := range models {
		key := strings.ToLower(strings.TrimSpace(m.Name))
		if key == "" {
			continue
		}
		byName[key] = append(byName[key], i)
	}
	for _, idxs := range byName {
		if len(idxs) < 2 {
			continue
		}
		for _, idx := range idxs {
			if !nameMatchesModelID(models[idx].Name, models[idx].ID) {
				models[idx].Name = idDisplayLabel(models[idx].ID)
			}
		}
	}
	second := make(map[string][]int, len(models))
	for i, m := range models {
		key := strings.ToLower(strings.TrimSpace(m.Name))
		if key == "" {
			continue
		}
		second[key] = append(second[key], i)
	}
	for _, idxs := range second {
		if len(idxs) < 2 {
			continue
		}
		for _, idx := range idxs {
			models[idx].Name = models[idx].ID
		}
	}
}

func composeLaunchModel(modelID, effort string) string {
	if effort == "" {
		return modelID
	}
	family, sep, level, ok := parseLevelModelID(modelID)
	if ok && sep == '-' && level != effort {
		return family
	}
	return modelID
}

func (c agyModelCatalog) reconcileEffort(modelID, effort string) string {
	modelID = strings.TrimSpace(modelID)
	effort = strings.TrimSpace(effort)
	if effort == "" {
		return ""
	}
	target := modelID
	if target != "" {
		if ref, ok := c.concreteToFamily[target]; ok {
			target = ref.family
		} else if _, found := protocol.ResolveModel(c.models, target); !found {
			if family, _, _, ok := parseLevelModelID(target); ok {
				if _, ok := protocol.ResolveModel(c.models, family); ok {
					target = family
				}
			}
		}
	}
	reconciled, _ := protocol.ReconcileEffort(c.models, target, effort)
	if reconciled == "minimal" {
		if m, ok := protocol.ResolveModel(c.models, target); !ok || c.variants[m.ID]["minimal"] == "" {
			return ""
		}
	}
	return reconciled
}

func (c agyModelCatalog) resolveLaunch(modelID, effort string) (launchModel, launchEffort string) {
	modelID = strings.TrimSpace(modelID)
	effort = strings.TrimSpace(effort)

	baseModel := modelID
	if modelID != "" && effort != "" {
		if ref, ok := c.concreteToFamily[modelID]; ok {
			baseModel = ref.family
		} else if _, found := protocol.ResolveModel(c.models, modelID); !found {
			if family, _, _, ok := parseLevelModelID(modelID); ok {
				if _, ok := protocol.ResolveModel(c.models, family); ok {
					baseModel = family
				}
			}
		}
	}

	if resolvedModel, hasModel := protocol.ResolveModel(c.models, baseModel); hasModel {
		if resolvedModel.NoEffort {
			launchEffort = ""
		} else if effort != "" {
			launchEffort, _ = protocol.ReconcileEffort(c.models, resolvedModel.ID, effort)
		}
		targetFamily := resolvedModel.ID
		if launchEffort != "" {
			if variants := c.variants[targetFamily]; variants != nil {
				if concrete, ok := variants[launchEffort]; ok {
					if concrete != targetFamily+"-"+launchEffort || !slices.Contains(agyEffortLevels, launchEffort) {
						return concrete, ""
					}
				}
			}
			if launchEffort == "minimal" {
				launchEffort = ""
			}
		}
		if modelID == "" {
			return "", launchEffort
		}
		if baseModel != modelID {
			return resolvedModel.ID, launchEffort
		}
		return composeLaunchModel(resolvedModel.ID, launchEffort), launchEffort
	}

	if effort == "minimal" {
		effort = ""
	}
	return composeLaunchModel(baseModel, effort), effort
}

func (c agyModelCatalog) normalizeReported(raw, configuredModel string) (model, effort string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	if ref, ok := c.concreteToFamily[raw]; ok {
		return ref.family, ref.effort
	}
	family, sep, level, ok := parseLevelModelID(raw)
	if !ok {
		return raw, ""
	}
	if sep == ':' && c.variants[family] != nil && c.variants[family][level] == raw {
		return family, level
	}
	if sep == '-' && (c.hyphenFamilies[family] || (configuredModel != "" && strings.EqualFold(configuredModel, family))) {
		return family, level
	}
	return raw, ""
}
