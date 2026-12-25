import { useLayoutEffect, useRef, type RefObject, type UIEventHandler } from "react";

export const BOTTOM_STICK_PX = 80;

export function isNearBottom(
  scrollTop: number,
  clientHeight: number,
  scrollHeight: number,
  threshold = BOTTOM_STICK_PX,
): boolean {
  return scrollHeight - clientHeight - scrollTop <= threshold;
}

export function shouldStickToBottom({
  nearBottom,
  force,
}: {
  nearBottom: boolean;
  force: boolean;
}): boolean {
  return force || nearBottom;
}

export function useStickToBottom(resetKey: string, contentKey: string) {
  const ref = useRef<HTMLDivElement | null>(null);
  const innerRef = useRef<HTMLDivElement | null>(null);
  const stuckRef = useRef(true);
  const programmaticRef = useRef(false);

  function scrollToBottom() {
    const el = ref.current;
    if (!el) return;
    programmaticRef.current = true;
    el.scrollTop = el.scrollHeight;
    requestAnimationFrame(() => {
      if (ref.current) ref.current.scrollTop = ref.current.scrollHeight;
      programmaticRef.current = false;
    });
  }

  function stickNow() {
    stuckRef.current = true;
    scrollToBottom();
  }

  const onScroll: UIEventHandler<HTMLDivElement> = (event) => {
    if (programmaticRef.current) return;
    const el = event.currentTarget;
    stuckRef.current = shouldStickToBottom({
      nearBottom: isNearBottom(el.scrollTop, el.clientHeight, el.scrollHeight),
      force: false,
    });
  };

  useLayoutEffect(() => {
    stuckRef.current = true;
    scrollToBottom();
  }, [resetKey]);

  useLayoutEffect(() => {
    if (stuckRef.current) scrollToBottom();
    const el = ref.current;
    const inner = innerRef.current;
    if (!el || !inner) return;
    const observer = new ResizeObserver(() => {
      if (stuckRef.current) scrollToBottom();
    });
    observer.observe(inner);
    observer.observe(el);
    return () => observer.disconnect();
  }, [contentKey]);

  return {
    ref: ref as RefObject<HTMLDivElement>,
    innerRef: innerRef as RefObject<HTMLDivElement>,
    onScroll,
    stickNow,
  };
}
