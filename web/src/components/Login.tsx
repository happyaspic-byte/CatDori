import { useState } from "react";
import { ArrowRight, KeyRound, LockKeyhole } from "lucide-react";
import { useAction } from "../live.ts";
import { useLocale } from "../locale.tsx";
import { ErrorMessage, Mark, Preferences, Spinner } from "./UI.tsx";
import { SignalArt } from "./SignalArt.tsx";

export function Login({ login }: { login: (token: string) => Promise<void> }) {
  const { t } = useLocale();
  const [token, setToken] = useState("");
  const { run, error, pending } = useAction();
  return <main className="login">
    <header><Mark /><div className="row"><Preferences /></div></header>
    <div className="login-body">
      <div className="login-art">
        <SignalArt />
        <h2>{t("하나의 허브에서 연결되는 에이전트", "One hub for all your agents")}</h2>
        <p>{t("작업을 배정하고, 진행 상황을 살피고, 병합 전 결과를 검토하세요.",
          "Assign tasks, monitor progress and review the results before merging.")}</p>
      </div>
      <form className="login-card" onSubmit={event => {
        event.preventDefault();
        if (token.trim()) void run(() => login(token.trim()));
      }}>
        <div className="login-icon"><LockKeyhole size={24} /></div>
        <h1>{t("허브에 로그인", "Sign in to your hub")}</h1>
        <p>{t("관리자가 발급한 액세스 토큰을 입력하세요.", "Enter the access token issued by your administrator.")}</p>
        <label htmlFor="access">{t("액세스 토큰", "Access token")}</label>
        <div className="password-field">
          <KeyRound size={17} />
          <input autoFocus id="access" type="password" required autoComplete="off" spellCheck={false}
            placeholder={t("토큰 붙여넣기", "Paste your token")} value={token} onChange={e => setToken(e.target.value)} />
        </div>
        <ErrorMessage error={error} />
        <button className="btn primary" type="submit" disabled={!token.trim() || pending}>
          {t("로그인", "Sign in")}{pending ? <Spinner /> : <ArrowRight size={18} />}
        </button>
        <details>
          <summary>{t("토큰은 어디에서 찾나요?", "Where do I find my token?")}</summary>
          <p>{t("허브 관리자라면 서버에서 ", "If you are the hub admin, run ")}<code>catdori dashboard</code>
            {t("를 실행해 토큰 파일 경로를 확인하세요. 기본 위치는 ", " on the server to locate your token file. The default path is ")}
            <code>~/.catdori/admin.token</code>{t("입니다. 토큰은 다른 사람과 공유하지 마세요.", ". Keep your token private.")}</p>
        </details>
      </form>
    </div>
    <footer>CatDori <span>·</span> {t("에이전트 운영 콘솔", "Agent operations console")}</footer>
  </main>;
}
