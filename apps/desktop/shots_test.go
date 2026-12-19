package main

import (
	"encoding/json"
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
	acp "github.com/austiecodes/solax/pkg/acp/v2"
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
			"chat": func(cn *connector) { cn.sh.Replace(route.Chat) },
			"chat-empty": func(cn *connector) {
				cn.sh.Replace(route.Chat)
				seedSample(cn, func(s *remote.Snapshot) { delete(s.Sessions, "ses_s") })
			},
			"chat-working": func(cn *connector) {
				cn.sh.Replace(route.Chat)
				seedSample(cn, func(s *remote.Snapshot) {
					ses := s.Sessions["ses_s"]
					ses.Events = append(ses.Events, remotetest.Event(5, time.Now(), protocol.UserMessage("m5", "give coder the README task")))
					s.Sessions["ses_s"] = ses
					s.Chats[0].Busy = true
				})
			},
			"chat-model": func(cn *connector) {
				cn.sh.Replace(route.Chat)
				seedSample(cn, func(s *remote.Snapshot) {
					sup := &s.Agents[1]
					sup.Runtime, sup.Effort, sup.SessionID = protocol.KindClaude, "high", "ses_s"
					ses := s.Sessions["ses_s"]
					ses.Events = append(ses.Events,
						remotetest.Event(5, time.Now(), protocol.ModelOption("claude-opus-5-5")),
						remotetest.Event(6, time.Now(), protocol.Lifecycle{Kind: protocol.LifecycleStarted}.Update()))
					s.Sessions["ses_s"] = ses
				})
			},
			"chat-events": func(cn *connector) {
				cn.sh.Replace(route.Chat)
				seedSample(cn, func(s *remote.Snapshot) {
					ses := s.Sessions["ses_s"]
					remotetest.AddReport(&ses, "task", "tsk_3", "coder", "done", "")
					remotetest.AddReport(&ses, "task", "tsk_2", "reviewer", "failed", "")
					remotetest.AddReport(&ses, "workflow", "wfl_1", "fix-until-pass", "waiting", "The demo loop ran 3 rounds. Ship it?")
					remotetest.AddReport(&ses, "workflow", "wfl_2", "update-and-review", "done", "")
					remotetest.AddReport(&ses, "task", "tsk_1", "coder", "cancelled", "")
					s.Sessions["ses_s"] = ses
				})
			},
			"task": func(cn *connector) { cn.sh.Replace(route.Task("tsk_3")) },
			"agents-task": func(cn *connector) {
				cn.sh.Replace(route.Agents)
				cn.sh.Replace(route.Task("tsk_3"))
			},
			"task-live": func(cn *connector) {
				cn.sh.Replace(route.Task("tsk_1"))
				seedSample(cn, liveSession(remotetest.LongSession(time.Now())))
			},
			"agents":          func(cn *connector) { cn.sh.Replace(route.Agents) },
			"agent":           func(cn *connector) { cn.sh.Replace(route.Agent("coder")) },
			"agent-new":       func(cn *connector) { cn.sh.Replace(route.Agents) },
			"projects":        func(cn *connector) { cn.sh.Replace(route.Projects) },
			"project-new":     func(cn *connector) { cn.sh.Replace(route.Projects) },
			"project-managed": func(cn *connector) { cn.sh.Replace(route.Project("prj_3")) },
			"machines":        func(cn *connector) { cn.sh.Replace(route.Machines) },
			"machine":         func(cn *connector) { cn.sh.Replace(route.Machine("mac_1")) },
			"project":         func(cn *connector) { cn.sh.Replace(route.Project("prj_1")) },
			"settings":        func(cn *connector) { cn.sh.Replace(route.Settings) },
			"workspace":       func(cn *connector) { cn.sh.Replace(route.Chat) },
			"agent-filter":    func(cn *connector) { cn.sh.Replace(route.Chat) },
			"session-config": func(cn *connector) {
				cn.sh.Replace(route.Chat)
				seedSample(cn, func(s *remote.Snapshot) {
					models := []protocol.ModelInfo{
						{ID: "zai/glm-5.4", Name: "GLM-5.4", Provider: "magpie"},
						{ID: "google/gemini-4-neon", Name: "Gemini 4 Neon", Provider: "magpie"},
						{ID: "openai-codex/gpt-6-astra", Name: "GPT-6 Astra", Provider: "openai-codex"},
					}
					for i := range s.Machines[0].Runtimes {
						if s.Machines[0].Runtimes[i].Kind == protocol.KindPi {
							s.Machines[0].Runtimes[i].Models = models
						}
					}
					s.Agents[1].Model = "zai/glm-5.4"
				})
			},
			"tasks-empty": func(cn *connector) {
				cn.sh.Replace(route.Chat)
				seedSample(cn, func(s *remote.Snapshot) { s.Tasks = nil })
			},
			"chat-unset": func(cn *connector) {
				cn.sh.Replace(route.Chat)
				seedSample(cn, func(s *remote.Snapshot) {
					s.Agents, s.Chats = nil, nil
					delete(s.Sessions, "ses_s")
				})
			},
			"palette":       func(cn *connector) { cn.sh.Run("palette.open") },
			"confirm":       func(cn *connector) { cn.sh.Replace(route.Workflow("wfl_1")) },
			"workflows":     func(cn *connector) { cn.sh.Replace(route.Workflows) },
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
			"workflow-run-rail":      func(cn *connector) { cn.sh.Replace(route.Workflow("wfl_2")) },
			"workflow-failed-rail":   func(cn *connector) { cn.sh.Replace(route.Workflow("wfl_2")) },
			"workflow-failed":        func(cn *connector) { cn.sh.Replace(route.Workflow("wfl_4")) },
			"workflow-start":         func(cn *connector) { cn.sh.Replace(route.Workflow("wfl_5")) },
			"workflow-saved":         func(cn *connector) { cn.sh.Replace(route.Workflow("fix-until-pass")) },
			"workflow-saved-wide":    func(cn *connector) { cn.sh.Replace(route.Workflow("fix-until-pass")) },
			"workflow-saved-inspect": func(cn *connector) { cn.sh.Replace(route.Workflow("fix-until-pass")) },
			"workflow-saved-rail":    func(cn *connector) { cn.sh.Replace(route.Workflow("fix-until-pass")) },
			"workflow-pending": func(cn *connector) {
				cn.sh.Replace(route.Chat)
				seedSample(cn, func(s *remote.Snapshot) {
					saved := s.Items["fix-until-pass"].Saved
					now := time.Now()
					w := protocol.Workflow{
						ID: "wfl_6", Name: saved.Name, Title: saved.Name, RequestedBy: "super",
						State: protocol.WorkflowPending, Source: saved.Source, Meta: saved.Meta,
						Args:      json.RawMessage(`{"goal":"Add OAuth login","branch":"feat/oauth","maxRounds":3}`),
						CreatedAt: now, UpdatedAt: now,
					}
					s.Workflows.Runs = append([]protocol.Workflow{w}, s.Workflows.Runs...)
					s.Items[w.ID] = protocol.WorkflowItem{Run: &w}
					ses := s.Sessions["ses_s"]
					remotetest.AddReport(&ses, "workflow", w.ID, w.Title, "pending", "")
					s.Sessions["ses_s"] = ses
				})
				cn.sh.Open(route.Workflow("wfl_6"))
			},
			"workbench-chats": func(cn *connector) {
				cn.sh.ShowView("chats")
				cn.sh.Open(route.Agent("coder"))
				cn.sh.Open(route.Chat)
				cn.sh.Open(route.Task("tsk_1"))
			},
			"workbench-agents": func(cn *connector) {
				cn.sh.ShowView("agents")
				cn.sh.Open(route.Agent("coder"))
				cn.sh.Open(route.Task("tsk_1"))
			},
			"workbench-promoted": func(cn *connector) {
				cn.sh.Run("sidebar.toggle")
				cn.sh.OpenInTab(route.Task("tsk_1"))
				cn.sh.Open(route.Workflow("wfl_1"))
			},
			"workbench-info": func(cn *connector) {
				cn.sh.ShowView("chats")
				cn.sh.Open(route.Chat)
				cn.sh.Open(route.TaskInfo("tsk_3"))
			},
		}
		drive := map[string]func(*connector, *ui.Tester) error{
			"task":        click(locales.ToolsUsed(2)),
			"agent-new":   click(locales.NewAgent()),
			"project-new": click(locales.NewProject()),
			"confirm":     click(locales.WorkflowCancel()),
			"workspace":   click("solax"),
			"agent-filter": func(_ *connector, tt *ui.Tester) error {
				if err := tt.Click(locales.SideFilterAgents()); err != nil {
					return err
				}
				tt.Frame()
				return tt.Click("coder")
			},
			"session-config": click("zai/glm-5.4"),

			"workflow-live-rail":   railThen(route.Workflow("wfl_3")),
			"workflow-run-rail":    railThen(route.Workflow("wfl_1")),
			"workflow-failed-rail": railThen(route.Workflow("wfl_4")),
			"workflow-saved-wide":  click(locales.WidenPanel()),
			"workflow-saved-inspect": func(_ *connector, tt *ui.Tester) error {
				if err := tt.Click(locales.WidenPanel()); err != nil {
					return err
				}
				tt.Advance(time.Second)
				tt.Frame()
				return tt.Click("Review diff")
			},
			"workflow-saved-rail": click(locales.WorkflowRail()),
			"workflow-pending":    click(locales.WidenPanel()),
		}
		for page, setup := range shots {
			cn := sampleConnector(t)
			setup(cn)
			tt := ui.NewTester(cn.sh.View, 1360, 860)
			tt.SetTitleBar(ui.TitleBar{Height: 28, Left: 78})
			tt.SetDark(dark)
			tt.SetScale(2)
			if fn, ok := drive[page]; ok {
				if err := fn(cn, tt); err != nil {
					t.Fatalf("%s: %v", page, err)
				}
				tt.MoveTo(ui.Point{})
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
	seedSample(cn, liveSession([]protocol.Event{remotetest.Event(1, time.Now(), remotetest.Bash("t1", "go test ./internal/auth/...", acp.ToolCallStatusInProgress))}))
}

func liveSession(evs []protocol.Event) func(*remote.Snapshot) {
	return func(s *remote.Snapshot) {
		s.Tasks[0].SessionID = "ses_1"
		s.Sessions["ses_1"] = remote.Session{Events: evs}
	}
}
