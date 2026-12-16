import type { Snapshot } from "./types.ts";

export class HubError extends Error {
  status: number;
  constructor(status: number, message = "") {
    super(message);
    this.status = status;
  }
}

export const apiRoot = "/api/v1/";
export function resource(collection: string, id: string, action?: string) {
  if (!id || id === "." || id === ".." || /[/\\]/.test(id)) throw new HubError(400);
  return collection + "/" + encodeURIComponent(id) + (action ? "/" + action : "");
}
export type Method = "GET" | "POST" | "PATCH" | "DELETE";
export async function request<T>(
  path: string,
  method: Method = "GET",
  data?: unknown,
  signal?: AbortSignal,
  idempotencyKey?: string,
): Promise<T> {
  const timeout = AbortSignal.timeout(method === "GET" ? 25_000 : 60_000);
  const response = await fetch(apiRoot + path, {
    method,
    signal: signal ? AbortSignal.any([signal, timeout]) : timeout,
    credentials: "same-origin",
    redirect: "error",
    cache: "no-store",
    headers: method === "GET"
      ? { Accept: "application/json" }
      : {
        Accept: "application/json", "Content-Type": "application/json", "X-CatDori": "1",
        ...(idempotencyKey && { "Idempotency-Key": idempotencyKey }),
      },
    body: method === "GET" ? undefined : JSON.stringify(data ?? {}),
  });
  if (response.status === 204) return undefined as T;
  const json = await response.json().catch(() => null);
  if (!response.ok) {
    if (response.status === 401 && path !== "login") {
      window.dispatchEvent(new Event("catdori:signed-out"));
    }
    const detail = typeof json?.error === "string" ? json.error.slice(0, 1024) : "";
    throw new HubError(response.status, detail);
  }
  if (!json) throw new HubError(502);
  return json;
}

const collections = [
  "projects", "tasks", "sessions", "agents", "workers", "models", "workflows",
  "approvals", "pulls", "schedules", "logs", "usage",
] as const;
export function validate(data: Snapshot) {
  if (!data?.user || !data.settings || !["viewer", "operator", "admin"].includes(data.user.role)) {
    throw new HubError(502);
  }
  for (const key of collections) {
    // Go may serialize a nil slice as null. Treat a missing API field as incompatible.
    if (data[key] === null) data[key] = [];
    if (!Array.isArray(data[key])) throw new HubError(502);
  }
  return data;
}
