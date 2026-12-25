package main

import (
	"encoding/json"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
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
		{route.Home, []string{"连接到 Solax 服务器", "打开设置"}},
		{route.Sessions, []string{"会话", "新建会话", "搜索会话、目标或项目"}},
		{route.Workflows, []string{"还没有工作流", "工作流"}},
		{route.Bots, []string{"还没有 Bot。", "新建 Bot"}},
		{route.Projects, []string{"还没有项目。", "新建项目"}},
		{route.Machines, []string{"还没有机器", "添加机器", "刷新"}},
		{route.Settings, []string{"搜索设置", "外观", "字号", "12", "重置", "语言", "跟随系统"}},
		{route.SettingsSection(route.SettingsServer), []string{"服务器与配置", "保存并连接"}},
		{route.Task("tsk_1"), []string{"无法连接服务器", "打开设置"}},
	} {
		t.Run(tc.loc, func(t *testing.T) {
			cn := testConnector(t)
			cn.sh.Replace(tc.loc)
			tt := ui.NewTester(cn.sh.View, 1240, 820)
			for _, w := range tc.want {
				if !tt.HasText(w) {
					t.Errorf("no %q in %q", w, tt.Texts())
				}
			}
			en := locales.In("en")
			for _, word := range []string{en.NavTasks(), en.NavMachines(), en.Settings(), en.Refresh()} {
				if tt.HasText(word) {
					t.Errorf("English %q left in %q", word, tt.Texts())
				}
			}
		})
	}
}

func TestPopulatedPagesInChinese(t *testing.T) {
	inLocale(t, "zh-Hans")
	for _, tc := range []struct {
		name  string
		setup func(*connector)
		click string
		want  []string
	}{
		{"home", func(cn *connector) { cn.sh.Replace(route.Home) }, "", []string{"Solax", "新建会话", "添加项目", "前往设置审批"}},
		{"archive", func(cn *connector) { cn.sh.Replace(route.ChatPath("cht_main")) }, "", []string{"已归档 · 只读", "新建会话"}},
		{"task", func(cn *connector) { cn.sh.Replace(route.Task("tsk_1")) }, "", []string{"停止", "需要你处理", "等你回答", "详情", text.Tip("关闭面板", "panel.toggle"), "加宽面板"}},
		{"bots", func(cn *connector) { cn.sh.Replace(route.Bots) }, "", []string{"新建 Bot", "模型", "运行中", "reviewer"}},
		{"bot", func(cn *connector) { cn.sh.Replace(route.Bot("b1")) }, "", []string{"在线", "当前", "并发上限", "运行时默认值", "描述", "指令", "删除 coder"}},
		{"new-bot", func(cn *connector) { cn.sh.Replace(route.Bots) }, "新建 Bot", []string{"新建 Bot", "名称", "运行位置", "运行时", "描述", "指令", "添加 Bot"}},
		{"workflows", func(cn *connector) { cn.sh.Replace(route.Workflows) }, "", []string{"运行记录", "已保存", "提问", "等待中"}},
		{"workflow-run", func(cn *connector) { cn.sh.Replace(route.Workflow("wfl_1")) }, "", []string{"工作流提问", "进度", "图", "轨道", "2/3 轮", "日志", "脚本", "取消工作流"}},
		{"workflow-gone", func(cn *connector) { cn.sh.Replace(route.Workflow("wfl_9")) }, "", []string{"找不到工作流", "wfl_9"}},
		{"projects", func(cn *connector) { cn.sh.Replace(route.Projects) }, "", []string{"目录", "会话", "由 Solax 创建", "没有描述", "1 个运行中"}},
		{"project", func(cn *connector) { cn.sh.Replace(route.Project("prj_1")) }, "", []string{"在线", "会话", "名称", "目录", "描述", "新建会话", "删除 solax"}},
		{"machines", func(cn *connector) { cn.sh.Replace(route.Machines) }, "", []string{"build-box 请求加入", "审批", "已批准", "最近在线", "添加机器"}},
		{"machine", func(cn *connector) { cn.sh.Replace(route.Machine("mac_1")) }, "", []string{"在线", "就绪", "不可用", "在此新建 Bot", "吊销这台机器"}},
		{"settings", func(cn *connector) { cn.sh.Replace(route.Settings) }, "", []string{"搜索设置", "外观", "语言", "机器", "Bot"}},
		{"settings-server", func(cn *connector) { cn.sh.Replace(route.SettingsSection(route.SettingsServer)) }, "", []string{"服务器与配置", "保存并连接"}},
		{"palette", func(cn *connector) { cn.sh.Run("palette.open") }, "", []string{"搜索", "移动", "打开", "关闭"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cn := sampleConnector(t)
			tc.setup(cn)
			tt := ui.NewTester(cn.sh.View, 1240, 820)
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
		{"theme", theme.GitHub, "GitHub", "VS Code Default", theme.VSCode, theme.Names, theme.Label},
		{"appearance", "", "跟随系统", "深色", "dark", theme.Appearances, theme.AppearanceLabel},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value := ui.NewSignal(tc.initial)
			tt := ui.NewTester(func() {
				ui.Row().Style(s.Width(180)).Children(func() {
					widget.Choose(value, tc.values, tc.label)
				})
			}, 500, 400)
			if err := tt.Click(tc.shown); err != nil {
				t.Fatal(err)
			}
			if err := tt.Click(tc.click); err != nil {
				t.Fatal(err)
			}
			if value.Peek() != tc.want {
				t.Fatalf("value = %q, want %q", value.Peek(), tc.want)
			}
		})
	}
}
