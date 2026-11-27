// 把归知现有的 preload/index.ts 打成内置 Web 端用的 IIFE（dist/web/web-preload.js）。
// 与 vite.preload.config.ts 的区别只有两点：electron 别名到 shim/web.ts（HTTP + SSE 传输），
// 且输出进 dist/web 而不清空目录（渲染进程产物由 vite.web.config.ts 先构建，见 package.json 的 build:web）。
import { defineConfig } from "vite";
import path from "node:path";

const desktop = path.resolve(__dirname, "../desktop");

export default defineConfig({
  root: desktop,
  // preload 不含静态资源；define 掉环境差异，避免 IIFE 里残留 process.env 引用
  define: { "process.env.NODE_ENV": JSON.stringify("production") },
  resolve: {
    alias: [
      { find: /^electron$/, replacement: path.resolve(__dirname, "shim/web.ts") },
      { find: "@guizhi/core", replacement: path.resolve(desktop, "../../packages/core/src") },
      { find: "@shared", replacement: path.resolve(desktop, "../../packages/shared") },
      { find: "@guizhi/shared", replacement: path.resolve(desktop, "../../packages/shared") },
      { find: "@guizhi/db", replacement: path.resolve(desktop, "../../packages/db/src") },
      { find: "@", replacement: path.resolve(desktop, "src") },
    ],
  },
  build: {
    outDir: path.resolve(__dirname, "dist/web"),
    emptyOutDir: false,
    lib: {
      entry: path.resolve(desktop, "src/preload/index.ts"),
      formats: ["iife"],
      name: "guizhiWebPreload",
      fileName: () => "web-preload.js",
    },
    minify: true,
  },
});
