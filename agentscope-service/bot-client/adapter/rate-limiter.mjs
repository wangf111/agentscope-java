// Sliding-window three-tier rate limiter + per-bot circuit breaker.

function envInt(name, fallback) {
  const raw = Number(process.env[name]);
  return Number.isFinite(raw) && raw > 0 ? Math.floor(raw) : fallback;
}

export class SlidingWindowLimiter {
  constructor(options = {}) {
    this.windowMs = options.windowMs || 60_000;
    this.userPerMin = options.userPerMin || envInt("PLAZA_RATE_USER_PER_MIN", 20);
    this.botWakeupsPerMin = options.botWakeupsPerMin || envInt("PLAZA_RATE_BOT_WAKEUPS_PER_MIN", 10);
    this.groupRepliesPerMin = options.groupRepliesPerMin || envInt("PLAZA_RATE_GROUP_REPLIES_PER_MIN", 12);
    this.buckets = new Map();
  }

  _consume(key, limit, nowMs = Date.now()) {
    const cutoff = nowMs - this.windowMs;
    const list = (this.buckets.get(key) || []).filter((ts) => ts > cutoff);
    if (list.length >= limit) {
      this.buckets.set(key, list);
      const retryAfterMs = Math.max(100, list[0] + this.windowMs - nowMs);
      return { allowed: false, remaining: 0, limit, retryAfterMs };
    }
    list.push(nowMs);
    this.buckets.set(key, list);
    return { allowed: true, remaining: Math.max(0, limit - list.length), limit, retryAfterMs: 0 };
  }

  consumeUser(userId, nowMs = Date.now()) {
    return this._consume(`user:${userId}`, this.userPerMin, nowMs);
  }

  consumeBotWakeup(userId, botId, nowMs = Date.now()) {
    return this._consume(`bot:${userId}:${botId}`, this.botWakeupsPerMin, nowMs);
  }

  consumeGroupReply(groupId, nowMs = Date.now()) {
    return this._consume(`group:${groupId}`, this.groupRepliesPerMin, nowMs);
  }

  reset() {
    this.buckets.clear();
  }
}

export class CircuitBreaker {
  constructor(options = {}) {
    this.failureThreshold = options.failureThreshold || envInt("PLAZA_CB_THRESHOLD", 3);
    this.cooldownMs = options.cooldownMs || envInt("PLAZA_CB_COOLDOWN_MS", 30_000);
    this.states = new Map();
  }

  _entry(key) {
    if (!this.states.has(key)) {
      this.states.set(key, { failures: 0, state: "closed", openedAt: 0 });
    }
    return this.states.get(key);
  }

  canExecute(key, nowMs = Date.now()) {
    const e = this._entry(key);
    if (e.state === "closed") return { allowed: true, state: "closed" };
    if (e.state === "open") {
      if (nowMs - e.openedAt >= this.cooldownMs) {
        e.state = "half-open";
        return { allowed: true, state: "half-open" };
      }
      return {
        allowed: false,
        state: "open",
        retryAfterMs: Math.max(100, e.openedAt + this.cooldownMs - nowMs),
      };
    }
    // half-open allows probe
    return { allowed: true, state: "half-open" };
  }

  recordSuccess(key) {
    const e = this._entry(key);
    e.failures = 0;
    e.state = "closed";
    e.openedAt = 0;
  }

  recordFailure(key, nowMs = Date.now()) {
    const e = this._entry(key);
    e.failures += 1;
    if (e.state === "half-open" || e.failures >= this.failureThreshold) {
      e.state = "open";
      e.openedAt = nowMs;
    }
    return { ...e };
  }

  status(key) {
    return { ...this._entry(key) };
  }
}
