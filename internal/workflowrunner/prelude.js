export function makeWf(host) {
  let phase = undefined;
  let round = undefined;
  const counts = new Map();
  const keys = new Set();

  const claimKey = (key) => {
    if (key === undefined) return;
    if (typeof key !== "string" || !key.trim()) throw new Error("stepKey must be a nonempty string");
    if (keys.has(key)) throw new Error("duplicate stepKey: " + key);
    keys.add(key);
  };

  const occurrence = (kind, ident) => {
    const key = kind + "\u0000" + ident;
    const n = (counts.get(key) || 0) + 1;
    counts.set(key, n);
    return n;
  };

  const scoped = (opts) => {
    const out = Object.assign({}, opts || {});
    if (out.phase === undefined && phase !== undefined) out.phase = phase;
    if (out.loop === undefined && round !== undefined) Object.assign(out, round);
    return out;
  };

  const step = (kind, identParts, call) => {
    const ident = JSON.stringify(identParts);
    return call(ident, occurrence(kind, ident));
  };

  const message = (e) => (e && e.message) || String(e);

  const wf = {
    bots: () => step("bots", [], (ident, n) => host.bots(scoped(), ident, n)),

    recall: (type, id) => {
      if (typeof id !== "string" || !id.trim()) throw new Error("wf.recall requires an object type and ID");
      return step("recall", [type, id], (ident, n) => host.recall(type, id, scoped(), ident, n));
    },

    task: (target, prompt, opts) => {
      const o = scoped(opts);
      claimKey(o.stepKey);
      const t = typeof target === "string" ? { bot: target } : target;
      if (!t || typeof t !== "object" || Array.isArray(t)) throw new Error("wf.task requires a bot or a runtime target");
      const bot = t.bot ?? "";
      const machine = t.machine ?? "";
      const runtime = t.runtime ?? "";
      const key = bot && !machine && !runtime ? bot : [bot, machine, runtime];
      return step("task", [key, String(prompt), o.schema ?? null, o.stepKey ?? null],
        (ident, n) => host.task(target, String(prompt), o, ident, n));
    },

    reply: (taskId, text, opts) => {
      const o = scoped(opts);
      claimKey(o.stepKey);
      return step("reply", [String(taskId), String(text), o.schema ?? null, o.stepKey ?? null],
        (ident, n) => host.reply(String(taskId), String(text), o, ident, n));
    },

    ask: (prompt, options) => {
      const opts = (options || []).map(String);
      return step("ask", [String(prompt), opts], (ident, n) => host.ask(String(prompt), opts, scoped(), ident, n));
    },

    sleep: (ms) => step("sleep", [Number(ms)], (ident, n) => host.sleep(Number(ms), scoped(), ident, n)),

    log: (msg) => { host.log(String(msg)); },

    phase: (title) => {
      phase = String(title);
      host.log("phase: " + phase, { phase });
    },

    round: (loop, n, maxRounds) => {
      if (loop === null || loop === undefined) {
        round = undefined;
        return;
      }
      const r = Math.trunc(Number(n));
      if (!(r >= 1)) throw new Error("wf.round: round must be a number from 1");
      round = { loop: String(loop), round: r };
      if (maxRounds !== undefined) round.maxRounds = Math.trunc(Number(maxRounds));
      host.log("round: " + round.loop + " " + r + (round.maxRounds ? "/" + round.maxRounds : ""), round);
    },

    parallel: (thunks) =>
      Promise.all(thunks.map(async (thunk, i) => {
        try {
          return await thunk();
        } catch (e) {
          host.log("parallel item " + i + " failed: " + message(e));
          return null;
        }
      })),

    pipeline: (items, ...stages) =>
      Promise.all(items.map(async (item, i) => {
        let value = item;
        for (const stage of stages) {
          try {
            value = await stage(value, item, i);
          } catch (e) {
            host.log("pipeline item " + i + " failed: " + message(e));
            return null;
          }
        }
        return value;
      })),
  };
  return Object.freeze(wf);
}
