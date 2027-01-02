// A record's values of which the first is the primary and the others sit beside it: a company's
// domains, a contact's phone numbers (and companies, in a list row). In a list row the others open from a quiet +2; in a form
// they are rows, saved with the rest of it.

import { Plus, X } from "lucide-react";
import { useEffect, useRef, type InputHTMLAttributes, type ReactNode } from "react";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/input";
import { Popover } from "@/components/ui/popover";
import { Tooltip } from "@/components/ui/tooltip";
import { cn } from "@/lib/cn";

/** The quiet +2 beside a primary value: it opens the others, and never the row it is in. */
export function MoreValues({ label, values, render, plain }: { label: string; values: string[]; render?: (value: string) => ReactNode; /** Names, not numbers or domains. */ plain?: boolean }) {
  if (values.length === 0) return null;
  return (
    <span
      className="flex shrink-0"
      onClick={(e) => {
        e.preventDefault();
        e.stopPropagation();
      }}
    >
      <Popover
        className="max-w-72 p-1.5"
        trigger={
          <button
            type="button"
            aria-label={`+${values.length} ${label}`}
            className="relative rounded px-1 text-[10.5px] leading-5 text-fg-4 outline-none transition-colors hover:bg-hover hover:text-fg-2 focus-visible:shadow-[0_0_0_3px_var(--focus)] data-[state=open]:bg-hover data-[state=open]:text-fg-2 after:absolute after:-inset-1.5"
          >
            <span dir="ltr">+{values.length}</span>
          </button>
        }
      >
        <div className="label-caps px-2 pb-1 pt-0.5">{label}</div>
        <ul className="max-h-60 overflow-y-auto">
          {values.map((v) => (
            <li key={v} className={cn("px-2 py-1 text-xs text-fg-2", !plain && "mono break-all")}>
              {render ? render(v) : v}
            </li>
          ))}
        </ul>
      </Popover>
    </span>
  );
}

export type ValueListText = { label: string; hint: string; item: string; add: string; primary: string; makePrimary: string; remove: string; removeLabel: (value: string) => string };

/** A form's list: one input a value, the primary first, and always at least one row. */
export function ValueListField({
  value,
  onChange,
  max,
  text,
  input,
  note,
}: {
  value: string[];
  onChange: (next: string[]) => void;
  /** The most values there can be, the primary included. */
  max: number;
  text: ValueListText;
  input: InputHTMLAttributes<HTMLInputElement>;
  /** A line under a value's row. */
  note?: (value: string) => ReactNode;
}) {
  const rows = value.length ? value : [""];
  const list = useRef<HTMLUListElement>(null);
  const focusRow = useRef<number | null>(null);
  useEffect(() => {
    if (focusRow.current === null) return;
    list.current?.querySelectorAll("input")[focusRow.current]?.focus();
    focusRow.current = null;
  });

  const write = (next: string[], focus: number) => {
    focusRow.current = focus;
    onChange(next);
  };
  // An empty row is used before another one is added.
  const add = () => {
    const blank = rows.findIndex((v) => !v.trim());
    if (blank >= 0) write([...rows], blank);
    else if (rows.length < max) write([...rows, ""], rows.length);
  };
  const remove = (i: number) => write(rows.filter((_, x) => x !== i), Math.min(i, Math.max(rows.length - 2, 0)));
  const makePrimary = (i: number) => {
    const next = [...rows];
    [next[0], next[i]] = [next[i]!, next[0]!];
    write(next, 0);
  };

  return (
    <Field label={text.label} hint={text.hint}>
      {({ id, "aria-describedby": hint }) => (
        <div className="flex flex-col items-start gap-2">
          <ul ref={list} className="flex w-full flex-col divide-y divide-line-soft rounded-md border border-line">
            {rows.map((v, i) => (
              <li
                key={i}
                className="py-1 transition-shadow duration-150 first:rounded-t-[5px] last:rounded-b-[5px] has-[input:focus]:shadow-[0_0_0_3px_var(--focus)]"
              >
                <div className="flex min-h-7 items-center gap-2 pe-1.5">
                  <input
                    dir="ltr"
                    autoCapitalize="none"
                    autoCorrect="off"
                    spellCheck={false}
                    {...input}
                    id={i === 0 ? id : undefined}
                    aria-label={i === 0 ? undefined : `${text.item} ${i + 1}`}
                    aria-describedby={i === 0 ? hint : undefined}
                    className="mono h-7 min-w-0 flex-1 bg-transparent ps-3 text-[12.5px] text-fg outline-none placeholder:text-fg-4 focus-visible:shadow-none"
                    value={v}
                    onChange={(e) => onChange(rows.map((x, n) => (n === i ? e.target.value : x)))}
                    onKeyDown={(e) => {
                      // Enter goes on to the next value here, and does not save the form.
                      if (e.key === "Enter" && !e.nativeEvent.isComposing) {
                        e.preventDefault();
                        if (v.trim()) add();
                      }
                    }}
                  />
                  {i === 0 ? (
                    v.trim() && <span className="shrink-0 px-2 text-[11.5px] text-fg-3">{text.primary}</span>
                  ) : (
                    <Button size="xs" variant="ghost" disabled={!v.trim()} onClick={() => makePrimary(i)}>
                      {text.makePrimary}
                    </Button>
                  )}
                  {(rows.length > 1 || v) && (
                    <Tooltip content={text.remove}>
                      <Button size="xs" variant="ghost" square aria-label={v.trim() ? text.removeLabel(v.trim()) : text.remove} onClick={() => remove(i)}>
                        <X />
                      </Button>
                    </Tooltip>
                  )}
                </div>
                {note?.(v)}
              </li>
            ))}
          </ul>
          <Button icon={<Plus />} disabled={rows.length >= max} onClick={add}>
            {text.add}
          </Button>
        </div>
      )}
    </Field>
  );
}
