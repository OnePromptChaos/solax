package main

import (
	"encoding/json"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

var testLocale atomic.Pointer[string]

func TestMain(m *testing.M) {
	setTestLocale("en")
	i18n.SetLocaleFunc(func() string { return *testLocale.Load() })
	os.Exit(m.Run())
}

func setTestLocale(tag string) { testLocale.Store(&tag) }

func inLocale(t *testing.T, tag string) {
	t.Helper()
	setTestLocale(tag)
	t.Cleanup(func() { setTestLocale("en") })
}

func TestCatalogsComplete(t *testing.T) {
	read := func(name string) map[string]any {
		b, err := os.ReadFile("locales/" + name)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	en, zh := read("en.json"), read("zh-Hans.json")
	for k := range en {
		if strings.HasPrefix(k, "@") {
			continue
		}
		if _, ok := zh[k]; !ok {
			t.Errorf("zh-Hans.json has no %q", k)
		}
	}
	if got := locales.In("zh-Hans").ToolsUsed(3); got != "使用了 3 个工具" {
		t.Errorf("ToolsUsed(3) = %q", got)
	}
	if got := locales.In("en").ToolsUsed(1); got != "1 tool used" {
		t.Errorf("ToolsUsed(1) = %q", got)
	}
}

func TestPagesInChinese(t *testing.T) {
	inLocale(t, "zh-Hans")
	for _, tc := range []struct {
		loc  string
		want []string
	}{
		{route.Chat(), []string{"Solax 尚未设置", "任务", "机器"}},
		{route.Tasks(), []string{"还没有任务", "给 Solax 发消息"}},
		{route.Workflows(), []string{"还没有工作流", "工作流"}},
		{route.Agents(), []string{"还没有 Agent。在下方添加一个。", "添加 Agent"}},
		{route.Projects(), []string{"还没有项目。在下方添加一个。", "添加项目", "目录"}},
		{route.Machines(), []string{"审批机器", "刷新"}},
		{route.Settings(), []string{"外观", "语言", "跟随系统", "保存并连接"}},
		{route.Task("tsk_1"), []string{"无法连接服务器", "打开设置"}},
	} {
		t.Run(tc.loc, func(t *testing.T) {
			d := testDesktop(t)
			d.sh.Replace(tc.loc)
			tt := ui.NewTester(d.sh.View, 1240, 820)
			for _, w := range tc.want {
				if !tt.HasText(w) {
					t.Errorf("no %q in %q", w, tt.Texts())
				}
			}
			for _, en := range []string{"Tasks", "Machines", "Settings", "Refresh"} {
				if tt.HasText(en) {
					t.Errorf("English %q left in %q", en, tt.Texts())
				}
			}
		})
	}
}

func TestPopulatedPagesInChinese(t *testing.T) {
	inLocale(t, "zh-Hans")
	for _, tc := range []struct {
		name  string
		setup func(*desktop)
		click string
		want  []string
	}{
		{"tasks", func(d *desktop) { d.sh.Replace(route.Tasks()) }, "", []string{"所有任务", "3 个任务，1 个运行中", "最近的任务", "任务分组"}},
		{"agent", func(d *desktop) { d.sh.Replace(route.Agents()) }, "", []string{"Agent 列表", "状态", "在线", "运行时默认值", "设为 Solax", "指令"}},
		{"new-agent", func(d *desktop) { d.sh.Replace(route.Agents()) }, "新建 Agent", []string{"新建 Agent", "名称", "运行时", "描述", "指令", "添加 Agent"}},
		{"workflows", func(d *desktop) { d.sh.Replace(route.Workflows()) }, "", []string{"运行记录", "已保存", "提问", "等待中"}},
		{"workflow-run", func(d *desktop) { d.sh.Replace(route.Workflow("wfl_1")) }, "", []string{"工作流提问", "进度", "图", "轨道", "2/3 轮", "日志", "脚本", "取消工作流"}},
		{"workflow-gone", func(d *desktop) { d.sh.Replace(route.Workflow("wfl_9")) }, "", []string{"找不到工作流", "所有工作流"}},
		{"projects", func(d *desktop) { d.sh.Replace(route.Projects()) }, "", []string{"项目", "状态", "在线", "目录", "编辑", "删除"}},
		{"machines", func(d *desktop) { d.sh.Replace(route.Machines()) }, "", []string{"配对码", "最近在线", "机器 ID", "就绪", "不可用"}},
		{"settings", func(d *desktop) { d.sh.Replace(route.Settings()) }, "", []string{"外观", "语言", "侧边栏", "任务分组方式", "项目", "保存并连接"}},
		{"palette", func(d *desktop) { d.openPalette() }, "", []string{"搜索", "移动", "打开", "关闭"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := sampleDesktop(t)
			tc.setup(d)
			tt := ui.NewTester(d.sh.View, 1240, 820)
			if tc.click != "" {
				if err := tt.Click(tc.click); err != nil {
					t.Fatal(err)
				}
			}
			for _, want := range tc.want {
				if !tt.HasText(want) {
					t.Errorf("no %q in %q", want, tt.Texts())
				}
			}
		})
	}
}

func TestLocalizedSelectValues(t *testing.T) {
	inLocale(t, "zh-Hans")
	for _, tc := range []struct {
		name, initial, shown, click, want string
		values                            []string
		label                             func(string) string
	}{
		{"appearance", "", "跟随系统", "深色", "dark", theme.Appearances, theme.AppearanceLabel},
		{"grouping", "project", "项目", "不分组", "none", groupingIDs(), groupingLabel},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value := tc.initial
			tt := ui.NewTester(func(c *ui.Context) {
				ui.Row(c).Width(180).Children(func() {
					if next, changed := widget.Choose(c, tc.name, value, tc.values, tc.label); changed {
						value = next
					}
				})
			}, 500, 400)
			if err := tt.Click(tc.shown); err != nil {
				t.Fatal(err)
			}
			if err := tt.Click(tc.click); err != nil {
				t.Fatal(err)
			}
			if value != tc.want {
				t.Fatalf("value = %q, want %q", value, tc.want)
			}
		})
	}
}

func TestGroupLabelsFollowLocale(t *testing.T) {
	inLocale(t, "en")
	if got := groupingLabel("project"); got != "Project" {
		t.Fatalf("English label = %q", got)
	}
	setTestLocale("zh-Hans")
	if got := groupingLabel("project"); got != "项目" {
		t.Fatalf("Chinese label = %q", got)
	}
	if got := groupOf(protocol.Task{}, nil, nil, "project"); got.title != "无项目" || got.key != "project:" {
		t.Fatalf("no-project task group = %+v", got)
	}
	if got := suggestions[0].text(); got != "让 coder 给仓库加一个 README" {
		t.Fatalf("suggestion = %q", got)
	}
}
