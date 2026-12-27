package protocol_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/austiecodes/solax/pkg/protocol"
)

func TestWorkspaceFilesJSONRoundTrip(t *testing.T) {
	req := protocol.WorkspaceFilesRequest{
		Path:        "/repo/solax",
		Query:       "api.go",
		Limit:       100,
		IncludeDirs: true,
	}
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var gotReq protocol.WorkspaceFilesRequest
	if err := json.Unmarshal(data, &gotReq); err != nil {
		t.Fatal(err)
	}
	if gotReq != req {
		t.Fatalf("WorkspaceFilesRequest round-trip = %+v, want %+v", gotReq, req)
	}

	minReqData, err := json.Marshal(protocol.WorkspaceFilesRequest{Path: "/repo/solax"})
	if err != nil {
		t.Fatal(err)
	}
	if string(minReqData) != `{"path":"/repo/solax"}` {
		t.Fatalf("minimal WorkspaceFilesRequest JSON = %s, want omitempty fields omitted", minReqData)
	}

	res := protocol.WorkspaceFilesResult{
		Root: "/repo/solax",
		Entries: []protocol.WorkspaceFileEntry{
			{Path: "pkg/protocol", IsDirectory: true},
			{Path: "pkg/protocol/api.go"},
		},
		Truncated: true,
	}
	resData, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(resData), `{"path":"pkg/protocol/api.go"}`) {
		t.Fatalf("WorkspaceFileEntry omitted is_directory expected in %s", resData)
	}
	var gotRes protocol.WorkspaceFilesResult
	if err := json.Unmarshal(resData, &gotRes); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotRes, res) {
		t.Fatalf("WorkspaceFilesResult round-trip = %+v, want %+v", gotRes, res)
	}

	minResData, err := json.Marshal(protocol.WorkspaceFilesResult{
		Root:    "/repo/solax",
		Entries: []protocol.WorkspaceFileEntry{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(minResData), "truncated") {
		t.Fatalf("WorkspaceFilesResult JSON should omit false truncated: %s", minResData)
	}
}

func TestPendingInputImageCountJSON(t *testing.T) {
	created := time.Date(2026, 12, 27, 16, 40, 0, 0, time.UTC)
	withImages := protocol.PendingInput{
		ID:         "in_1",
		SessionID:  "ses_1",
		Mode:       protocol.ModeFollowUp,
		State:      protocol.InputQueued,
		Author:     "user",
		MessageID:  "msg_1",
		Text:       "",
		ImageCount: 2,
		CreatedAt:  created,
	}
	data, err := json.Marshal(withImages)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"image_count":2`) {
		t.Fatalf("PendingInput JSON missing image_count: %s", data)
	}
	var got protocol.PendingInput
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got != withImages {
		t.Fatalf("PendingInput round-trip = %+v, want %+v", got, withImages)
	}

	textOnly := protocol.PendingInput{
		ID:        "in_2",
		SessionID: "ses_1",
		Mode:      protocol.ModeSteer,
		State:     protocol.InputSteering,
		Text:      "focus",
		CreatedAt: created,
	}
	textOnlyData, err := json.Marshal(textOnly)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(textOnlyData), "image_count") {
		t.Fatalf("PendingInput JSON should omit zero image_count: %s", textOnlyData)
	}
}
