import test from "node:test";
import assert from "node:assert/strict";
import { startSerialPolling, type VisibilityDoc } from "./src/polling.ts";

class FakeVisibilityDoc implements VisibilityDoc {
  hidden = false;
  private listeners = new Set<() => void>();

  addEventListener(_type: "visibilitychange", listener: () => void) {
    this.listeners.add(listener);
  }

  removeEventListener(_type: "visibilitychange", listener: () => void) {
    this.listeners.delete(listener);
  }

  setHidden(next: boolean) {
    this.hidden = next;
    for (const fn of this.listeners) fn();
  }

  get listenerCount() {
    return this.listeners.size;
  }
}

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

test("never overlaps slow requests", async () => {
  const doc = new FakeVisibilityDoc();
  let active = 0;
  let maxActive = 0;
  let calls = 0;

  const stop = startSerialPolling(
    async () => {
      calls += 1;
      active += 1;
      maxActive = Math.max(maxActive, active);
      await sleep(60);
      active -= 1;
    },
    15,
    { doc },
  );

  await sleep(160);
  stop();
  await sleep(80);

  assert.ok(calls >= 2, `expected >=2 calls, got ${calls}`);
  assert.equal(maxActive, 1, "concurrent overlapping calls must never exceed 1");
});

test("pauses while document is hidden and resumes immediately on foreground", async () => {
  const doc = new FakeVisibilityDoc();
  let calls = 0;

  const stop = startSerialPolling(
    async () => {
      calls += 1;
    },
    25,
    { doc },
  );

  await sleep(40);
  assert.ok(calls >= 1);

  doc.setHidden(true);
  const callsWhenHidden = calls;
  await sleep(90);
  assert.equal(calls, callsWhenHidden, "no polling should happen while hidden");

  doc.setHidden(false);
  await sleep(10);
  assert.equal(calls, callsWhenHidden + 1, "should trigger immediately when visible again");

  stop();
});

test("stops scheduling on cleanup and when task returns false", async () => {
  const doc = new FakeVisibilityDoc();
  let calls = 0;

  const stop = startSerialPolling(
    async () => {
      calls += 1;
      if (calls >= 2) return false;
    },
    15,
    { doc },
  );

  await sleep(100);
  assert.equal(calls, 2, "should stop automatically when task returns false");
  assert.equal(doc.listenerCount, 0, "visibilitychange listener should be removed");
  stop();
});
