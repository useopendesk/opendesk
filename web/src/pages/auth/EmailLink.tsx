// Where the link of a sign-in email lands: /auth/email#<secret>. The secret rides in the
// fragment, which browsers send to no server, and leaves the address bar at once. In the
// browser that asked for the email it signs in by itself. Anywhere else it waits for a
// click, since mail scanners open links too and a link works once.

import { Link, useRouter } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { AuthHeading } from "@/app/AuthLayout";
import { MfaStep } from "@/components/auth/MfaStep";
import { completeSignIn } from "@/components/auth/parts";
import { NameStep } from "@/components/auth/SignInFlow";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { errorMessage, isApiError } from "@/lib/api/client";
import { api } from "@/lib/api/endpoints";
import type { TokenResponse } from "@/lib/api/types";
import { track } from "@/lib/analytics";
import { awaitingEmailSignIn, endEmailSignIn } from "@/lib/emailSignIn";
import { MAX_ACCOUNTS } from "@/lib/session";
import { rememberSignIn } from "@/lib/signInMethod";

type State =
  | { kind: "ask" }
  | { kind: "working" }
  | { kind: "name"; token: string; email: string; redirect?: string }
  | { kind: "mfa"; token: string; redirect?: string }
  | { kind: "failed"; title: string; body: string };

export default function EmailLink() {
  const { t: a } = useTranslation("auth");
  const { t } = useTranslation("shell");
  const router = useRouter();
  const [secret] = useState(() => window.location.hash.replace(/^#/, ""));
  const expired: State = { kind: "failed", title: a("flow.linkExpiredTitle"), body: a("flow.linkExpiredBody") };
  const [state, setState] = useState<State>(() => (!secret ? expired : awaitingEmailSignIn() ? { kind: "working" } : { kind: "ask" }));
  const ran = useRef(false);

  const finish = async (tok: TokenResponse, redirect?: string, isNew = false) => {
    if (isNew) track("signup_completed", { invited: false });
    else track("login_succeeded", { method: "email" });
    rememberSignIn("email");
    const path = await completeSignIn({ ...tok, redirect_to: tok.redirect_to ?? redirect });
    // After the session is in place, so the tab that waits for this finds it.
    endEmailSignIn();
    router.history.push(path);
  };

  const signIn = async () => {
    if (ran.current) return;
    ran.current = true;
    setState({ kind: "working" });
    try {
      const r = await api.auth.emailCodeVerify({ link: secret });
      if ("mfa_required" in r) setState({ kind: "mfa", token: r.mfa_token, redirect: r.redirect_to });
      else if ("signup_required" in r) setState({ kind: "name", token: r.signup_token, email: r.email, redirect: r.redirect_to });
      else await finish(r);
    } catch (e) {
      if (isApiError(e, "code_expired") || isApiError(e, "invalid_code")) return setState(expired);
      setState({
        kind: "failed",
        title: a("couldntSignYouIn"),
        body: isApiError(e, "signup_disabled")
          ? a("newSignupsAreTurnedOffAskAnAdmin")
          : isApiError(e, "too_many_accounts")
            ? t("accounts.limit", { count: MAX_ACCOUNTS })
            : errorMessage(e),
      });
    }
  };

  useEffect(() => {
    if (window.location.hash) window.history.replaceState(window.history.state, "", window.location.pathname);
    if (state.kind === "working") void signIn();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  if (state.kind === "working")
    return (
      <div className="flex flex-col items-center gap-3 py-12 text-[13px] text-fg-3" aria-live="polite">
        <Spinner />
        {a("signingYouIn")}
      </div>
    );
  if (state.kind === "mfa") return <MfaStep mfaToken={state.token} onDone={(tok) => finish(tok, state.redirect)} onBack={() => router.history.push("/login")} />;
  if (state.kind === "name") return <NameStep email={state.email} token={state.token} onDone={(tok) => finish(tok, state.redirect, true)} onExpired={() => setState(expired)} />;
  if (state.kind === "ask")
    return (
      <div>
        <AuthHeading title={a("flow.linkTitle")} subtitle={a("flow.linkBody")} />
        <Button variant="primary" size="lg" className="h-11 w-full" onClick={() => void signIn()}>
          {a("flow.linkAction")}
        </Button>
      </div>
    );
  return (
    <div>
      <AuthHeading title={state.title} subtitle={state.body} />
      <Button variant="secondary" size="lg" className="h-11 w-full" asChild>
        <Link to="/login">{a("backToLogIn")}</Link>
      </Button>
    </div>
  );
}
