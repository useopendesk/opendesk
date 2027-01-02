// The sign-in page's steps, shared by Log in and Create your account: pick a way in, give
// an email address, type the emailed code, and for a new address add a name. A password
// stays available where the instance has passwords, and a second factor follows where the
// account has one (contracts/api.md "Sign in by email").

import { useQuery } from "@tanstack/react-query";
import { ArrowLeft, ArrowUpRight, KeyRound, Lock, Mail } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { Trans, useTranslation } from "react-i18next";
import { AuthHeading } from "@/app/AuthLayout";
import { Button } from "@/components/ui/button";
import { TextInput } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { api } from "@/lib/api/endpoints";
import { errorMessage, isApiError } from "@/lib/api/client";
import { cancelPasskeyCeremony, isPasskeyCancel, passkeyAutofillSupported, passkeysSupported, signInWithPasskey } from "@/lib/api/passkeys";
import type { AuthConfig, EmailCodeResponse, TokenResponse } from "@/lib/api/types";
import { awaitEmailSignIn, endEmailSignIn, onEmailSignInDone } from "@/lib/emailSignIn";
import { q } from "@/lib/queries";
import { MAX_ACCOUNTS } from "@/lib/session";
import { lastSignIn, rememberSignIn, type SignInMethod } from "@/lib/signInMethod";
import { AgentSignUp } from "./AgentSignUp";
import { MfaStep, OtpInput } from "./MfaStep";
import { AuthField, FieldError, Notice, oauthErrorMessage, ProviderButtons, safeNext, WayButton } from "./parts";
import { Turnstile, useTurnstileSiteKey, type TurnstileHandle } from "./Turnstile";

type Method = Extract<SignInMethod, "email" | "password" | "passkey">;
type Step =
  | { kind: "choices" }
  | { kind: "email" }
  | { kind: "password" }
  | { kind: "code"; session: string }
  | { kind: "name"; token: string; redirect?: string }
  | { kind: "mfa"; token: string; method: Method; redirect?: string };

export type PasswordFormProps = {
  email: string;
  autoComplete: string;
  onAnswer: (r: EmailCodeResponse) => Promise<void>;
};

type Props = {
  mode: "login" | "register";
  title: string;
  subtitle: ReactNode;
  next?: string;
  email?: string;
  /** The address is fixed: an invitation was sent to it. */
  emailLocked?: boolean;
  /** Why a provider sent the visitor back. */
  oauthError?: string;
  /** Signs in and leaves. `isNew` when the account was just opened. */
  onDone: (tok: TokenResponse, method: Method, isNew: boolean) => Promise<void>;
  /** An address signed in to here already: switches to it and answers true. */
  onHeld?: (email: string) => Promise<boolean>;
  passwordForm: (p: PasswordFormProps) => ReactNode;
  footer?: ReactNode;
};

export const EMAIL = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;

export function SignInFlow(props: Props) {
  const { data: cfg, isLoading } = useQuery(q.authConfig());
  if (isLoading)
    return (
      <div aria-busy="true">
        <AuthHeading title={props.title} subtitle={props.subtitle} />
        <div className="flex flex-col gap-2">
          <Skeleton className="h-11 rounded-lg" />
          <Skeleton className="h-11 rounded-lg" />
          <Skeleton className="h-11 rounded-lg" />
        </div>
      </div>
    );
  return <Steps {...props} cfg={cfg} />;
}

function Steps({ cfg, mode, title, subtitle, next, email: given, emailLocked, oauthError, onDone, onHeld, passwordForm, footer }: Props & { cfg?: AuthConfig }) {
  const { t: a } = useTranslation("auth");
  const codes = !!cfg?.email_code;
  const passwords = cfg?.password_login ?? true;
  const passkeysOn = mode === "login" && !!(cfg as (AuthConfig & { passkeys?: boolean }) | undefined)?.passkeys && passkeysSupported();
  const byEmail: Step = codes ? { kind: "email" } : { kind: "password" };
  // Signing up for an invitation needs its address, which a provider might not give.
  const hasChoices = !emailLocked && (!!cfg?.providers.length || passkeysOn);
  const first: Step = hasChoices ? { kind: "choices" } : byEmail;
  const [last] = useState(() => (mode === "login" ? lastSignIn() : null));
  const [step, setStep] = useState<Step>(() => {
    if (oauthError || (!given && last !== "password")) return first;
    return last === "password" && passwords ? { kind: "password" } : byEmail;
  });
  const [email, setEmail] = useState(given ?? "");
  const [error, setError] = useState<string | null>(() => oauthErrorMessage(oauthError));
  const [passkeyBusy, setPasskeyBusy] = useState(false);

  const to = (s: Step) => {
    setError(null);
    setStep(s);
  };

  const finish = async (tok: TokenResponse, method: Method, isNew = false) => {
    rememberSignIn(method);
    endEmailSignIn();
    await onDone(tok, method, isNew);
  };

  const answer = async (r: EmailCodeResponse, method: Method) => {
    if ("mfa_required" in r) to({ kind: "mfa", token: r.mfa_token, method, redirect: r.redirect_to });
    else if ("signup_required" in r) {
      setEmail(r.email);
      to({ kind: "name", token: r.signup_token, redirect: r.redirect_to });
    } else await finish(r, method);
  };

  // Conditional UI: the browser offers saved passkeys right in the email field.
  const autofill = passkeysOn && (step.kind === "email" || step.kind === "password");
  useEffect(() => {
    if (!autofill) return;
    let live = true;
    void passkeyAutofillSupported().then((ok) => {
      if (!ok || !live) return;
      signInWithPasskey({ autofill: true })
        .then((r) => (live ? answer(r, "passkey") : undefined))
        // Autofill waits quietly; only a refused sign-in after a pick is worth saying.
        .catch((e) => {
          if (live && isApiError(e)) setError(e.status === 401 ? a("thatPasskeyDidntWorkTryAnotherWayTo") : errorMessage(e));
        });
    });
    return () => {
      live = false;
      cancelPasskeyCeremony();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [autofill]);

  const passkey = async () => {
    setError(null);
    setPasskeyBusy(true);
    try {
      await answer(await signInWithPasskey(), "passkey");
    } catch (e) {
      if (!isPasskeyCancel(e)) setError(isApiError(e) && e.status === 401 ? a("thatPasskeyDidntWorkTryAnotherWayTo") : errorMessage(e));
    } finally {
      setPasskeyBusy(false);
    }
  };

  if (step.kind === "mfa")
    return <MfaStep mfaToken={step.token} onDone={(tok) => finish({ ...tok, redirect_to: tok.redirect_to ?? step.redirect }, step.method)} onBack={() => to(first)} />;

  if (step.kind === "code")
    return (
      <CodeStep
        key={step.session}
        email={email}
        session={step.session}
        next={next}
        onSession={(session) => setStep({ kind: "code", session })}
        onAnswer={(r) => answer(r, "email")}
        onBack={() => to({ kind: "email" })}
      />
    );

  if (step.kind === "name")
    return (
      <NameStep
        email={email}
        token={step.token}
        onDone={(tok) => finish({ ...tok, redirect_to: tok.redirect_to ?? step.redirect }, "email", true)}
        onExpired={(message) => {
          to({ kind: "email" });
          setError(message);
        }}
      />
    );

  const back = hasChoices && step.kind !== "choices" && (
    <button type="button" onClick={() => to(first)} className="inline-flex items-center gap-1.5 rounded-sm text-fg-3 outline-none transition-colors hover:text-fg focus-visible:shadow-[0_0_0_3px_var(--focus)]">
      <ArrowLeft className="size-3.5 rtl:-scale-x-100" />
      {mode === "register" ? a("flow.otherWaysSignUp") : a("flow.otherWays")}
    </button>
  );
  const swap = (step: Step, label: string) => (
    <button type="button" onClick={() => to(step)} className="rounded-sm text-fg-3 outline-none transition-colors hover:text-fg focus-visible:shadow-[0_0_0_3px_var(--focus)]">
      {label}
    </button>
  );

  const emailButton = (codes || passwords) && (
    <WayButton icon={codes ? <Mail className="size-4" /> : <Lock className="size-4" />} last={last === "email"} onClick={() => to(byEmail)}>
      {a("flow.continueWithEmail")}
    </WayButton>
  );
  const passkeyButton = passkeysOn && (
    <WayButton icon={<KeyRound className="size-4" />} last={last === "passkey"} loading={passkeyBusy} onClick={() => void passkey()}>
      {a("signInWithAPasskey")}
    </WayButton>
  );

  return (
    <div>
      <AuthHeading title={title} subtitle={subtitle} />
      {error && <Notice className="mb-4">{error}</Notice>}
      {step.kind === "choices" && (
        <div className="flex flex-col gap-2">
          {last === "email" && emailButton}
          {last === "passkey" && passkeyButton}
          <ProviderButtons next={next} verb={mode === "register" ? "Sign up" : undefined} last={last} />
          {last !== "email" && emailButton}
          {last !== "passkey" && passkeyButton}
        </div>
      )}
      {step.kind === "email" && (
        <EmailStep
          email={email}
          locked={emailLocked}
          next={next}
          passkeys={passkeysOn}
          onError={setError}
          onHeld={onHeld}
          onSent={(address, session) => {
            setEmail(address);
            awaitEmailSignIn(address);
            to({ kind: "code", session });
          }}
        />
      )}
      {step.kind === "password" && passwordForm({ email, autoComplete: passkeysOn ? "username webauthn" : "username", onAnswer: (r) => answer(r, "password") })}
      {step.kind !== "choices" && (back || (codes && passwords)) && (
        <div className="mt-5 flex items-center justify-between gap-4 text-[12.5px]">
          {back || <span />}
          {codes && passwords && (step.kind === "email" ? swap({ kind: "password" }, a("flow.usePassword")) : swap({ kind: "email" }, a("flow.useCode")))}
        </div>
      )}
      {/* Someone sent here by their agent has the prompt already. */}
      {step.kind === "choices" && !next?.startsWith("/connect") && <AgentSignUp />}
      {mode === "register" && step.kind !== "password" && <Terms className="mt-6" />}
      {footer}
    </div>
  );
}

export function Terms({ className }: { className?: string }) {
  const link = "underline underline-offset-2 transition-colors hover:text-fg-2";
  return (
    <p className={`text-[11.5px] leading-4 text-fg-4 ${className ?? ""}`}>
      <Trans ns="auth" i18nKey="termsAgreement" components={{ terms: <a href="https://opendesk.sh/terms" className={link} />, privacy: <a href="https://opendesk.sh/privacy" className={link} /> }} />
    </p>
  );
}

/** What a refused start says; the same for every address. */
function useStartError() {
  const { t: a } = useTranslation("auth");
  return (e: unknown) =>
    isApiError(e, "captcha_failed") ? a("weCouldntVerifyYoureHumanTryTheCheck") : isApiError(e, "rate_limited") ? a("tooManyAttemptsWaitAMomentAndTry") : errorMessage(e);
}

function EmailStep({
  email: given,
  locked,
  next,
  passkeys,
  onSent,
  onHeld,
  onError,
}: {
  email: string;
  locked?: boolean;
  next?: string;
  passkeys: boolean;
  onSent: (email: string, session: string) => void;
  onHeld?: (email: string) => Promise<boolean>;
  onError: (message: string | null) => void;
}) {
  const { t: a } = useTranslation("auth");
  const startError = useStartError();
  const [email, setEmail] = useState(given);
  const [token, setToken] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [invalid, setInvalid] = useState<string | undefined>();
  const turnstile = useRef<TurnstileHandle>(null);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    const address = email.trim();
    onError(null);
    if (!EMAIL.test(address)) return setInvalid(address ? a("enterAValidEmailAddress") : a("enterYourEmail"));
    setBusy(true);
    try {
      if (await onHeld?.(address)) return;
      const r = await api.auth.emailCodeStart({ email: address, redirect_to: safeNext(next) ?? undefined, turnstile_token: token ?? undefined });
      onSent(address, r.session);
    } catch (err) {
      turnstile.current?.reset();
      setBusy(false);
      onError(startError(err));
    }
  };

  return (
    <form className="flex flex-col gap-4" onSubmit={(e) => void submit(e)} noValidate>
      <AuthField label={a("email")}>
        {(id) => (
          <div className="flex flex-col gap-1.5">
            <TextInput
              id={id}
              name="email"
              inputSize="lg"
              type="email"
              autoComplete={passkeys ? "username webauthn" : "username"}
              autoFocus
              readOnly={locked}
              placeholder="you@company.com"
              value={email}
              invalid={!!invalid}
              onChange={(e) => {
                setEmail(e.target.value);
                setInvalid(undefined);
              }}
            />
            {invalid ? <FieldError message={invalid} /> : <p className="text-[12px] leading-4 text-fg-3">{a("flow.emailHint")}</p>}
          </div>
        )}
      </AuthField>
      <Turnstile ref={turnstile} onToken={setToken} action="login" />
      <Button type="submit" variant="primary" size="lg" className="h-11 w-full" loading={busy}>
        {a("continue")}
      </Button>
    </form>
  );
}

const WEBMAIL: [RegExp, string, string][] = [
  [/@(gmail|googlemail)\.com$/i, "Gmail", "https://mail.google.com/"],
  [/@(outlook|hotmail|live|msn)\.[a-z.]+$/i, "Outlook", "https://outlook.live.com/mail/"],
  [/@(icloud|me|mac)\.com$/i, "iCloud Mail", "https://www.icloud.com/mail/"],
  [/@(proton\.me|protonmail\.com|pm\.me)$/i, "Proton Mail", "https://mail.proton.me/"],
];

function CodeStep({
  email,
  session,
  next,
  onSession,
  onAnswer,
  onBack,
}: {
  email: string;
  session: string;
  next?: string;
  onSession: (session: string) => void;
  onAnswer: (r: EmailCodeResponse) => Promise<void>;
  onBack: () => void;
}) {
  const { t: a } = useTranslation("auth");
  const { t } = useTranslation("shell");
  const startError = useStartError();
  const siteKey = useTurnstileSiteKey();
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  // Remounts the boxes after a refused code, so they have the cursor again.
  const [tries, setTries] = useState(0);
  const [sending, setSending] = useState<"no" | "checking" | "sending">("no");
  const webmail = WEBMAIL.find(([re]) => re.test(email));

  // The link in the email, opened in another tab of this browser, finishes this one too.
  useEffect(() => onEmailSignInDone(() => window.location.assign(safeNext(next) ?? "/")), [next]);

  const submit = async (value: string) => {
    setBusy(true);
    setError(null);
    try {
      await onAnswer(await api.auth.emailCodeVerify({ session, code: value }));
    } catch (e) {
      setCode("");
      setBusy(false);
      setTries((n) => n + 1);
      setError(
        isApiError(e, "invalid_code")
          ? a("flow.wrongCode")
          : isApiError(e, "code_expired")
            ? a("flow.codeExpired")
            : isApiError(e, "signup_disabled")
              ? a("newSignupsAreTurnedOffAskAnAdmin")
              : isApiError(e, "too_many_accounts")
                ? t("accounts.limit", { count: MAX_ACCOUNTS })
                : isApiError(e, "rate_limited")
                  ? a("tooManyAttemptsWaitAMomentAndTry")
                  : errorMessage(e),
      );
    }
  };

  const send = async (token?: string) => {
    setSending("sending");
    setError(null);
    try {
      const r = await api.auth.emailCodeStart({ email, redirect_to: safeNext(next) ?? undefined, turnstile_token: token });
      awaitEmailSignIn(email);
      onSession(r.session);
    } catch (e) {
      setError(startError(e));
      setSending("no");
    }
  };

  return (
    <div>
      <AuthHeading
        title={a("checkYourEmail")}
        subtitle={<Trans ns="auth" i18nKey="flow.codeSent" values={{ email }} components={{ email: <span className="font-medium text-fg [overflow-wrap:anywhere]" /> }} />}
      />
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          if (code.length === 6) void submit(code);
        }}
      >
        <OtpInput
          key={tries}
          value={code}
          onChange={(v) => {
            setCode(v);
            if (v) setError(null);
          }}
          onComplete={(v) => void submit(v)}
          disabled={busy}
          invalid={!!error && !code}
        />
        {error && <Notice>{error}</Notice>}
        {sending === "checking" && <Turnstile onToken={(token) => token && void send(token)} action="login" />}
        <Button type="submit" variant="primary" size="lg" className="h-11 w-full" loading={busy} disabled={code.length !== 6}>
          {a("continue")}
        </Button>
        {webmail && (
          <Button variant="secondary" size="lg" className="h-11 w-full" asChild>
            <a href={webmail[2]} target="_blank" rel="noreferrer">
              {a("flow.openMail", { name: webmail[1] })}
              <ArrowUpRight className="size-3.5 text-fg-3" />
            </a>
          </Button>
        )}
      </form>
      <div className="mt-5 flex items-center justify-between gap-4 text-[12.5px]">
        <button type="button" onClick={onBack} className="inline-flex items-center gap-1.5 rounded-sm text-fg-3 outline-none transition-colors hover:text-fg focus-visible:shadow-[0_0_0_3px_var(--focus)]">
          <ArrowLeft className="size-3.5 rtl:-scale-x-100" />
          {a("useADifferentEmail")}
        </button>
        <SendAgain busy={sending !== "no"} onSend={() => (siteKey ? setSending("checking") : void send())} />
      </div>
    </div>
  );
}

const WAIT_S = 30;

/** Offers another code once this one had time to arrive. It counts by itself, so only it redraws. */
function SendAgain({ busy, onSend }: { busy: boolean; onSend: () => void }) {
  const { t: a } = useTranslation("auth");
  const [left, setLeft] = useState(WAIT_S);
  useEffect(() => {
    if (left <= 0) return;
    const timer = window.setTimeout(() => setLeft(left - 1), 1000);
    return () => window.clearTimeout(timer);
  }, [left]);
  if (left > 0) return <span className="tabular-nums text-fg-4">{a("flow.sendAgainIn", { seconds: left })}</span>;
  return (
    <button type="button" disabled={busy} onClick={onSend} className="rounded-sm font-medium text-fg-2 outline-none transition-colors hover:text-fg focus-visible:shadow-[0_0_0_3px_var(--focus)] disabled:opacity-50">
      {a("flow.sendAgain")}
    </button>
  );
}

export function NameStep({ email, token, onDone, onExpired }: { email: string; token: string; onDone: (tok: TokenResponse) => Promise<void>; onExpired: (message: string) => void }) {
  const { t: a } = useTranslation("auth");
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | undefined>();

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!name.trim()) return setError(a("tellUsYourName"));
    setBusy(true);
    setError(undefined);
    try {
      await onDone(await api.auth.emailCodeRegister({ signup_token: token, name: name.trim() }));
    } catch (err) {
      setBusy(false);
      if (isApiError(err, "code_expired") || isApiError(err, "email_taken")) onExpired(a("flow.signupExpired"));
      else setError(errorMessage(err));
    }
  };

  return (
    <div>
      <AuthHeading
        title={a("flow.nameTitle")}
        subtitle={<Trans ns="auth" i18nKey="flow.nameBody" values={{ email }} components={{ email: <span className="font-medium text-fg [overflow-wrap:anywhere]" /> }} />}
      />
      <form className="flex flex-col gap-4" onSubmit={(e) => void submit(e)} noValidate>
        <AuthField label={a("name")}>
          {(id) => (
            <div className="flex flex-col gap-1.5">
              <TextInput id={id} name="name" inputSize="lg" autoComplete="name" autoFocus maxLength={80} placeholder="Ada Lovelace" value={name} invalid={!!error} onChange={(e) => { setName(e.target.value); setError(undefined); }} />
              <FieldError message={error} />
            </div>
          )}
        </AuthField>
        <Button type="submit" variant="primary" size="lg" className="h-11 w-full" loading={busy}>
          {a("createAccount")}
        </Button>
      </form>
      <Terms className="mt-5" />
    </div>
  );
}
