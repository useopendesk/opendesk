// AI agents in the app header. With none connected it walks through connecting one: copy a
// prompt, paste it into the agent, approve the page it opens. It watches for the agent for
// ten minutes after the copy, then stops asking. With some connected it lists them.

import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ArrowUpRight, Check } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { AgentMark, AgentStack } from "@/components/aiClients/AgentLogos";
import { connectPrompt } from "@/components/aiClients/agentPrompt";
import { CopyPromptButton } from "@/components/aiClients/CopyPrompt";
import { Button } from "@/components/ui/button";
import { CopyField } from "@/components/ui/copy-button";
import { Popover } from "@/components/ui/popover";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { track } from "@/lib/analytics";
import type { AIClientConnection } from "@/lib/api/types";
import { cn } from "@/lib/cn";
import { relLong } from "@/lib/format";
import { q } from "@/lib/queries";
import { useWorkspace } from "@/lib/session";
import { shell, useShell } from "./shellStore";

const WAIT_MS = 10 * 60_000;
const POLL_MS = 3000;

export function AgentMenu() {
  const { t } = useTranslation("aiSetup");
  const ws = useWorkspace();
  const open = useShell((s) => s.agentsOpen);
  // From the copy until the agent signs in: when, and who was connected by then.
  const [waiting, setWaiting] = useState<{ until: number; had: string[] } | null>(null);
  const server = useQuery(q.aiClientServer());
  const connections = useQuery({ ...q.aiClientConnections(), refetchInterval: waiting ? POLL_MS : false });
  const mine = (connections.data ?? []).filter((c) => c.mine);
  const joined = waiting && mine.find((c) => !waiting.had.includes(c.id));

  useEffect(() => {
    if (!waiting) return;
    if (joined) {
      setWaiting(null);
      toast.success(t("agents.connected", { name: joined.client.name }));
      return;
    }
    const timer = window.setTimeout(() => setWaiting(null), Math.max(0, waiting.until - Date.now()));
    return () => window.clearTimeout(timer);
  }, [waiting, joined, t]);

  if (!ws || !server.data) return null;
  const url = server.data.url;
  const prompt = connectPrompt({ url, workspace: ws.name });
  const copied = () => {
    setWaiting({ until: Date.now() + WAIT_MS, had: mine.map((c) => c.id) });
    track("agent_prompt_copied", { from: "header" });
  };
  const first = mine[0];
  const label = first ? (mine.length > 1 ? `${first.client.name} +${mine.length - 1}` : first.client.name) : t("agents.connect");

  return (
    <Popover
      open={open}
      onOpenChange={(o) => shell.agents(o)}
      align="end"
      className="w-[368px] max-w-[calc(100vw-16px)] overflow-hidden"
      trigger={
        <button
          type="button"
          aria-label={first ? t("agents.label", { name: label }) : label}
          className="group flex h-7 items-center gap-2 rounded-md px-1.5 text-[12.5px] text-fg-2 transition-colors hover:bg-chrome-hover hover:text-fg data-[state=open]:bg-chrome-active data-[state=open]:text-fg max-sm:hidden"
        >
          {first ? (
            <AgentMark name={first.client.name} size="sm" />
          ) : (
            <span className="opacity-80 grayscale transition-[filter,opacity] duration-200 group-hover:opacity-100 group-hover:grayscale-0 group-data-[state=open]:opacity-100 group-data-[state=open]:grayscale-0">
              <AgentStack className="[--stack-ring:var(--chrome)]" />
            </span>
          )}
          <span className="hidden max-w-36 truncate font-medium xl:inline">{label}</span>
        </button>
      }
    >
      {mine.length ? (
        <Connected connections={mine} prompt={prompt} waiting={!!waiting} onCopied={copied} />
      ) : (
        <Setup prompt={prompt} waiting={!!waiting} onCopied={copied} />
      )}
      <div className="flex flex-col gap-1.5 border-t border-line-soft bg-sunken px-4 pt-3 pb-3.5">
        <p className="text-[11.5px] text-fg-3">{t("agents.serverUrl")}</p>
        <CopyField value={url} className="bg-surface" />
        <Link to="/settings/ai-clients" onClick={() => shell.agents(false)} className="mt-1 inline-flex items-center gap-1 self-start text-[12px] text-fg-3 transition-colors hover:text-fg">
          {mine.length ? t("agents.manage") : t("agents.otherWays")}
          <ArrowUpRight className="size-3 rtl:-scale-x-100" />
        </Link>
      </div>
    </Popover>
  );
}

function Setup({ prompt, waiting, onCopied }: { prompt: string; waiting: boolean; onCopied: () => void }) {
  const { t } = useTranslation("aiSetup");
  return (
    <div className="flex flex-col gap-3.5 p-4">
      <div>
        <p className="text-[14px] font-semibold tracking-[-0.015em] text-fg">{t("agents.title")}</p>
        <p className="mt-1 text-[12.5px] leading-[18px] text-fg-3">{t("agents.body")}</p>
      </div>
      <PromptSteps waiting={waiting} />
      <PromptActions prompt={prompt} waiting={waiting} onCopied={onCopied} />
    </div>
  );
}

/** Copy, paste, approve: the first is done once the prompt is on the clipboard. */
export function PromptSteps({ waiting }: { waiting: boolean }) {
  const { t } = useTranslation("aiSetup");
  return (
    <>
      <ol className="flex flex-col">
        <Step n={1} done={waiting}>
          {waiting ? t("agents.stepCopied") : t("agents.stepCopy")}
        </Step>
        <Step n={2} now={waiting}>
          {t("agents.stepPaste")}
          <AgentStack className="ms-auto [--stack-ring:var(--raised)]" />
        </Step>
        <Step n={3}>{t("agents.stepApprove")}</Step>
      </ol>
      {waiting && (
        <p role="status" className="flex h-9 animate-rise-in items-center gap-2.5 rounded-md bg-sunken px-3 text-[12.5px] text-fg-2 motion-reduce:animate-none">
          <Spinner className="size-3.5" />
          {t("agents.waiting")}
        </p>
      )}
    </>
  );
}

function Step({ n, done, now, children }: { n: number; done?: boolean; now?: boolean; children: ReactNode }) {
  return (
    <li className="group/step relative flex min-h-8 items-center gap-2.5 text-[12.5px]">
      <span aria-hidden className="absolute start-2.5 top-[calc(50%+10px)] h-3 w-px bg-line group-last/step:hidden" />
      <span
        aria-hidden
        className={cn(
          "grid size-5 shrink-0 place-items-center rounded-full text-[11px] font-medium tabular-nums transition-colors duration-200",
          done ? "bg-tone-green-solid text-white" : now ? "bg-inverse text-inverse-fg" : "bg-hover text-fg-3",
        )}
      >
        {done ? <Check className="size-3 animate-check-pop motion-reduce:animate-none" strokeWidth={3} /> : n}
      </span>
      <span className={cn("flex min-w-0 flex-1 items-center gap-2", done ? "text-fg-4" : "text-fg")}>{children}</span>
    </li>
  );
}

/** Copy the prompt, or read what it says before handing it to anything. */
export function PromptActions({ prompt, waiting, onCopied }: { prompt: string; waiting: boolean; onCopied: () => void }) {
  const { t } = useTranslation("aiSetup");
  const [reading, setReading] = useState(false);
  return (
    <>
      <div className="grid grid-cols-2 gap-2">
        <CopyPromptButton text={prompt} size="md" variant={waiting ? "secondary" : "primary"} label={waiting ? t("agents.copyAgain") : undefined} onCopied={onCopied} />
        <Button size="md" aria-expanded={reading} onClick={() => setReading(!reading)}>
          {reading ? t("agents.hidePrompt") : t("agents.readPrompt")}
        </Button>
      </div>
      {reading && (
        <pre dir="ltr" className="mono max-h-52 overflow-auto rounded-md border border-line-soft bg-sunken p-3 text-[11px] leading-[17px] whitespace-pre-wrap text-fg-2 [overflow-wrap:anywhere]">
          {prompt}
        </pre>
      )}
    </>
  );
}

function Connected({ connections, prompt, waiting, onCopied }: { connections: AIClientConnection[]; prompt: string; waiting: boolean; onCopied: () => void }) {
  const { t } = useTranslation("aiSetup");
  return (
    <div className="p-2">
      <p className="px-2 pt-2 pb-1.5 text-[12px] font-medium text-fg-3">{t("agents.list")}</p>
      <ul className="max-h-60 overflow-y-auto">
        {connections.map((c) => (
          <li key={c.id}>
            <Link to="/settings/ai-clients" onClick={() => shell.agents(false)} className="flex h-11 items-center gap-2.5 rounded-md px-2 transition-colors hover:bg-hover">
              <AgentMark name={c.client.name} />
              <span className="min-w-0 flex-1 truncate text-[13px] font-medium text-fg">{c.client.name}</span>
              <span className="shrink-0 text-[11.5px] text-fg-4">{c.last_used_at ? t("clients.lastUsed", { when: relLong(c.last_used_at) }) : t("agents.notUsed")}</span>
            </Link>
          </li>
        ))}
      </ul>
      <div className="mt-1 flex min-h-11 items-center gap-2.5 px-2 pb-1">
        {waiting && <Spinner className="size-3.5 shrink-0" />}
        <span role="status" className="min-w-0 flex-1 text-[12.5px] text-fg-3">
          {waiting ? t("agents.pasteNow") : t("agents.another")}
        </span>
        <CopyPromptButton text={prompt} label={waiting ? t("agents.copyAgain") : undefined} onCopied={onCopied} />
      </div>
    </div>
  );
}
