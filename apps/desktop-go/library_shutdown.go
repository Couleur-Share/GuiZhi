package main

import "context"

// shutdownLibrary 是正常退出时的收尾：先停各后台服务，最后关库（React 版与原生版共用）。
func shutdownLibrary(lib *Library, shutdownDB func()) {
	if lib.crawl != nil { // 对应 closeWebCapture：先暂停运行中的批次，再关库
		lib.crawl.close(context.Background())
	}
	if lib.platformCap != nil { // 无头服务端没有登录采集会话
		lib.platformCap.close() // 取消进行中的登录采集并回收其浏览器进程
	}
	lib.readingViews().closeAll() // 关闭所有主题阅读视图并释放素材租约
	if lib.themedRT != nil {      // 对应 shutdownThemedReading：把活动任务标为已中断并等执行线程退出
		lib.themedRT.shutdown(context.Background())
	}
	if lib.funasrEng != nil { // 对应 will-quit：停掉由本进程拉起的转写服务
		lib.funasrEng.stop()
	}
	shutdownDB()
}
