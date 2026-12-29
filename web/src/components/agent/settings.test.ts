import { describe, expect, it } from "vitest";
import { agentSettings, allHandoffs, handsOff, playgroundSettings } from "./settings";

describe("handoff rules", () => {
  it("hands off for every reason by default, with older servers too", () => {
    expect(agentSettings(null)).toMatchObject({
      widget_handoff_agent: true,
      widget_handoff_visitor_request: true,
      widget_handoff_needs_human: true,
      widget_max_replies: 20,
      widget_contact_hourly_limit: 5,
    });
    expect(handsOff(agentSettings(null), true)).toBe(true);
  });

  it("turns every reason off and back on at once, leaving the hourly limit alone", () => {
    const off = { ...agentSettings(null), ...allHandoffs(false) };
    expect(handsOff(off, true)).toBe(false);
    expect(off).toMatchObject({ widget_max_replies: 0, widget_contact_hourly_limit: 5 });
    expect({ ...off, ...allHandoffs(true) }).toEqual(agentSettings(null));
  });

  it("counts the check only where the instance runs it", () => {
    const only = { ...agentSettings(null), ...allHandoffs(false), widget_handoff_needs_human: true };
    expect(handsOff(only, true)).toBe(true);
    expect(handsOff(only, false)).toBe(false);
  });

  it("tries the unsaved rules in the playground, not what a trial has no use for", () => {
    const tried = playgroundSettings({ ai: { ...agentSettings(null), ...allHandoffs(false) } });
    expect(tried).toEqual({
      widget_model: "",
      widget_blocked_topics: [],
      widget_max_replies: 0,
      widget_handoff_agent: false,
      widget_handoff_visitor_request: false,
      widget_handoff_needs_human: false,
      widget_contact_hourly_limit: 5,
    });
  });
});
