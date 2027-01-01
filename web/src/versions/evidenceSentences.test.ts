import { describe, expect, it } from "vitest";

import type { VersionJudgeEvidence } from "../api/client";
import { evidenceSentences } from "./evidenceSentences";

function evidence(extra: Partial<VersionJudgeEvidence>): VersionJudgeEvidence {
  return { rule: "frames_differ", compared: 40, differing: 6, ...extra };
}

describe("evidenceSentences", () => {
  it("ルールで同じと決めた組は、違ったコマの数を書く", () => {
    expect(
      evidenceSentences(evidence({ rule: "frames_match", differing: 1 }), undefined),
    ).toEqual([
      "1 of 40 frames compared by time differ, no two in a row and within the 5% allowed, so they were judged the same video.",
    ]);
  });

  it("比べられなかった組は、版の違いかコマ不足かを書き分ける", () => {
    expect(
      evidenceSentences(
        evidence({ rule: "incomparable", compared: 0, versionMismatch: true }),
        undefined,
      )[0],
    ).toContain("different versions of vv");
    expect(
      evidenceSentences(evidence({ rule: "incomparable", compared: 2 }), undefined),
    ).toEqual([
      "Only 2 frames could be compared by time, fewer than the 3 needed, often because the picture is flat or dark.",
    ]);
  });

  it("散らばった違いだけの組は、コマを示して持ち主に任せると書く", () => {
    expect(
      evidenceSentences(
        evidence({ frames: [{ aMs: 0, bMs: 0, distance: 20 }] }),
        undefined,
      ),
    ).toEqual([
      "6 of 40 frames compared by time differ here and there, more than the 5% allowed.",
      "1 pair of those frames is below.",
      "The frames alone can't tell whether these are different videos, so the pair is left to you.",
    ]);
  });

  it("コマが違っても動画の情報で同じと決めた組は、任せるとは書かない", () => {
    expect(evidenceSentences(evidence({ byProperties: true }), undefined)).toEqual([
      "6 of 40 frames compared by time differ here and there, more than the 5% allowed.",
      "The video information below settled this: titled chapters at the same times or an equal recording time decide on their own.",
    ]);
  });

  it("前の版で AI が答えた組は、その答えを残す", () => {
    expect(
      evidenceSentences(
        evidence({ frames: [{ aMs: 0, bMs: 0, distance: 20 }] }),
        0.55,
      )[2],
    ).toContain("It answered 55%.");
  });

  it("同じと判定しても、違うと記録した組とぶつかったときはその理由を足す", () => {
    const sentences = evidenceSentences(
      evidence({ rule: "frames_match", differing: 0, conflict: true }),
      undefined,
    );
    expect(sentences).toHaveLength(2);
    expect(sentences[1]).toContain("already marked different");
  });
});
