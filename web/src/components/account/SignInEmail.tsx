import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { PasswordInput } from "@/components/auth/parts";
import { Row } from "@/components/layout";
import { isReauthError, ReauthNotice } from "@/components/settings/ReauthNotice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog } from "@/components/ui/dialog";
import { Field, TextInput } from "@/components/ui/input";
import { toast } from "@/components/ui/toast";
import { errorMessage, isApiError } from "@/lib/api/client";
import { api } from "@/lib/api/endpoints";
import type { EmailChange } from "@/lib/api/types";
import { q, qk } from "@/lib/queries";
import { updateUser, useSession } from "@/lib/session";

/** The address you sign in with. A new one takes over once its link is opened; until then it shows as waiting. */
export function SignInEmail() {
  const { t } = useTranslation("settings");
  const user = useSession((s) => s.user)!;
  const qc = useQueryClient();
  const [changing, setChanging] = useState(false);
  const { data } = useQuery(q.email());
  const pending = data?.pending_email;

  // The link was opened elsewhere (a phone, another tab): show the address the account has now.
  const moved = !!data && data.email !== user.email;
  useEffect(() => {
    if (!moved) return;
    api.me
      .get()
      .then((m) => updateUser(m.user))
      .catch(() => {});
  }, [moved]);

  const resend = useMutation({
    mutationFn: api.auth.resendVerification,
    onSuccess: () => toast.success(t("profile.verifySent"), { description: t("profile.verifySentHint") }),
    onError: (e) => toast.error(e),
  });
  const cancel = useMutation({
    mutationFn: api.me.cancelEmailChange,
    onSuccess: () => {
      qc.setQueryData<EmailChange>(qk.email, (c) => c && { ...c, pending_email: null, expires_at: null });
      toast.success(t("profile.changeEmail.cancelled"));
    },
    onError: (e) => toast.error(e),
    onSettled: () => qc.invalidateQueries({ queryKey: qk.email }),
  });

  return (
    <>
      <Row
        label={t("profile.email")}
        description={
          pending
            ? t("profile.changeEmail.pending", { email: pending })
            : user.email_verified
              ? t("profile.emailHint")
              : t("profile.emailUnverified")
        }
      >
        <span className="mono min-w-0 truncate text-[12.5px] text-fg-2">{user.email}</span>
        {user.email_verified ? (
          <Badge tone="ok">{t("profile.verified")}</Badge>
        ) : (
          <Button size="xs" loading={resend.isPending} onClick={() => resend.mutate()}>
            {t("profile.resend")}
          </Button>
        )}
        {pending ? (
          <Button size="xs" loading={cancel.isPending} onClick={() => cancel.mutate()}>
            {t("profile.changeEmail.cancel")}
          </Button>
        ) : (
          <Button size="xs" onClick={() => setChanging(true)}>
            {t("profile.changeEmail.change")}
          </Button>
        )}
      </Row>
      {changing && <ChangeEmailDialog onClose={() => setChanging(false)} />}
    </>
  );
}

/** Asks for the new address and proof of who is asking: the password, and a code when 2FA is on. */
function ChangeEmailDialog({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation("settings");
  const { t: a } = useTranslation("auth");
  const user = useSession((s) => s.user)!;
  const qc = useQueryClient();
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const change = useMutation({
    mutationFn: () =>
      api.me.changeEmail({ email: email.trim(), password: password || undefined, code: user.totp_enabled ? code.trim() : undefined }),
    onSuccess: (c) => {
      qc.setQueryData(qk.email, c);
      toast.success(t("profile.changeEmail.sent", { email: c.pending_email }));
      onClose();
    },
  });
  const ready = email.includes("@") && (!user.totp_enabled || code.trim().length >= 6);
  const wrong = isApiError(change.error, "invalid_credentials") || isApiError(change.error, "invalid_code");
  // Without a password, a recent sign-in stands in for it: the notice says so.
  const reauth = isReauthError(change.error);
  return (
    <Dialog
      open
      onOpenChange={(o) => !o && onClose()}
      size="sm"
      title={t("profile.changeEmail.title")}
      description={t("profile.changeEmail.description", { email: user.email })}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            {a("cancel")}
          </Button>
          <Button variant="primary" type="submit" form="change-email" loading={change.isPending} disabled={!ready}>
            {t("profile.changeEmail.send")}
          </Button>
        </>
      }
    >
      <form
        id="change-email"
        className="flex flex-col gap-3 pb-1"
        onSubmit={(e) => {
          e.preventDefault();
          if (ready && !change.isPending) change.mutate();
        }}
      >
        <Field label={t("profile.changeEmail.newEmail")}>
          {({ id }) => <TextInput id={id} type="email" autoComplete="email" autoFocus maxLength={254} value={email} onChange={(e) => setEmail(e.target.value)} />}
        </Field>
        <Field label={a("password")} hint={a("leaveEmptyIfYouOnlySignInWith")}>
          {({ id, ...rest }) => (
            <PasswordInput id={id} {...rest} inputSize="md" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
          )}
        </Field>
        {user.totp_enabled && (
          <Field label={a("twofactorCode")}>
            {({ id }) => <TextInput id={id} className="mono" autoComplete="one-time-code" value={code} onChange={(e) => setCode(e.target.value)} placeholder="123456" />}
          </Field>
        )}
        {change.error && !reauth && (
          <p role="alert" className="text-xs text-danger-fg">
            {wrong ? a("thatPasswordOrCodeIsNotRight") : errorMessage(change.error)}
          </p>
        )}
        {reauth && <ReauthNotice error={change.error} />}
      </form>
    </Dialog>
  );
}
