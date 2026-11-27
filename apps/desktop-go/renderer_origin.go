package main

// rendererScheme 是渲染资源的自定义协议名；WebView2 里页面 origin 固定为 http://guizhi.localhost，
// localStorage 因此能跨启动保留（见 verify/run-localstorage-persist.ps1）。
const rendererScheme = "guizhi"

// rendererOrigin 是页面在 WebView2 里看到的 location.origin（自定义协议在 Windows 上落在 http://<协议>.localhost）。
const rendererOrigin = "http://" + rendererScheme + ".localhost"
