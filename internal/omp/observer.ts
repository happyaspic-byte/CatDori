// This file is embedded and loaded through OMP's extension API. It observes
// typed hooks only. No prompts, arguments or context bytes are sent to the hub.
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

  pi.on("session_start", (_, ctx) => {
    if (ctx.agent.kind !== "main") return;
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
