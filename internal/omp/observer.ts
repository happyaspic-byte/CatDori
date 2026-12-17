// This file is embedded and loaded through OMP's extension API.
// No prompts, arguments or context bytes are sent to the hub.

// OMP rebinds this module's factory to every subagent. With a cost limit,
// task.workerThreads=0 keeps the tree in one JS realm. The native gate
// meters the agent requests but misses asynchronous task-label calls.
const limit = __COST_LIMIT__;
const projectModels = __PROJECT_MODELS__;
const sessions = new Set();
let closedCost = 0;
let spawning = false;
let hasLabels = false;
let stopped = false;
let refuse;
let uncertain;
let deductLabel;
let canLabel;

// The npm runtime can accept a prompt before its session daemon is
// listening. The standalone build has its own bundled client.
async function prepareSession(ctx) {
  const manager = ctx.sessionManager;
  const file = manager.getSessionFile();
  if (!file) return;
  const {isCompiledBinary} = await import("@oh-my-pi/pi-utils");
  if (!isCompiledBinary()) {
    const {daemonClient, DaemonTimeoutError} = await import("@oh-my-pi/pi-coding-agent/daemon/client");
    try {
      await daemonClient();
    } catch (error) {
      // A busy worker can exceed OMP's launch window. Rejoin once
      // before prompting. Respect access errors and launch backoff.
      if (!(error instanceof DaemonTimeoutError) &&
          !error?.message?.startsWith("The omp daemon did not answer at ")) throw error;
      await daemonClient();
    }
  }
  // Let OMP publish a new session before a billable request. A successful
  // daemon handshake alone does not establish that it can save history.
  const {existsSync} = await import("node:fs");
  if (!existsSync(file)) {
    await manager.ensureOnDisk();
    if (!existsSync(file)) throw new Error("OMP session was not saved");
  }
}

// OMP uses one cost gate for the agent tree and for each request in
// a split summary. Its internal balance excludes task labels. Lower the
// in-memory cap by their actual cost so queued calls see the same limit.
// Leave a stricter cap in place and never write the operator's profile.
async function bindLimit(ctx, report) {
  const {findScopedSettings} = await import("@oh-my-pi/pi-coding-agent/config/settings");
  const {cfgSessionMaxCost} = await import("@oh-my-pi/pi-coding-agent/session/settings");
  const {cfgOffline} = await import("@oh-my-pi/pi-coding-agent/config/auxiliary-model-policy");
  const {resolveRoleSelection} = await import("@oh-my-pi/pi-coding-agent/config/model-resolver");
  const {roleCandidatePool} = await import("@oh-my-pi/pi-coding-agent/config/model-roles");
  const settings = findScopedSettings(ctx.cwd);
  if (!settings || cfgSessionMaxCost.get(settings) !== limit) {
    throw new Error("OMP session cost limit unavailable");
  }
  canLabel = () => {
    // Offline titles can use the active model even with no title roles.
    const scope = findScopedSettings() ?? settings;
    if (cfgOffline.get(scope)) return true;
    const pool = roleCandidatePool("tiny", scope, ctx.modelRegistry);
    const title = resolveRoleSelection(["tiny", "commit", "smol"], scope, pool);
    return title && title.model.api !== "local-inference";
  };
  let remaining = limit;
  deductLabel = cost => {
    if (!(cost > 0)) return;
    const current = cfgSessionMaxCost.get(settings) ?? limit;
    remaining = Math.max(Number.MIN_VALUE, Math.min(remaining, current) - cost);
    cfgSessionMaxCost.override(settings, remaining);
  };
  refuse = () => report(ctx, "cost_refused", true);
  uncertain = () => report(ctx, "cost_unconfirmed", true);
}

// A title can consume the balance just before another title's HTTP
// retry timer fires. The usage index is current at append. Abort the
// pending job in this same turn, before the timer can start a new call.
function watchUsageEntries(manager) {
  const prior = manager.onEntryAppended;
  function appended(entry) {
    try {
      prior?.(entry);
    } finally {
      if (entry.type === "model_usage" && !stopped && hasPending() && totalSpend() >= limit) {
        stopPending(false);
      }
    }
  }
  manager.onEntryAppended = appended;
  return () => {
    if (manager.onEntryAppended === appended) manager.onEntryAppended = prior;
  };
}

async function watchCosts(ctx, events) {
  const {SessionManager} = await import("@oh-my-pi/pi-coding-agent/session/session-manager");
  const manager = ctx.sessionManager;
  // An extension's read interface alone doesn't promise notifications.
  // Verify the exported 19.7 manager before relying on its append hook.
  if (!(manager instanceof SessionManager) || !Object.hasOwn(manager, "onEntryAppended")) {
    throw new Error("OMP session usage notifications unavailable");
  }
  const main = ctx.agent.kind === "main";
  // --max-cost includes prior root spend. A resumed child's history
  // belongs to an earlier turn and cannot consume this allowance again.
  const base = main ? 0 : manager.getUsageStatistics().cost;
  let cursor = manager.getEntries().length;
  let previous = -1, charged = 0, folded = 0, pending = 0;
  // A supplied eval label is visible only when its child starts.
  // Completed frames may also contain a generated title. Use the
  // initial description and the actual assignment, once per spawn.
  // Keep only the key, never the assignment or label text.
  const expected = new Set();
  function skip(key) {
    if (expected.delete(key) && pending > 0) pending--;
  }
  const removeLifecycle = events.on("task:subagent:lifecycle", ({status, id, description}) => {
    if (status !== "started") expected.delete(id);
    else if (description?.trim()) skip(id);
  });
  const removeProgress = events.on("task:subagent:progress", ({progress, assignment}) => {
    const key = progress?.id;
    if (!expected.has(key) || typeof assignment !== "string") return;
    if (skipsTitle(assignment)) skip(key);
    else expected.delete(key);
  });
  function cost() {
    const current = manager.getUsageStatistics().cost;
    // Even a free title may complete while the balance stays unchanged.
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
  // The title shares its task's signal. A blocking task has no job ID
  // and runs directly under the prompt's abort signal.
  function cancelPending() {
    if (!pending) return;
    const jobs = ctx.getAsyncJobSnapshot()?.running ?? [];
    for (const job of jobs) {
      if (job.type === "task") ctx.cancelAsyncJob(job.id);
    }
    ctx.abort();
  }
  let unsubscribe;
  const session = {
    cost, cancelPending, pending: () => pending,
    // Profile extensions may register a listener during session_start.
    // Chain it only when a title is possible, after startup finishes.
    listen() {
      unsubscribe ??= watchUsageEntries(manager);
    },
    spawn(key) {
      if (!canLabel()) return;
      for (const owner of sessions) owner.listen();
      if (key) expected.add(key);
      pending++;
    },
    close() {
      unsubscribe?.();
      removeLifecycle();
      removeProgress();
      if (sessions.delete(session)) closedCost += cost();
    },
  };
  sessions.add(session);
  return session;
}

function totalSpend() {
  let spent = closedCost;
  for (const session of sessions) spent += session.cost();
  return spent;
}

function stopPending(unconfirmed) {
  if (stopped || !hasPending()) return;
  stopped = true;
  if (unconfirmed) {
    // There is no confirmed balance for a later native summary.
    deductLabel(limit);
    uncertain();
  } else {
    refuse();
  }
  for (const owner of sessions) owner.cancelPending();
}

function hasPending() {
  for (const owner of sessions) if (owner.pending()) return true;
  return false;
}

// OMP 19.7 skips titles on bare numbers, punctuation, greetings and
// acknowledgements. Its standalone build does not export the text
// classifier. Recognize only unambiguous cases and wait when in doubt.
const untitledWords = new Set([
  "hi", "hey", "hello", "there", "yo", "greetings", "hiya", "howdy", "hola", "ciao",
  "good", "morning", "afternoon", "evening", "night", "day", "please", "thank", "you",
  "thanks", "thx", "cheers", "ok", "okay", "yes", "no", "yep", "sure", "cool", "great",
  "ping", "pong", "test", "tests", "testing",
]);

function skipsTitle(assignment) {
  const words = assignment.toLowerCase().match(/[\p{L}\p{N}]+/gu) ?? [];
  return words.every(word => /^\d+$/.test(word) || untitledWords.has(word));
}

// OMP 19.7 can finish a task before its independently retried label.
// Keep the job cancellable until the journal records that label. Check
// again at compaction, including when it overlaps active child work.
async function waitForLabels(signal) {
  if (!spawning || stopped) return;
  const until = performance.now() + 10000;
  let delay = 20;
  while (!stopped && !signal?.aborted) {
    const spent = totalSpend();
    if (!hasPending()) return;
    if (spent >= limit || performance.now() >= until) {
      stopPending(spent < limit);
      return;
    }
    // OMP clears session timers on shutdown. This short, bounded wait
    // must still resolve when a job aborts in the middle of its hook.
    await new Promise(resolve => setTimeout(resolve, delay));
    delay = Math.min(200, delay * 2);
  }
}

function overLimit(spawn) {
  if (stopped) return true;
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

  // A native task can name a different profile model. Keep delegated
  // calls on the parent's effective model, including after a live switch.
  if (projectModels?.length) {
    const allowed = ctx => {
      const id = ctx.model?.provider + "/" + ctx.model?.id;
      return projectModels.includes(id) ? id : undefined;
    };
    pi.on("before_subagent_spawn", async (event, ctx) => {
      const model = allowed(ctx);
      if (!model) return {block: true, reason: "No permitted project model"};
      // A custom agent can opt back into a separate WATCHDOG reviewer
      // or switch to another model for implementation. Only override this
      // launcher's in-memory settings, including for user-defined agents.
      try {
        const {findScopedSettings} = await import("@oh-my-pi/pi-coding-agent/config/settings");
        const {cfgTaskAgentAdvisor, cfgTaskAgentPrewalk, cfgTaskAgentPrewalkAuto} =
          await import("@oh-my-pi/pi-coding-agent/task/settings");
        const settings = findScopedSettings(ctx.cwd);
        if (!settings || !event.agent) throw new Error("Missing task settings");
        for (const setting of [cfgTaskAgentAdvisor, cfgTaskAgentPrewalk, cfgTaskAgentPrewalkAuto]) {
          setting.override(settings, {...setting.get(settings), [event.agent]: "off"});
        }
      } catch {
        return {block: true, reason: "Unable to enforce project model selection for this agent"};
      }
      return {model};
    });
    pi.on("before_provider_request", (_, ctx) => {
      if (!allowed(ctx)) ctx.abort();
    });
  }
  let session;
  if (limit > 0) {
    pi.on("session_shutdown", () => session?.close());
    pi.on("before_subagent_spawn", event => {
      spawning = true;
      if (overLimit(true)) return {block: true, reason: "OMP cost limit reached before delegation"};
      session?.spawn(event.spawnKey);
    });
    const guard = (_, ctx) => {
      if (overLimit(false)) ctx.abort();
    };
    // Child setup may keep the JS thread busy while a title response
    // waits in the I/O queue. Let OMP publish completed charges before
    // checking the next request. Do not wait for an in-flight response.
    const admit = async (event, ctx) => {
      if (!stopped && hasPending()) await new Promise(resolve => setTimeout(resolve, 0));
      guard(event, ctx);
    };
    pi.on("context", admit);
    pi.on("before_provider_request", admit);
    function settle(amount) {
      if (!spawning || totalSpend() + amount < limit) return;
      stopPending(false);
    }
    // The finalized assistant charge is available before persistence,
    // tool dispatch and turn_end. Stop pending retries immediately.
    pi.on("assistant_message", ({message}) => settle(message.usage?.cost?.total ?? 0));
    pi.on("turn_end", async ({message}, ctx) => {
      settle(0);
      if (ctx.agent.kind === "sub" && message.stopReason === "stop") await waitForLabels();
    });
    pi.on("session_stop", ({signal}) => waitForLabels(signal));
    pi.on("session.compacting", async (event, ctx) => {
      await waitForLabels();
      guard(event, ctx);
    });
  }
  pi.on("session_start", async (_, ctx) => {
    if (ctx.agent.kind === "main") {
      await prepareSession(ctx);
      if (limit > 0) await bindLimit(ctx, report);
    }
    if (limit > 0) session = await watchCosts(ctx, pi.events);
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
    if (hasPending()) session?.listen();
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
