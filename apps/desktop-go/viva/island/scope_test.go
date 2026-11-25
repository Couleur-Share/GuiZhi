package island

import (
	"os"
	"strings"
	"testing"
)

const (
	wantV8Default   = "--js-flags=--max-old-space-size=128"
	wantDefaultArgs = "--disable-component-update --disable-gpu-compositing " + wantV8Default
)

func TestIslandBrowserArgsDefault(t *testing.T) {
	t.Setenv(islandGPUCompositingEnv, "")
	t.Setenv(islandV8HeapEnv, "")
	if got := islandBrowserArgs(); got != wantDefaultArgs {
		t.Fatalf("默认参数 = %q，期望 %q", got, wantDefaultArgs)
	}
}

func TestIslandBrowserArgsEscapeHatchKeepsGPUCompositing(t *testing.T) {
	t.Setenv(islandGPUCompositingEnv, " 1 ")
	t.Setenv(islandV8HeapEnv, "")
	want := "--disable-component-update " + wantV8Default
	if got := islandBrowserArgs(); got != want {
		t.Fatalf("GPU 逃生开关 =1 时参数 = %q，期望 %q（仅去掉 GPU 合成，保留 V8 封顶）", got, want)
	}
}

func TestIslandBrowserArgsV8HeapOff(t *testing.T) {
	t.Setenv(islandGPUCompositingEnv, "")
	for _, v := range []string{"0", "off", " OFF "} {
		t.Setenv(islandV8HeapEnv, v)
		want := "--disable-component-update --disable-gpu-compositing"
		if got := islandBrowserArgs(); got != want {
			t.Fatalf("V8 开关 %q：参数 = %q，期望 %q", v, got, want)
		}
	}
}

func TestIslandBrowserArgsV8HeapCustom(t *testing.T) {
	t.Setenv(islandGPUCompositingEnv, "")
	cases := map[string]string{"256": "256", " 256 ": "256", "32": "32", "4096": "4096"}
	for in, mb := range cases {
		t.Setenv(islandV8HeapEnv, in)
		want := "--disable-component-update --disable-gpu-compositing --js-flags=--max-old-space-size=" + mb
		if got := islandBrowserArgs(); got != want {
			t.Fatalf("V8 开关 %q：参数 = %q，期望 %q", in, got, want)
		}
	}
}

func TestIslandBrowserArgsV8HeapInvalidFallsBackToDefault(t *testing.T) {
	t.Setenv(islandGPUCompositingEnv, "")
	for _, v := range []string{"abc", "-1", "16", "31", "4097", "99999", "1.5", "128MB"} {
		t.Setenv(islandV8HeapEnv, v)
		if got := islandBrowserArgs(); got != wantDefaultArgs {
			t.Fatalf("非法值 %q：参数 = %q，期望回退 %q", v, got, wantDefaultArgs)
		}
	}
}

func TestIslandBrowserArgsHaveNoQuotesOrInnerSpaces(t *testing.T) {
	t.Setenv(islandGPUCompositingEnv, "")
	t.Setenv(islandV8HeapEnv, "")
	if arg := islandV8HeapArg(); strings.ContainsAny(arg, " \t\"'") {
		t.Fatalf("--js-flags 参数不得含空白或引号（Chromium 会拆词）：%q", arg)
	}
}

func TestAppendBrowserArgsWithIslandArgsRestores(t *testing.T) {
	t.Setenv(islandGPUCompositingEnv, "")
	t.Setenv(islandV8HeapEnv, "")
	const prev = "--disable-features=X  "
	t.Setenv(browserArgsVar, prev)
	restore := appendBrowserArgs(islandBrowserArgs())
	if got, want := os.Getenv(browserArgsVar), "--disable-features=X "+wantDefaultArgs; got != want {
		t.Fatalf("追加后 = %q，期望 %q", got, want)
	}
	restore()
	if got := os.Getenv(browserArgsVar); got != prev {
		t.Fatalf("还原应逐字节回到进入前的值，实际 %q", got)
	}

	os.Unsetenv(browserArgsVar)
	restore = appendBrowserArgs(islandBrowserArgs())
	if got := os.Getenv(browserArgsVar); got != wantDefaultArgs {
		t.Fatalf("原本没设时追加后 = %q", got)
	}
	restore()
	if v, ok := os.LookupEnv(browserArgsVar); ok {
		t.Fatalf("原本没设的变量应当被取消，实际 %q", v)
	}
}

func TestAppendBrowserArgsRestoresUnset(t *testing.T) {
	t.Setenv(browserArgsVar, "x") // 先登记还原点
	os.Unsetenv(browserArgsVar)
	restore := appendBrowserArgs("--a")
	if got := os.Getenv(browserArgsVar); got != "--a" {
		t.Fatalf("追加后 = %q，期望 --a", got)
	}
	restore()
	if v, ok := os.LookupEnv(browserArgsVar); ok {
		t.Fatalf("原本没设的变量应当被取消，实际 %q", v)
	}
}

func TestAppendBrowserArgsKeepsExisting(t *testing.T) {
	t.Setenv(browserArgsVar, "--disable-features=CalculateNativeWinOcclusion  ")
	restore := appendBrowserArgs("--disable-component-update")
	if got := os.Getenv(browserArgsVar); got != "--disable-features=CalculateNativeWinOcclusion --disable-component-update" {
		t.Fatalf("追加后 = %q", got)
	}
	restore()
	if got := os.Getenv(browserArgsVar); got != "--disable-features=CalculateNativeWinOcclusion  " {
		t.Fatalf("还原应当逐字节回到进入前的值，实际 %q", got)
	}
}

func TestAppendBrowserArgsEmptyPreviousIsUnsetLike(t *testing.T) {
	t.Setenv(browserArgsVar, "   ")
	restore := appendBrowserArgs("--a")
	if got := os.Getenv(browserArgsVar); got != "--a" {
		t.Fatalf("空白的旧值不应留下前导空格：%q", got)
	}
	restore()
	if got := os.Getenv(browserArgsVar); got != "   " {
		t.Fatalf("还原 = %q", got)
	}
}
