// The personal switch for taking tickets by working on them, against the mock API.

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import "@/i18n";
import { TooltipProvider } from "@/components/ui/tooltip";
import { useSession } from "@/lib/session";
import { installMock } from "@/mock";
import { db } from "@/mock/db";
import { AssignOnActionSetting } from "./AssignOnActionSetting";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

describe("taking tickets by working on them, for one person", () => {
  installMock();
  let root: Root;
  let el: HTMLDivElement;
  const me = () => db.users.find((u) => u.id === db.meId)!;
  const settings = () => db.workspaces[0].workspace.settings;
  beforeEach(() => {
    me().assign_on_action = true;
    useSession.setState({ workspaceId: db.workspaces[0].workspace.id, user: { ...me() } });
    el = document.createElement("div");
    document.body.appendChild(el);
    root = createRoot(el);
  });
  afterEach(() => {
    act(() => root.unmount());
    el.remove();
    delete settings().assign_on_action;
    me().assign_on_action = true;
  });
  const render = () =>
    act(() =>
      root.render(
        <QueryClientProvider client={new QueryClient()}>
          <TooltipProvider>
            <AssignOnActionSetting />
          </TooltipProvider>
        </QueryClientProvider>,
      ),
    );
  const control = () => el.querySelector<HTMLElement>('[role="switch"]')!;

  it("is on until the person turns it off, and is saved to their account", async () => {
    render();
    expect(control().getAttribute("aria-checked")).toBe("true");
    act(() => control().click());
    await vi.waitFor(() => expect(me().assign_on_action).toBe(false));
    await vi.waitFor(() => expect(control().getAttribute("aria-checked")).toBe("false"));
  });

  it("says when the workspace has it off for everyone", async () => {
    settings().assign_on_action = false;
    render();
    await vi.waitFor(() => expect(el.textContent).toContain("An admin turned this off"));
  });
});
