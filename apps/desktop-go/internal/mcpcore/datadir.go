package mcpcore

// userData 目录解析：对应主包 data_path.go + startup_paths.go 的只读部分。
//
// 为什么必须在这里复刻：`GuiZhi.exe --mcp` 启动时 main 会先按「自定义目录 > 历史默认目录 > 安装目录旁 data」
// 解析出 userData，再交给 MCP server；独立的 guizhi-mcp.exe 不经过 main，若只看 %APPDATA%\GuiZhi，
// 用户在设置里把数据目录改到别处（data-path.json）或用便携安装时就会读到错误（甚至不存在）的知识库。
// Why this exists: the standalone binary skips main's startup path resolution, so it must resolve the
// userData directory itself (custom data-path.json > historical default > install-scoped data).

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	dataPathConfigDir  = "GuiZhi"
	dataPathConfigFile = "data-path.json"
	dataDirEnvVar      = "GUIZHI_DATA_DIR"
)

// dataMarkers 与主包同名变量一致：目录里出现任何一个就视为「已有归知数据」。
var dataMarkers = []string{"data", "config", "backups", "logs", "Local Storage", "Session Storage", "shortcuts.json", "shortcut-mode.json"}

// ResolveUserDataDir 返回 userData 目录：显式参数 > GUIZHI_DATA_DIR > 与 GuiZhi.exe 相同的自动解析。
// packaged 对应主包的 packagedBuild：只有打包版才会考虑「安装目录旁的 data」。
// 注意：`GuiZhi.exe --mcp` 里 GUIZHI_DATA_DIR 实际不生效（main 总是先填好 userData）；
// 独立版保留 TS 版与错误提示里承诺过的这个覆盖手段，未设置该变量时两者的解析结果一致。
func ResolveUserDataDir(explicit string, packaged bool) string {
	if strings.TrimSpace(explicit) != "" {
		return explicit
	}
	if env := strings.TrimSpace(os.Getenv(dataDirEnvVar)); env != "" {
		return env
	}
	exe, err := os.Executable()
	if err != nil {
		exe = os.Args[0]
	}
	return autoUserDataDir(defaultAppDataDir(), exe, packaged)
}

func defaultAppDataDir() string {
	if v := os.Getenv("APPDATA"); v != "" {
		return v
	}
	if d, err := os.UserConfigDir(); err == nil {
		return d
	}
	return ""
}

// autoUserDataDir 对应 resolveInitialUserDataPath：
// 自定义目录 > 历史默认目录（已有数据）> 安装目录旁的 data（已有数据且可写）> 历史默认目录。
func autoUserDataDir(appData, exePath string, packaged bool) string {
	if p := readConfiguredDataPath(appData); p != "" {
		return p
	}
	def := filepath.Join(appData, dataPathConfigDir)
	if hasExistingData(def) {
		return def
	}
	if scoped := installScopedDataPath(exePath, packaged); scoped != "" && isDirWritable(win32Dir(scoped)) && hasExistingData(scoped) {
		return scoped
	}
	return def
}

// readConfiguredDataPath 对应同名函数：没有、格式不对或为空串都回 ""。
func readConfiguredDataPath(appData string) string {
	raw, err := os.ReadFile(filepath.Join(appData, dataPathConfigDir, dataPathConfigFile))
	if err != nil {
		return ""
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		fmt.Fprintf(os.Stderr, "[guizhi-mcp] 读取数据目录配置失败：%v\n", err)
		return ""
	}
	s, ok := parsed["dataPath"].(string)
	if !ok || strings.TrimSpace(s) == "" {
		return ""
	}
	abs, err := filepath.Abs(s)
	if err != nil {
		return filepath.Clean(s)
	}
	return abs
}

func isLinkMode(m fs.FileMode) bool { return m&(fs.ModeSymlink|fs.ModeIrregular) != 0 }

// hasExistingData 对应 hasExistingAppData(inspectDataPath)：目标是真目录（非链接）且含任一标记；任何读取错误都算没有。
func hasExistingData(target string) bool {
	if target == "" {
		return false
	}
	resolved, err := filepath.Abs(target)
	if err != nil {
		resolved = filepath.Clean(target)
	}
	st, err := os.Lstat(resolved)
	if err != nil || isLinkMode(st.Mode()) {
		return false
	}
	found := false
	for _, name := range dataMarkers {
		ms, err := os.Lstat(filepath.Join(resolved, name))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return false
		}
		if !isLinkMode(ms.Mode()) {
			found = true
		}
	}
	return found
}

// isDirWritable 对应 isPathWritable 的目录分支：Windows 上目录的 W_OK 不可靠，实际创建并删除一个探测文件。
func isDirWritable(p string) bool {
	st, err := os.Stat(p)
	if err != nil {
		return false
	}
	if !st.IsDir() {
		return st.Mode().Perm()&0o200 != 0
	}
	f, err := os.CreateTemp(p, ".guizhi-write-probe-*")
	if err != nil {
		return false
	}
	name := f.Name()
	f.Close()
	os.Remove(name)
	return true
}

func win32Dir(p string) string {
	p = strings.ReplaceAll(p, "/", "\\")
	i := strings.LastIndex(p, "\\")
	switch {
	case i < 0:
		return "."
	case i == 0:
		return "\\"
	case i == 2 && len(p) >= 2 && p[1] == ':':
		return p[:3]
	}
	return p[:i]
}

func isProtectedInstallDir(target string) bool {
	n := strings.ToLower(strings.ReplaceAll(target, "/", "\\"))
	for _, seg := range []string{"\\windows\\", "\\program files\\", "\\program files (x86)\\"} {
		if strings.Contains(n, seg) {
			return true
		}
	}
	return false
}

func isDefaultPerUserInstallDir(target string) bool {
	return strings.Contains(strings.ToLower(strings.ReplaceAll(target, "/", "\\")), "\\appdata\\local\\programs\\")
}

// installScopedDataPath 对应主包同名函数（win32 语义）：打包版且装在非受保护、非默认每用户目录时，数据可放在 exe 旁的 data。
func installScopedDataPath(exePath string, packaged bool) string {
	if !packaged {
		return ""
	}
	installDir := win32Dir(strings.ReplaceAll(exePath, "/", "\\"))
	if isProtectedInstallDir(installDir) || isDefaultPerUserInstallDir(installDir) {
		return ""
	}
	return filepath.Join(installDir, "data")
}
