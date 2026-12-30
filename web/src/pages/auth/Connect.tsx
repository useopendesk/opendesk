// An AI agent asked for an API key and gave the person this page's link, or its code to
// type here (contracts/agent.md "Sign-up from an agent"). An admin picks the workspace,
// compares the code with the one the agent shows, and approves or denies. The agent picks
// the key up itself: it never appears here.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import { Check, X } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { AgentMark } from "@/components/aiClients/AgentLogos";
import { ConsentCard, ConsentIdentity, ConsentStatus, ConsentWarning, MailPicker, ScopeList, useMailPick, WorkspacePicker } from "@/components/auth/Consent";
import { AuthField, FieldError, Notice } from "@/components/auth/parts";
import { isReauthError, ReauthNotice } from "@/components/settings/ReauthNotice";
import { Button } from "@/components/ui/button";
import { TextInput } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
import { errorMessage, isApiError } from "@/lib/api/client";
import { api } from "@/lib/api/endpoints";
import type { AgentRequest } from "@/lib/api/types";
import { cn } from "@/lib/cn";
import { q, qk } from "@/lib/queries";
import { reloadSession, selectWorkspace, useSession } from "@/lib/session";
import { tone } from "@/lib/tones";

const route = getRouteApi("/consent/connect");

/** The code as the agent shows it: eight letters and digits in two groups. Null when it can't be one. */
export function agentCode(v: string): string | null {
  const c = v.toUpperCase().replace(/[^A-Z0-9]/g, "");
  return c.length === 8 ? `${c.slice(0, 4)}-${c.slice(4)}` : null;
}

export default function Connect() {
  const { t } = useTranslation("aiSetup");
  const { code: given = "" } = route.useSearch();
  const code = agentCode(given);
  const req = useQuery({ ...q.agentRequest(code ?? ""), enabled: !!code });

  if (!code) return <EnterCode />;
  if (req.isLoading) return <Spinner />;
  if (req.isError || !req.data) {
    const gone = isApiError(req.error, "request_expired") || isApiError(req.error, "not_found");
    return (
      <ConsentStatus title={gone ? t("consent.expiredTitle") : t("consent.error")} body={gone ? t("connect.expiredBody") : errorMessage(req.error)}>
        <Button variant="secondary" size="lg" className="h-11 w-full" asChild>
          <Link to="/connect" search={{}}>
            {t("connect.another")}
          </Link>
        </Button>
      </ConsentStatus>
    );
  }
  if (!req.data.workspaces.length) return <FirstWorkspace req={req.data} onCreated={() => void req.refetch()} />;
  return <ApproveAgent key={code} req={req.data} />;
}

function EnterCode() {
  const { t } = useTranslation("aiSetup");
  const navigate = useNavigate();
  const [value, setValue] = useState("");
  const [invalid, setInvalid] = useState(false);
  return (
    <ConsentStatus title={t("connect.enterTitle")} body={t("connect.enterBody")}>
      <form
        className="flex flex-col gap-3"
        noValidate
        onSubmit={(e) => {
          e.preventDefault();
          const code = agentCode(value);
          if (!code) return setInvalid(true);
          void navigate({ to: "/connect", search: { code } });
        }}
      >
        <TextInput
          dir="ltr"
          autoFocus
          inputSize="lg"
          className="mono h-12 text-center text-[18px] uppercase tracking-[0.12em] placeholder:tracking-[0.12em]"
          aria-label={t("connect.code")}
          autoComplete="off"
          autoCapitalize="characters"
          spellCheck={false}
          maxLength={12}
          placeholder="XXXX-XXXX"
          value={value}
          invalid={invalid}
          onChange={(e) => {
            setValue(e.target.value);
            setInvalid(false);
          }}
        />
        <FieldError message={invalid ? t("connect.enterInvalid") : undefined} />
        <Button type="submit" variant="primary" size="lg" className="h-11 w-full">
          {t("connect.next")}
        </Button>
      </form>
    </ConsentStatus>
  );
}

/** Someone who just signed up through the agent's link has no workspace to connect yet. */
function FirstWorkspace({ req, onCreated }: { req: AgentRequest; onCreated: () => void }) {
  const { t: a } = useTranslation("auth");
  const { t } = useTranslation("aiSetup");
  const [name, setName] = useState("");
  const [missing, setMissing] = useState(false);
  const create = useMutation({
    mutationFn: () => api.workspaces.create(name.trim()),
    onSuccess: async (ws) => {
      await reloadSession(ws.id);
      selectWorkspace(ws.id);
      onCreated();
    },
  });
  return (
    <ConsentStatus mark={<AgentMark name={req.client_name} size="lg" />} title={a("createYourWorkspace")} body={t("connect.firstWorkspace", { name: req.client_name })}>
      <form
        className="flex flex-col gap-4"
        noValidate
        onSubmit={(e) => {
          e.preventDefault();
          if (!name.trim()) return setMissing(true);
          create.mutate();
        }}
      >
        <AuthField label={a("workspaceName")}>
          {(id) => (
            <div className="flex flex-col gap-1.5">
              <TextInput id={id} inputSize="lg" autoFocus value={name} maxLength={60} placeholder={a("acmeSupport")} invalid={missing} onChange={(e) => { setName(e.target.value); setMissing(false); }} />
              <FieldError message={missing ? a("giveYourWorkspaceAName") : create.isError ? errorMessage(create.error) : undefined} />
            </div>
          )}
        </AuthField>
        <Button type="submit" variant="primary" size="lg" className="h-11 w-full" loading={create.isPending || create.isSuccess}>
          {a("continue")}
        </Button>
      </form>
    </ConsentStatus>
  );
}

/** The decision on a loaded request. */
export function ApproveAgent({ req }: { req: AgentRequest }) {
  const { t } = useTranslation("aiSetup");
  const qc = useQueryClient();
  const current = useSession((s) => s.workspaceId);
  const email = useSession((s) => s.user?.email ?? "");
  const mine = req.workspaces.filter((w) => w.can_approve);
  const [wid, setWid] = useState(() => mine.find((w) => w.id === current)?.id ?? mine[0]?.id);
  const name = req.client_name;
  const mail = useMailPick(req.scopes, mine.find((w) => w.id === wid));

  const decide = useMutation({
    mutationFn: (approve: boolean) => (approve ? api.agentRequests.approve(req.user_code, wid!, mail.ids) : api.agentRequests.deny(req.user_code)),
    onSuccess: (_, approve) => {
      if (approve) void qc.invalidateQueries({ queryKey: qk.apiKeys });
    },
  });

  if (isApiError(decide.error, "request_expired") || isApiError(decide.error, "not_found"))
    return <Answered ok={false} name={name} title={t("consent.expiredTitle")} body={t("connect.expiredBody")} />;
  if (decide.isSuccess)
    return decide.variables ? (
      <Answered ok name={name} title={t("connect.approvedTitle", { name })} body={t("connect.approvedBody")} />
    ) : (
      <Answered ok={false} name={name} title={t("connect.deniedTitle")} body={t("connect.deniedBody", { name })} />
    );

  return (
    <ConsentCard
      identity={
        <ConsentIdentity name={name} title={t("consent.title", { name })}>
          <p>{t("connect.subtitle")}</p>
          {req.ip && <p className="mt-1">{t("connect.askedFrom", { ip: req.ip })}</p>}
        </ConsentIdentity>
      }
    >
      <div className="flex items-center justify-between gap-4 rounded-lg border border-line bg-sunken px-4 py-3">
        <p className="text-[12.5px] leading-[18px] text-fg-2">{t("connect.compare")}</p>
        <p dir="ltr" className="mono shrink-0 text-[19px] font-medium tracking-[0.06em] text-fg" aria-label={t("connect.code")}>
          {req.user_code}
        </p>
      </div>
      <ConsentWarning title={t("connect.warnTitle")}>{t("connect.warnBody")}</ConsentWarning>
      {req.email && email && req.email.toLowerCase() !== email.toLowerCase() && <Notice tone="info">{t("connect.otherEmail", { asked: req.email, email })}</Notice>}
      {mine.length ? (
        <>
          <WorkspacePicker value={wid} workspaces={mine} onChange={setWid} />
          <ScopeList scopes={req.scopes} granted={new Set(req.scopes)} />
          <MailPicker name={name} asked={req.scopes} mail={mail} />
          <p className="text-[12px] leading-[18px] text-fg-3">{t("connect.keyNote")}</p>
        </>
      ) : (
        <Notice tone="info">{t("connect.needsAdmin", { name: req.workspaces[0].name })}</Notice>
      )}
      {isReauthError(decide.error) ? <ReauthNotice error={decide.error} /> : decide.error ? <Notice>{errorMessage(decide.error)}</Notice> : null}
      <div className="mt-auto flex gap-2 pt-1">
        <Button variant="secondary" size="lg" className="h-11 flex-1" disabled={decide.isPending} loading={decide.isPending && decide.variables === false} onClick={() => decide.mutate(false)}>
          {t("consent.deny")}
        </Button>
        <Button variant="primary" size="lg" className="h-11 flex-[1.4]" disabled={!wid || (mail.required && !mail.ids.length) || decide.isPending} loading={decide.isPending && decide.variables === true} onClick={() => decide.mutate(true)}>
          {t("consent.approve")}
        </Button>
      </div>
    </ConsentCard>
  );
}

function Answered({ ok, name, title, body }: { ok: boolean; name: string; title: string; body: string }) {
  const { t } = useTranslation("aiSetup");
  return (
    <ConsentStatus
      mark={
        <span className="relative">
          <AgentMark name={name} size="lg" />
          <span className={cn("absolute -end-1.5 -bottom-1.5 grid size-5 animate-check-pop place-items-center rounded-full text-white shadow-[0_0_0_2px_var(--surface)] motion-reduce:animate-none", ok ? tone.green.solid : tone.gray.solid)}>
            {ok ? <Check className="size-3" strokeWidth={3} /> : <X className="size-3" strokeWidth={3} />}
          </span>
        </span>
      }
      title={title}
      body={body}
    >
      <Button variant="secondary" size="lg" className="h-11 w-full" asChild>
        {/* A full load, not a route change: no router is needed to answer. */}
        <a href="/">{t("consent.goHome")}</a>
      </Button>
    </ConsentStatus>
  );
}
