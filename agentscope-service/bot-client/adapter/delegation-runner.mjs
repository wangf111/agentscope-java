// Incremental 1:1 async delegation runner. Uses the existing dispatch queue worker.

const WAKE_PREFIX = "[DELEGATION_WAKE]";

function stepTimeoutMs() {
  const raw = Number(process.env.PLAZA_DELEGATION_STEP_TIMEOUT_MS || 180000);
  return Number.isFinite(raw) && raw > 0 ? Math.floor(raw) : 180000;
}

function scopeOf(delegationId, seq) {
  return `deleg:${delegationId}:s${seq}`;
}

function summarize(text, max = 1200) {
  const value = String(text || "").trim();
  if (value.length <= max) return value;
  return value.slice(0, max - 1) + "…";
}

export class DelegationRunner {
  constructor({
    db,
    resolveUser,
    assertBotVisible,
    runBotTurn,
    abortScopedChat,
    lookupScopeSession,
    sendOriginTurn,
    originBusyCheck,
  }) {
    this.db = db;
    this.resolveUser = resolveUser;
    this.assertBotVisible = assertBotVisible;
    this.runBotTurn = runBotTurn;
    this.abortScopedChat = abortScopedChat;
    this.lookupScopeSession = lookupScopeSession;
    this.sendOriginTurn = sendOriginTurn;
    this.originBusyCheck = originBusyCheck;
  }

  async failMissingUser(delegationId, stepId, reason) {
    const ended = new Date().toISOString();
    if (stepId) {
      await this.db.patchDelegationStep(stepId, {
        status: "failed",
        errorMessage: reason,
        markEnded: true,
      }).catch(() => undefined);
    }
    if (delegationId) {
      const detail = await this.db.getDelegation(delegationId).catch(() => null);
      const steps = detail?.delegation?.steps || [];
      for (const st of steps) {
        if (st.id !== stepId && (st.status === "queued" || st.status === "running")) {
          await this.db.patchDelegationStep(st.id, {
            status: "failed",
            errorMessage: reason,
            markEnded: true,
          }).catch(() => undefined);
        }
      }
      await this.db.patchDelegation(delegationId, {
        status: "failed",
        errorMessage: reason,
        wakeState: "skipped",
        completed: true,
      }).catch(() => undefined);
    }
    return { failed: true, reason, endedAt: ended };
  }

  async handleStep(item) {
    const payload = item.payload || {};
    const delegationId = payload.delegation_id || "";
    const stepId = payload.step_id || "";
    const userId = payload.user_id || item.user_id || "";
    const detail = await this.db.getDelegation(delegationId);
    const delegation = detail?.delegation;
    if (!delegation) return;
    if (delegation.cancelRequested || delegation.status === "cancelled") {
      if (stepId) {
        await this.db.patchDelegationStep(stepId, { status: "cancelled", markEnded: true }).catch(() => undefined);
      }
      return;
    }
    const step = (delegation.steps || []).find((s) => s.id === stepId);
    if (!step) return;
    if (["completed", "failed", "cancelled"].includes(step.status)) {
      await this.db.maybeWakeDelegation(delegationId).catch(() => undefined);
      return;
    }

    const user = await this.resolveUser(userId);
    if (!user) {
      await this.failMissingUser(
        delegationId,
        stepId,
        "adapter 重启后缺少发起用户上下文，后台派活已终止",
      );
      return;
    }

    try {
      await this.assertBotVisible(user, step.targetBotId);
    } catch (err) {
      await this.db.patchDelegationStep(stepId, {
        status: "failed",
        errorMessage: err?.message || "目标 Bot 不可见或无访问权限",
        markEnded: true,
      });
      await this.db.maybeWakeDelegation(delegationId);
      return;
    }

    const scope = scopeOf(delegationId, step.seq);
    const started = Date.now();
    await this.db.patchDelegationStep(stepId, { status: "running", markStarted: true });

    let reply = "";
    let failed = "";
    try {
      reply = await this.runBotTurn(user, step.targetBotId, step.taskText, scope, stepTimeoutMs());
      if (String(reply || "").includes("回复超时")) {
        failed = "子 Bot 执行超时";
        await this.abortScopedChat(user, step.targetBotId, scope).catch(() => undefined);
      }
    } catch (err) {
      failed = err?.message || "子 Bot 执行失败";
    }
    const scoped = this.lookupScopeSession ? this.lookupScopeSession(user.id, step.targetBotId, scope) : null;
    const scopeSessionId = scoped?.runtimeSessionId || scoped?.sessionId || "";
    const duration = Date.now() - started;

    const latest = await this.db.getDelegation(delegationId);
    const cancelled = latest?.delegation?.cancelRequested || latest?.delegation?.status === "cancelled";
    if (cancelled) {
      await this.db.patchDelegationStep(stepId, {
        status: "cancelled",
        scopeSessionId,
        durationMs: duration,
        markEnded: true,
      }).catch(() => undefined);
      return;
    }
    await this.db.patchDelegationStep(stepId, {
      status: failed ? "failed" : "completed",
      scopeSessionId,
      outputSummary: summarize(reply),
      errorMessage: failed,
      durationMs: duration,
      markEnded: true,
    });
    await this.db.maybeWakeDelegation(delegationId);
  }

  buildWakeMessage(delegation) {
    const lines = [
      WAKE_PREFIX,
      `chainId=${delegation.chainId} round=${delegation.roundNo}/${delegation.maxRounds} delegationId=${delegation.id}`,
      "以下是后台协作结果。请决定继续接力复验/修复，或直接给用户一条简洁可用的最终结论。不要向用户展示本段内部标记。",
    ];
    for (const st of delegation.steps || []) {
      lines.push(
        `- ${st.targetBotName || st.targetBotId} [${st.role}] 状态=${st.status} 耗时=${st.durationMs || 0}ms`,
      );
      if (st.outputSummary) lines.push(st.outputSummary);
      if (st.errorMessage) lines.push("错误：" + st.errorMessage);
    }
    return lines.join("\n");
  }

  async handleWake(item) {
    const payload = item.payload || {};
    const delegationId = payload.delegation_id || "";
    const detail = await this.db.getDelegation(delegationId);
    const delegation = detail?.delegation;
    if (!delegation) return;
    if (delegation.cancelRequested || delegation.status === "cancelled") {
      await this.db.patchDelegation(delegationId, { wakeState: "skipped" }).catch(() => undefined);
      return;
    }
    if (delegation.wakeState === "done") return;

    const user = await this.resolveUser(delegation.userId || payload.user_id || item.user_id);
    if (!user) {
      await this.failMissingUser(
        delegationId,
        "",
        "adapter 重启后缺少发起用户上下文，自动唤醒已终止",
      );
      return;
    }

    const message = this.buildWakeMessage(delegation);
    try {
      await this.sendOriginTurn(user, delegation, message);
    } catch (err) {
      const msg = String(err?.message || err || "");
      const status = Number(err?.status || 0);
      if (status === 409 || status === 503 || /busy|conflict|already/i.test(msg)) {
        const busy = new Error("managed session is busy");
        busy.status = 409;
        throw busy;
      }
      throw err;
    }
    const after = await this.db.getDelegation(delegationId);
    if (after?.delegation?.cancelRequested || after?.delegation?.status === "cancelled") {
      await this.db.patchDelegation(delegationId, { wakeState: "skipped" }).catch(() => undefined);
      return;
    }
    await this.db.patchDelegation(delegationId, {
      status: "completed",
      wakeState: "done",
      completed: true,
    });
  }

  async cancelForUser(user, delegationId) {
    const result = await this.db.cancelDelegation(delegationId, user.id);
    const scopes = result?.scopeSessionIds || [];
    const delegation = result?.delegation;
    for (const st of delegation?.steps || []) {
      if (!st.scopeSessionId && !scopes.length) continue;
      const scope = scopeOf(delegation.id, st.seq);
      await this.abortScopedChat(user, st.targetBotId, scope).catch(() => undefined);
    }
    return result;
  }
}

export { WAKE_PREFIX, scopeOf };
