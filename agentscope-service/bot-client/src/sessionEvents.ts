export const SESSION_EVENT_PAGE_SIZE = 500;

export function sessionEventsPath(sessionId: string, beforeSeq?: number): string {
  const base = `/api/v1/sessions/${encodeURIComponent(sessionId)}/events?limit=${SESSION_EVENT_PAGE_SIZE}`;
  return beforeSeq && beforeSeq > 0 ? `${base}&before=${beforeSeq}` : base;
}

export function mergeSessionEventPages(newer: any[], older: any[]): any[] {
  const seen = new Set<number>();
  const out: any[] = [];
  for (const event of [...(older || []), ...(newer || [])]) {
    const seq = Number(event?.seq);
    if (Number.isFinite(seq)) {
      if (seen.has(seq)) continue;
      seen.add(seq);
    }
    out.push(event);
  }
  return out.sort((a, b) => Number(a?.seq || 0) - Number(b?.seq || 0));
}

export async function loadAllSessionEvents(
  sessionId: string,
  fetchPage: (path: string) => Promise<{ events?: any[] }>,
): Promise<any[]> {
  let events: any[] = [];
  let before: number | undefined;
  for (let i = 0; i < 40; i += 1) {
    const page = await fetchPage(sessionEventsPath(sessionId, before));
    const batch = Array.isArray(page?.events) ? page.events : [];
    if (!batch.length) break;
    events = mergeSessionEventPages(events, batch);
    const firstSeq = Number(batch[0]?.seq);
    if (batch.length < SESSION_EVENT_PAGE_SIZE || !Number.isFinite(firstSeq) || firstSeq <= 1) break;
    before = firstSeq;
  }
  return events;
}
