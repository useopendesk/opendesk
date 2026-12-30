// The way this browser last signed in, so the sign-in page can offer it first. A
// convenience of this browser alone: nothing about the account is kept.

const KEY = "od-last-sign-in";
const PENDING = "od-sign-in-method";

const METHODS = ["google", "microsoft", "github", "oidc", "apple", "email", "password", "passkey"] as const;
export type SignInMethod = (typeof METHODS)[number];

const known = (v: string | null): SignInMethod | null => METHODS.find((m) => m === v) ?? null;

export function lastSignIn(): SignInMethod | null {
  try {
    return known(localStorage.getItem(KEY));
  } catch {
    return null;
  }
}

export function rememberSignIn(m: SignInMethod) {
  try {
    localStorage.setItem(KEY, m);
  } catch {
    /* storage unavailable */
  }
}

/** A provider sign-in leaves the page: noted when it starts, remembered once it came back signed in. */
export function startedSignIn(m: SignInMethod) {
  try {
    sessionStorage.setItem(PENDING, m);
  } catch {
    /* storage unavailable */
  }
}

export function finishedSignIn() {
  try {
    const m = known(sessionStorage.getItem(PENDING));
    sessionStorage.removeItem(PENDING);
    if (m) rememberSignIn(m);
  } catch {
    /* storage unavailable */
  }
}
