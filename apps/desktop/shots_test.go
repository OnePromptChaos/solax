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
			"home":        func(cn *connector) { cn.sh.Replace(route.Home) },
			"home-empty":  func(cn *connector) { seedSample(cn, func(s *remote.Snapshot) { s.Projects, s.Tasks = nil, nil }) },
			"session-tab": func(cn *connector) { cn.sh.OpenSession("tsk_3") },
			"session-direct": func(cn *connector) {
				cn.sh.OpenSession("tsk_1")
				seedSample(cn, liveSession(remotetest.LongSession(time.Now())))
			},
			"new-session":           func(cn *connector) { cn.sh.Open(route.NewSessionIn("prj_1")) },
			"new-session-picker":    func(cn *connector) { cn.sh.Open(route.NewSessionIn("prj_1")) },
			"settings":              func(cn *connector) { cn.sh.Open(route.Settings) },
			"settings-server":       func(cn *connector) { cn.sh.Open(route.SettingsSection(route.SettingsServer)) },
			"settings-machines":     func(cn *connector) { cn.sh.Open(route.SettingsSection(route.SettingsMachines)) },
			"settings-bots":         func(cn *connector) { cn.sh.Open(route.SettingsSection(route.SettingsBots)) },
			"settings-projects":     func(cn *connector) { cn.sh.Open(route.SettingsSection(route.SettingsProjects)) },
			"settings-projects-add": func(cn *connector) { cn.sh.Open(route.SettingsSection(route.SettingsProjects)) },
			"add-project":           func(cn *connector) { cn.sh.OpenSession("tsk_3") },
			"settings-workflows": func(cn *connector) {
				cn.sh.Open(route.SettingsSection(route.SettingsWorkflows))
			},
			"settings-archive": func(cn *connector) { cn.sh.Open(route.SettingsSection(route.SettingsArchive)) },
			"settings-search":  func(cn *connector) { cn.sh.Open(route.Settings) },
			"workbench-tabs": func(cn *connector) {
				cn.sh.OpenSession("tsk_3")
				cn.sh.Open(route.SettingsSection(route.SettingsMachines))
				cn.sh.Open(route.TaskInfo("tsk_3"))
			},
			"ui-tree-footer": func(cn *connector) {
				seedSample(cn, func(s *remote.Snapshot) {
					s.Projects = append(s.Projects,
						protocol.Project{ID: "prj_4", Name: "biu-sdk", MachineID: "mac_1", Machine: "AustiedeMacBook-Pro.local", Path: "~/codes/biu-sdk", Online: true},
						protocol.Project{ID: "prj_5", Name: "biubiu-bench", MachineID: "mac_1", Machine: "AustiedeMacBook-Pro.local", Path: "~/codes/biubiu-bench", Online: true},
						protocol.Project{ID: "prj_6", Name: "cw1-home-work", MachineID: "mac_1", Machine: "AustiedeMacBook-Pro.local", Path: "~/codes/cw1-home-work", Online: true},
					)
					s.Bots = append(s.Bots, protocol.Bot{
						ID: "b_linus", Name: "linus", Runtime: protocol.KindClaude,
						Model: "remote-magpie/baidu-qianfan/glm-5.4", Effort: "high",
						Machine: "AustiedeMacBook-Pro.local", MachineID: "mac_1", Online: true,
					})
					s.Tasks = append([]protocol.Task{{
						ID: "tsk_long", Number: 9, TargetKind: protocol.TargetBot, BotID: "b_linus", Bot: "linus",
						MachineID: "mac_1", Machine: "AustiedeMacBook-Pro.local", Runtime: protocol.KindClaude,
						Project: "solax", ProjectID: "prj_1", WorkflowID: "wfl_1", RequestedBy: "workflow",
						State: protocol.TaskDone, Title: "Check branch state", CreatedAt: time.Now().Add(-19 * time.Minute),
					}}, s.Tasks...)
				})
				cn.sh.OpenSession("tsk_3")
				cn.sh.Open(route.Task("tsk_long"))
			},
			"project":        func(cn *connector) { cn.sh.Open(route.Project("prj_1")) },
			"bot":            func(cn *connector) { cn.sh.Open(route.Bot("b1")) },
			"machine":        func(cn *connector) { cn.sh.Open(route.Machine("mac_1")) },
			"workflow-run":   func(cn *connector) { cn.sh.Open(route.Workflow("wfl_1")) },
			"workflow-saved": func(cn *connector) { cn.sh.Open(route.Workflow("fix-until-pass")) },
			"palette":        func(cn *connector) { cn.sh.Run("palette.open") },
		}
		drive := map[string]func(*connector, *ui.Tester) error{
			"new-session-picker": func(_ *connector, tt *ui.Tester) error {
				return tt.Click("claude · 2.1.0")
			},
			"settings-search": func(_ *connector, tt *ui.Tester) error {
				if err := tt.Click(locales.SettingsSearchPlaceholder()); err != nil {
					return err
				}
				tt.Type("bots")
				return nil
			},
			"add-project": func(_ *connector, tt *ui.Tester) error {
				return tt.Click(locales.ProjectAddOn("AustiedeMacBook-Pro.local"))
			},
			"settings-projects-add": func(_ *connector, tt *ui.Tester) error {
				return tt.Click(locales.NewProject())
			},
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

func liveSession(evs []protocol.Event) func(*remote.Snapshot) {
	return func(s *remote.Snapshot) {
		s.Tasks[0].SessionID = "ses_1"
		s.Sessions["ses_1"] = remote.Session{Events: evs}
	}
}
