import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import type { Video } from "../api/client";
import { FolderOffMark } from "./FolderOffMark";

describe("FolderOffMark", () => {
  afterEach(() => cleanup());

  it("marks only a video whose folder is off", () => {
    render(<FolderOffMark video={{ id: 1, folderOff: true } as Video} />);
    expect(screen.getByText("Folder off")).toBeDefined();
    cleanup();

    const { container } = render(<FolderOffMark video={{ id: 1 } as Video} />);
    expect(container.textContent).toBe("");
  });
});
