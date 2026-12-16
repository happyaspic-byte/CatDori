// This file is embedded and loaded through OMP's extension API. It observes
// typed hooks only. No prompts, arguments or context bytes are sent to the hub.
export default function observe(pi) {
  const prefix = "catdori:__RUN_NONCE__:";
  const observed = new Set();
  let cursor = 0;
  function report(ctx, key, value) {
    if (ctx.agent.kind !== "main" || observed.has(key)) return;
    observed.add(key);
    ctx.ui.notify(prefix + JSON.stringify({ key, value }), "info");
  }

  pi.on("session_start", (_, ctx) => {
    if (ctx.agent.kind !== "main") return;
    cursor = ctx.sessionManager.getEntries().length;
    report(ctx, "tools", pi.getActiveTools());
  });
  // Non-chat model calls such as compaction are journaled separately.
  // Active-window RPC statistics may lose a prior turn on compaction.
  function journalUsage(_, ctx) {
    if (ctx.agent.kind !== "main") return;
    const entries = ctx.sessionManager.getEntries();
    for (; cursor < entries.length; cursor++) {
      const entry = entries[cursor];
      if (entry.type !== "model_usage") continue;
      const {provider, model, usage} = entry;
      const {input, output, cacheRead, cacheWrite, totalTokens,
        reasoningTokens, tokensMissing, cost} = usage;
      ctx.ui.notify(prefix + JSON.stringify({
        key: "usage",
        value: {
          model: provider + "/" + model,
          usage: {input, output, cacheRead, cacheWrite, totalTokens,
            reasoningTokens, tokensMissing, cost},
        },
      }), "info");
    }
  }
  pi.on("session_compact", journalUsage);
  pi.on("agent_end", journalUsage);
  pi.on("before_agent_start", (event, ctx) => {
    if (event.reason !== "prompt") return;
    if (event.systemPrompt.some(block =>
      block.startsWith("<omp-super-policy>\n<super-mode>") &&
      block.endsWith("</super-mode>\n</omp-super-policy>"))) {
      report(ctx, "super", true);
    }
  });
  pi.on("context", (event, ctx) => {
    // Superkit inserts a fresh developer block for this request. A pasted
    // policy, historical assistant text, or a tool result is not evidence.
    if (event.messages.some(message =>
      message.role === "developer" && message.attribution === "agent" &&
      Array.isArray(message.content) && message.content.some(block =>
        block.type === "text" &&
        block.text.startsWith("<omp-superstack-policy>\nPackaged Superstack directory: ") &&
        block.text.endsWith("\n</omp-superstack-policy>")))) {
      report(ctx, "superstack", true);
    }
  });
}
