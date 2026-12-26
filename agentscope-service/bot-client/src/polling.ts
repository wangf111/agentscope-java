export interface VisibilityDoc {
  readonly hidden: boolean;
  addEventListener(type: "visibilitychange", listener: () => void): void;
  removeEventListener(type: "visibilitychange", listener: () => void): void;
}

export interface SerialPollingOptions {
  doc?: VisibilityDoc | null;
}

/**
 * Serialized polling helper that prevents overlapping request avalanches:
 * - Never schedules the next tick until the previous request finishes (finally).
 * - Pauses scheduled ticks while document.hidden is true, and triggers an
 *   immediate refresh when the tab returns to foreground (unless already in flight).
 * - Returning `false` from `task` stops further polling.
 */
export function startSerialPolling(
  task: () => Promise<boolean | void> | boolean | void,
  delayMs: number,
  options?: SerialPollingOptions,
): () => void {
  const doc: VisibilityDoc | null =
    options && "doc" in options
      ? (options.doc ?? null)
      : typeof document !== "undefined"
        ? document
        : null;

  let cancelled = false;
  let inFlight = false;
  let timer: ReturnType<typeof setTimeout> | null = null;

  const clearTimer = () => {
    if (timer !== null) {
      clearTimeout(timer);
      timer = null;
    }
  };

  const scheduleNext = () => {
    clearTimer();
    if (cancelled || doc?.hidden) return;
    timer = setTimeout(() => {
      timer = null;
      void run();
    }, delayMs);
  };

  const run = async () => {
    if (cancelled || inFlight || doc?.hidden) return;
    inFlight = true;
    let keepGoing = true;
    try {
      const result = await task();
      if (result === false) keepGoing = false;
    } catch {
      // Swallow transient polling errors so the loop stays resilient.
    } finally {
      inFlight = false;
      if (!cancelled && keepGoing) {
        scheduleNext();
      } else if (!keepGoing) {
        stop();
      }
    }
  };

  const onVisibilityChange = () => {
    if (cancelled || !doc) return;
    if (doc.hidden) {
      clearTimer();
    } else if (!inFlight) {
      clearTimer();
      void run();
    }
  };

  const stop = () => {
    if (cancelled) return;
    cancelled = true;
    clearTimer();
    doc?.removeEventListener("visibilitychange", onVisibilityChange);
  };

  doc?.addEventListener("visibilitychange", onVisibilityChange);
  scheduleNext();

  return stop;
}
