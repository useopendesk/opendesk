import { Check, Copy } from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Morph } from "@/components/motion";
import { Button, type ButtonProps } from "@/components/ui/button";
import { copyText } from "@/components/ui/copy-button";
import { toast } from "@/components/ui/toast";

/** Copies on click and says so for two seconds. `onCopied` runs once the text is on the clipboard. */
export function CopyPromptButton({ text, label, onCopied, ...rest }: Omit<ButtonProps, "onClick" | "children" | "icon"> & { text: string; label?: string; onCopied?: () => void }) {
  const { t } = useTranslation("aiSetup");
  const [done, setDone] = useState(false);
  useEffect(() => {
    if (!done) return;
    const timer = window.setTimeout(() => setDone(false), 2000);
    return () => window.clearTimeout(timer);
  }, [done]);
  return (
    <Button
      icon={<Morph k={done ? "done" : "copy"}>{done ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}</Morph>}
      onClick={async () => {
        if (!(await copyText(text))) return toast.error(t("agents.copyFailed"));
        setDone(true);
        onCopied?.();
      }}
      {...rest}
    >
      <span aria-live="polite">{done ? t("agents.copied") : (label ?? t("agents.copyPrompt"))}</span>
    </Button>
  );
}
