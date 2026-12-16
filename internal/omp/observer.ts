// This file is embedded and loaded through OMP's extension API.
// No prompts, arguments or context bytes are sent to the hub.

// OMP rebinds this module's factory to every subagent. With a cost limit,
// task.workerThreads=0 keeps the tree in one JS realm. The native gate
// meters the agent requests but misses asynchronous task-label calls.
const limit = __COST_LIMIT__;
const sessions = new Set();
let closedCost = 0;
let spawning = false;
let hasLabels = false;
let refuse;
let deductLabel;
let canLabel;

// On one core, OMP's npm runtime can accept a prompt before its session
// daemon is listening. Join its normal connection before declaring ready.
// The standalone build bundles its own client without this module export.
async function awaitSessionDaemon(ctx) {
  if (!ctx.sessionManager.getSessionFile()) return;
  const {availableParallelism} = await import("node:os");
  if (availableParallelism() !== 1) return;
  const {isCompiledBinary} = await import("@oh-my-pi/pi-utils");
  if (isCompiledBinary()) return;
  const {daemonClient} = await import("@oh-my-pi/pi-coding-agent/daemon/client");
  await daemonClient();
}

// OMP uses one cost gate for the agent tree and for each request in
// a split summary. Its internal balance excludes task labels. Lower the
// in-memory cap by their actual cost so queued calls see the same limit.
// Leave a stricter cap in place and never write the operator's profile.
async function bindLimit(ctx) {
  const {findScopedSettings} = await import("@oh-my-pi/pi-coding-agent/config/settings");
  const {cfgSessionMaxCost} = await import("@oh-my-pi/pi-coding-agent/session/settings");
  const {cfgOffline} = await import("@oh-my-pi/pi-coding-agent/config/auxiliary-model-policy");
  const settings = findScopedSettings(ctx.cwd);
  if (!settings || cfgSessionMaxCost.get(settings) !== limit) {
    throw new Error("OMP session cost limit unavailable");
  }
  canLabel = () => {
    // Offline titles can use the active model even with no title roles.
    const scope = findScopedSettings() ?? settings;
    return cfgOffline.get(scope) || ["tiny", "commit", "smol"].some(role => scope.getModelRole(role));
  };
  let remaining = limit;
  deductLabel = cost => {
    if (!(cost > 0)) return;
    const current = cfgSessionMaxCost.get(settings) ?? limit;
    remaining = Math.max(Number.MIN_VALUE, Math.min(remaining, current) - cost);
    cfgSessionMaxCost.override(settings, remaining);
  };
}

function watchCosts(ctx, report) {
  const manager = ctx.sessionManager;
  const main = ctx.agent.kind === "main";
  if (main) refuse = () => report(ctx, "cost_refused", true);
  // --max-cost includes prior root spend. A resumed child's history
  // belongs to an earlier turn and cannot consume this allowance again.
  const base = main ? 0 : manager.getUsageStatistics().cost;
  let cursor = manager.getEntries().length;
  let previous = -1, charged = 0, folded = 0, pending = 0;
  function cost() {
    const current = manager.getUsageStatistics().cost;
    // Even a free title can close an outstanding job's retry window.
    if (current === previous && !pending) return charged;
    previous = current;
    const entries = manager.getEntries();
    for (; cursor < entries.length; cursor++) {
      const row = entries[cursor];
      if (row.type === "model_usage" && row.purpose === "task-label") {
        hasLabels = true;
        if (row.stopReason !== "error" && pending > 0) pending--;
        deductLabel(row.usage?.cost?.total);
      }
      // A completed task can also copy its child's bill into the parent.
      const msg = row.message;
      if (msg?.role === "toolResult" && msg.toolName === "task") {
        folded += msg.details?.usage?.cost?.total ?? 0;
      }
    }
    charged = Math.max(charged, current - base - folded);
    return charged;
  }
  // The title shares its task's abort signal. When a session may still
  // owe a title, stop its running task jobs at exhaustion to interrupt
  // transient retries. Other job types have independent owners.
  function cancelPending() {
    if (!pending) return;
    const jobs = ctx.getAsyncJobSnapshot()?.running ?? [];
    for (const job of jobs) {
      if (job.type === "task" && ctx.cancelAsyncJob(job.id)) refuse?.();
    }
  }
  const session = {
    cost, cancelPending,
    spawn() { if (canLabel()) pending++; },
    close() { if (sessions.delete(session)) closedCost += cost(); },
  };
  sessions.add(session);
  return session;
}

function totalSpend() {
  let spent = closedCost;
  for (const session of sessions) spent += session.cost();
  return spent;
}

function overLimit(spawn) {
  if (!spawning) return false;
  const spent = totalSpend();
  // Block before a new task can launch a title request. For ordinary
  // turns let the native gate handle the refusal unless a label was billed.
  if (spent < limit || (!spawn && !hasLabels)) return false;
  refuse?.();
  return true;
}

export default function observe(pi) {
  const prefix = "catdori:__RUN_NONCE__:";
  const observed = new Set();
  let cursor = 0;
  let superstack = false;
  function report(ctx, key, value) {
    if (ctx.agent.kind !== "main" || observed.has(key)) return;
    observed.add(key);
    ctx.ui.notify(prefix + JSON.stringify({ key, value }), "info");
  }

  let session;
  if (limit > 0) {
    pi.on("session_shutdown", () => session?.close());
    pi.on("before_subagent_spawn", () => {
      spawning = true;
      if (overLimit(true)) return {block: true, reason: "OMP cost limit reached before delegation"};
      session?.spawn();
    });
    const guard = (_, ctx) => {
      if (overLimit(false)) ctx.abort();
    };
    pi.on("context", guard);
    function settle(amount) {
      if (!spawning || totalSpend() + amount < limit) return;
      for (const owner of sessions) owner.cancelPending();
    }
    // The finalized assistant charge is available before persistence,
    // tool dispatch and turn_end. Stop pending retries immediately.
    pi.on("assistant_message", ({message}) => settle(message.usage?.cost?.total ?? 0));
    pi.on("turn_end", () => settle(0));
    pi.on("session.compacting", guard);
  }
  pi.on("session_start", async (_, ctx) => {
    if (ctx.agent.kind === "main") await awaitSessionDaemon(ctx);
    if (limit > 0 && ctx.agent.kind === "main") await bindLimit(ctx);
    if (limit > 0) session = watchCosts(ctx, report);
    if (ctx.agent.kind !== "main") {
      // Each subagent binds a fresh extension. The default task agent
      // can enable auto even when the parent selected a fixed effort.
      if (limit > 0) pi.setThinkingLevel(pi.getThinkingLevel() ?? "off");
      return;
    }
    const entries = ctx.sessionManager.getEntries();
    cursor = entries.length;
    superstack = ctx.skills.some(skill => skill.name === "superstack");
    report(ctx, "tools", {
      names: pi.getActiveTools(), superstack, journalStart: entries.at(-1)?.id,
      sessionCost: ctx.sessionManager.getUsageStatistics().cost,
    });
  });
  // Non-chat model calls such as compaction are journaled separately.
  // Active-window RPC statistics may lose a prior turn on compaction.
  function journalUsage(_, ctx) {
    if (ctx.agent.kind !== "main") return;
    const entries = ctx.sessionManager.getEntries();
    for (; cursor < entries.length; cursor++) {
      const entry = entries[cursor];
      // OMP moves the bill for an empty reply into a discarded-turn
      // entry when it rewrites the branch. Its original message_end
      // already carried that usage. Equal amounts can be distinct calls.
      if (entry.type !== "model_usage" || entry.purpose === "discarded-turn") continue;
      const {provider, model, usage} = entry;
      const {input, output, cacheRead, cacheWrite, totalTokens,
        reasoningTokens, tokensMissing, cost} = usage;
      ctx.ui.notify(prefix + JSON.stringify({
        key: "usage",
        value: {
          id: entry.id,
          model: provider + "/" + model,
          usage: {input, output, cacheRead, cacheWrite, totalTokens,
            reasoningTokens, tokensMissing, cost},
        },
      }), "info");
    }
  }
  pi.on("session_compact", journalUsage);
  pi.on("agent_end", journalUsage);
  const superPolicy = block =>
    block.startsWith("<omp-super-policy>\n<super-mode>") &&
    block.endsWith("</super-mode>\n</omp-super-policy>");
  const stackTag = "<omp-superstack-policy>";
  const stackStart = stackTag + "\nPackaged Superstack directory: ";
  const stackEnd = "\n</omp-superstack-policy>";
  function someText(content, matches) {
    if (typeof content === "string") return matches(content);
    return Array.isArray(content) && content.some(block =>
      typeof block?.text === "string" && matches(block.text));
  }

  pi.on("before_agent_start", (event, ctx) => {
    if (event.reason === "prompt" && event.systemPrompt.some(superPolicy)) {
      report(ctx, "super", true);
    }
  });
  let checkProjection = false;
  pi.on("context", (event, ctx) => {
    if (ctx.agent.kind !== "main") return;
    if (!observed.has("super") && ctx.getSystemPrompt().some(superPolicy)) report(ctx, "super", true);
    if (!superstack || observed.has("superstack")) return;
    // The usual case, Superkit inserted a fresh attributed developer block.
    if (event.messages.some(message =>
      message.role === "developer" && message.attribution === "agent" &&
      someText(message.content, text => text.startsWith(stackStart) && text.endsWith(stackEnd)))) {
      report(ctx, "superstack", true);
      return;
    }
    // OMP can load profile-configured packages after CLI extensions. In
    // that order we must see the policy *added after* this context hook.
    // Reject any pre-existing marker, including quoted and historical text.
    checkProjection = !event.messages.some(message =>
      someText(message.content, text => text.includes(stackTag)));
  });
  pi.on("before_provider_request", ({payload}, ctx) => {
    if (ctx.agent.kind !== "main" || !checkProjection || observed.has("superstack")) return;
    checkProjection = false;
    // A state entry alone can be stale. Require both the current branch's
    // enabled state and the newly projected packaged policy in this request.
    const enabled = ctx.sessionManager.getBranch().findLast(entry =>
      entry.type === "custom" && entry.customType === "omp-superstack:state");
    if (enabled?.data !== true) return;
    const messages = payload?.messages ?? payload?.input ?? payload?.contents;
    if (!Array.isArray(messages)) return;
    if (messages.some(message => someText(message?.content ?? message?.parts, text => {
      const start = text.indexOf(stackStart);
      return start !== -1 && text.indexOf(stackEnd, start + stackStart.length) !== -1;
    }))) report(ctx, "superstack", true);
  });
}
