import { describe, expect, it } from "vitest";
import { agentSettings, picturesInEffect } from "./settings";

describe("pictures", () => {
  it("defaults to seeing pictures", () => {
    expect(agentSettings(null).widget_images).toBe("vision");
    expect(agentSettings({ widget_images: "off" } as never).widget_images).toBe("off");
  });

  it("steps down to what the model and the instance offer", () => {
    const all = { vision: true, ocr: true };
    expect(picturesInEffect("vision", all)).toBe("vision");
    expect(picturesInEffect("vision", { vision: false, ocr: true })).toBe("ocr");
    expect(picturesInEffect("vision", { vision: false, ocr: false })).toBe("off");
    expect(picturesInEffect("ocr", { vision: true, ocr: false })).toBe("off");
    expect(picturesInEffect("off", all)).toBe("off");
    // An older server that does not say keeps the choice.
    expect(picturesInEffect("ocr", undefined)).toBe("ocr");
  });
});
