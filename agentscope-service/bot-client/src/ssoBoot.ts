let claimedTicket = "";
let bootPromise: Promise<void> | null = null;

export function resetSsoBootForTest(): void {
  claimedTicket = "";
  bootPromise = null;
}

export function claimSsoTicket(ticket: string): boolean {
  if (!ticket || claimedTicket === ticket) return false;
  claimedTicket = ticket;
  return true;
}

export function sharedSsoBoot(start: () => Promise<void>): Promise<void> {
  if (!bootPromise) {
    bootPromise = start().finally(() => {
      bootPromise = null;
    });
  }
  return bootPromise;
}
