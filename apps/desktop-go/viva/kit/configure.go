package kit

import (
	"sync"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/desktop"
)

// vivaPaintMu 串行化同一进程内多个 Page 的绘制与关闭：Viva v0.7.0 去掉显式 ui.C 参数后，
// 声明与绘制上下文（currentPage / declaringCtx / paintingCtx）存放在 base 包级全局变量中，
// 并行无头测试（t.Parallel）若同时执行 Page.Paint 会互相覆盖声明栈。光栅化（Session.Image）在锁外并行。
var vivaPaintMu sync.Mutex

// ConfigurePage 封装 desktop.Configure，并为 Paint 与 OnClosed 加进程内互斥锁，保证并行测试安全。
func ConfigurePage(page *ui.Page, config app.Config) app.Config {
	out := desktop.Configure(page, config)
	paint := out.Paint
	if paint != nil {
		out.Paint = func(canvas *gfx.Canvas, size gfx.Size) {
			vivaPaintMu.Lock()
			defer vivaPaintMu.Unlock()
			paint(canvas, size)
		}
	}
	closed := out.OnClosed
	if closed != nil {
		out.OnClosed = func() {
			vivaPaintMu.Lock()
			defer vivaPaintMu.Unlock()
			closed()
		}
	}
	return out
}
