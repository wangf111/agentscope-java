// Persistent PostgreSQL dispatch queue worker with lease renewal, execution tokens,
// 409/busy backoff & dead-letter handling.

import { isBusySessionError } from "./group-collab.mjs";

function envInt(name, fallback) {
  const raw = Number(process.env[name]);
  return Number.isFinite(raw) && raw > 0 ? Math.floor(raw) : fallback;
}

export function isConflictError(err) {
  if (!err) return false;
  if (Number(err.status) === 409) return true;
  if (isBusySessionError(err)) return true;
  const msg = String(err.message || err);
  return /\b409\b|conflict|busy|already running/i.test(msg);
}

/** Transient busy: retry without counting toward circuit breaker. */
export function isTransientBusyError(err) {
  return isBusySessionError(err);
}

export class DispatchQueueWorker {
  constructor(db, options = {}) {
    this.db = db;
    this.concurrency = options.concurrency || envInt("PLAZA_QUEUE_CONCURRENCY", 4);
    this.pollIntervalMs = options.pollIntervalMs || envInt("PLAZA_QUEUE_POLL_MS", 250);
    // Default lease 180s; still renewed during execution so long model turns stay single-instance.
    this.leaseMs = options.leaseMs || envInt("PLAZA_QUEUE_LEASE_MS", 180_000);
    this.renewEveryMs = options.renewEveryMs || envInt("PLAZA_QUEUE_RENEW_MS", 45_000);
    this.retryBaseMs = options.retryBaseMs || envInt("PLAZA_RETRY_BASE_MS", 500);
    this.retryMaxMs = options.retryMaxMs || envInt("PLAZA_RETRY_MAX_MS", 8_000);
    this.handlers = new Map();
    this.onDeadLetter = options.onDeadLetter || null;
    this.activeCount = 0;
    this.running = false;
    this.timer = null;
    this.metrics = {
      claimed: 0,
      completed: 0,
      retried409: 0,
      retriedOther: 0,
      deadLettered: 0,
      renewed: 0,
      staleCompleteIgnored: 0,
    };
  }

  register(kind, handler) {
    this.handlers.set(kind, handler);
  }

  start() {
    if (this.running) return;
    this.running = true;
    this._schedule(10);
  }

  stop() {
    this.running = false;
    if (this.timer) {
      clearTimeout(this.timer);
      this.timer = null;
    }
  }

  nudge() {
    if (!this.running) return;
    if (this.timer) {
      clearTimeout(this.timer);
      this.timer = null;
    }
    this._schedule(5);
  }

  _schedule(delayMs) {
    if (!this.running || this.timer) return;
    this.timer = setTimeout(() => {
      this.timer = null;
      this._pump().catch(() => undefined);
    }, delayMs);
  }

  async _pump() {
    if (!this.running) return;
    let claimedAny = false;
    while (this.running && this.activeCount < this.concurrency) {
      let resp;
      try {
        resp = await this.db.claimDispatch(this.leaseMs);
      } catch {
        break;
      }
      const item = resp?.item;
      if (!item) break;
      claimedAny = true;
      this.metrics.claimed += 1;
      this.activeCount += 1;
      this._execute(item).finally(() => {
        this.activeCount -= 1;
        if (this.running) this._schedule(10);
      });
    }
    if (this.running) {
      this._schedule(claimedAny ? 20 : this.pollIntervalMs);
    }
  }

  _startRenewLoop(item) {
    const id = item.id;
    const token = item.execution_token || item.executionToken || "";
    if (!id || typeof this.db.renewDispatch !== "function") {
      return () => undefined;
    }
    const handle = setInterval(() => {
      this.db
        .renewDispatch(id, this.leaseMs, token)
        .then((res) => {
          if (res?.ok) this.metrics.renewed += 1;
        })
        .catch(() => undefined);
    }, this.renewEveryMs);
    if (typeof handle.unref === "function") handle.unref();
    return () => clearInterval(handle);
  }

  async _execute(item) {
    const handler = this.handlers.get(item.kind);
    if (!handler) {
      await this.db.deadLetterDispatch(item.id, `unknown dispatch kind: ${item.kind}`).catch(() => undefined);
      this.metrics.deadLettered += 1;
      return;
    }
    const stopRenew = this._startRenewLoop(item);
    const token = item.execution_token || item.executionToken || "";
    try {
      const result = await handler(item);
      // Handler may request requeue without completing (e.g. open circuit, still-running peer).
      if (result && result.requeue) {
        const delayMs = Math.max(200, Number(result.delayMs) || this.retryBaseMs);
        const reason = String(result.reason || "requeue").slice(0, 500);
        await this.db.retryDispatch(item.id, delayMs, reason, token).catch(() => undefined);
        this.metrics.retriedOther += 1;
        return;
      }
      const done = await this.db.completeDispatch(item.id, token);
      if (done?.stale || done?.ignored) {
        this.metrics.staleCompleteIgnored += 1;
      } else {
        this.metrics.completed += 1;
      }
    } catch (err) {
      const busy = isTransientBusyError(err);
      const conflict = isConflictError(err);
      const attempt = Math.max(1, Number(item.attempts || 1));
      // Busy: back off longer and ask control plane not to dead-letter on attempt budget.
      const delayMs = busy
        ? Math.min(30_000, Math.max(2_000, this.retryBaseMs * Math.pow(2, attempt)))
        : Math.min(this.retryMaxMs, this.retryBaseMs * Math.pow(2, attempt - 1));
      const reason = String(err?.message || err || "dispatch error").slice(0, 500);
      let res = null;
      try {
        res = await this.db.retryDispatch(item.id, delayMs, reason, token, { busy });
      } catch {
        res = { status: "dead_letter" };
      }
      if (conflict || busy) this.metrics.retried409 += 1;
      else this.metrics.retriedOther += 1;

      if (res?.status === "dead_letter") {
        this.metrics.deadLettered += 1;
        if (this.onDeadLetter) {
          await Promise.resolve(this.onDeadLetter(item, err)).catch(() => undefined);
        }
      }
    } finally {
      stopRenew();
    }
  }
}
