// Persistent PostgreSQL dispatch queue worker with 409 exponential backoff & dead-letter handling.

function envInt(name, fallback) {
  const raw = Number(process.env[name]);
  return Number.isFinite(raw) && raw > 0 ? Math.floor(raw) : fallback;
}

export function isConflictError(err) {
  if (!err) return false;
  if (Number(err.status) === 409) return true;
  const msg = String(err.message || err);
  return /\b409\b|conflict|busy|already running/i.test(msg);
}

export class DispatchQueueWorker {
  constructor(db, options = {}) {
    this.db = db;
    this.concurrency = options.concurrency || envInt("PLAZA_QUEUE_CONCURRENCY", 4);
    this.pollIntervalMs = options.pollIntervalMs || envInt("PLAZA_QUEUE_POLL_MS", 250);
    this.leaseMs = options.leaseMs || envInt("PLAZA_QUEUE_LEASE_MS", 60_000);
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

  async _execute(item) {
    const handler = this.handlers.get(item.kind);
    if (!handler) {
      await this.db.deadLetterDispatch(item.id, `unknown dispatch kind: ${item.kind}`).catch(() => undefined);
      this.metrics.deadLettered += 1;
      return;
    }
    try {
      await handler(item);
      await this.db.completeDispatch(item.id);
      this.metrics.completed += 1;
    } catch (err) {
      const conflict = isConflictError(err);
      const attempt = Math.max(1, Number(item.attempts || 1));
      const delayMs = Math.min(this.retryMaxMs, this.retryBaseMs * Math.pow(2, attempt - 1));
      const reason = String(err?.message || err || "dispatch error").slice(0, 500);
      let res = null;
      try {
        res = await this.db.retryDispatch(item.id, delayMs, reason);
      } catch {
        res = { status: "dead_letter" };
      }
      if (conflict) this.metrics.retried409 += 1;
      else this.metrics.retriedOther += 1;

      if (res?.status === "dead_letter") {
        this.metrics.deadLettered += 1;
        if (this.onDeadLetter) {
          await Promise.resolve(this.onDeadLetter(item, err)).catch(() => undefined);
        }
      }
    }
  }
}
