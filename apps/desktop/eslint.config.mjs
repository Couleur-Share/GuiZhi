import js from "@eslint/js";
import tsParser from "@typescript-eslint/parser";
import tsPlugin from "@typescript-eslint/eslint-plugin";
import reactPlugin from "eslint-plugin-react";
import reactHooksPlugin from "eslint-plugin-react-hooks";
import { noRedundantTitle } from "./eslint-rules/no-redundant-title.mjs";

const commonGlobals = {
  window: "readonly",
  document: "readonly",
  navigator: "readonly",
  localStorage: "readonly",
  sessionStorage: "readonly",
  fetch: "readonly",
  console: "readonly",
  process: "readonly",
  Buffer: "readonly",
  global: "readonly",
  globalThis: "readonly",
  module: "readonly",
  require: "readonly",
  __dirname: "readonly",
  __filename: "readonly",
  setTimeout: "readonly",
  clearTimeout: "readonly",
  setInterval: "readonly",
  clearInterval: "readonly",
  URL: "readonly",
  TextEncoder: "readonly",
  Blob: "readonly",
  File: "readonly",
  HTMLElement: "readonly",
  HTMLDivElement: "readonly",
  HTMLInputElement: "readonly",
  HTMLTextAreaElement: "readonly",
  KeyboardEvent: "readonly",
  MouseEvent: "readonly",
  Event: "readonly",
};

export default [
  {
    ignores: [
      "dist/**",
      "out/**",
      ".tmp-*/**",
      "node_modules/**",
      // 已移除的随包 Crawl4AI 运行时可能残留在旧检出里
      "resources/crawl4ai/**",
      "coverage/**",
      "website/**",
      "src/renderer/out/**",
      "**/*.d.ts",
      "**/*.js",
      "*.tsbuildinfo",
    ],
  },
  {
    files: ["**/*.{ts,tsx,mts}"],
    languageOptions: {
      parser: tsParser,
      parserOptions: {
        ecmaVersion: "latest",
        sourceType: "module",
        ecmaFeatures: {
          jsx: true,
        },
      },
      globals: commonGlobals,
    },
    plugins: {
      "@typescript-eslint": tsPlugin,
      react: reactPlugin,
      "react-hooks": reactHooksPlugin,
      guizhi: { rules: { "no-redundant-title": noRedundantTitle } },
    },
    settings: {
      react: {
        version: "detect",
      },
    },
    rules: {
      // flat config 不 extend 任何预设时默认零规则，--max-warnings 0 也就形同虚设。
      // 这里显式铺开三层：JS 基础 → TS 推荐 → 类型感知的那几条关键规则。
      ...js.configs.recommended.rules,
      ...tsPlugin.configs["eslint-recommended"].overrides[0].rules,
      ...tsPlugin.configs.recommended.rules,

      "react/react-in-jsx-scope": "off",
      "react/prop-types": "off",
      "react-hooks/rules-of-hooks": "error",
      "react-hooks/exhaustive-deps": "warn",

      "@typescript-eslint/no-unused-vars": [
        "error",
        {
          argsIgnorePattern: "^_",
          varsIgnorePattern: "^_",
          caughtErrors: "none",
        },
      ],
      "@typescript-eslint/no-explicit-any": "off",
      "@typescript-eslint/ban-ts-comment": "off",
      "@typescript-eslint/no-empty-object-type": "off",
      "@typescript-eslint/no-require-imports": "off",
      "no-empty": ["error", { allowEmptyCatch: true }],
      eqeqeq: ["error", "always", { null: "ignore" }],
      // 「先声明、在闭包里读、之后再赋值」是定时器/取消回调的常规写法，
      // 默认设置会把它们判成 const 并给出会编译不过的自动修复
      "prefer-const": ["error", { ignoreReadBeforeAssign: true }],
      // 清洗文件名与路径本来就要按控制字符成段匹配（\u0000-\u001f），
      // 这条规则在本仓库全是误报
      "no-control-regex": "off",

      // 原生弹窗由 Chromium/系统绘制，标题栏写的是应用名，配色与应用无关；
      // 用 components/ui/ConfirmDialog 代替
      "no-alert": "error",

      // 悬浮气泡把元素自己已经写着的字再念一遍，等于没有信息
      "guizhi/no-redundant-title": "error",

      // 会拉起操作系统窗口、CSS 完全够不着的元素。globals.css 里能收敛的
      // （range / number / search）已经收敛，剩下这些只能换自绘组件。
      "no-restricted-syntax": [
        "error",
        {
          selector:
            "JSXOpeningElement[name.name=/^(select|option|optgroup|datalist)$/]",
          message:
            "原生 <select> 的下拉列表是系统弹窗，无法套用主题令牌。请改用 components/ui/Select。",
        },
        {
          selector:
            "JSXOpeningElement[name.name='input'] > JSXAttribute[name.name='type'][value.value='color']",
          message:
            "<input type=\"color\"> 会拉起系统取色对话框。请改用 components/ui/ColorPicker。",
        },
      ],
    },
  },
  {
    // 类型感知规则只铺在业务代码与单测上：vite/vitest/playwright 那几个
    // 配置文件不在任何 tsconfig 的 include 里，硬拉进来只会换一批解析错误。
    files: ["src/**/*.{ts,tsx}", "tests/unit/**/*.{ts,tsx}"],
    languageOptions: {
      parser: tsParser,
      parserOptions: {
        project: ["./tsconfig.test.json"],
        tsconfigRootDir: import.meta.dirname,
      },
    },
    plugins: {
      "@typescript-eslint": tsPlugin,
    },
    rules: {
      // 未处理的 Promise 拒绝在这个仓库里只会进 console，界面毫无反应；
      // 有意不等的地方用 void 显式标注
      "@typescript-eslint/no-floating-promises": "error",
      "@typescript-eslint/await-thenable": "error",
      "@typescript-eslint/no-misused-promises": [
        "error",
        { checksVoidReturn: false },
      ],
    },
  },
  {
    // 渲染进程沙箱边界：禁止直接导入 Electron / Node 系统模块，一切壳能力必须经 preload（window.api）白名单调用。
    files: ["src/renderer/**/*.{ts,tsx}"],
    rules: {
      "no-restricted-imports": [
        "error",
        {
          paths: [
            "electron",
            "fs",
            "fs/promises",
            "path",
            "os",
            "child_process",
            "crypto",
            "net",
            "tls",
            "http",
            "https",
            "dgram",
            "dns",
            "worker_threads",
            "sqlite3",
            "better-sqlite3",
          ],
          patterns: [
            {
              group: ["node:*", "*/preload", "*/preload/*"],
              message:
                "渲染进程禁止直接访问 Node/系统模块或绕过桥接导入 preload，请经 window.api 白名单调用。",
            },
          ],
        },
      ],
    },
  },
];
