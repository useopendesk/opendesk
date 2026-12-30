import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import "@/i18n";
import { PanelScene } from "./PanelScene";

// jsdom never finishes the fade between two conversations, so the next one takes over at once here.
vi.mock("motion/react", async (real) => ({ ...(await real<object>()), AnimatePresence: ({ children }: { children: ReactNode }) => children }));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

describe("the scene beside the sign-in forms", () => {
  let root: Root;
  let el: HTMLDivElement;
  /** In small steps: each stage starts its timer only once the one before it has rendered. */
  const wait = async (ms: number) => {
    for (let at = 0; at < ms; at += 100) await act(async () => void (await vi.advanceTimersByTimeAsync(100)));
  };

  beforeEach(async () => {
    vi.useFakeTimers();
    el = document.createElement("div");
    document.body.appendChild(el);
    root = createRoot(el);
    await act(async () => root.render(<PanelScene />));
  });
  afterEach(() => {
    act(() => root.unmount());
    el.remove();
    vi.useRealTimers();
  });

  it("goes from the question to a draft to a sent answer", async () => {
    expect(el.textContent).toContain("Freya Nilsen");
    await wait(1600);
    expect(el.textContent).toContain("Ollie is writing");
    await wait(1500);
    expect(el.textContent).toContain("Draft by Ollie");
    expect(el.textContent).toContain("Maya is reviewing");
    await wait(4000);
    expect(el.textContent).toContain("Sent by Maya");
  });

  it("comes to rest on the last answer after playing twice", async () => {
    await wait(70_000);
    expect(el.textContent).toContain("Sent by Sam");
    await wait(20_000);
    expect(el.textContent).toContain("Sent by Sam");
  });
});
