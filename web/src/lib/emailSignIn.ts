// Which sign-in email this browser is waiting for. The emailed link signs in by itself
// only in the browser that asked for it; anywhere else it asks first, so a mail scanner
// that opens links never spends one. Holds the address and the time, never a secret.

const KEY = "od-email-sign-in";
/** As long as the emailed code works. */
const TTL_MS = 10 * 60_000;

export function awaitEmailSignIn(email: string) {
  try {
    localStorage.setItem(KEY, JSON.stringify({ email, at: Date.now() }));
  } catch {
    /* storage unavailable: the link asks first */
  }
}

export function awaitingEmailSignIn(now = Date.now()): boolean {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(KEY) ?? "null");
    const at = v && typeof v === "object" && "at" in v ? v.at : undefined;
    return typeof at === "number" && now >= at && now - at < TTL_MS;
  } catch {
    return false;
  }
}

/** The address is signed in, or another way in was picked. Other tabs of this browser hear it. */
export function endEmailSignIn() {
  try {
    localStorage.removeItem(KEY);
  } catch {
    /* storage unavailable */
  }
}

/** Runs when another tab of this browser finished the sign-in this one waits for. Returns its cleanup. */
export function onEmailSignInDone(done: () => void): () => void {
  const heard = (e: StorageEvent) => {
    if (e.key === KEY && e.oldValue !== null && e.newValue === null) done();
  };
  window.addEventListener("storage", heard);
  return () => window.removeEventListener("storage", heard);
}
