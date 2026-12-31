import { render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { describe, expect, it } from "vitest";

import type { Video } from "../../api/client";
import { TooltipProvider } from "../../ui/shadcn/tooltip";
import PeoplePanel from "./PeoplePanel";

const hanako = { id: 3, name: "山田 花子", provisional: false };
const unnamed = { id: 1042, name: "", provisional: true };

const video: Video = {
  id: 7,
  virtual: false,
  title: "a",
  sizeBytes: 1,
  addedAt: "2026-09-20T12:00:00Z",
  updatedAt: "2026-09-20T12:00:00Z",
  fileCreatedAt: "2026-09-20T12:00:00Z",
  fileModifiedAt: "2026-09-20T12:00:00Z",
  playable: true,
  probeState: "done",
  thumbnailState: "done",
  previewState: "done",
  durationMs: 60_000,
  workInfo: {
    dates: [],
    people: [
      { role: "performer", person: hanako, provisional: false },
      { role: "director", person: hanako, provisional: false },
      { role: "performer", person: unnamed, provisional: true },
    ],
    organizations: [],
    urls: [],
    externalIds: [],
  },
  tags: [],
  public: false,
};

function renderPanel(subject: Video) {
  return render(
    <MemoryRouter>
      <TooltipProvider>
        <PeoplePanel video={subject} />
      </TooltipProvider>
    </MemoryRouter>,
  );
}

describe("PeoplePanel", () => {
  it("クレジットされた人物は役割をまとめた1枚で、人物のページへのリンクになる", () => {
    renderPanel(video);
    const credits = screen.getByRole("region", { name: "Credits" });
    const tile = within(credits).getByRole("link", { name: /山田 花子/ });
    expect(tile.getAttribute("href")).toBe("/people/3");
    expect(tile.textContent).toContain("Performer · Director");
    expect(within(credits).getAllByRole("link")).toHaveLength(2);
  });

  it("名前の無い人物は #{id} と出す", () => {
    renderPanel(video);
    const credits = screen.getByRole("region", { name: "Credits" });
    const link = within(credits).getByRole("link", { name: /#1042/ });
    expect(link.getAttribute("href")).toBe("/people/1042");
  });
});
