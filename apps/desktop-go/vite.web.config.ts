// 构建归知渲染进程的内置 Web 版（apps/desktop-go/dist/web），供 guizhi-server 静态托管。
// 与 vite.renderer.config.ts 的区别：输出目录不同，且 index.html 里在渲染进程入口之前注入 web preload
// （<script src="./web-preload.js">，经典脚本先于 type=module 脚本执行，window.api 先就绪）。
// 构建顺序：先本配置（清空 dist/web），再 vite.web-preload.config.ts（写入 web-preload.js），见 package.json 的 build:web。
import { defineConfig, type Plugin } from "vite";
import react from "@vitejs/plugin-react";
import path from "node:path";

const desktop = path.resolve(__dirname, "../desktop");

/** 在 <head> 最前面插入 web preload；用相对路径，兼容挂在子路径下的反代。 */
function injectWebPreload(): Plugin {
  return {
    name: "guizhi-inject-web-preload",
    apply: "build",
    transformIndexHtml: {
      order: "post",
      handler: () => [
        { tag: "script", attrs: { src: "./web-preload.js" }, injectTo: "head-prepend" },
      ],
    },
  };
}

export default defineConfig({
  root: desktop,
  base: "./",
  plugins: [react(), injectWebPreload()],
  resolve: {
    alias: {
      "@": path.resolve(desktop, "src"),
      "@guizhi/core": path.resolve(desktop, "../../packages/core/src"),
      "@shared": path.resolve(desktop, "../../packages/shared"),
      "@guizhi/shared": path.resolve(desktop, "../../packages/shared"),
      "@guizhi/db": path.resolve(desktop, "../../packages/db/src"),
      "@renderer": path.resolve(desktop, "src/renderer"),
    },
  },
  build: {
    outDir: path.resolve(__dirname, "dist/web"),
    emptyOutDir: true,
    chunkSizeWarningLimit: 4000,
  },
});
