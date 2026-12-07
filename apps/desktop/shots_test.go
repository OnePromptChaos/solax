package main

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote/remotetest"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/ir"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestShots(t *testing.T) {
	dir := os.Getenv("SOLAX_SHOTS")
	if dir == "" {
		t.Skip("set SOLAX_SHOTS to a folder to draw the pages")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, dark := range []bool{true, false} {
		shots := map[string]func(cn *connector){
			"chat": func(cn *connector) { cn.sh.Replace(route.Chat()) },
			"chat-empty": func(cn *connector) {
				cn.sh.Replace(route.Chat())
				seedSample(cn, func(s *remote.Snapshot) { s.Messages = nil })
			},
			"chat-working": func(cn *connector) {
				cn.sh.Replace(route.Chat())
				seedSample(cn, func(s *remote.Snapshot) {
					s.Messages = append(s.Messages, protocol.Message{ID: "m5", Seq: 5, Author: protocol.Author{Kind: "human"}, Text: "give coder the README task"})
				})
				cn.rem.SetSuperWaiting(true)
			},
			"chat-events": func(cn *connector) {
				cn.sh.Replace(route.Chat())
				seedSample(cn, func(s *remote.Snapshot) {
					sys := func(id, text string) protocol.Message {
						return protocol.Message{ID: id, Seq: int64(len(s.Messages) + 1), Author: protocol.Author{Kind: "system"}, Text: text}
					}
					s.Messages = append(s.Messages,
						sys("e1", "[task tsk_3] agent coder: done"),
						sys("e2", "[task tsk_2] agent reviewer: failed"),
						sys("e3", "[workflow wfl_1] fix-until-pass: asks: The demo loop ran 3 rounds. Ship it?"),
						sys("e4", "[workflow wfl_2] update-and-review: done"),
						sys("e5", "[task tsk_1] agent coder: cancelled by the user"),
					)
				})
			},
			"tasks": func(cn *connector) { cn.sh.Replace(route.Tasks()) },
			"task":  func(cn *connector) { cn.sh.Replace(route.Task("tsk_3")) },
			"task-live": func(cn *connector) {
				cn.sh.Replace(route.Task("tsk_1"))
				seedSample(cn, liveSession(remotetest.LongSession(time.Now())))
			},
			"agents":          func(cn *connector) { cn.sh.Replace(route.Agents()) },
			"agent-new":       func(cn *connector) { cn.sh.Replace(route.Agents()) },
			"projects":        func(cn *connector) { cn.sh.Replace(route.Projects()) },
			"project-new":     func(cn *connector) { cn.sh.Replace(route.Projects()) },
			"project-managed": func(cn *connector) { cn.sh.Replace(route.Project("prj_3")) },
			"machines":        func(cn *connector) { cn.sh.Replace(route.Machines()) },
			"settings":        func(cn *connector) { cn.sh.Replace(route.Settings()) },
			"tasks-agent":     func(cn *connector) { cn.sh.Replace(route.Tasks()) },
			"tasks-empty": func(cn *connector) {
				cn.sh.Replace(route.Tasks())
				seedSample(cn, func(s *remote.Snapshot) { s.Tasks = nil })
			},
			"chat-unset": func(cn *connector) {
				cn.sh.Replace(route.Chat())
				seedSample(cn, func(s *remote.Snapshot) { s.Agents, s.Messages = nil, nil })
			},
			"palette":       func(cn *connector) { cn.sh.Run("palette.open") },
			"confirm":       func(cn *connector) { cn.sh.Replace(route.Task("tsk_1")) },
			"tasks-flat":    func(cn *connector) { cn.sh.Replace(route.Tasks()) },
			"workflows":     func(cn *connector) { cn.sh.Replace(route.Workflows()) },
			"workflow-run":  func(cn *connector) { cn.sh.Replace(route.Workflow("wfl_1")) },
			"workflow-done": func(cn *connector) { cn.sh.Replace(route.Workflow("wfl_2")) },
			"workflow-live": func(cn *connector) {
				cn.sh.Replace(route.Workflow("wfl_3"))
				followSample(cn)
			},
			"workflow-live-rail": func(cn *connector) {
				cn.sh.Replace(route.Workflow("wfl_2"))
				followSample(cn)
			},
			"workflow-run-rail":    func(cn *connector) { cn.sh.Replace(route.Workflow("wfl_2")) },
			"workflow-failed-rail": func(cn *connector) { cn.sh.Replace(route.Workflow("wfl_2")) },
			"workflow-failed":      func(cn *connector) { cn.sh.Replace(route.Workflow("wfl_4")) },
			"workflow-start":       func(cn *connector) { cn.sh.Replace(route.Workflow("wfl_5")) },
			"workflow-saved":       func(cn *connector) { cn.sh.Replace(route.Workflow("fix-until-pass")) },
		}
		drive := map[string]func(*connector, *ui.Tester) error{
			"task":        click(locales.ToolsUsed(2)),
			"agent-new":   click(locales.NewAgent()),
			"project-new": click(locales.NewProject()),
			"confirm":     click(locales.TaskCancel()),
			"tasks-agent": groupBy(locales.GroupByAgent()),
			"tasks-flat":  groupBy(locales.GroupByNone()),

			"workflow-live-rail":   railThen(route.Workflow("wfl_3")),
			"workflow-run-rail":    railThen(route.Workflow("wfl_1")),
			"workflow-failed-rail": railThen(route.Workflow("wfl_4")),
		}
		for page, setup := range shots {
			cn := sampleConnector(t)
			setup(cn)
			tt := ui.NewTester(cn.sh.View, 1000, 640)
			tt.SetTitleBar(ui.TitleBar{Height: 28, Left: 78})
			tt.SetDark(dark)
			tt.SetScale(2)
			if fn, ok := drive[page]; ok {
				if err := fn(cn, tt); err != nil {
					t.Fatalf("%s: %v", page, err)
				}
				tt.Move(0, 0)
			}
			tt.Advance(time.Second)
			tt.Frame()
			name := page
			if dark {
				name += "-dark"
			}
			writePNG(t, filepath.Join(dir, name+".png"), tt)
		}
	}
}

func click(label string) func(*connector, *ui.Tester) error {
	return func(_ *connector, tt *ui.Tester) error { return tt.Click(label) }
}

func railThen(loc string) func(*connector, *ui.Tester) error {
	return func(cn *connector, tt *ui.Tester) error {
		if err := tt.Click(locales.WorkflowRail()); err != nil {
			return err
		}
		cn.sh.Replace(loc)
		return nil
	}
}

func groupBy(item string) func(*connector, *ui.Tester) error {
	return func(_ *connector, tt *ui.Tester) error {
		if err := tt.Click(locales.GroupTasks()); err != nil {
			return err
		}
		return tt.ChooseMenuItem(item)
	}
}

func writePNG(t *testing.T, path string, tt *ui.Tester) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func followSample(cn *connector) {
	seedSample(cn, liveSession([]ir.Event{{Seq: 1, Type: ir.ItemStarted, At: time.Now(),
		Item: &ir.Item{ID: "t1", Kind: ir.ItemToolCall, Status: ir.StatusInProgress, Tool: remotetest.Bash("go test ./internal/auth/...")}}}))
}

func liveSession(evs []ir.Event) func(*remote.Snapshot) {
	return func(s *remote.Snapshot) {
		s.Tasks[0].SessionID = "ses_1"
		s.Sessions["ses_1"] = remote.Session{Events: evs}
	}
}
