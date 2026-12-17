import { useCallback, useEffect, useRef, useState } from "react";
import { apiRoot, request, validate, HubError } from "./api.ts";
import type { Snapshot } from "./types.ts";
import { useLocale } from "./locale.tsx";

export type Connection = "connecting" | "live" | "polling" | "offline";

export function useErrorMessage() {
  const { t } = useLocale();
  return (error: unknown) => {
    if (error instanceof HubError) {
      if (error.status === 401) return t("토큰이 올바르지 않거나 만료되었습니다.", "Invalid or expired access token.");
      if (error.status === 403) return t("이 작업을 수행할 권한이 없습니다.", "You do not have permission for this action.");
      if (error.status === 429) return t("요청이 너무 많습니다. 잠시 후 다시 시도하세요.", "Too many requests. Try again shortly.");
      if (error.message === "choose a project model available on this session's worker") return t(
        "이 세션이 실행되는 워커에서 사용할 수 있는 모델을 선택하세요.", "Choose a model available on this session's worker.");
      if (error.message === "project has unfinished work") return t("이 프로젝트에 미완료 작업이 있습니다. 작업이 끝난 뒤 설정을 저장하세요.",
        "Wait for this project's outstanding tasks to finish before saving.");
      if (error.message === "disable active schedules before changing project policy") return t("이 프로젝트의 일정을 비활성화한 뒤 설정을 변경하세요.",
        "Disable this project's schedules before changing its settings.");
      if (error.status === 502 && !error.message) return t("허브 응답을 읽지 못했습니다. 버전을 확인하세요.", "Unexpected response. Check the hub version.");
      return error.message || t(`허브 요청에 실패했습니다 (${error.status}).`, `Hub request failed (${error.status}).`);
    }
    return t("응답을 받지 못했습니다. 다시 시도하기 전에 연결과 작업 상태를 확인하세요.",
      "No response. Check your connection and the current state before retrying.");
  };
}

export function useHub() {
  const [data, setData] = useState<Snapshot | null>(null);
  const [auth, setAuth] = useState<"checking" | "guest" | "member">("checking");
  const [connection, setConnection] = useState<Connection>("connecting");
  const [lastUpdate, setLastUpdate] = useState(0);
  const [error, setError] = useState<unknown>(null);
  const [generation, setGeneration] = useState(0);
  const refreshRef = useRef<() => void>(() => {});
  const refresh = useCallback(() => refreshRef.current(), []);
  const signedOut = useCallback(() => {
    setData(null);
    setLastUpdate(0);
    setAuth("guest");
    setError(null);
  }, []);
  useEffect(() => {
    const changed = () => {
      setData(null);
      setAuth("checking");
      setGeneration(g => g + 1);
    };
    window.addEventListener("catdori:signed-out", signedOut);
    const channel = "BroadcastChannel" in window ? new BroadcastChannel("catdori:auth") : null;
    channel?.addEventListener("message", changed);
    return () => {
      window.removeEventListener("catdori:signed-out", signedOut);
      channel?.close();
    };
  }, [signedOut]);

  function announce() {
    if ("BroadcastChannel" in window) {
      const channel = new BroadcastChannel("catdori:auth");
      channel.postMessage("refresh"); // Never send the token or session data.
      channel.close();
    }
  }
  async function login(token: string) {
    await request("login", "POST", { token });
    setError(null);
    setAuth("checking");
    setGeneration(g => g + 1);
    announce();
  }
  async function logout() {
    await request("logout", "POST");
    signedOut();
    announce();
  }

  const guest = auth === "guest";
  useEffect(() => {
    if (guest) return;
    const controller = new AbortController();
    const { signal } = controller;
    let socket: WebSocket | undefined;
    let pending = false, again = false, ready = false, failed = false;
    let reconnect = 0, poll = 0, debounce = 0, errors = 0;
    const jitter = () => Math.random() * 500;

    function schedule() {
      window.clearTimeout(poll);
      const delay = document.hidden ? 60_000 : failed ? 15_000 : socket?.readyState === WebSocket.OPEN ? 30_000 : 6_000;
      poll = window.setTimeout(load, delay + jitter());
    }
    function connect() {
      if (signal.aborted || !ready || socket) return;
      const url = new URL(apiRoot + "events", location.href);
      url.protocol = location.protocol === "https:" ? "wss:" : "ws:";
      const ws = new WebSocket(url);
      socket = ws;
      ws.onopen = () => {
        errors = 0;
        if (!signal.aborted) load();
      };
      ws.onmessage = () => {
        // Bounded coalescing. A continuously busy stream cannot starve a refresh.
        if (!debounce && !document.hidden) debounce = window.setTimeout(() => {
          debounce = 0;
          load();
        }, 350);
      };
      ws.onclose = () => {
        socket = undefined;
        if (signal.aborted) return;
        if (!failed) setConnection("polling");
        schedule();
        reconnect = window.setTimeout(connect, Math.min(30_000, 1_000 * 2 ** errors++) + jitter());
      };
    }
    async function load() {
      if (signal.aborted) return;
      if (pending) {
        again = true;
        return;
      }
      pending = true;
      try {
        const next = validate(await request<Snapshot>("snapshot", "GET", undefined, signal));
        if (signal.aborted) return;
        ready = true;
        failed = false;
        setAuth("member");
        setData(next);
        setLastUpdate(Date.now());
        setError(null);
        setConnection(socket?.readyState === WebSocket.OPEN ? "live" : "polling");
        if (!reconnect && !socket) connect();
      } catch (e) {
        if (signal.aborted || (e instanceof HubError && e.status === 401)) return;
        failed = true;
        setError(e);
        setConnection("offline");
      } finally {
        pending = false;
        if (!signal.aborted) {
          if (again) {
            again = false;
            void load();
          } else schedule();
        }
      }
    }
    function visible() {
      if (document.hidden) schedule();
      else void load();
    }
    refreshRef.current = load;
    void load();
    window.addEventListener("online", visible);
    document.addEventListener("visibilitychange", visible);
    return () => {
      controller.abort();
      window.clearTimeout(reconnect);
      window.clearTimeout(debounce);
      window.clearTimeout(poll);
      socket?.close();
      document.removeEventListener("visibilitychange", visible);
      window.removeEventListener("online", visible);
    };
  }, [guest, generation]);

  return { data, auth, connection, lastUpdate, error, login, logout, refresh };
}

// A failed mutation might have reached the hub. Never retry it automatically.
export function useAction() {
  const showError = useErrorMessage();
  const busy = useRef(false);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);
  async function run(fn: () => Promise<void>) {
    if (busy.current) return;
    busy.current = true;
    setPending(true);
    setError(null);
    try {
      await fn();
    } catch (e) {
      setError(showError(e));
    } finally {
      setPending(false);
      busy.current = false;
    }
  }
  return { run, pending, error, setError };
}

export function useList<T>(path: string, version = "") {
  const [result, setResult] = useState<{ path: string; data: T[] }>();
  const [error, setError] = useState<unknown>(null);
  const [count, setCount] = useState(0);
  useEffect(() => {
    if (!path) return;
    const controller = new AbortController();
    setError(null);
    request<T[]>(path, "GET", undefined, controller.signal)
      .then(data => {
        if (!Array.isArray(data)) throw new HubError(502);
        if (!controller.signal.aborted) setResult({ path, data });
      })
      .catch(e => {
        if (!controller.signal.aborted) setError(e);
      });
    return () => controller.abort();
  }, [path, count, version]);
  return { items: result?.path === path ? result.data : undefined, error, reload: () => setCount(n => n + 1) };
}
