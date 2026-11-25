package mcpcore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustMkdir(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestAutoUserDataDirCustomPathWins(t *testing.T) {
	appData := t.TempDir()
	custom := filepath.Join(t.TempDir(), "自定义数据")
	mustMkdir(t, filepath.Join(appData, "GuiZhi", "data")) // 历史默认目录也有数据：自定义目录仍然优先
	cfg := filepath.Join(appData, "GuiZhi", "data-path.json")
	if err := os.WriteFile(cfg, []byte(`{"dataPath":`+jsonString(custom)+`,"updatedAt":"x"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := autoUserDataDir(appData, filepath.Join(t.TempDir(), "guizhi-mcp.exe"), true); got != custom {
		t.Errorf("应取 data-path.json 指定的目录：%q", got)
	}
	// 坏配置 / 空串 / 非字符串都当没有
	for _, body := range []string{`{`, `{"dataPath":""}`, `{"dataPath":"  "}`, `{"dataPath":3}`, `[]`} {
		if err := os.WriteFile(cfg, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		want := filepath.Join(appData, "GuiZhi")
		if got := autoUserDataDir(appData, "x", false); got != want {
			t.Errorf("%s 应回落到历史默认目录：%q", body, got)
		}
	}
}

func TestAutoUserDataDirInstallScoped(t *testing.T) {
	appData := t.TempDir() // 历史默认目录里没有数据
	install := filepath.Join(t.TempDir(), "GuiZhiPortable")
	mustMkdir(t, filepath.Join(install, "data", "data")) // <安装目录>\data 就是 userData：里面要有 data\ 等标记才算「已有数据」
	exe := filepath.Join(install, "guizhi-mcp.exe")
	if got, want := autoUserDataDir(appData, exe, true), filepath.Join(install, "data"); got != want {
		t.Errorf("打包版应取安装目录旁已有的 data：got %q want %q", got, want)
	}
	if got, want := autoUserDataDir(appData, exe, false), filepath.Join(appData, "GuiZhi"); got != want {
		t.Errorf("非打包版不看安装目录：got %q want %q", got, want)
	}
	// 历史默认目录有数据时优先于安装目录旁的 data
	mustMkdir(t, filepath.Join(appData, "GuiZhi", "config"))
	if got, want := autoUserDataDir(appData, exe, true), filepath.Join(appData, "GuiZhi"); got != want {
		t.Errorf("历史默认目录有数据时应优先：got %q want %q", got, want)
	}
}

func TestInstallScopedDataPathRules(t *testing.T) {
	for _, protected := range []string{`C:\Program Files\GuiZhi\guizhi-mcp.exe`, `C:\Program Files (x86)\GuiZhi\guizhi-mcp.exe`, `C:\Windows\x\guizhi-mcp.exe`,
		`C:\Users\a\AppData\Local\Programs\GuiZhi\guizhi-mcp.exe`} {
		if got := installScopedDataPath(protected, true); got != "" {
			t.Errorf("%s 不应推断安装目录数据：%q", protected, got)
		}
	}
	if got := installScopedDataPath(`D:\Apps\GuiZhi\guizhi-mcp.exe`, false); got != "" {
		t.Errorf("非打包版：%q", got)
	}
	if got := installScopedDataPath(`D:\Apps\GuiZhi\guizhi-mcp.exe`, true); !strings.HasSuffix(got, "data") || !strings.Contains(got, `GuiZhi`) {
		t.Errorf("便携安装目录：%q", got)
	}
}

func TestHasExistingData(t *testing.T) {
	dir := t.TempDir()
	if hasExistingData(dir) || hasExistingData("") || hasExistingData(filepath.Join(dir, "nope")) {
		t.Errorf("空目录/空串/不存在的目录都不算有数据")
	}
	if err := os.WriteFile(filepath.Join(dir, "shortcuts.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !hasExistingData(dir) {
		t.Errorf("有标记文件应算有数据")
	}
}

func TestResolveUserDataDirPrecedence(t *testing.T) {
	t.Setenv("GUIZHI_DATA_DIR", "")
	if got := ResolveUserDataDir("  /explicit ", false); got != "  /explicit " {
		t.Errorf("显式参数原样返回（后续再 Abs）：%q", got)
	}
	t.Setenv("GUIZHI_DATA_DIR", " /from-env ")
	if got := ResolveUserDataDir("", false); got != "/from-env" {
		t.Errorf("环境变量次之：%q", got)
	}
	if got := ResolveUserDataDir("/explicit", false); got != "/explicit" {
		t.Errorf("显式参数优先于环境变量：%q", got)
	}
	appData := t.TempDir()
	t.Setenv("GUIZHI_DATA_DIR", "")
	t.Setenv("APPDATA", appData)
	if got, want := ResolveUserDataDir("", false), filepath.Join(appData, "GuiZhi"); got != want {
		t.Errorf("都没给时按 APPDATA 解析：got %q want %q", got, want)
	}
}
