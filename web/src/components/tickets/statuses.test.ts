import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { q } from "@/lib/queries";
import { afterEach, describe, expect, it } from "vitest";
import { i18n, loadAgentCatalogs } from "@/i18n";
import { ticket } from "@/lib/test/fixtures";
import { stateMatches } from "@/lib/ticketCache";
import type { OwnStatus } from "@/lib/api/types";
import { useDisplay, finishVerb, finishWords, offeredStatuses, restoreStatus, statusChoices, statusPatch } from "./fields";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

describe("hidden statuses", () => {
  const hidden = { pending: { hidden: true }, on_hold: { hidden: true }, solved: { hidden: true }, closed: { label: "Done" } };

  it("offers every status until the workspace hides some", () => {
    expect(offeredStatuses(undefined)).toEqual(["open", "pending", "on_hold", "solved", "closed"]);
    expect(offeredStatuses(hidden)).toEqual(["open", "solved", "closed"]);
  });

  it("keeps the ticket's current status in its menu, even hidden", () => {
    expect(offeredStatuses(hidden, "on_hold")).toEqual(["open", "on_hold", "solved", "closed"]);
  });

  it("Finish selects solved with hidden statuses or a Closed presentation label", async () => {
    for (const labels of [hidden, { solved: { label: "Closed" }, closed: { hidden: true } }]) {
      const client = new QueryClient();
      client.setQueryData(q.workspace().queryKey, {
        id: "w", name: "Acme", slug: "acme", widget_key: "widget", created_at: "2026-10-28T00:00:00Z",
        mail_available: true, avatar_url: null, avatar_source: null,
        images: { help_center_logo: null, help_center_favicon: null, widget_avatar: null, widget_launcher: null },
        settings: { status_labels: labels },
      });
      const host = document.createElement("div");
      const root = createRoot(host);
      function Finish() {
        const display = useDisplay();
        return createElement("button", { "data-status": display.finish }, display.status(display.finish));
      }
      await act(async () => root.render(createElement(QueryClientProvider, { client }, createElement(Finish))));
      expect(host.querySelector("button")?.dataset.status).toBe("solved");
      await act(async () => root.unmount());
      client.clear();
    }
  });

});

describe("the finishing action's words", () => {
  afterEach(async () => {
    await i18n.changeLanguage("en");
  });
  type Labels = Parameters<typeof finishWords>[0];
  const prod = { solved: { label: "Closed" }, pending: { hidden: true }, closed: { hidden: true } };

  it("say solve when solved keeps its built-in name", () => {
    const cases: Labels[] = [undefined, { pending: { hidden: true } }, { solved: { label: "Solved" } }];
    for (const labels of cases) {
      const w = finishWords(labels);
      expect(w.verb).toBe("solve");
      expect(w.button()).toBe("Solve");
      expect(w.command()).toBe("Solve ticket");
      expect(w.toast(42)).toBe("Solved #42");
      expect(w.quick(42)).toBe("Solve #42");
      expect(w.tip()).toBe("Solve the focused ticket");
      expect(w.sendTip()).toBe("Send and solve");
      expect(w.listShortcut()).toBe("Solve focused ticket");
      expect(w.shortcut()).toBe("Solve");
    }
  });

  it("say close when the semantic finish status is labelled Closed", () => {
    for (const labels of [prod, { solved: { label: " closed " }, closed: { hidden: true } }] satisfies Labels[]) {
      const w = finishWords(labels);
      expect(w.verb).toBe("close");
      expect(w.button()).toBe("Close");
      expect(w.command()).toBe("Close ticket");
      expect(w.toast(42)).toBe("Closed #42");
      expect(w.quick(42)).toBe("Close #42");
      expect(w.tip()).toBe("Close the focused ticket");
      expect(w.sendTip()).toBe("Send and close");
      expect(w.listShortcut()).toBe("Close focused ticket");
      expect(w.shortcut()).toBe("Close");
    }
  });

  it("mark as the workspace's own finish label", () => {
    const w = finishWords({ solved: { label: "Done" }, closed: { hidden: true } });
    expect(w.verb).toBe("mark");
    expect(w.button()).toBe("Mark as Done");
    expect(w.toast(42)).toBe("Marked #42 as Done");
    expect(w.sendTip()).toBe("Send and mark as Done");
  });

  it("read an English label as closed's own name for a French agent", async () => {
    await loadAgentCatalogs("fr");
    await i18n.changeLanguage("fr");
    expect(finishVerb(prod)).toBe("close");
    expect(finishWords(prod).button()).toBe("Fermer");
    expect(finishWords(prod).toast(42)).toBe("#42 fermé");
    expect(finishWords(undefined).button()).toBe("Résoudre");
  });
});

describe("the workspace's own statuses", () => {
  const own: OwnStatus[] = [
    { id: "parts", state: "on_hold", name: "Waiting for parts", color: "purple", position: 1 },
    { id: "vendor", state: "on_hold", name: "With the vendor", color: "pink", position: 0 },
    { id: "eng", state: "in_progress", name: "With engineering", color: "indigo", position: 0 },
  ];
  const choices = statusChoices({ new: { label: "Inbox", color: "orange" } }, own);

  it("sit under the built-in status they count as, in their order", () => {
    expect(choices.map((c) => c.label)).toEqual(["Inbox", "In progress", "With engineering", "Pending", "On hold", "With the vendor", "Waiting for parts", "Solved", "Closed"]);
    expect(choices[0]).toMatchObject({ value: "new", state: "new", tone: "orange" });
    expect(choices[2]).toMatchObject({ value: "eng", state: "in_progress", tone: "indigo" });
  });

  it("are picked with the status they belong to, and left by picking a built-in one", () => {
    const patch = (value: string) => statusPatch(choices.find((c) => c.value === value)!);
    expect(patch("eng")).toEqual({ status: "open", progress: "in_progress", custom_status_id: "eng" });
    expect(patch("parts")).toEqual({ status: "on_hold", custom_status_id: "parts" });
    expect(patch("on_hold")).toEqual({ status: "on_hold", custom_status_id: null });
    expect(patch("new")).toEqual({ status: "open", progress: "new", custom_status_id: null });
  });

  it("come back on undo, and match filters by their state or their own id", () => {
    const t = ticket({ status: "on_hold", progress: null, custom_status: own[0] });
    expect(restoreStatus({ ...t, assignee: null })).toEqual({ status: "on_hold", custom_status_id: "parts", assignee_id: null });
    expect(restoreStatus({ ...t, assignee: { id: "sam", name: "Sam", email: "sam@example.com", avatar_url: null } })).toEqual({ status: "on_hold", custom_status_id: "parts" });
    expect(stateMatches(["on_hold"], t)).toBe(true);
    expect(stateMatches(["parts"], t)).toBe(true);
    expect(stateMatches(["vendor", "pending"], t)).toBe(false);
  });
});
