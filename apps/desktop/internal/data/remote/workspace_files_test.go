package remote

import (
	"encoding/base64"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestTaskWorkspace(t *testing.T) {
	s := New(func(fn func()) { fn() })
	s.Seed(Snapshot{
		Machines: []protocol.Machine{
			{ID: "mac_1", Name: "alpha", State: protocol.MachineApproved, Online: true},
			{ID: "mac_2", Name: "beta", State: protocol.MachineApproved, Online: false},
		},
		Projects: []protocol.Project{
			{ID: "prj_1", Name: "solax", MachineID: "mac_1", Machine: "alpha", Path: "/repo/solax", Online: true},
			{ID: "prj_2", Name: "solax", MachineID: "mac_2", Machine: "beta", Path: "/srv/solax", Online: false},
			{ID: "prj_3", Name: "unique", MachineID: "mac_1", Machine: "alpha", Path: "/repo/unique", Online: true},
		},
	})
	s.data.cwds["task/tsk_cwd"] = "/work/from-cwd"

	mid, root, online := s.TaskWorkspace(protocol.Task{ID: "t1", ProjectID: "prj_1"})
	if mid != "mac_1" || root != "/repo/solax" || !online {
		t.Fatalf("by ProjectID = (%q, %q, %v), want (mac_1, /repo/solax, true)", mid, root, online)
	}

	mid, root, online = s.TaskWorkspace(protocol.Task{ID: "t2", Project: "solax", MachineID: "mac_2"})
	if mid != "mac_2" || root != "/srv/solax" || online {
		t.Fatalf("by Project+MachineID = (%q, %q, %v), want (mac_2, /srv/solax, false)", mid, root, online)
	}

	mid, root, online = s.TaskWorkspace(protocol.Task{ID: "t3", Project: "unique"})
	if mid != "mac_1" || root != "/repo/unique" || !online {
		t.Fatalf("by unique Project = (%q, %q, %v), want (mac_1, /repo/unique, true)", mid, root, online)
	}

	mid, root, online = s.TaskWorkspace(protocol.Task{ID: "t_ambig", Project: "solax"})
	if mid != "" || root != "" || online {
		t.Fatalf("ambiguous Project without machine = (%q, %q, %v), want empty", mid, root, online)
	}

	mid, root, online = s.TaskWorkspace(protocol.Task{ID: "tsk_cwd", MachineID: "mac_1"})
	if mid != "mac_1" || root != "/work/from-cwd" || !online {
		t.Fatalf("by cwd fallback = (%q, %q, %v), want (mac_1, /work/from-cwd, true)", mid, root, online)
	}

	mid, root, online = s.TaskWorkspace(protocol.Task{ID: "tsk_child", ParentSessionID: "task/tsk_cwd", MachineID: "mac_2"})
	if mid != "mac_2" || root != "/work/from-cwd" || online {
		t.Fatalf("by root cwd fallback = (%q, %q, %v), want (mac_2, /work/from-cwd, false)", mid, root, online)
	}
}

func TestWorkspaceFilesCacheDedupErrorAndTruncatedQuery(t *testing.T) {
	origNow := workspaceFilesNow
	origTTL := workspaceFilesTTL
	origDebounce := workspaceFilesDebounce
	origErrHold := workspaceFilesErrorHold
	t.Cleanup(func() {
		workspaceFilesNow = origNow
		workspaceFilesTTL = origTTL
		workspaceFilesDebounce = origDebounce
		workspaceFilesErrorHold = origErrHold
	})

	var clockMu sync.Mutex
	curTime := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	workspaceFilesNow = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curTime
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		curTime = curTime.Add(d)
		clockMu.Unlock()
	}
	workspaceFilesTTL = 30 * time.Second
	workspaceFilesDebounce = 25 * time.Millisecond
	workspaceFilesErrorHold = 2 * time.Second

	var mu sync.Mutex
	var reqs []protocol.WorkspaceFilesRequest
	var failNext bool
	var truncated bool
	var gate chan struct{}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/machines/mac_1/files" {
			http.NotFound(w, r)
			return
		}
		var req protocol.WorkspaceFilesRequest
		if err := json.UnmarshalRead(r.Body, &req); err != nil {
			http.Error(w, `{"error":"bad json"}`, http.StatusBadRequest)
			return
		}
		mu.Lock()
		reqs = append(reqs, req)
		g := gate
		fail := failNext
		failNext = false
		trunc := truncated
		mu.Unlock()

		if g != nil {
			<-g
		}
		if fail {
			http.Error(w, `{"error":"daemon busy"}`, http.StatusInternalServerError)
			return
		}
		res := protocol.WorkspaceFilesResult{Root: req.Path, Truncated: trunc}
		if req.Query == "" {
			res.Entries = []protocol.WorkspaceFileEntry{
				{Path: "README.md"},
				{Path: "src", IsDirectory: true},
				{Path: "src/main.go"},
			}
		} else {
			res.Entries = []protocol.WorkspaceFileEntry{
				{Path: "deep/nested/" + req.Query + ".go"},
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.MarshalWrite(w, res)
	}))
	t.Cleanup(ts.Close)

	l := newLoop(t)
	s := New(l.post)
	t.Cleanup(s.Disconnect)
	var notifications int
	unsub := s.Files().Subscribe(func() { notifications++ })
	t.Cleanup(unsub)

	if entries, loading, errText := s.WorkspaceFiles("mac_1", "/repo", ""); len(entries) != 0 || loading || errText == "" {
		t.Fatalf("without client = (%v, %v, %q), want error without loading", entries, loading, errText)
	}

	s.Seed(Snapshot{Client: client.New(ts.URL, "")})

	mu.Lock()
	failNext = true
	mu.Unlock()
	entries, loading, errText := s.WorkspaceFiles("mac_1", "/repo", "")
	if len(entries) != 0 || !loading || errText != "" {
		t.Fatalf("first fetch start = (%v, %v, %q)", entries, loading, errText)
	}
	l.until("error settled", func() bool { return notifications == 1 })
	entries, loading, errText = s.WorkspaceFiles("mac_1", "/repo", "")
	if len(entries) != 0 || loading || errText == "" {
		t.Fatalf("after failure = (%v, %v, %q), want error", entries, loading, errText)
	}
	if len(reqs) != 1 {
		t.Fatalf("error hold re-fetched immediately: reqs=%d", len(reqs))
	}

	advance(3 * time.Second)
	ch := make(chan struct{})
	mu.Lock()
	gate = ch
	mu.Unlock()

	_, loading, _ = s.WorkspaceFiles("mac_1", "/repo", "")
	if !loading {
		t.Fatal("expected retry after error hold expired")
	}
	_, loading2, _ := s.WorkspaceFiles("mac_1", "/repo", "main")
	if !loading2 {
		t.Fatal("expected in-flight dedup while loading")
	}
	close(ch)
	mu.Lock()
	gate = nil
	mu.Unlock()

	l.until("index loaded", func() bool { return notifications == 2 })
	mu.Lock()
	gotReqs := slices.Clone(reqs)
	mu.Unlock()
	if len(gotReqs) != 2 || gotReqs[1].Limit != workspaceFilesIndexLimit || !gotReqs[1].IncludeDirs || gotReqs[1].Query != "" {
		t.Fatalf("unexpected requests after dedup: %+v", gotReqs)
	}

	entries, loading, errText = s.WorkspaceFiles("mac_1", "/repo", "main")
	if loading || errText != "" || len(entries) != 3 {
		t.Fatalf("cached non-truncated = (%+v, %v, %q)", entries, loading, errText)
	}
	mu.Lock()
	countBeforeTTL := len(reqs)
	mu.Unlock()
	if countBeforeTTL != 2 {
		t.Fatalf("unexpected extra request on cache hit: %d", countBeforeTTL)
	}

	advance(31 * time.Second)
	mu.Lock()
	truncated = true
	mu.Unlock()
	entries, loading, errText = s.WorkspaceFiles("mac_1", "/repo", "")
	if !loading || errText != "" || len(entries) != 3 {
		t.Fatalf("stale-while-revalidate = (%+v, %v, %q)", entries, loading, errText)
	}
	l.until("refreshed truncated index", func() bool { return notifications == 3 })

	entries, loading, errText = s.WorkspaceFiles("mac_1", "/repo", "foo")
	if !loading || errText != "" || len(entries) != 3 {
		t.Fatalf("truncated query start (foo) = (%+v, %v, %q)", entries, loading, errText)
	}
	entries, loading, errText = s.WorkspaceFiles("mac_1", "/repo", "foobar")
	if !loading || errText != "" || len(entries) != 3 {
		t.Fatalf("truncated query supersede (foobar) = (%+v, %v, %q)", entries, loading, errText)
	}

	l.until("debounced query loaded", func() bool { return notifications == 4 })
	entries, loading, errText = s.WorkspaceFiles("mac_1", "/repo", "foobar")
	if loading || errText != "" || len(entries) != 1 || entries[0].Path != "deep/nested/foobar.go" {
		t.Fatalf("debounced query result = (%+v, %v, %q)", entries, loading, errText)
	}
	mu.Lock()
	finalReqs := slices.Clone(reqs)
	mu.Unlock()
	if len(finalReqs) != 4 || finalReqs[3].Query != "foobar" || finalReqs[3].Limit != workspaceFilesQueryLimit || !finalReqs[3].IncludeDirs {
		t.Fatalf("debounced requests = %+v, want only foobar query after debounce", finalReqs)
	}
}

func TestSendTaskAndStartProjectSessionWithImages(t *testing.T) {
	img1 := acp.ContentBlockImage{
		Data:     base64.StdEncoding.EncodeToString([]byte("png-bytes-1")),
		MIMEType: "image/png",
	}
	img2 := acp.ContentBlockImage{
		Data:     base64.StdEncoding.EncodeToString([]byte("png-bytes-2")),
		MIMEType: "image/png",
	}

	want := protocol.Task{
		ID: "imgtask", SessionID: "runtime", ProjectID: "pr", TargetKind: protocol.TargetDirect, Runtime: protocol.KindClaude, RequestedBy: "human", State: protocol.TaskRunning,
	}
	sv := newServer(t, func(sv *server) { sv.taskReply = want })
	s, l, r := connected(t, sv)

	var started protocol.Task
	var errs []error
	s.StartProjectSession("pr", SessionTarget{Runtime: protocol.KindClaude}, "   ", []acp.ContentBlockImage{img1}, func(j protocol.Task, err error) {
		started = j
		errs = append(errs, err)
	})
	l.until("image-only project session", func() bool { return len(errs) == 1 })
	if errs[0] != nil || started != want || len(r.errs) != 0 {
		t.Fatalf("image-only start: task=%+v errs=%v remErrs=%v", started, errs, r.errs)
	}

	s.SendTask(started, "describe both", []acp.ContentBlockImage{img1, img2}, func(err error) {
		errs = append(errs, err)
	})
	l.until("text+images follow-up", func() bool { return len(errs) == 2 })

	s.SendTask(started, "", []acp.ContentBlockImage{img2}, func(err error) {
		errs = append(errs, err)
	})
	l.until("image-only follow-up", func() bool { return len(errs) == 3 })

	if errs[1] != nil || errs[2] != nil || len(r.errs) != 0 {
		t.Fatalf("follow-up errs=%v remErrs=%v", errs, r.errs)
	}

	sv.with(func() {
		if len(sv.prompts) != 3 {
			t.Fatalf("prompts = %d, want 3", len(sv.prompts))
		}
		imgAt := func(blocks []acp.ContentBlock, idx int) acp.ContentBlockImage {
			img, ok := blocks[idx].(acp.ContentBlockImage)
			if !ok {
				t.Fatalf("block[%d] = %T, want ContentBlockImage", idx, blocks[idx])
			}
			return img
		}
		if got := sv.prompts[0].Prompt; len(got) != 1 || !sameImages([]acp.ContentBlockImage{imgAt(got, 0)}, []acp.ContentBlockImage{img1}) {
			t.Fatalf("prompt[0] (image-only start) = %#v, want [img1]", got)
		}
		if got := sv.prompts[1].Prompt; len(got) != 3 || protocol.Text(got) != "describe both" || !sameImages([]acp.ContentBlockImage{imgAt(got, 1), imgAt(got, 2)}, []acp.ContentBlockImage{img1, img2}) {
			t.Fatalf("prompt[1] (text+2 images) = %#v", got)
		}
		if got := sv.prompts[2].Prompt; len(got) != 1 || !sameImages([]acp.ContentBlockImage{imgAt(got, 0)}, []acp.ContentBlockImage{img2}) {
			t.Fatalf("prompt[2] (image-only follow-up) = %#v, want [img2]", got)
		}
	})

	d1 := s.draft("dedup", submission{body: "hi", images: []acp.ContentBlockImage{img1}})
	d2 := s.draft("dedup", submission{body: "hi", images: []acp.ContentBlockImage{img1}})
	d3 := s.draft("dedup", submission{body: "hi", images: []acp.ContentBlockImage{img2}})
	if d1.key != d2.key {
		t.Fatalf("same text+images produced different idempotency keys")
	}
	if d3.key == d1.key {
		t.Fatalf("different images reused idempotency key")
	}
}

func TestWorkspaceFilesInvalidatedRootDoesNotClearNewerQueries(t *testing.T) {
	origDebounce := workspaceFilesDebounce
	t.Cleanup(func() { workspaceFilesDebounce = origDebounce })
	workspaceFilesDebounce = 15 * time.Millisecond

	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	firstReturned := make(chan struct{})
	var mu sync.Mutex
	var reqCount int

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req protocol.WorkspaceFilesRequest
		if err := json.UnmarshalRead(r.Body, &req); err != nil {
			http.Error(w, `{"error":"bad json"}`, http.StatusBadRequest)
			return
		}
		mu.Lock()
		reqCount++
		n := reqCount
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			close(firstStarted)
			<-releaseFirst
			_ = json.MarshalWrite(w, protocol.WorkspaceFilesResult{
				Root:    req.Path,
				Entries: []protocol.WorkspaceFileEntry{{Path: "stale.go"}},
			})
			close(firstReturned)
			return
		}
		if req.Query == "" {
			_ = json.MarshalWrite(w, protocol.WorkspaceFilesResult{
				Root:      req.Path,
				Truncated: true,
				Entries:   []protocol.WorkspaceFileEntry{{Path: "fresh.go"}},
			})
			return
		}
		_ = json.MarshalWrite(w, protocol.WorkspaceFilesResult{
			Root:    req.Path,
			Entries: []protocol.WorkspaceFileEntry{{Path: "deep/" + req.Query + ".go"}},
		})
	}))
	t.Cleanup(ts.Close)

	l := newLoop(t)
	s := New(l.post)
	t.Cleanup(s.Disconnect)
	var notifications int
	unsub := s.Files().Subscribe(func() { notifications++ })
	t.Cleanup(unsub)
	s.Seed(Snapshot{Client: client.New(ts.URL, "")})

	_, loading, _ := s.WorkspaceFiles("mac_1", "/repo", "")
	if !loading {
		t.Fatal("expected initial load")
	}
	<-firstStarted

	s.InvalidateWorkspaceFiles("mac_1", "/repo")
	before := notifications
	_, loading, _ = s.WorkspaceFiles("mac_1", "/repo", "")
	if !loading {
		t.Fatal("expected fresh load after invalidation")
	}
	l.until("fresh root loaded", func() bool { return notifications > before })

	before = notifications
	_, loading, _ = s.WorkspaceFiles("mac_1", "/repo", "foo")
	if !loading {
		t.Fatal("expected debounced query load")
	}
	l.until("query loaded", func() bool { return notifications > before })

	close(releaseFirst)
	<-firstReturned
	deadline := time.After(200 * time.Millisecond)
drain:
	for {
		select {
		case fn := <-l.ch:
			fn()
		case <-deadline:
			break drain
		}
	}

	entries, loading, errText := s.WorkspaceFiles("mac_1", "/repo", "foo")
	if loading || errText != "" || len(entries) != 1 || entries[0].Path != "deep/foo.go" {
		t.Fatalf("invalidated root cleared newer query: entries=%+v loading=%v err=%q", entries, loading, errText)
	}
	entries, loading, errText = s.WorkspaceFiles("mac_1", "/repo", "")
	if loading || errText != "" || len(entries) != 1 || entries[0].Path != "fresh.go" {
		t.Fatalf("invalidated root overwrote fresh root: entries=%+v loading=%v err=%q", entries, loading, errText)
	}
	mu.Lock()
	gotCount := reqCount
	mu.Unlock()
	if gotCount != 3 {
		t.Fatalf("unexpected extra requests after stale root settled: %d, want 3", gotCount)
	}
}
