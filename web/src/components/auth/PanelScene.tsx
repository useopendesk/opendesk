// What opendesk does, played over the painting beside the sign-in forms: a customer
// writes, Ollie or the team's own agent drafts the answer, a teammate sends it. It plays
// twice and then rests on the finished answer. Under reduced motion it only shows that.

import { AnimatePresence, motion, useReducedMotion, type Transition } from "motion/react";
import { ArrowUp, Check, Mail, MessageCircle, type LucideIcon } from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { AgentMark } from "@/components/aiClients/AgentLogos";
import { OllieMark } from "@/components/assistant/OllieMark";
import { Avatar } from "@/components/ui/avatar";
import { cn } from "@/lib/cn";
import { ease, springs } from "@/lib/motion";

type Scene = { id: "chat" | "email"; customer: string; icon: LucideIcon; writer: "Ollie" | "Claude Code"; sender: string };

const SCENES: Scene[] = [
  { id: "chat", customer: "Freya Nilsen", icon: MessageCircle, writer: "Ollie", sender: "Maya Chen" },
  { id: "email", customer: "Kofi Lindqvist", icon: Mail, writer: "Claude Code", sender: "Sam Okafor" },
];
const ROUNDS = 2;

const STAGES = ["asked", "drafting", "drafted", "pressed", "sent"] as const;
type Stage = (typeof STAGES)[number];
/** How long each stage stays, in ms. The draft writes itself out within its own. */
const HOLD: Record<Stage, number> = { asked: 1500, drafting: 1500, drafted: 3600, pressed: 220, sent: 6500 };
/** Seconds between two words of a draft. */
const WORD = 0.055;

/** A word with the space after it, or one Chinese character. */
const WORDS = /[\u4e00-\u9fff]|[^\s\u4e00-\u9fff]+\s*/g;

const enter: Transition = { duration: 0.55, ease: ease.out };
const card = "rounded-2xl bg-surface/95 p-4 shadow-[0_1px_2px_rgb(4_24_52/0.12),0_24px_48px_-20px_rgb(4_24_52/0.55)] backdrop-blur-xl";

export function PanelScene() {
  const reduced = useReducedMotion();
  const [step, setStep] = useState(0);
  const last = SCENES.length * ROUNDS * STAGES.length - 1;
  const stage: Stage = reduced ? "sent" : STAGES[step % STAGES.length];
  const scene = SCENES[reduced ? 0 : Math.floor(step / STAGES.length) % SCENES.length];

  useEffect(() => {
    if (reduced || step >= last) return;
    const timer = window.setTimeout(() => setStep(step + 1), HOLD[stage]);
    return () => window.clearTimeout(timer);
  }, [reduced, step, stage, last]);

  return (
    <div className="absolute inset-0 grid place-items-center px-6 [@media(max-height:560px)]:hidden">
      <AnimatePresence mode="wait" initial={!reduced}>
        <motion.div
          key={scene.id}
          exit={{ opacity: 0, y: -8, transition: { duration: 0.3, ease: ease.in } }}
          className="flex w-full max-w-[460px] flex-col gap-3"
        >
          <Question scene={scene} />
          <Answer scene={scene} at={STAGES.indexOf(stage)} still={!!reduced} />
        </motion.div>
      </AnimatePresence>
    </div>
  );
}

function Question({ scene }: { scene: Scene }) {
  const { t } = useTranslation("auth");
  return (
    <motion.div initial={{ opacity: 0, y: 14 }} animate={{ opacity: 1, y: 0 }} transition={{ ...enter, delay: 0.25 }} className={cn(card, "me-[13%]")}>
      <div className="flex items-center gap-2.5">
        <Avatar name={scene.customer} size="lg" />
        <div className="min-w-0 flex-1">
          <p className="truncate text-[13px] font-semibold leading-[18px] tracking-[-0.01em] text-fg">{scene.customer}</p>
          <p className="flex items-center gap-1 text-[11.5px] leading-4 text-fg-4">
            <scene.icon className="size-3" />
            {t(`scene.${scene.id}.via`)}
          </p>
        </div>
      </div>
      <p className="mt-3 text-pretty text-[13.5px] leading-[21px] text-fg-2">{t(`scene.${scene.id}.question`)}</p>
    </motion.div>
  );
}

/** The space it needs is there from the start, so nothing on the panel moves to make room. */
function Answer({ scene, at, still }: { scene: Scene; at: number; still: boolean }) {
  const { t } = useTranslation("auth");
  const ollie = scene.writer === "Ollie";
  const drafted = at >= 2;
  const sent = at >= 4;
  const words = t(`scene.${scene.id}.answer`).match(WORDS) ?? [];
  return (
    <motion.div
      initial={still ? false : { opacity: 0, y: 14 }}
      animate={at >= 1 ? { opacity: 1, y: 0 } : { opacity: 0, y: 14 }}
      transition={enter}
      className={cn(card, "ms-[13%]")}
    >
      <div className="flex items-center gap-2">
        {ollie ? <OllieMark size={20} state={drafted ? "idle" : "thinking"} celebrate={false} /> : <AgentMark name={scene.writer} size="sm" />}
        <p className={cn("text-[12.5px] font-medium tracking-[-0.01em]", ollie ? "text-tone-violet" : "text-fg")}>
          {t(drafted ? "scene.draftBy" : "scene.writing", { name: scene.writer })}
        </p>
      </div>
      <p className="mt-2.5 text-pretty text-[13.5px] leading-[21px] text-fg-2">
        {words.map((word, i) => (
          <motion.span
            key={i}
            initial={still ? false : { opacity: 0 }}
            animate={{ opacity: drafted ? 1 : 0 }}
            transition={{ duration: 0.22, delay: at === 2 ? i * WORD : 0 }}
          >
            {word}
          </motion.span>
        ))}
      </p>
      <div className="mt-3.5 flex items-center gap-2 border-t border-line pt-3.5 text-[12px] text-fg-3">
        <Avatar name={scene.sender} size="sm" />
        <span className="flex-1 truncate">{t(sent ? "scene.sentBy" : "scene.reviewing", { name: scene.sender.split(" ")[0] })}</span>
        <motion.span
          animate={{ scale: at === 3 ? 0.92 : 1 }}
          transition={springs.snap}
          className={cn(
            "inline-flex h-7 items-center gap-1 rounded-md px-2.5 font-medium transition-colors duration-200",
            sent ? "bg-tone-green-soft text-tone-green" : "bg-inverse text-inverse-fg",
          )}
        >
          {sent ? <Check className="size-3.5" strokeWidth={2.5} /> : <ArrowUp className="size-3.5" strokeWidth={2.25} />}
          {t(sent ? "scene.sent" : "scene.send")}
        </motion.span>
      </div>
    </motion.div>
  );
}
