import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type FormEvent,
  type ReactNode,
} from "react";
import { LogOutIcon } from "lucide-react";
import { useTranslation } from "react-i18next";
import {
  WEB_AUTHENTICATED_EVENT,
  WEB_UNAUTHORIZED_EVENT,
} from "@guizhi/shared/types/web-shell";
import { Button } from "../ui/Button";
import { Input } from "../ui/Input";
import { Spinner } from "../ui/Spinner";
import { useToast } from "../ui/Toast";
import { isWebRuntime } from "../../runtime";

type GatePhase =
  | { kind: "checking" }
  | { kind: "authed" }
  | { kind: "login" }
  /** 查询会话时服务不可达：给重试，而不是误判成未登录 */
  | { kind: "unreachable"; message: string };

function WebLoginPanel({ overlay }: { overlay: boolean }) {
  const { t } = useTranslation();
  const [secret, setSecret] = useState("");
  const [error, setError] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => inputRef.current?.focus(), []);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    const web = window.guizhiWeb;
    if (!web || !secret.trim() || submitting) return;
    setSubmitting(true);
    setError("");
    try {
      const result = await web.authLogin(secret.trim());
      if (!result.ok) {
        setError(result.error || t("webAuth.loginFailed", "登录失败，请重试"));
        return;
      }
      // 成功后由 WEB_AUTHENTICATED_EVENT 驱动门禁收起；这里只清掉口令
      setSecret("");
    } catch (loginError) {
      setError(
        loginError instanceof Error ? loginError.message : String(loginError),
      );
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div
      data-testid="web-login"
      className={`flex items-center justify-center bg-background px-4 text-foreground ${
        overlay ? "fixed inset-0 z-[10000]" : "h-screen"
      }`}
    >
      <form
        onSubmit={(event) => void submit(event)}
        className="w-full max-w-sm space-y-5 rounded-2xl border border-border bg-popover p-6 shadow-lg"
      >
        <div className="space-y-1">
          <h1 className="text-lg font-semibold">
            {overlay
              ? t("webAuth.expiredTitle", "登录已过期")
              : t("webAuth.title", "登录归知")}
          </h1>
          <p className="text-sm text-muted-foreground">
            {t(
              "webAuth.description",
              "请输入服务器的管理员口令或访问 Token。",
            )}
          </p>
        </div>
        <Input
          ref={inputRef}
          type="password"
          autoComplete="current-password"
          label={t("webAuth.secretLabel", "管理员口令 / Token")}
          value={secret}
          onChange={(event) => setSecret(event.target.value)}
          error={error || undefined}
          disabled={submitting}
        />
        <Button
          type="submit"
          className="w-full"
          disabled={submitting || !secret.trim()}
        >
          {submitting ? <Spinner size="sm" tone="current" /> : null}
          {t("webAuth.login", "登录")}
        </Button>
      </form>
    </div>
  );
}

function WebAuthGateInner({ children }: { children: ReactNode }) {
  const { t } = useTranslation();
  const [phase, setPhase] = useState<GatePhase>({ kind: "checking" });
  // 进过一次主界面后，会话过期只盖遮罩、不卸载界面，免得丢掉正在编辑的内容
  const hasEnteredApp = useRef(false);

  const checkSession = useCallback(async () => {
    const web = window.guizhiWeb;
    if (!web) {
      setPhase({
        kind: "unreachable",
        message: t("webAuth.shimMissing", "Web 运行环境未就绪（缺少 web preload）"),
      });
      return;
    }
    setPhase({ kind: "checking" });
    try {
      const state = await web.authMe();
      setPhase(state.authenticated ? { kind: "authed" } : { kind: "login" });
    } catch (error) {
      setPhase({
        kind: "unreachable",
        message: error instanceof Error ? error.message : String(error),
      });
    }
  }, [t]);

  useEffect(() => {
    void checkSession();
    const onUnauthorized = () => setPhase({ kind: "login" });
    const onAuthenticated = () => setPhase({ kind: "authed" });
    window.addEventListener(WEB_UNAUTHORIZED_EVENT, onUnauthorized);
    window.addEventListener(WEB_AUTHENTICATED_EVENT, onAuthenticated);
    return () => {
      window.removeEventListener(WEB_UNAUTHORIZED_EVENT, onUnauthorized);
      window.removeEventListener(WEB_AUTHENTICATED_EVENT, onAuthenticated);
    };
  }, [checkSession]);

  if (phase.kind === "authed") hasEnteredApp.current = true;

  if (phase.kind === "checking" && !hasEnteredApp.current) {
    return (
      <div
        role="status"
        aria-busy="true"
        className="flex h-screen items-center justify-center bg-background text-muted-foreground"
      >
        <Spinner size="md" tone="muted" />
      </div>
    );
  }

  if (phase.kind === "unreachable") {
    return (
      <div className="flex h-screen items-center justify-center bg-background px-4 text-foreground">
        <div
          role="alert"
          className="w-full max-w-sm space-y-4 rounded-2xl border border-border bg-popover p-6 shadow-lg"
        >
          <h1 className="text-lg font-semibold">
            {t("webAuth.unreachableTitle", "无法连接服务器")}
          </h1>
          <p className="break-words text-sm text-muted-foreground">
            {phase.message}
          </p>
          <Button className="w-full" onClick={() => void checkSession()}>
            {t("common.retry", "重试")}
          </Button>
        </div>
      </div>
    );
  }

  if (phase.kind === "login" && !hasEnteredApp.current) {
    return <WebLoginPanel overlay={false} />;
  }

  return (
    <>
      {children}
      {phase.kind === "login" ? <WebLoginPanel overlay /> : null}
    </>
  );
}

/**
 * Web 登录门禁：仅内置 Web 端（`window.__GUIZHI_WEB_MODE__`）生效，桌面端原样透传 children。
 * 首次进入先查会话；之后任一 /api 请求 401 会派发未登录事件，在界面上方盖出登录遮罩。
 */
export function WebAuthGate({ children }: { children: ReactNode }) {
  if (!isWebRuntime()) return <>{children}</>;
  return <WebAuthGateInner>{children}</WebAuthGateInner>;
}

/** 顶栏上的退出登录按钮；非 Web 端不渲染。 */
export function WebLogoutButton() {
  const { t } = useTranslation();
  const { showToast } = useToast();
  const [busy, setBusy] = useState(false);
  if (!isWebRuntime()) return null;

  const logout = async () => {
    const web = window.guizhiWeb;
    if (!web || busy) return;
    setBusy(true);
    try {
      const result = await web.authLogout();
      if (!result.ok) {
        showToast(t("webAuth.logoutFailed", "退出登录失败"), "error", {
          detail: result.error,
        });
      }
    } finally {
      setBusy(false);
    }
  };

  const label = t("webAuth.logout", "退出登录");
  return (
    <button
      type="button"
      data-testid="web-logout"
      onClick={() => void logout()}
      disabled={busy}
      title={label}
      aria-label={label}
      className="inline-flex h-8 w-8 items-center justify-center rounded-lg text-muted-foreground transition-colors hover:bg-accent/60 hover:text-foreground disabled:opacity-50"
    >
      <LogOutIcon aria-hidden="true" className="h-4 w-4" />
    </button>
  );
}
