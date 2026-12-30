import { describe, expect, it } from "vitest";

import { fitBox } from "./fitBox";

describe("fitBox", () => {
  it("箱は比率を保って、全体が見えるいちばん大きな大きさに収める", () => {
    expect(fitBox(1600, 600, 2)).toEqual({ width: 1200, height: 600 });
    expect(fitBox(320, 600, 16 / 9)).toEqual({ width: 320, height: 180 });
    expect(fitBox(0, 600, 16 / 9)).toEqual({ width: 0, height: 0 });
  });
});
