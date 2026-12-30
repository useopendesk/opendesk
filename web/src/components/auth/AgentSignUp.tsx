import { useState } from "react";
import { useTranslation } from "react-i18next";
import { AgentStack } from "@/components/aiClients/AgentLogos";
import { signUpPrompt } from "@/components/aiClients/agentPrompt";
import { CopyPromptButton } from "@/components/aiClients/CopyPrompt";
import { track } from "@/lib/analytics";

/** The other way in: one prompt, and the person's own agent signs up or connects with them. */
export function AgentSignUp() {
  const { t: a } = useTranslation("auth");
  const [copied, setCopied] = useState(false);
  return (
    <div className="mt-6 flex items-center gap-3 rounded-xl bg-sunken py-3 ps-3.5 pe-3 desktop:hidden">
      <AgentStack size={24} className="[--stack-ring:var(--sunken)] max-[460px]:hidden" />
      <div className="min-w-0 flex-1">
        <p className="text-[12.5px] font-medium leading-[18px] text-fg">{a("flow.agentTitle")}</p>
        <p className="text-[12px] leading-[17px] text-fg-3" role="status">
          {copied ? a("flow.agentCopied") : a("flow.agentBody")}
        </p>
      </div>
      <CopyPromptButton
        text={signUpPrompt()}
        className="bg-surface"
        onCopied={() => {
          setCopied(true);
          track("agent_prompt_copied", { from: "sign_in" });
        }}
      />
    </div>
  );
}
