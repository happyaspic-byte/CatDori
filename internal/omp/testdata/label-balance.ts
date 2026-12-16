// Observe the native in-memory limit from a second OMP extension. Read
// it after all synchronous subscribers and before the next retry timer.
import {appendFileSync} from "node:fs";
import {join} from "node:path";
import {findScopedSettings} from "@oh-my-pi/pi-coding-agent/config/settings";
import {cfgSessionMaxCost} from "@oh-my-pi/pi-coding-agent/session/settings";

export default function observeBalance(pi) {
  pi.on("session_start", (_, ctx) => {
    if (ctx.agent.kind !== "main") return;
    const settings = findScopedSettings(ctx.cwd);
    const manager = ctx.sessionManager;
    const path = join(ctx.cwd, "limits");
    function onEntry(entry) {
      if (entry.type !== "model_usage" || entry.purpose !== "task-label") return;
      if (!(entry.usage.cost.total > 0)) return;
      queueMicrotask(() => {
        const micros = Math.round(cfgSessionMaxCost.get(settings) * 1e6);
        appendFileSync(path, micros + "\n");
      });
    }
    // Like the native collaboration host, claim this slot at startup.
    // CatDori should then chain this listener and return it at shutdown.
    manager.onEntryAppended = onEntry;
    pi.on("session_shutdown", () => {
      if (manager.onEntryAppended === onEntry) appendFileSync(path, "restored\n");
    });
  });
}
