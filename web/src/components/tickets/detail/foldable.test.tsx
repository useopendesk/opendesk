import { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { i18n } from "@/i18n";
import { TooltipProvider } from "@/components/ui/tooltip";
import { FoldedLine, FoldToggle, foldedText, useFoldable } from "./foldable";

const focus = vi.fn();
let api: ReturnType<typeof useFoldable>;

// Mirrors how the composer wires the pieces: toggle in the header, a line when folded, the editor kept mounted.
function Harness({ initial = "" }: { initial?: string }) {
  const [html, setHtml] = useState(initial);
  const [mode, setMode] = useState("reply");
  const f = useFoldable(html, mode, focus);
  api = f;
  return (
    <TooltipProvider>
      <button data-testid="type" onClick={() => setHtml("<p>Hello   there</p>")} />
      <button data-testid="clear" onClick={() => setHtml("")} />
      <button data-testid="mode" onClick={() => setMode("note")} />
      {!!html && <FoldToggle collapsed={f.collapsed} onToggle={f.toggle} />}
      {f.collapsed && <FoldedLine text={f.text} onOpen={f.reveal} />}
      <div className={f.collapsed ? "hidden" : undefined} data-testid="editor" />
    </TooltipProvider>
  );
}

describe("useFoldable", () => {
  let host: HTMLDivElement;
  let root: Root;
  const click = (el: Element | null) => act(() => el?.dispatchEvent(new MouseEvent("click", { bubbles: true })));
  const toggle = () => host.querySelector<HTMLButtonElement>("button[aria-expanded]");
  const id = (n: string) => host.querySelector(`[data-testid=${n}]`);

  beforeEach(async () => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    vi.useFakeTimers();
    focus.mockClear();
    await i18n.changeLanguage("en");
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
    act(() => root.render(<Harness />));
  });
  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.useRealTimers();
  });

  it("shows the fold button only once there is text", () => {
    expect(toggle()).toBeNull();
    click(id("type"));
    expect(toggle()).not.toBeNull();
    click(id("clear"));
    expect(toggle()).toBeNull();
  });

  it("folds to a preview line and keeps the editor mounted", () => {
    click(id("type"));
    click(toggle());
    expect(host.textContent).toContain("Hello there");
    expect(id("editor")?.className).toContain("hidden");
    expect(toggle()?.getAttribute("aria-expanded")).toBe("false");
  });

  it("opening from the preview line focuses the editor", () => {
    click(id("type"));
    click(toggle());
    click(host.querySelector("button[title]"));
    expect(api.collapsed).toBe(false);
    expect(focus).toHaveBeenCalledTimes(1);
  });

  it("opening with the chevron does not move focus", () => {
    click(id("type"));
    click(toggle());
    click(toggle());
    expect(api.collapsed).toBe(false);
    act(() => void vi.runAllTimers());
    expect(focus).not.toHaveBeenCalled();
  });

  it("reveal unfolds and focuses, and focuses an open composer too", () => {
    click(id("type"));
    click(toggle());
    act(() => api.reveal());
    expect(api.collapsed).toBe(false);
    expect(focus).toHaveBeenCalledTimes(1);
    act(() => api.reveal());
    act(() => void vi.runAllTimers());
    expect(focus).toHaveBeenCalledTimes(2);
  });

  it("open unfolds without focusing", () => {
    click(id("type"));
    click(toggle());
    act(() => api.open());
    expect(api.collapsed).toBe(false);
    act(() => void vi.runAllTimers());
    expect(focus).not.toHaveBeenCalled();
  });

  it("unfolds when the draft is emptied or the mode changes", () => {
    click(id("type"));
    click(toggle());
    click(id("clear"));
    expect(api.collapsed).toBe(false);
    click(id("type"));
    click(toggle());
    expect(api.collapsed).toBe(true);
    click(id("mode"));
    expect(api.collapsed).toBe(false);
  });
});

describe("foldedText", () => {
  it("keeps paragraphs and line breaks apart on one line", () => {
    expect(foldedText("<p>Hi Freya,</p><p>Thanks for writing.<br>Best,</p><ul><li>One</li><li>Two</li></ul>")).toBe(
      "Hi Freya, Thanks for writing. Best, One Two",
    );
  });
});
