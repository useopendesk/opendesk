import type { TFunction } from "i18next";
import { zodResolver } from "@hookform/resolvers/zod";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useRouter } from "@tanstack/react-router";
import { ArrowLeft } from "lucide-react";
import { useRef, useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";
import { AuthHeading } from "@/app/AuthLayout";
import { AuthField, completeSignIn, FieldError, Notice, PasswordInput, safeNext } from "@/components/auth/parts";
import { SignInFlow, type PasswordFormProps } from "@/components/auth/SignInFlow";
import { Turnstile, type TurnstileHandle } from "@/components/auth/Turnstile";
import { Button } from "@/components/ui/button";
import { TextInput } from "@/components/ui/input";
import { toast } from "@/components/ui/toast";
import { errorMessage, isApiError } from "@/lib/api/client";
import { api } from "@/lib/api/endpoints";
import type { TokenResponse } from "@/lib/api/types";
import { track } from "@/lib/analytics";
import { q } from "@/lib/queries";
import { MAX_ACCOUNTS, switchAccount, useSession, useWorkspace } from "@/lib/session";

const route = getRouteApi("/auth/login");

const createSchema = (a: TFunction<"auth">) => z.object({
  email: z.string().trim().min(1, a("enterYourEmail")).email(a("enterAValidEmailAddress")),
  password: z.string().min(1, a("enterYourPassword")),
});
type Values = z.infer<ReturnType<typeof createSchema>>;

export default function Login() {
  const { t: a } = useTranslation("auth");
  const { t } = useTranslation("shell");
  const search = route.useSearch();
  const router = useRouter();
  // Add-account mode: the accounts signed in here stay signed in.
  const authed = useSession((s) => s.status === "authed");
  const accounts = useSession((s) => s.accounts);
  const active = useSession((s) => s.user);
  const workspace = useWorkspace();
  const adding = search.add === "1" && authed;
  const { data: cfg } = useQuery(q.authConfig());

  const done = async (tok: TokenResponse, method: "email" | "password" | "passkey", isNew: boolean) => {
    if (isNew) track("signup_completed", { invited: false });
    else track("login_succeeded", { method });
    const next = await completeSignIn(tok, search.next);
    // A breached or too short password still signs in, straight to choosing a new one.
    if (tok.change_password) {
      toast.info(t("signIn.changePassword"));
      router.history.push("/settings/security");
      return;
    }
    router.history.push(next);
  };

  // An account already signed in here: switch to it rather than signing in twice.
  const held = async (email: string) => {
    const account = adding ? accounts.find((x) => x.user.email.toLowerCase() === email.toLowerCase()) : undefined;
    const s = account && (await switchAccount(account.user.id));
    if (!s) return false;
    router.history.push(safeNext(search.next) ?? (s.workspaceId ? "/" : "/onboarding"));
    return true;
  };

  const back = adding && (
    <p className="mt-7 text-[12.5px] text-fg-3">
      <Link to="/" className="inline-flex items-center gap-1.5 font-medium text-fg-2 transition-colors hover:text-fg">
        <ArrowLeft className="size-3.5 rtl:-scale-x-100" />
        {workspace ? t("accounts.back", { name: workspace.name }) : t("accounts.backPlain")}
      </Link>
    </p>
  );

  if (adding && accounts.length >= MAX_ACCOUNTS)
    return (
      <div>
        <AuthHeading title={t("accounts.addTitle")} />
        <Notice tone="info">{t("accounts.limit", { count: MAX_ACCOUNTS })}</Notice>
        {back}
      </div>
    );

  const signUp = cfg?.signup_enabled !== false && (
    <>
      {a("newToOpendesk")}{" "}
      <Link to="/register" search={{ next: search.next, add: adding ? "1" : undefined }} className="font-medium text-fg underline decoration-line-strong underline-offset-[3px] transition-colors hover:decoration-fg">
        {a("createAnAccount")}
      </Link>
    </>
  );

  return (
    <SignInFlow
      mode="login"
      title={adding ? t("accounts.addTitle") : a("logInToOpendesk")}
      subtitle={
        adding
          ? accounts.length > 1
            ? t("accounts.addSubtitleMany", { count: accounts.length })
            : t("accounts.addSubtitle", { email: active?.email ?? "" })
          : signUp || a("welcomeBackPickUpWhereYourTeamLeft")
      }
      next={search.next}
      email={search.email}
      oauthError={search.error}
      onDone={done}
      onHeld={held}
      passwordForm={(p) => <PasswordForm {...p} onHeld={held} />}
      footer={
        adding && (
          <>
            {signUp && <p className="mt-6 text-[12.5px] text-fg-3">{signUp}</p>}
            {back}
          </>
        )
      }
    />
  );
}

function PasswordForm({ email, autoComplete, onAnswer, onHeld }: PasswordFormProps & { onHeld: (email: string) => Promise<boolean> }) {
  const { t: a } = useTranslation("auth");
  const { t } = useTranslation("shell");
  const [token, setToken] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const turnstile = useRef<TurnstileHandle>(null);
  const {
    register,
    handleSubmit,
    formState: { errors, isSubmitting },
  } = useForm<Values>({ resolver: zodResolver(createSchema(a)), defaultValues: { email, password: "" } });

  const submit = handleSubmit(async ({ email, password }) => {
    setError(null);
    try {
      if (await onHeld(email.trim())) return;
      await onAnswer(await api.auth.login({ email: email.trim(), password, turnstile_token: token ?? undefined }));
    } catch (err) {
      turnstile.current?.reset();
      if (isApiError(err, "invalid_credentials") || (isApiError(err) && err.status === 401)) setError(a("wrongEmailOrPassword"));
      else if (isApiError(err, "too_many_accounts")) setError(t("accounts.limit", { count: MAX_ACCOUNTS }));
      else if (isApiError(err, "captcha_failed")) setError(a("weCouldntVerifyYoureHumanTryTheCheck"));
      else setError(errorMessage(err));
    }
  });

  return (
    <form className="flex flex-col gap-4" onSubmit={submit} noValidate>
      {error && <Notice>{error}</Notice>}
      <AuthField label={a("email")}>
        {(id) => (
          <div className="flex flex-col gap-1.5">
            <TextInput id={id} inputSize="lg" type="email" autoComplete={autoComplete} autoFocus={!email} placeholder="you@company.com" invalid={!!errors.email} {...register("email")} />
            <FieldError message={errors.email?.message} />
          </div>
        )}
      </AuthField>
      <AuthField
        label={a("password")}
        aside={
          <Link to="/forgot" className="text-xs text-fg-3 transition-colors hover:text-fg">
            {a("forgotPassword")}
          </Link>
        }
      >
        {(id) => (
          <div className="flex flex-col gap-1.5">
            <PasswordInput id={id} autoComplete="current-password" autoFocus={!!email} invalid={!!errors.password} {...register("password")} />
            <FieldError message={errors.password?.message} />
          </div>
        )}
      </AuthField>
      <Turnstile ref={turnstile} onToken={setToken} action="login" />
      <Button type="submit" variant="primary" size="lg" className="h-11 w-full" loading={isSubmitting}>
        {a("logIn")}
      </Button>
    </form>
  );
}
