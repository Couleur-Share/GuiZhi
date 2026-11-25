package island

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
)

// browserArgsVar 是 WebView2 运行时读取「额外浏览器参数」的环境变量（运行时在启动浏览器进程时读取）。
// It is the environment variable the WebView2 runtime reads for extra browser arguments.
const browserArgsVar = "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS"

// componentUpdateOff 关掉 WebView2 浏览器进程启动时的组件更新检查。
// 这是 R2「开岛慢 5.5 s」的 W1 绕法：岛的独立环境只在 Open 期间带上它（计划 §10.7、§10.9）。
const componentUpdateOff = "--disable-component-update"

// gpuCompositingOff 让阅读岛的 WebView2 用软件合成，不再起 GPU 合成路径。
// 实测（islandprobe -probe reading，含 200KB / 77,041px 长文滚动 990 帧）：
// WV2 峰值私有工作集 204.2→110.1 MB（-46%）、Commit 265.2→170.8 MB（-36%）、GPU Shared 121.9→7.1 MB（-94%）；
// 长文滚屏 p50 6.0 ms / p99 7.9 ms、>20 ms 为 0 帧，且保留硬件视频解码。
// Software compositing for the reading island: cuts ~94 MB private working set and most GPU shared memory
// with no measurable scroll jank, while hardware video decode stays available.
const gpuCompositingOff = "--disable-gpu-compositing"

// islandGPUCompositingEnv 是逃生开关：设为 "1" 时不加 gpuCompositingOff，恢复 GPU 合成（排障或特殊机器用）。
// Escape hatch: set to "1" to keep GPU compositing.
const islandGPUCompositingEnv = "GUIZHI_ISLAND_GPU_COMPOSITING"

// V8 老生代堆软封顶：防止超大网页快照或复杂 ECharts 主题页让 V8 堆无限扩张。
// Soft cap on the V8 old-space heap (MB) so huge snapshots / heavy chart pages cannot grow it unbounded.
const (
	defaultV8MaxOldSpaceMB = 128
	minV8MaxOldSpaceMB     = 32
	maxV8MaxOldSpaceMB     = 4096
)

// islandV8HeapEnv 是 V8 堆上限的开关：空取默认 128；"0" 或 "off" 关闭封顶；
// 32–4096 的整数为自定义 MB；其他非法值回退默认（fail-safe）。
// Overrides the V8 heap cap: empty = default, "0"/"off" = no cap, 32–4096 = custom MB, anything else = default.
const islandV8HeapEnv = "GUIZHI_ISLAND_V8_HEAP_MB"

// islandV8HeapArg 返回 --js-flags 参数；返回空串表示不封顶。
// 值内不带空格与引号，避免 Chromium 按空白拆词。
func islandV8HeapArg() string {
	mb := defaultV8MaxOldSpaceMB
	raw := strings.TrimSpace(os.Getenv(islandV8HeapEnv))
	if raw == "0" || strings.EqualFold(raw, "off") {
		return ""
	}
	if n, err := strconv.Atoi(raw); err == nil && n >= minV8MaxOldSpaceMB && n <= maxV8MaxOldSpaceMB {
		mb = n
	}
	return fmt.Sprintf("--js-flags=--max-old-space-size=%d", mb)
}

// islandBrowserArgs 返回岛 Open 期间追加的浏览器参数：
// 默认 W1 + 关 GPU 合成 + V8 堆软封顶；各自的环境变量逃生开关见对应常量。
func islandBrowserArgs() string {
	args := []string{componentUpdateOff}
	if strings.TrimSpace(os.Getenv(islandGPUCompositingEnv)) != "1" {
		args = append(args, gpuCompositingOff)
	}
	if v8 := islandV8HeapArg(); v8 != "" {
		args = append(args, v8)
	}
	return strings.Join(args, " ")
}

// openMu 串行化「设置环境变量 → Open → 还原」：环境变量是进程级的，
// 两个并发的 Open 交错设置/还原会让变量停在错误的值上。
var openMu sync.Mutex

// appendBrowserArgs 把 args 追加在进程里原有的值之后，返回把变量还原成进入前状态（包括「原本没设」）的函数。
// 只应在一次 WebHost.Open 调用期间持有：Viva 在创建代理环境时会再读取这个变量并追加代理参数，
// 创建调用返回后还原到我们设的值；调用方随后调用返回的函数，把它还原到进入前的值。
//
// Appends args after the existing value and returns a function restoring the exact prior state
// (including "was unset"). Hold it only for the duration of one WebHost.Open call.
func appendBrowserArgs(args string) func() {
	prev, had := os.LookupEnv(browserArgsVar)
	value := args
	if p := strings.TrimSpace(prev); p != "" {
		value = p + " " + args
	}
	_ = os.Setenv(browserArgsVar, value)
	return func() {
		if had {
			_ = os.Setenv(browserArgsVar, prev)
		} else {
			_ = os.Unsetenv(browserArgsVar)
		}
	}
}
