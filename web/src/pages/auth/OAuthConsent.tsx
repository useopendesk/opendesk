// The MCP OAuth consent page (contracts/agent.md "OAuth"): an AI client asked to
// connect through /oauth/authorize, which sent the browser here. The signed-in user
// sees the client's name, where the browser returns to and what it asks for, picks
// a workspace and the mail accounts it may work in, and approves or denies. The API answers with the client's redirect
// URI (a code or an error, and state), and the browser goes there.

import { useMutation, useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { ConsentCard, ConsentIdentity, ConsentStatus, ConsentWarning, MailPicker, ScopeList, useMailPick, WorkspacePicker } from "@/components/auth/Consent";
import { Notice } from "@/components/auth/parts";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { api } from "@/lib/api/endpoints";
import { errorMessage, isApiError } from "@/lib/api/client";
import type { OAuthRequest } from "@/lib/api/types";
import { q } from "@/lib/queries";
import { useSession } from "@/lib/session";

const route = getRouteApi("/consent/oauth/consent");

/** Leaves the app for the client's redirect URI. A seam for tests. */
export const leave = { to: (url: string) => window.location.assign(url) };

// Schemes a browser would run or load as a page; a native app's own scheme is fine.
const UNSAFE_SCHEMES = new Set(["javascript:", "data:", "file:", "vbscript:", "blob:", "about:", "ftp:", "ws:", "wss:", "mailto:", "tel:", "sms:", "intent:", "chrome:", "view-source:"]);

/** Only http(s) URLs and native app schemes leave the app; the API only answers with registered ones. */
export function safeRedirect(url: string): boolean {
  try {
    const u = new URL(url);
    if (u.protocol === "https:" || u.protocol === "http:") return true;
    return /^[a-z][a-z0-9+.-]*:$/.test(u.protocol) && !UNSAFE_SCHEMES.has(u.protocol);
  } catch {
    return false;
  }
}

/** The workspace to preselect: the current one when the user may connect it, else the first. */
export function initialWorkspace(req: Pick<OAuthRequest, "workspaces">, current: string | null): string | undefined {
  return req.workspaces.find((w) => w.id === current)?.id ?? req.workspaces[0]?.id;
}

export default function OAuthConsent(): React.JSX.Element {
  const { t } = useTranslation("aiSetup");
  const { request = "", error } = route.useSearch();
  const valid = /^[0-9a-f-]{36}$/i.test(request);
  const req = useQuery({ ...q.oauthRequest(request), enabled: valid && !error });

  if (error || !valid) return <Ended title={t("consent.invalidTitle")} body={t("consent.invalidBody")} />;
  if (req.isLoading) return <Spinner />;
  if (req.isError || !req.data) {
    const gone = isApiError(req.error, "request_expired") || isApiError(req.error, "not_found");
    return gone ? <Ended title={t("consent.expiredTitle")} body={t("consent.expiredBody")} /> : <Ended title={t("consent.error")} body={errorMessage(req.error)} />;
  }
  if (!req.data.workspaces.length) return <Ended title={t("consent.noWorkspaceTitle")} body={t("consent.noWorkspaceBody")} />;
  return <ConsentForm req={req.data} />;
}

/** The decision form for a loaded request. */
export function ConsentForm({ req }: { req: OAuthRequest }) {
  const { t } = useTranslation("aiSetup");
  const current = useSession((s) => s.workspaceId);
  const [wid, setWid] = useState(() => initialWorkspace(req, current));
  const [leaving, setLeaving] = useState(false);
  const ws = req.workspaces.find((w) => w.id === wid);
  const granted = new Set(ws?.scopes ?? []);
  const mail = useMailPick(ws?.scopes ?? [], ws);

  const decide = useMutation({
    mutationFn: (approve: boolean) => (approve ? api.oauth.approve(req.id, wid!, mail.ids) : api.oauth.deny(req.id)),
    onSuccess: (d) => {
      if (!safeRedirect(d.redirect_to)) return;
      setLeaving(true);
      leave.to(d.redirect_to);
    },
  });
  const failed = decide.error;
  const gone = isApiError(failed, "request_expired");
  if (gone) return <Ended title={t("consent.expiredTitle")} body={t("consent.expiredBody")} />;

  return (
    <ConsentCard
      identity={
        <ConsentIdentity name={req.client.name} title={t("consent.title", { name: req.client.name })}>
          {t("consent.subtitle", { name: req.client.name })}
        </ConsentIdentity>
      }
    >
      {failed && <Notice>{errorMessage(failed)}</Notice>}
      <ConsentWarning title={t("consent.warnTitle")}>
        {req.client.local ? t("consent.redirectLocal", { host: req.client.redirect_host }) : t("consent.redirect", { host: req.client.redirect_host })} {t("consent.trust")}
      </ConsentWarning>
      <WorkspacePicker value={wid} workspaces={req.workspaces} onChange={setWid} />
      <ScopeList scopes={req.scopes} granted={granted} />
      <MailPicker name={req.client.name} asked={ws?.scopes ?? []} mail={mail} />
      {ws && !ws.scopes.length && <Notice tone="info">{t("consent.noScopes")}</Notice>}
      <div className="mt-auto flex gap-2 pt-1">
        <Button variant="secondary" size="lg" className="h-11 flex-1" disabled={leaving} loading={decide.isPending && decide.variables === false} onClick={() => decide.mutate(false)}>
          {t("consent.deny")}
        </Button>
        <Button variant="primary" size="lg" className="h-11 flex-[1.4]" disabled={!ws || !ws.scopes.length || (mail.required && !mail.ids.length) || leaving} loading={decide.isPending && decide.variables === true} onClick={() => decide.mutate(true)}>
          {leaving && decide.variables ? t("consent.returning", { name: req.client.name }) : t("consent.approve")}
        </Button>
      </div>
    </ConsentCard>
  );
}

function Ended({ title, body }: { title: string; body: string }) {
  const { t } = useTranslation("aiSetup");
  return (
    <ConsentStatus title={title} body={body}>
      <Button variant="secondary" size="lg" className="h-11 w-full" asChild>
        <Link to="/">{t("consent.goHome")}</Link>
      </Button>
    </ConsentStatus>
  );
}
