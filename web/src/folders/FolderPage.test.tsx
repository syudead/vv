import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import {
  emitServerEvent,
  FakeEventSource,
  installFakeEventSource,
} from "../api/fakeEventSource";

import type {
  FolderListing,
  FolderSummary,
  RootFolder,
  RootFolderListing,
  Video,
  VideoPage,
} from "../api/client";
import {
  clearListSnapshot,
  saveListSnapshot,
  takeListSnapshot,
} from "../api/listSnapshot";
import { type Audience, AudienceProvider } from "../auth/audience";
import { enablePseudoLocale, expectCatalogTextOnly } from "../i18n/pseudo";
import { ScanProvider } from "../shell/ScanProvider";
import { settle } from "../testing/settle";
import { ToastProvider } from "../ui/Toast";
import { TooltipProvider } from "../ui/shadcn/tooltip";
import FolderCard from "./FolderCard";
import RootFolderCard from "./RootFolderCard";
import FolderPage from "./FolderPage";
import { folderKey } from "./folderPath";

function summary(extra: Partial<FolderSummary>): FolderSummary {
  return {
    rootId: 3,
    path: "",
    name: "movies",
    rootPath: "/a/movies",
    videoCount: 0,
    folderCount: 0,
    previews: [],
    ...extra,
  };
}

function rootFolder(extra: Partial<RootFolder>): RootFolder {
  return { rootId: 3, name: "movies", rootPath: "/a/movies", previews: [], ...extra };
}

function previews(count: number) {
  return Array.from({ length: count }, (_, index) => ({
    videoId: index + 1,
    thumbnailUrl: `/api/videos/${String(index + 1)}/thumbnail?v=x`,
  }));
}

function video(id: number, title: string, extra: Partial<Video> = {}): Video {
  return {
    id,
    virtual: false,
    title,
    public: false,
    sizeBytes: 1024,
    addedAt: "2026-09-01T00:00:00Z",
    updatedAt: "2026-09-01T00:00:00Z",
    fileCreatedAt: "2026-09-01T00:00:00Z",
    fileModifiedAt: "2026-09-01T00:00:00Z",
    playable: true,
    probeState: "done",
    thumbnailState: "done",
    previewState: "pending",
    tags: [],
    ...extra,
  };
}

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const roots: RootFolderListing = {
  folders: [
    rootFolder({ rootId: 3, rootPath: "/a/movies" }),
    rootFolder({ rootId: 7, rootPath: "/b/movies", previews: previews(1) }),
  ],
};

const folderA: FolderListing = {
  folder: summary({ path: "A", name: "A", videoCount: 1, folderCount: 1 }),
  folders: [
    summary({
      path: "A/B",
      name: "B",
      videoCount: 1,
      folderCount: 1,
      previews: previews(1),
    }),
  ],
};

const folderRoot: FolderListing = {
  folder: summary({ folderCount: 3 }),
  folders: [
    summary({ path: "five", name: "five", videoCount: 6, previews: previews(4) }),
    summary({ path: "only-deeper", name: "only-deeper", folderCount: 1 }),
    summary({ path: "100% #1 日本語", name: "100% #1 日本語", videoCount: 1 }),
  ],
};

function Player() {
  const navigate = useNavigate();
  return (
    <button type="button" onClick={() => void navigate(-1)}>
      戻る
    </button>
  );
}

function LocationProbe() {
  const location = useLocation();
  const navigate = useNavigate();
  return (
    <>
      <span data-testid="location">{`${location.pathname}${location.search}`}</span>
      <button type="button" onClick={() => void navigate(-1)}>
        テストで戻る
      </button>
    </>
  );
}

function LibraryProbe() {
  const location = useLocation();
  return (
    <span data-testid="library-location">{`${location.pathname}${location.search}`}</span>
  );
}

function renderFolders(initial: string, audience: Audience = "owner") {
  return render(
    <MemoryRouter initialEntries={[initial]}>
      <TooltipProvider>
        <ToastProvider>
          <AudienceProvider audience={audience}>
            <ScanProvider>
              <Routes>
                <Route
                  path="/folders/*"
                  element={
                    <>
                      <FolderPage />
                      <LocationProbe />
                    </>
                  }
                />
                <Route path="/videos/:id" element={<Player />} />
                <Route path="/" element={<LibraryProbe />} />
              </Routes>
            </ScanProvider>
          </AudienceProvider>
        </ToastProvider>
      </TooltipProvider>
    </MemoryRouter>,
  );
}

describe("FolderPage", () => {
  const fetchMock = vi.fn<typeof fetch>();
  const requests: string[] = [];

  beforeEach(() => {
    requests.length = 0;
    vi.stubGlobal("fetch", fetchMock);
    installFakeEventSource();
    vi.stubGlobal("scrollTo", vi.fn());
    vi.stubGlobal(
      "IntersectionObserver",
      class {
        observe() {}
        disconnect() {}
      },
    );
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      requests.push(url);
      if (url.startsWith("/api/scans/current")) return Promise.resolve(json({}, 404));
      if (url === "/api/media-folders") return Promise.resolve(json([{}]));
      if (url === "/api/folders") return Promise.resolve(json(roots));
      if (url === "/api/folders/3?path=A") return Promise.resolve(json(folderA));
      if (url === "/api/folders/3") return Promise.resolve(json(folderRoot));
      // A person the URL filters by; an unknown one is a deleted filter the page removes from the URL.
      if (url === "/api/people/2")
        return Promise.resolve(
          json({ id: 2, name: "Alice", aliases: [], externalIds: [], videoCount: 1 }),
        );
      if (url.startsWith("/api/folders/3/videos?")) {
        const params = new URL(url, "http://localhost").searchParams;
        if (params.get("path") !== "A")
          return Promise.resolve(json({ items: [], total: 0 }));
        if (params.get("query") === "京都") {
          const page: VideoPage = {
            items: [
              video(1, "x", { folder: { rootId: 3, path: "A" } }),
              video(2, "y", { folder: { rootId: 3, path: "A/B" } }),
            ],
            total: 2,
          };
          return Promise.resolve(json(page));
        }
        // Simulate a missing folder while listing still succeeds and descendant search returns 404.
        if (params.get("query") === "gone") {
          return Promise.resolve(
            json({ code: "not_found", message: "folder not found" }, 404),
          );
        }
        if (params.get("query") === "broken") {
          return Promise.resolve(json({ code: "internal", message: "broken" }, 500));
        }
        if (params.has("query")) return Promise.resolve(json({ items: [], total: 0 }));
        // Favorites by size hold no videos; this stands for a filter that matches none.
        if (params.get("favorite") === "true" && params.get("sort") === "sizeAsc") {
          return Promise.resolve(json({ items: [], total: 0 }));
        }
        const page: VideoPage = { items: [video(1, "x")], total: 1 };
        return Promise.resolve(json(page));
      }
      if (url.startsWith("/api/videos?")) {
        const params = new URL(url, "http://localhost").searchParams;
        if (params.get("query") === "京都") {
          const page: VideoPage = {
            items: [
              video(1, "x", { folder: { rootId: 3, path: "A" } }),
              video(2, "y", { folder: { rootId: 3, path: "A/B" } }),
              video(4, "z", { folder: { rootId: 7, path: "" } }),
            ],
            total: 3,
          };
          return Promise.resolve(json(page));
        }
        return Promise.resolve(json({ items: [], total: 0 }));
      }
      // Match the server when polling individual videos still being prepared.
      const single = /^\/api\/videos\/(\d+)$/.exec(url);
      if (single !== null) return Promise.resolve(json(video(Number(single[1]), "x")));
      return Promise.resolve(
        json({ code: "not_found", message: "folder not found" }, 404),
      );
    });
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    localStorage.clear();
    clearListSnapshot();
  });

  it("動画のカードにタグを出し、押すとそのタグで絞ったライブラリへ移る（issue 308）", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.startsWith("/api/scans/current")) return Promise.resolve(json({}, 404));
      if (url === "/api/folders/3?path=A") return Promise.resolve(json(folderA));
      const page: VideoPage = {
        items: [
          video(1, "x", {
            tags: [
              {
                kind: null,
                id: 5,
                name: "旅行",
                manual: true,
                fromFolder: false,
                tentative: false,
              },
            ],
          }),
        ],
        total: 1,
      };
      return Promise.resolve(json(page));
    });
    renderFolders("/folders/3/A");
    const tag = await screen.findByRole("button", { name: "Filter by 旅行" });
    await userEvent.setup().click(tag);
    expect(screen.getByTestId("library-location").textContent).toBe("/?tag=5");
  });

  it("ホバープレビューは同時に 1 件だけ再生する（issue 308）", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.startsWith("/api/scans/current")) return Promise.resolve(json({}, 404));
      if (url === "/api/folders/3?path=A") return Promise.resolve(json(folderA));
      const ready = { previewState: "done" as const };
      const page: VideoPage = {
        items: [
          video(1, "x", { ...ready, previewUrl: "/p/1" }),
          video(2, "y", { ...ready, previewUrl: "/p/2" }),
        ],
        total: 2,
      };
      return Promise.resolve(json(page));
    });
    const hover = async (title: string) => {
      const card = (await screen.findByRole("link", { name: title })).closest("article");
      if (card === null) throw new Error("card not found");
      fireEvent.pointerEnter(card, { pointerType: "mouse" });
      // The card starts its preview after a 400 ms hover.
      await act(() => vi.advanceTimersByTimeAsync(400));
    };
    vi.spyOn(HTMLMediaElement.prototype, "play").mockResolvedValue(undefined);
    vi.spyOn(HTMLMediaElement.prototype, "pause").mockReturnValue(undefined);
    vi.spyOn(HTMLMediaElement.prototype, "load").mockReturnValue(undefined);
    vi.useFakeTimers();
    try {
      renderFolders("/folders/3/A");
      await screen.findByRole("link", { name: "y" });
      await hover("x");
      expect(
        Array.from(document.querySelectorAll("video"), (v) => v.getAttribute("src")),
      ).toEqual(["/p/1"]);
      await hover("y");
      expect(
        Array.from(document.querySelectorAll("video"), (v) => v.getAttribute("src")),
      ).toEqual(["/p/2"]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("最上位に登録フォルダをパス付きで並べる", async () => {
    renderFolders("/folders");
    const a = await screen.findByRole("link", {
      name: "movies, /a/movies",
    });
    const b = screen.getByRole("link", { name: "movies, /b/movies" });
    // The root card shows its recent thumbnails, not counts.
    expect(b.querySelectorAll("img")).toHaveLength(1);
    expect(b.textContent).not.toMatch(/video|folder/);
    expect(a.getAttribute("href")).toBe("/folders/3");
    expect(b.getAttribute("href")).toBe("/folders/7");
    expect(screen.getByRole("heading", { level: 2 }).textContent).toBe("Media folders 2");
  });

  it("長い名前と登録パスを省略しても全体を確認でき、ゲストにパスを出さない", () => {
    const name = "長い日本語のフォルダ名 and a long English folder name";
    const rootPath = "/media/long/registered/path/to/long-folder";
    const folder = rootFolder({ name, rootPath });
    const { rerender } = render(
      <MemoryRouter>
        <RootFolderCard folder={folder} showPath />
      </MemoryRouter>,
    );
    const card = screen.getByRole("link", {
      name: `${name}, ${rootPath}`,
    });
    expect(card.querySelector("h3")?.getAttribute("title")).toBe(name);
    expect(card.querySelector("h3 span")?.className).toContain("line-clamp-2");
    expect(card.querySelector("p[dir=rtl]")?.getAttribute("title")).toBe(rootPath);
    expect(card.className).toContain("border-border");

    rerender(
      <MemoryRouter>
        <RootFolderCard folder={folder} showPath={false} />
      </MemoryRouter>,
    );
    expect(screen.getByRole("link", { name })).toBeDefined();
    expect(screen.queryByText(rootPath)).toBeNull();
  });

  it("所有者の空の登録ルートに理由と取り込み操作を示す", async () => {
    const original = fetchMock.getMockImplementation();
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url === "/api/folders/7") {
        return Promise.resolve(
          json({ folder: summary({ rootId: 7, rootPath: "/b/movies" }), folders: [] }),
        );
      }
      if (url.startsWith("/api/folders/7/videos?")) {
        return Promise.resolve(json({ items: [], total: 0 }));
      }
      return original!(input, init);
    });
    renderFolders("/folders/7");
    expect(
      await screen.findByRole("heading", { name: "The media folders are empty" }),
    ).toBeDefined();
    expect(
      screen.getByText("No videos or subfolders were found. Put files there, then scan."),
    ).toBeDefined();
    expect(screen.getByRole("link", { name: "Scan" }).getAttribute("href")).toBe(
      "/settings/scan#scan-status",
    );
  });

  it("登録フォルダが無ければ、設定の Library のページへの入口を出す", async () => {
    const original = fetchMock.getMockImplementation();
    fetchMock.mockImplementation((input, init) =>
      String(input) === "/api/folders"
        ? Promise.resolve(json({ folders: [] }))
        : original!(input, init),
    );
    renderFolders("/folders");
    expect(
      await screen.findByRole("heading", { name: "No folders to show" }),
    ).toBeDefined();
    expect(screen.getByRole("link", { name: "Open Settings" }).getAttribute("href")).toBe(
      "/settings/library",
    );
  });

  it("直下の子フォルダと直下の動画を、子フォルダを先にして出す", async () => {
    renderFolders("/folders/3/A");
    const child = await screen.findByRole("link", {
      name: "B, 1 video, 1 folder",
    });
    const movie = await screen.findByRole("link", { name: "x" });
    expect(child.getAttribute("href")).toBe("/folders/3/A/B");
    expect(movie.getAttribute("href")).toBe("/videos/1");
    expect(
      child.compareDocumentPosition(movie) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();

    const headings = screen
      .getAllByRole("heading", { level: 2 })
      .map((h) => h.textContent);
    expect(headings).toEqual(["Folders 1", "Videos 1"]);
  });

  it("所有者はフォルダの動画を選ぶと選択バーが出て、Escape で解け、ゲストには選択が無い", async () => {
    const user = userEvent.setup();
    const { unmount } = renderFolders("/folders/3/A");
    await user.click(await screen.findByRole("checkbox", { name: 'Select "x"' }));
    expect(screen.getByText("1 video selected")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Edit" })).toBeTruthy();
    await user.keyboard("{Escape}");
    expect(screen.queryByText("1 video selected")).toBeNull();
    unmount();

    renderFolders("/folders/3/A", "guest");
    await screen.findByRole("link", { name: "x" });
    expect(screen.queryByRole("checkbox")).toBeNull();
  });

  it("最上位の検索結果でも動画を選べ、Shift でチェックすると間の動画も選ぶ", async () => {
    const user = userEvent.setup();
    renderFolders("/folders?q=京都");
    await user.click(await screen.findByRole("checkbox", { name: 'Select "x"' }));
    await user.keyboard("{Shift>}");
    await user.click(screen.getByRole("checkbox", { name: 'Select "z"' }));
    await user.keyboard("{/Shift}");
    expect(screen.getByText("3 videos selected")).toBeTruthy();
    expect(
      screen.getByRole("checkbox", { name: 'Select "y"' }).getAttribute("aria-checked"),
    ).toBe("true");
  });

  it("リスト表示に切り替えると動画を表の行で出し、行のチェックでも選べる", async () => {
    const user = userEvent.setup();
    renderFolders("/folders/3/A");
    await screen.findByRole("link", { name: "x" });
    await user.click(screen.getByRole("button", { name: "View and sort" }));
    await user.click(
      within(screen.getByRole("dialog")).getByRole("radio", { name: "List" }),
    );
    await user.keyboard("{Escape}");

    const table = screen.getByRole("table");
    expect(screen.getAllByRole("link", { name: "x" })).toHaveLength(1);
    expect(within(table).getByRole("link", { name: "x" })).toBeTruthy();
    await user.click(within(table).getByRole("checkbox", { name: 'Select "x"' }));
    expect(screen.getByText("1 video selected")).toBeTruthy();
  });

  it("パンくずに現在地までの段を出し、現在地はリンクにしない", async () => {
    renderFolders("/folders/3/A");
    const nav = await screen.findByRole("navigation", { name: "Breadcrumbs" });
    await within(nav).findByRole("link", { name: "movies" });
    const links = within(nav)
      .getAllByRole("link")
      .map((link) => [link.textContent, link.getAttribute("href")]);
    expect(links).toEqual([
      ["Folders", "/folders"],
      ["movies", "/folders/3"],
    ]);
    const current = within(nav).getByText("A");
    expect(current.getAttribute("aria-current")).toBe("page");
    // Override upstream flex-wrap to keep the path on one line.
    const list = within(nav).getByRole("list");
    expect(list.className.split(" ")).toEqual(
      expect.arrayContaining(["flex-nowrap", "whitespace-nowrap"]),
    );
    expect(list.className.split(" ")).not.toContain("flex-wrap");
    expect(list.className.split(" ")).not.toContain("wrap-break-word");
  });

  it("プレビューは4件までで残りは続きの1枚にまとめ、サムネイルが無いフォルダは外形だけを描く", async () => {
    const { container } = renderFolders("/folders/3");
    await screen.findByRole("link", { name: "five, 6 videos, 0 folders" });
    const five = container.querySelector('[data-folder-path="five"]');
    const deeper = container.querySelector('[data-folder-path="only-deeper"]');
    expect(five?.querySelectorAll("[data-folder-preview]").length).toBe(4);
    expect(five?.querySelectorAll("img").length).toBe(4);
    expect(five?.querySelector("[data-folder-more]")?.textContent).toContain("2");
    expect(deeper?.querySelectorAll("img").length).toBe(0);
    expect(deeper?.textContent).toContain("0 videos");
  });

  it("フォルダの絵柄の上でマウスを横に動かすと、位置に応じたサムネイルを前に出す", () => {
    const folder = summary({
      path: "five",
      name: "five",
      videoCount: 4,
      previews: previews(4),
    });
    const { container } = render(
      <MemoryRouter>
        <FolderCard folder={folder} backTo="/folders" />
      </MemoryRouter>,
    );
    const art = container.querySelector<HTMLElement>(
      '[data-folder-path="five"] [data-folder-art]',
    );
    if (art === null) throw new Error("folder art not found");
    art.getBoundingClientRect = () => new DOMRect(100, 0, 200, 100);
    const front = () => art.querySelector("[data-folder-front]");

    fireEvent.pointerMove(art, { pointerType: "touch", clientX: 290 });
    expect(front()).toBeNull();

    fireEvent.pointerMove(art, { pointerType: "mouse", clientX: 110 });
    expect(art.querySelectorAll("[data-folder-front]").length).toBe(1);
    expect(front()?.querySelector("img")?.getAttribute("src")).toBe(
      "/api/videos/1/thumbnail?v=x",
    );
    // The promoted sheet shows the cover alone, without a play mark or title.
    expect(front()?.querySelector("svg")).toBeNull();

    fireEvent.pointerMove(art, { pointerType: "mouse", clientX: 290 });
    expect(front()?.querySelector("img")?.getAttribute("src")).toBe(
      "/api/videos/4/thumbnail?v=x",
    );

    fireEvent.pointerLeave(art);
    expect(front()).toBeNull();
  });

  it("1件だけのフォルダでも、マウスを乗せるとサムネイルを前に出す", () => {
    const one = summary({
      path: "one",
      name: "one",
      videoCount: 1,
      previews: previews(1),
    });
    const { container } = render(
      <MemoryRouter>
        <FolderCard folder={one} backTo="/folders" />
      </MemoryRouter>,
    );
    const art = container.querySelector<HTMLElement>("[data-folder-art]");
    if (art === null) throw new Error("folder art not found");
    art.getBoundingClientRect = () => new DOMRect(0, 0, 200, 100);
    fireEvent.pointerMove(art, { pointerType: "mouse", clientX: 150 });
    expect(art.querySelector("[data-folder-front]")).not.toBeNull();
  });

  it("前に出た1枚は、少し待ってからプレビュー動画を流し、外れると止める", async () => {
    vi.useFakeTimers();
    const play = vi
      .spyOn(HTMLMediaElement.prototype, "play")
      .mockResolvedValue(undefined);
    vi.spyOn(HTMLMediaElement.prototype, "pause").mockReturnValue(undefined);
    const load = vi.spyOn(HTMLMediaElement.prototype, "load").mockReturnValue(undefined);
    try {
      const folder = summary({
        path: "two",
        name: "two",
        videoCount: 2,
        previews: [
          {
            videoId: 1,
            thumbnailUrl: "/api/videos/1/thumbnail?v=x",
            previewUrl: "/api/videos/1/preview?v=x",
          },
          { videoId: 2, thumbnailUrl: "/api/videos/2/thumbnail?v=x" },
        ],
      });
      const { container } = render(
        <MemoryRouter>
          <FolderCard folder={folder} backTo="/folders" />
        </MemoryRouter>,
      );
      const art = container.querySelector<HTMLElement>("[data-folder-art]");
      if (art === null) throw new Error("folder art not found");
      art.getBoundingClientRect = () => new DOMRect(0, 0, 200, 100);
      const videos = () =>
        Array.from(art.querySelectorAll("video"), (video) => video.getAttribute("src"));

      fireEvent.pointerMove(art, { pointerType: "mouse", clientX: 10 });
      act(() => vi.advanceTimersByTime(300));
      expect(videos()).toEqual([]);
      act(() => vi.advanceTimersByTime(150));
      expect(videos()).toEqual(["/api/videos/1/preview?v=x"]);
      expect(art.querySelector("[data-folder-front] video")).not.toBeNull();
      expect(play).toHaveBeenCalled();

      fireEvent.pointerMove(art, { pointerType: "mouse", clientX: 190 });
      act(() => vi.advanceTimersByTime(500));
      expect(videos()).toEqual([]);
      expect(load).toHaveBeenCalled();

      fireEvent.pointerMove(art, { pointerType: "mouse", clientX: 10 });
      act(() => vi.advanceTimersByTime(500));
      expect(videos()).toHaveLength(1);
      fireEvent.pointerLeave(art);
      expect(videos()).toEqual([]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("再生を断られたら、読み込みを解いてサムネイルのまま前に出しておく", async () => {
    vi.useFakeTimers();
    let played: HTMLMediaElement | null = null;
    vi.spyOn(HTMLMediaElement.prototype, "play").mockImplementation(function (
      this: HTMLMediaElement,
    ) {
      played = this;
      return Promise.reject(new Error("denied"));
    });
    vi.spyOn(HTMLMediaElement.prototype, "pause").mockReturnValue(undefined);
    const load = vi.spyOn(HTMLMediaElement.prototype, "load").mockReturnValue(undefined);
    try {
      const folder = summary({
        path: "one",
        name: "one",
        videoCount: 1,
        previews: [
          {
            videoId: 1,
            thumbnailUrl: "/api/videos/1/thumbnail?v=x",
            previewUrl: "/api/videos/1/preview?v=x",
          },
        ],
      });
      const { container } = render(
        <MemoryRouter>
          <FolderCard folder={folder} backTo="/folders" />
        </MemoryRouter>,
      );
      const art = container.querySelector<HTMLElement>("[data-folder-art]");
      if (art === null) throw new Error("folder art not found");
      art.getBoundingClientRect = () => new DOMRect(0, 0, 200, 100);
      fireEvent.pointerMove(art, { pointerType: "mouse", clientX: 10 });
      await act(async () => {
        vi.advanceTimersByTime(450);
        await Promise.resolve();
      });
      const video = played as HTMLMediaElement | null;
      if (video === null) throw new Error("play was not called");
      expect(art.querySelector("video")).toBeNull();
      expect(video.hasAttribute("src")).toBe(false);
      expect(load).toHaveBeenCalled();
      expect(art.querySelector("[data-folder-front] img")).not.toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it("プレビュー動画が読めなければ、サムネイルのまま前に出しておく", () => {
    vi.useFakeTimers();
    vi.spyOn(HTMLMediaElement.prototype, "play").mockRejectedValue(new Error("nope"));
    vi.spyOn(HTMLMediaElement.prototype, "pause").mockReturnValue(undefined);
    vi.spyOn(HTMLMediaElement.prototype, "load").mockReturnValue(undefined);
    try {
      const folder = summary({
        path: "one",
        name: "one",
        videoCount: 1,
        previews: [
          {
            videoId: 1,
            thumbnailUrl: "/api/videos/1/thumbnail?v=x",
            previewUrl: "/api/videos/1/preview?v=x",
          },
        ],
      });
      const { container } = render(
        <MemoryRouter>
          <FolderCard folder={folder} backTo="/folders" />
        </MemoryRouter>,
      );
      const art = container.querySelector<HTMLElement>("[data-folder-art]");
      if (art === null) throw new Error("folder art not found");
      art.getBoundingClientRect = () => new DOMRect(0, 0, 200, 100);
      fireEvent.pointerMove(art, { pointerType: "mouse", clientX: 10 });
      act(() => vi.advanceTimersByTime(450));
      const video = art.querySelector("video");
      if (video === null) throw new Error("video not mounted");
      fireEvent.error(video);
      expect(art.querySelector("video")).toBeNull();
      expect(art.querySelector("[data-folder-front] img")).not.toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it("下見の位置がプレビューの件数を超えたら、下見をやめる", () => {
    const four = summary({
      path: "four",
      name: "four",
      videoCount: 4,
      previews: previews(4),
    });
    const { container, rerender } = render(
      <MemoryRouter>
        <FolderCard folder={four} backTo="/folders" />
      </MemoryRouter>,
    );
    const art = container.querySelector<HTMLElement>("[data-folder-art]");
    if (art === null) throw new Error("folder art not found");
    art.getBoundingClientRect = () => new DOMRect(0, 0, 200, 100);
    fireEvent.pointerMove(art, { pointerType: "mouse", clientX: 190 });
    expect(art.querySelector("[data-folder-front]")).not.toBeNull();

    rerender(
      <MemoryRouter>
        <FolderCard folder={{ ...four, previews: previews(2) }} backTo="/folders" />
      </MemoryRouter>,
    );
    expect(art.querySelector("[data-folder-front]")).toBeNull();
    expect(art.querySelectorAll("[data-folder-preview]").length).toBe(2);
  });

  it("特殊な文字を含む名前のフォルダへ、段を1回だけ符号化したリンクを張る", async () => {
    renderFolders("/folders/3");
    const link = await screen.findByRole("link", {
      name: "100% #1 日本語, 1 video, 0 folders",
    });
    expect(link.getAttribute("href")).toBe(
      `/folders/3/${encodeURIComponent("100% #1 日本語")}`,
    );
  });

  it("並び順を変えると動画だけを読み直し、子フォルダは読み直さない", async () => {
    const user = userEvent.setup();
    renderFolders("/folders/3/A");
    await screen.findByRole("link", { name: "x" });
    const before = requests.filter((url) => url === "/api/folders/3?path=A").length;

    await user.click(screen.getByRole("button", { name: "Sort by: Date added" }));
    await user.click(await screen.findByRole("menuitemradio", { name: "Title" }));

    await waitFor(() =>
      expect(requests.some((url) => url.includes("videos?path=A&sort=titleAsc"))).toBe(
        true,
      ),
    );
    expect(requests.filter((url) => url === "/api/folders/3?path=A").length).toBe(before);
    expect(screen.getByRole("link", { name: "B, 1 video, 1 folder" })).toBeDefined();
  });

  it("フォルダ画面でも「Date created」を選ぶと作成日の新しい順で動画を読む", async () => {
    const user = userEvent.setup();
    renderFolders("/folders/3/A");
    await screen.findByRole("link", { name: "x" });

    await user.click(screen.getByRole("button", { name: "Sort by: Date added" }));
    await user.click(await screen.findByRole("menuitemradio", { name: "Date created" }));

    await waitFor(() =>
      expect(requests.some((url) => url.includes("videos?path=A&sort=createdDesc"))).toBe(
        true,
      ),
    );
    expect(screen.getByRole("button", { name: "Sort by: Date created" })).toBeDefined();
  });

  it("フォルダ画面でも「Favorites only」と「Date favorited」が使え、URL に往復する（要件 11）", async () => {
    const user = userEvent.setup();
    renderFolders("/folders/3/A");
    await screen.findByRole("link", { name: "x" });

    await user.click(screen.getByRole("button", { name: "Filter" }));
    const filter = await screen.findByRole("dialog");
    await user.click(within(filter).getByRole("checkbox", { name: "Favorites only" }));
    await user.click(within(filter).getByRole("button", { name: "Apply" }));
    expect(screen.getByTestId("location").textContent).toBe(
      "/folders/3/A?fav=1&sort=addedDesc",
    );
    await waitFor(() =>
      expect(
        requests.some((url) =>
          url.includes("videos?path=A&favorite=true&sort=addedDesc"),
        ),
      ).toBe(true),
    );
    expect(screen.getByRole("button", { name: "Filter (1 applied)" })).toBeDefined();
    expect(screen.queryByRole("dialog")).toBeNull();

    await user.click(screen.getByRole("button", { name: "Sort by: Date added" }));
    await user.click(
      await screen.findByRole("menuitemradio", { name: "Date favorited" }),
    );
    expect(screen.getByTestId("location").textContent).toBe(
      "/folders/3/A?fav=1&sort=favoritedDesc",
    );
    await waitFor(() =>
      expect(
        requests.some((url) =>
          url.includes("videos?path=A&favorite=true&sort=favoritedDesc"),
        ),
      ).toBe(true),
    );
    expect(JSON.parse(localStorage.getItem("vv.view.v2") ?? "{}")).toMatchObject({
      sort: "favoritedDesc",
    });

    await user.click(
      screen.getByRole("button", {
        name: "Descending (newest first). Press for ascending",
      }),
    );
    await waitFor(() =>
      expect(
        requests.some((url) =>
          url.includes("videos?path=A&favorite=true&sort=favoritedAsc"),
        ),
      ).toBe(true),
    );
  });

  it("fav=1 のフォルダから動画を開いて戻ると fav=1 の控えで復元し、絞らないフォルダでは使わない", async () => {
    const user = userEvent.setup();
    renderFolders("/folders/3/A?fav=1&sort=addedDesc");
    await user.click(await screen.findByRole("link", { name: "x" }));
    const folder = folderKey({ rootId: 3, path: "A" });
    expect(
      takeListSnapshot({ query: "", favorite: true, sort: "addedDesc", folder }),
    ).toBeDefined();
    expect(
      takeListSnapshot({ query: "", favorite: false, sort: "addedDesc", folder }),
    ).toBeUndefined();
    await user.click(await screen.findByRole("button", { name: "戻る" }));
    expect(await screen.findByRole("link", { name: "x" })).toBeDefined();
    expect(
      requests.filter((url) => url.startsWith("/api/folders/3/videos?")).length,
    ).toBe(1);
  });

  it("見つからないフォルダでは空の格子ではなく案内と最上位への導線を出す", async () => {
    renderFolders("/folders/3/missing");
    expect(await screen.findByText("This folder wasn't found")).toBeDefined();
    const back = screen.getByRole("link", { name: "Go to all folders" });
    expect(back.getAttribute("href")).toBe("/folders");
    const headings = screen
      .getAllByRole("heading", { level: 2 })
      .map((h) => h.textContent);
    expect(headings).toEqual(["This folder wasn't found"]);
  });

  it("解釈できない URL も見つからない扱いにする", async () => {
    renderFolders("/folders/abc");
    expect(await screen.findByText("This folder wasn't found")).toBeDefined();
  });

  it("再生画面から戻ると控えから復元し、子フォルダも動画も読み直さない", async () => {
    const user = userEvent.setup();
    renderFolders("/folders/3/A");
    await user.click(await screen.findByRole("link", { name: "x" }));
    await user.click(await screen.findByRole("button", { name: "戻る" }));

    expect(await screen.findByRole("link", { name: "x" })).toBeDefined();
    expect(screen.getByRole("link", { name: "B, 1 video, 1 folder" })).toBeDefined();
    expect(requests.filter((url) => url === "/api/folders/3?path=A").length).toBe(1);
    expect(
      requests.filter((url) => url.startsWith("/api/folders/3/videos?")).length,
    ).toBe(1);
  });

  it("別のフォルダの控えでは復元しない", async () => {
    const user = userEvent.setup();
    renderFolders("/folders/3/A");
    // Cache A before opening B; B must fetch independently.
    await user.click(await screen.findByRole("link", { name: "B, 1 video, 1 folder" }));
    await screen.findByText("This folder wasn't found");
    expect(requests.filter((url) => url === "/api/folders/3?path=A%2FB").length).toBe(1);
  });

  it("取り込み後の読み直しが終わる前に動画を開いても、古い子フォルダを控えに残さない", async () => {
    const user = userEvent.setup();
    let listingCalls = 0;
    const base = fetchMock.getMockImplementation();
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url.startsWith("/api/scans/current")) {
        requests.push(url);
        return Promise.resolve(
          json({
            id: 9,
            state: "running",
            total: 1,
            completed: 0,
            failed: 0,
          }),
        );
      }
      if (url === "/api/folders/3?path=A") {
        listingCalls += 1;
        // Hold only the post-import child-folder refresh.
        if (listingCalls === 2) {
          requests.push(url);
          return new Promise<Response>(() => {});
        }
      }
      return base!(input, init);
    });
    renderFolders("/folders/3/A");
    await screen.findByRole("link", { name: "x" });
    await emitServerEvent("scan", {
      id: 9,
      state: "done",
      total: 1,
      completed: 1,
      failed: 0,
    });
    await waitFor(() => expect(listingCalls).toBe(2));

    await user.click(await screen.findByRole("link", { name: "x" }));
    await user.click(await screen.findByRole("button", { name: "戻る" }));

    await waitFor(() => expect(listingCalls).toBe(3));
  }, 10_000);

  it("最上位でも取り込みが終わると登録フォルダを読み直す", async () => {
    const base = fetchMock.getMockImplementation();
    fetchMock.mockImplementation((input, init) => {
      if (String(input).startsWith("/api/scans/current")) {
        requests.push(String(input));
        return Promise.resolve(
          json({
            id: 9,
            state: "running",
            total: 1,
            completed: 0,
            failed: 0,
          }),
        );
      }
      return base!(input, init);
    });
    renderFolders("/folders");
    await screen.findByRole("link", {
      name: "movies, /a/movies",
    });
    expect(requests.filter((url) => url === "/api/folders").length).toBe(1);

    await emitServerEvent("scan", {
      id: 9,
      state: "done",
      total: 1,
      completed: 1,
      failed: 0,
    });
    await waitFor(() =>
      expect(requests.filter((url) => url === "/api/folders").length).toBe(2),
    );
  }, 10_000);

  it("取り込みが終わると子フォルダと動画を読み直す", async () => {
    const base = fetchMock.getMockImplementation();
    fetchMock.mockImplementation((input, init) => {
      if (String(input).startsWith("/api/scans/current")) {
        requests.push(String(input));
        return Promise.resolve(
          json({
            id: 9,
            state: "running",
            total: 1,
            completed: 0,
            failed: 0,
          }),
        );
      }
      return base!(input, init);
    });
    renderFolders("/folders/3/A");
    await screen.findByRole("link", { name: "x" });
    expect(requests.filter((url) => url === "/api/folders/3?path=A").length).toBe(1);

    await emitServerEvent("scan", {
      id: 9,
      state: "done",
      total: 1,
      completed: 1,
      failed: 0,
    });
    await waitFor(() =>
      expect(requests.filter((url) => url === "/api/folders/3?path=A").length).toBe(2),
    );
    await waitFor(() =>
      expect(
        requests.filter((url) => url.startsWith("/api/folders/3/videos?")).length,
      ).toBe(2),
    );
  }, 10_000);

  it("URL の q・fav をそのまま送り、q があるときだけ scope=subtree にする", async () => {
    renderFolders("/folders/3/A?q=京都&fav=1");
    await waitFor(() =>
      expect(
        requests.some(
          (url) =>
            url.startsWith("/api/folders/3/videos?path=A&scope=subtree") &&
            url.includes("query=%E4%BA%AC%E9%83%BD") &&
            url.includes("favorite=true"),
        ),
      ).toBe(true),
    );

    requests.length = 0;
    renderFolders("/folders/3/A?fav=1");
    await waitFor(() =>
      expect(
        requests.some(
          (url) =>
            url.startsWith("/api/folders/3/videos?path=A&favorite=true") &&
            !url.includes("scope=") &&
            !url.includes("query="),
        ),
      ).toBe(true),
    );
  });

  it("URL のタグと人物で動画を絞り、お気に入りに切り替えても絞り込みを URL に残す", async () => {
    const user = userEvent.setup();
    renderFolders("/folders/3/A?tag=1&person=2");
    await screen.findByRole("link", { name: "x" });
    // The person chip has resolved, so a lost person below is not a pending lookup.
    await screen.findByText("Alice");
    const sent = requests.find((url) => url.startsWith("/api/folders/3/videos?path=A"));
    const params = new URL(sent ?? "", "http://localhost").searchParams;
    expect(params.getAll("tag")).toEqual(["1"]);
    expect(params.get("person")).toBe("2");

    await user.click(screen.getByRole("button", { name: /^Filter/ }));
    await user.click(screen.getByRole("checkbox", { name: "Favorites only" }));
    await user.click(screen.getByRole("button", { name: "Apply" }));
    await waitFor(() =>
      expect(screen.getByTestId("location").textContent).toContain("fav=1"),
    );
    const location = screen.getByTestId("location").textContent ?? "";
    expect(location).toContain("tag=1");
    expect(location).toContain("person=2");
  });

  it("タグの絞り込みだけを外しても一覧の先頭へ戻る", async () => {
    const user = userEvent.setup();
    renderFolders("/folders/3/A?tag=1");
    await screen.findByRole("link", { name: "x" });
    const scrollTo = vi.mocked(window.scrollTo);
    scrollTo.mockClear();

    await user.click(screen.getByRole("button", { name: /^Filter/ }));
    await user.click(screen.getByRole("button", { name: "Clear filters" }));
    await waitFor(() =>
      expect(screen.getByTestId("location").textContent).not.toContain("tag="),
    );
    expect(scrollTo).toHaveBeenCalledWith({ top: 0, behavior: "auto" });
  });

  it("配下の検索結果をリスト表示にしても、行に置き場所を出す", async () => {
    const user = userEvent.setup();
    renderFolders("/folders/3/A?q=京都");
    await screen.findByRole("link", { name: /^y/ });
    await user.click(screen.getByRole("button", { name: "View and sort" }));
    await user.click(
      within(screen.getByRole("dialog")).getByRole("radio", { name: "List" }),
    );
    await user.keyboard("{Escape}");

    const row = within(screen.getByRole("table")).getByRole("link", { name: /^y/ });
    expect(row.getAttribute("aria-label")).not.toBe("y");
    expect(row.closest("td")?.textContent).toContain("B");
  });

  it("検索語があると子フォルダを出さず、配下の検索結果に置き場所を添える。消すと元に戻る", async () => {
    const user = userEvent.setup();
    renderFolders("/folders/3/A?q=京都");

    const x = await screen.findByRole("link", { name: "x, This folder" });
    const y = await screen.findByRole("link", { name: "y, B" });
    expect(x).toBeDefined();
    expect(y).toBeDefined();
    expect(screen.queryByRole("link", { name: /^B, / })).toBeNull();
    expect(
      screen.getByRole("heading", { level: 2, name: "Search results" }),
    ).toBeDefined();
    const status = screen.getByText("2 videos");
    expect(status.textContent).toBe("2 videos");
    expect(status.classList.contains("sr-only")).toBe(false);
    expect(screen.getByRole("navigation", { name: "Breadcrumbs" }).textContent).toContain(
      "— searching inside",
    );

    await user.click(screen.getByRole("button", { name: "Clear search" }));
    expect(await screen.findByRole("link", { name: "x" })).toBeDefined();
    expect(screen.getByRole("link", { name: "B, 1 video, 1 folder" })).toBeDefined();
  });

  it("検索欄は入力や離れただけでは検索せず、Enter で検索する", async () => {
    const user = userEvent.setup();
    renderFolders("/folders/3/A");
    await screen.findByRole("link", { name: "x" });

    const box = screen.getByRole("combobox", { name: "Search in A" });
    await user.type(box, "京都");
    await user.tab();
    expect(screen.getByTestId("location").textContent).toBe("/folders/3/A");

    await user.type(box, "{Enter}");
    expect(screen.getByTestId("location").textContent).toBe(
      `/folders/3/A?q=${encodeURIComponent("京都")}&sort=addedDesc`,
    );
  });

  it("検索中にフォルダが無くなると、一致なしではなく見つからない案内を出す", async () => {
    renderFolders("/folders/3/A?q=gone");
    expect(await screen.findByText("This folder wasn't found")).toBeDefined();
    expect(screen.queryByText("No videos match these conditions")).toBeNull();
  });

  it("404 の後に条件を変えて取得に失敗したら、見つからない案内ではなく再試行を出す", async () => {
    const user = userEvent.setup();
    renderFolders("/folders/3/A?q=gone");
    await screen.findByText("This folder wasn't found");
    const box = screen.getByRole("combobox");
    await user.clear(box);
    await user.type(box, "broken{Enter}");
    expect(await screen.findByText("Couldn't load the list")).toBeDefined();
    expect(screen.queryByText("This folder wasn't found")).toBeNull();
    expect(screen.queryByRole("status")).toBeNull();
  });

  it("フォルダ検索の再試行中は読み込み表示へ戻す", async () => {
    const base = fetchMock.getMockImplementation();
    let attempts = 0;
    let resolveRetry: ((response: Response) => void) | undefined;
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url.startsWith("/api/folders/3/videos?")) {
        const params = new URL(url, "http://localhost").searchParams;
        if (params.get("query") === "broken") {
          attempts++;
          if (attempts === 1) {
            return Promise.resolve(json({ code: "internal", message: "broken" }, 500));
          }
          return new Promise<Response>((resolve) => {
            resolveRetry = resolve;
          });
        }
      }
      return base!(input, init);
    });
    const user = userEvent.setup();
    renderFolders("/folders/3/A?q=broken");
    expect(await screen.findByText("Couldn't load the list")).toBeDefined();

    await user.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(resolveRetry).toBeDefined());
    expect(screen.getAllByRole("status").map((status) => status.textContent)).toContain(
      "Loading…",
    );
    expect(screen.queryByText("Couldn't load the list")).toBeNull();

    await act(async () => {
      resolveRetry?.(
        json({
          items: [video(1, "x", { folder: { rootId: 3, path: "A" } })],
          total: 1,
        } satisfies VideoPage),
      );
    });
    expect(await screen.findByRole("link", { name: "x, This folder" })).toBeDefined();
  });

  it("最上位検索の再試行中は読み込み表示へ戻す", async () => {
    const base = fetchMock.getMockImplementation();
    let attempts = 0;
    let resolveRetry: ((response: Response) => void) | undefined;
    fetchMock.mockImplementation((input, init) => {
      if (String(input) === "/api/folders") {
        attempts++;
        if (attempts === 1) {
          return Promise.resolve(json({ code: "internal", message: "broken" }, 500));
        }
        return new Promise<Response>((resolve) => {
          resolveRetry = resolve;
        });
      }
      return base!(input, init);
    });
    const user = userEvent.setup();
    renderFolders("/folders?q=京都");
    expect(await screen.findByText("Couldn't load the list")).toBeDefined();
    expect(screen.queryByRole("link", { name: /^x/ })).toBeNull();
    expect(screen.queryByRole("status")).toBeNull();

    await user.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(resolveRetry).toBeDefined());
    expect(screen.getAllByRole("status").map((status) => status.textContent)).toContain(
      "Loading…",
    );
    expect(screen.queryByText("Couldn't load the list")).toBeNull();

    await act(async () => {
      resolveRetry?.(json(roots));
    });
    expect(await screen.findByRole("link", { name: "x, movies/A" })).toBeDefined();
  });

  it("最上位の検索で動画と登録フォルダ一覧の両方が失敗したら、1度の再試行で両方を取り直す", async () => {
    const base = fetchMock.getMockImplementation();
    let fail = true;
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (fail && (url === "/api/folders" || url.startsWith("/api/videos?"))) {
        return Promise.resolve(json({ code: "internal", message: "broken" }, 500));
      }
      return base!(input, init);
    });
    const user = userEvent.setup();
    renderFolders("/folders?q=京都");
    expect(await screen.findByText("Couldn't load the list")).toBeDefined();
    fail = false;
    await user.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByRole("link", { name: "x, movies/A" })).toBeDefined();
  });

  it("最上位の検索はライブラリ全体を対象にし、置き場所を登録フォルダ名から作る", async () => {
    renderFolders("/folders?q=京都");
    const x = await screen.findByRole("link", { name: "x, movies/A" });
    const y = await screen.findByRole("link", { name: "y, movies/A/B" });
    const z = await screen.findByRole("link", { name: "z, movies" });
    expect(x).toBeDefined();
    expect(y).toBeDefined();
    expect(z).toBeDefined();
    expect(requests.some((url) => url.startsWith("/api/videos?query="))).toBe(true);
    expect(
      (screen.getByRole("button", { name: "Filter" }) as HTMLButtonElement).disabled,
    ).toBe(false);
    expect(
      (screen.getByRole("button", { name: "Sort by: Date added" }) as HTMLButtonElement)
        .disabled,
    ).toBe(false);
  });

  // Only the library groups videos; folder and root search results remain individual videos.
  it("フォルダの一覧と最上位の検索結果は、グループにまとめず1本ずつ出す", async () => {
    renderFolders("/folders?q=京都");
    expect(await screen.findByRole("link", { name: "x, movies/A" })).toBeDefined();
    expect(screen.getByRole("link", { name: "y, movies/A/B" })).toBeDefined();
    cleanup();

    renderFolders("/folders/3/A");
    expect(await screen.findByRole("link", { name: "x" })).toBeDefined();
    expect(requests.some((url) => url.startsWith("/api/folders/3/videos?"))).toBe(true);
    expect(requests.some((url) => url.startsWith("/api/library"))).toBe(false);
    expect(document.querySelector("[data-group-root]")).toBeNull();
  });

  it("並び順の向きを切り替えられる", async () => {
    const user = userEvent.setup();
    renderFolders("/folders/3/A?sort=titleDesc");
    await screen.findByRole("link", { name: "x" });
    expect(screen.getByRole("button", { name: "Sort by: Title" })).toBeDefined();

    await user.click(
      screen.getByRole("button", { name: "Descending. Press for ascending" }),
    );
    await waitFor(() =>
      expect(requests.some((url) => url.includes("sort=titleAsc"))).toBe(true),
    );
  });

  it("絞り込みだけでは子フォルダのカードが残り、Nは絞った後のtotalになる", async () => {
    renderFolders("/folders/3/A?fav=1");
    const b = await screen.findByRole("link", {
      name: "B, 1 video, 1 folder",
    });
    expect(b).toBeDefined();
    expect(screen.getByRole("heading", { level: 2, name: /^Videos/ }).textContent).toBe(
      "Videos 1",
    );
    expect(screen.getByRole("link", { name: "x" })).toBeDefined();
  });

  it("絞り込みだけで一致が無いと、子フォルダの下に簡潔な一致なしを出す", async () => {
    renderFolders("/folders/3/A?fav=1&sort=sizeAsc");
    await screen.findByRole("link", { name: "B, 1 video, 1 folder" });
    expect(
      screen.getByRole("heading", { name: "No videos match these conditions" }),
    ).toBeDefined();
    expect(screen.queryByText(/中のフォルダも探すには/)).toBeNull();
    expect(screen.queryByText("Favorites only")).toBeNull();
    expect(screen.queryByText("Aの直下")).toBeNull();
    expect(screen.queryByRole("button", { name: "Clear filters" })).toBeNull();
  });

  it("検索の一致なしでは検索語や範囲や解除操作を重ねない", async () => {
    renderFolders("/folders/3/A?q=zzz-no-such-video");
    await screen.findByRole("heading", { name: "No videos match these conditions" });
    expect(screen.queryByText("検索語「zzz-no-such-video」")).toBeNull();
    expect(screen.queryByText("Aとその中")).toBeNull();
    expect(screen.queryByRole("button", { name: "Clear filters" })).toBeNull();
    expect(screen.queryByRole("link", { name: /^B, / })).toBeNull();
  });

  it("sort=random と seed を URL のまま使う", async () => {
    renderFolders("/folders/3/A?sort=random&seed=42");
    await screen.findByRole("link", { name: "x" });
    expect(screen.getByRole("button", { name: "Shuffle" })).toBeDefined();
    await waitFor(() =>
      expect(
        requests.some((url) => url.includes("sort=random") && url.includes("seed=42")),
      ).toBe(true),
    );
  });

  it("並べ直すは新しい seed で履歴を1つ増やし、戻ると前の seed に戻る", async () => {
    const user = userEvent.setup();
    renderFolders("/folders/3/A?sort=random&seed=7");
    await screen.findByRole("link", { name: "x" });

    await user.click(screen.getByRole("button", { name: "Shuffle" }));
    await waitFor(() =>
      expect(screen.getByTestId("location").textContent).not.toBe(
        "/folders/3/A?sort=random&seed=7",
      ),
    );
    const seed = new URLSearchParams(
      screen.getByTestId("location").textContent?.split("?")[1] ?? "",
    ).get("seed");
    expect(seed).not.toBe("7");
    await waitFor(() =>
      expect(requests.some((url) => url.includes(`seed=${seed ?? ""}`))).toBe(true),
    );

    await user.click(screen.getByRole("button", { name: "テストで戻る" }));
    expect(screen.getByTestId("location").textContent).toBe(
      "/folders/3/A?sort=random&seed=7",
    );
  });

  it("/ でフォルダの検索欄にフォーカスする", async () => {
    const user = userEvent.setup();
    renderFolders("/folders/3/A");
    await screen.findByRole("link", { name: "x" });
    const box = screen.getByRole("combobox", { name: "Search in A" });
    expect(document.activeElement).not.toBe(box);

    await user.keyboard("/");
    expect(document.activeElement).toBe(box);
  });

  it("最上位で検索語が空のときは、表示と並び順のまとめの中でも並べ替え・向きを無効にする", async () => {
    const user = userEvent.setup();
    renderFolders("/folders");
    await screen.findAllByRole("link", { name: /^movies, / });

    await user.click(screen.getByRole("button", { name: "View and sort" }));
    // jsdom does not propagate fieldset disabled to descendants, so assert the fieldset itself.
    const group = await screen.findByRole("group", { name: "Sort by" });
    expect((group as HTMLFieldSetElement).disabled).toBe(true);
    expect(
      (screen.getByRole("button", { name: "Filter" }) as HTMLButtonElement).disabled,
    ).toBe(true);
    expect(
      (screen.getByRole("button", { name: "Sort by: Date added" }) as HTMLButtonElement)
        .disabled,
    ).toBe(true);
  });
  describe("ゲスト", () => {
    function withoutRootPath<T extends { rootPath?: string }>({
      rootPath: _,
      ...rest
    }: T) {
      return rest;
    }

    function guestResponses(extra?: (url: string) => Response | undefined) {
      fetchMock.mockImplementation((input) => {
        const url = String(input);
        requests.push(url);
        const custom = extra?.(url);
        if (custom !== undefined) return Promise.resolve(custom);
        if (url === "/api/folders") {
          return Promise.resolve(json({ folders: roots.folders.map(withoutRootPath) }));
        }
        if (url === "/api/folders/3?path=A") {
          return Promise.resolve(
            json({
              folder: withoutRootPath(folderA.folder),
              folders: folderA.folders.map(withoutRootPath),
            }),
          );
        }
        if (url === "/api/folders/3") {
          return Promise.resolve(
            json({
              folder: withoutRootPath(folderRoot.folder),
              folders: folderRoot.folders.map(withoutRootPath),
            }),
          );
        }
        if (url.startsWith("/api/folders/3/videos?")) {
          return Promise.resolve(json({ items: [video(1, "x")], total: 1 }));
        }
        return Promise.resolve(json({ code: "unauthorized", message: "x" }, 401));
      });
    }

    it("最上位の登録フォルダにパスを添えず、所有者だけの API も /api/events も開かない", async () => {
      guestResponses();
      const { container } = renderFolders("/folders", "guest");
      expect(await screen.findAllByRole("link", { name: "movies" })).toHaveLength(2);
      expect(container.textContent).not.toContain("/a/movies");
      expect(requests).toEqual(["/api/folders"]);
      expect(FakeEventSource.instances).toHaveLength(0);
    });

    it("公開の動画が無ければ、設定でなくログインへの入口を出す", async () => {
      guestResponses((url) =>
        url === "/api/folders" ? json({ folders: [] }) : undefined,
      );
      renderFolders("/folders", "guest");
      expect(await screen.findByText("No videos are public")).toBeDefined();
      expect(screen.queryByRole("link", { name: "Open Settings" })).toBeNull();
      expect(screen.getByRole("link", { name: "Sign in" }).getAttribute("href")).toBe(
        "/login?next=%2Ffolders",
      );
    });

    it("子フォルダのパンくずの登録フォルダの段を、登録フォルダの name から作る", async () => {
      guestResponses();
      renderFolders("/folders/3/A", "guest");
      const nav = await screen.findByRole("navigation", { name: "Breadcrumbs" });
      const root = await within(nav).findByRole("link", { name: "movies" });
      expect(root.getAttribute("href")).toBe("/folders/3");
      expect(root.getAttribute("title")).toBe("movies");
      expect(requests).toContain("/api/folders/3");
    });

    it("登録フォルダの name を読めなければ、その段を骨組みのまま残さずに省く", async () => {
      guestResponses((url) =>
        url === "/api/folders/3"
          ? json({ code: "not_found", message: "not found" }, 404)
          : undefined,
      );
      renderFolders("/folders/3/A", "guest");
      const nav = await screen.findByRole("navigation", { name: "Breadcrumbs" });
      await waitFor(() => expect(requests).toContain("/api/folders/3"));
      await waitFor(() =>
        expect(
          within(nav)
            .getAllByRole("link")
            .map((link) => link.textContent),
        ).toEqual(["Folders"]),
      );
      expect(within(nav).getByText("A").getAttribute("aria-current")).toBe("page");
    });

    it("絞り込みのボタンを出さず、URL に残った fav=1 と favorited* は既定に丸めて要求し、URL も直す", async () => {
      guestResponses();
      const user = userEvent.setup();
      renderFolders("/folders/3/A?fav=1&sort=favoritedDesc", "guest");
      await screen.findByRole("link", { name: "x" });
      const videoRequests = requests
        .filter((url) => url.startsWith("/api/folders/3/videos?"))
        .map((url) => new URL(url, "http://localhost").searchParams);
      expect(videoRequests.length).toBeGreaterThan(0);
      for (const params of videoRequests) {
        expect(params.has("favorite")).toBe(false);
        expect(params.get("sort")).toBe("addedDesc");
      }
      await waitFor(() =>
        expect(screen.getByTestId("location").textContent).toBe(
          "/folders/3/A?sort=addedDesc",
        ),
      );

      expect(screen.queryByRole("button", { name: /^Filter/ })).toBeNull();
      await user.click(screen.getByRole("button", { name: /^Sort by:/ }));
      const menu = await screen.findByRole("menu");
      expect(within(menu).getAllByRole("menuitemradio")).toHaveLength(7);
      expect(within(menu).queryByText("Date favorited")).toBeNull();
    });

    it("URL に残った廃止の watch と最近再生した順は既定に丸めて要求し、URL も直す", async () => {
      guestResponses();
      renderFolders("/folders/3/A?watch=watched&sort=playedAsc", "guest");
      await screen.findByRole("link", { name: "x" });
      const videoRequests = requests
        .filter((url) => url.startsWith("/api/folders/3/videos?"))
        .map((url) => new URL(url, "http://localhost").searchParams);
      expect(videoRequests.length).toBeGreaterThan(0);
      for (const params of videoRequests) {
        expect(params.get("watch") ?? "all").toBe("all");
        expect(params.get("sort")).toBe("addedDesc");
      }
      await waitFor(() =>
        expect(screen.getByTestId("location").textContent).toBe(
          "/folders/3/A?sort=addedDesc",
        ),
      );
    });
  });
  describe("まとめ方のメニュー", () => {
    const series: FolderListing = {
      folder: summary({
        path: "series",
        name: "series",
        videoCount: 2,
        grouping: { mode: "auto", groupId: 7 },
      }),
      folders: [],
    };
    const rootWithVideos: FolderListing = {
      folder: summary({
        videoCount: 1,
        grouping: { mode: "auto" },
      }),
      folders: [],
    };
    const writes: { method: string; url: string; body: unknown }[] = [];

    function respond(
      grouping: (method: string, url: string) => Response,
      readGroup: () => Response = () => groupDetail("series"),
    ) {
      writes.length = 0;
      fetchMock.mockImplementation((input, init) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        requests.push(url);
        if (url.startsWith("/api/scans/current")) return Promise.resolve(json({}, 404));
        if (method === "GET" && /^\/api\/groups\/\d+$/.test(url)) {
          return Promise.resolve(readGroup());
        }
        if (url.includes("/grouping") || url.startsWith("/api/groups/")) {
          writes.push({
            method,
            url,
            body: typeof init?.body === "string" ? JSON.parse(init.body) : undefined,
          });
          return Promise.resolve(grouping(method, url));
        }
        if (url === "/api/folders/3?path=series") return Promise.resolve(json(series));
        if (url === "/api/folders/3") return Promise.resolve(json(rootWithVideos));
        if (url.startsWith("/api/folders/3/videos?")) {
          return Promise.resolve(
            json({ items: [video(1, "ep01"), video(2, "ep02")], total: 2 }),
          );
        }
        if (url === "/api/tags") return Promise.resolve(json([]));
        return Promise.resolve(json({ code: "not_found", message: "x" }, 404));
      });
    }

    function groupDetail(name: string) {
      return json({ group: { id: 7, name }, trail: [], items: [] });
    }

    function holdLibrarySnapshot() {
      saveListSnapshot(
        { query: "" },
        {
          items: [{ kind: "video", video: video(1, "ep01") }],
          total: 1,
          hasMore: false,
          scrollY: 0,
        },
      );
      expect(takeListSnapshot({ query: "" })).toBeDefined();
    }

    function trigger(grouped: boolean) {
      return screen.findByRole("button", {
        name: `Grouping in the library: ${grouped ? "shown as 1 item" : "shown one by one"}. Open the menu`,
      });
    }

    it("「動画 N」の行に今のまとめ方を出し、ラジオで PUT を送って応答で文言を変え、ライブラリの控えを捨てる（受け入れ条件 3・4・5）", async () => {
      respond(() => json({ mode: "ungroup" }));
      const user = userEvent.setup();
      renderFolders("/folders/3/series");
      const button = await trigger(true);
      expect(button.textContent).toBe("1 item in the library");
      expect(button.closest("section")?.querySelector("h2")?.textContent).toBe(
        "Videos 2",
      );
      const listingReads = requests.filter(
        (url) => url === "/api/folders/3?path=series",
      ).length;
      const videoReads = requests.filter((url) =>
        url.startsWith("/api/folders/3/videos?"),
      ).length;
      holdLibrarySnapshot();

      await user.click(button);
      const menu = await screen.findByRole("menu");
      expect(within(menu).getByText("Grouping in the library")).toBeDefined();
      expect(
        within(menu)
          .getAllByRole("menuitemradio")
          .map((item) => [item.textContent, item.getAttribute("aria-checked")]),
      ).toEqual([
        ["Automatic", "true"],
        ["Don't group", "false"],
        ["Group this folder's videos", "false"],
      ]);
      expect(
        within(menu).getByRole("menuitem", { name: "Turn the group into a tag…" }),
      ).toBeDefined();
      await user.click(within(menu).getByRole("menuitemradio", { name: "Don't group" }));

      expect((await trigger(false)).textContent).toBe("One by one in the library");
      expect(writes).toEqual([
        {
          method: "PUT",
          url: "/api/folders/3/grouping?path=series",
          body: { mode: "ungroup" },
        },
      ]);
      expect(takeListSnapshot({ query: "" })).toBeUndefined();
      expect(requests.filter((url) => url === "/api/folders/3?path=series").length).toBe(
        listingReads,
      );
      expect(
        requests.filter((url) => url.startsWith("/api/folders/3/videos?")).length,
      ).toBe(videoReads);
      await user.click(await trigger(false));
      expect(
        within(await screen.findByRole("menu")).queryByRole("menuitem", {
          name: "Turn the group into a tag…",
        }),
      ).toBeNull();
    });

    it("同じ値を選び直しても送る", async () => {
      respond(() => json({ mode: "auto", groupId: 7 }));
      const user = userEvent.setup();
      renderFolders("/folders/3/series");
      await user.click(await trigger(true));
      await user.click(await screen.findByRole("menuitemradio", { name: "Automatic" }));
      await waitFor(() =>
        expect(writes).toEqual([
          {
            method: "PUT",
            url: "/api/folders/3/grouping?path=series",
            body: { mode: "auto" },
          },
        ]),
      );
    });

    it("グループをタグに変えると、確かめてから送り、トーストで伝え、動画の一覧を読み直し、ライブラリの控えを捨てる", async () => {
      respond(() => json({ tag: { id: 5, name: "series" }, created: true }));
      const user = userEvent.setup();
      renderFolders("/folders/3/series");
      await user.click(await trigger(true));
      const videoReads = requests.filter((url) =>
        url.startsWith("/api/folders/3/videos?"),
      ).length;
      holdLibrarySnapshot();
      await user.click(
        await screen.findByRole("menuitem", { name: "Turn the group into a tag…" }),
      );

      const dialog = await screen.findByRole("alertdialog", {
        name: 'Turn "series" into a tag?',
      });
      expect(
        within(dialog).getByText(
          'The tag "series" is added to every video in the group, and the group is dissolved.',
        ),
      ).toBeDefined();
      expect(writes).toEqual([]);
      await user.click(within(dialog).getByRole("button", { name: "Turn into a tag" }));

      expect(
        await screen.findByText('Created the tag "series" and dissolved the group'),
      ).toBeDefined();
      expect(writes.map(({ method, url }) => [method, url])).toEqual([
        ["POST", "/api/groups/7/tag"],
      ]);
      expect((await trigger(false)).textContent).toBe("One by one in the library");
      await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
      await waitFor(() =>
        expect(
          requests.filter((url) => url.startsWith("/api/folders/3/videos?")).length,
        ).toBe(videoReads + 1),
      );
      expect(takeListSnapshot({ query: "" })).toBeUndefined();
    });

    it("タグ化の後、元の位置が続きのページにあれば、そこに届くまで読んでスクロールの位置を戻す", async () => {
      const pageHeight = 3000;
      let loadedPages = 0;
      respond(() => json({ tag: { id: 5, name: "series" }, created: true }));
      const base = fetchMock.getMockImplementation();
      fetchMock.mockImplementation((input, init) => {
        const url = String(input);
        if (!url.startsWith("/api/folders/3/videos?")) return base!(input, init);
        requests.push(url);
        const cursor = new URL(url, "http://localhost").searchParams.get("cursor");
        const index = cursor === null ? 0 : Number(cursor);
        loadedPages = index + 1;
        const page: VideoPage = {
          items: [
            video(index * 2 + 1, `ep${String(index)}a`),
            video(index * 2 + 2, `ep${String(index)}b`),
          ],
          total: 8,
          ...(index < 3 ? { nextCursor: String(index + 1) } : {}),
        };
        return Promise.resolve(json(page));
      });
      const scrollTo = vi.fn();
      vi.stubGlobal("scrollTo", scrollTo);
      Object.defineProperty(document.documentElement, "scrollHeight", {
        configurable: true,
        get: () => loadedPages * pageHeight,
      });
      Object.defineProperty(window, "scrollY", { configurable: true, value: 7000 });
      try {
        const user = userEvent.setup();
        renderFolders("/folders/3/series");
        await user.click(await trigger(true));
        await user.click(
          await screen.findByRole("menuitem", { name: "Turn the group into a tag…" }),
        );
        await user.click(await screen.findByRole("button", { name: "Turn into a tag" }));
        // The third page reaches 7000px (3 × 3000 - 768); do not fetch a fourth.
        await waitFor(() => expect(loadedPages).toBe(3));
        await waitFor(() =>
          expect(scrollTo).toHaveBeenLastCalledWith({ top: 7000, behavior: "auto" }),
        );
        // Let the next frame's realigning scroll and any read it would start land before asserting none came.
        await act(
          () => new Promise<void>((resolve) => requestAnimationFrame(() => resolve())),
        );
        await settle();
        expect(loadedPages).toBe(3);
      } finally {
        Reflect.deleteProperty(document.documentElement, "scrollHeight");
        Reflect.deleteProperty(window, "scrollY");
      }
    });

    it("タグ化の失敗は窓の中に出し、窓を開いたままにする", async () => {
      respond(() => json({ code: "invalid_request", message: "invalid tag name" }, 400));
      const user = userEvent.setup();
      renderFolders("/folders/3/series");
      await user.click(await trigger(true));
      await user.click(
        await screen.findByRole("menuitem", { name: "Turn the group into a tag…" }),
      );
      const dialog = await screen.findByRole("alertdialog");
      await user.click(within(dialog).getByRole("button", { name: "Turn into a tag" }));
      expect(
        await within(dialog).findByText(/^Couldn't turn the group into a tag: /),
      ).toBeDefined();
      expect(screen.getByRole("alertdialog")).toBe(dialog);
      await waitFor(() =>
        expect(
          (
            within(dialog).getByRole("button", {
              name: "Turn into a tag",
            }) as HTMLButtonElement
          ).disabled,
        ).toBe(false),
      );
    });

    it("窓からの 404（途中で解散された）は窓を閉じ、フォルダの grouping を読み直す", async () => {
      respond(() => json({ code: "not_found", message: "x" }, 404));
      const user = userEvent.setup();
      renderFolders("/folders/3/series");
      await user.click(await trigger(true));
      const listingReads = requests.filter(
        (url) => url === "/api/folders/3?path=series",
      ).length;
      await user.click(
        await screen.findByRole("menuitem", { name: "Turn the group into a tag…" }),
      );
      const submit = await screen.findByRole("button", { name: "Turn into a tag" });
      holdLibrarySnapshot();
      await user.click(submit);
      await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
      await waitFor(() =>
        expect(
          requests.filter((url) => url === "/api/folders/3?path=series").length,
        ).toBe(listingReads + 1),
      );
      expect(takeListSnapshot({ query: "" })).toBeUndefined();
    });

    it("窓には改名した後の今のグループの名前を出す", async () => {
      respond(
        () => json({ tag: { id: 5, name: "Favorites" }, created: true }),
        () => groupDetail("Favorites"),
      );
      const user = userEvent.setup();
      renderFolders("/folders/3/series");
      await user.click(await trigger(true));
      await user.click(
        await screen.findByRole("menuitem", { name: "Turn the group into a tag…" }),
      );
      const dialog = await screen.findByRole("alertdialog", {
        name: 'Turn "Favorites" into a tag?',
      });
      expect(requests).toContain("/api/groups/7");
      await user.click(within(dialog).getByRole("button", { name: "Turn into a tag" }));
      expect(
        await screen.findByText('Created the tag "Favorites" and dissolved the group'),
      ).toBeDefined();
    });

    it("窓を開く前の読み出しが 404 なら窓を開かず、フォルダの grouping を読み直して控えを捨てる", async () => {
      respond(
        () => json({}),
        () => json({ code: "not_found", message: "x" }, 404),
      );
      const user = userEvent.setup();
      renderFolders("/folders/3/series");
      await user.click(await trigger(true));
      const listingReads = requests.filter(
        (url) => url === "/api/folders/3?path=series",
      ).length;
      holdLibrarySnapshot();
      await user.click(
        await screen.findByRole("menuitem", { name: "Turn the group into a tag…" }),
      );
      await waitFor(() =>
        expect(
          requests.filter((url) => url === "/api/folders/3?path=series").length,
        ).toBe(listingReads + 1),
      );
      expect(screen.queryByRole("alertdialog")).toBeNull();
      expect(writes).toEqual([]);
      expect(takeListSnapshot({ query: "" })).toBeUndefined();
    });

    it("404 は「このフォルダは見つかりません」、ほかは「変更できませんでした」", async () => {
      let status = 404;
      respond(() => json({ code: "x", message: "x" }, status));
      const user = userEvent.setup();
      renderFolders("/folders/3/series");
      await user.click(await trigger(true));
      await user.click(await screen.findByRole("menuitemradio", { name: "Don't group" }));
      expect(await screen.findByText("This folder wasn't found")).toBeDefined();
      status = 500;
      await user.click(await trigger(true));
      await user.click(await screen.findByRole("menuitemradio", { name: "Don't group" }));
      expect(await screen.findByText("Couldn't make the change")).toBeDefined();
    });

    it("登録フォルダそのものの画面にも出し、送るときは path を省く", async () => {
      respond(() => json({ mode: "groupDirect", groupId: 9 }));
      const user = userEvent.setup();
      renderFolders("/folders/3");
      await user.click(await trigger(false));
      await user.click(
        await screen.findByRole("menuitemradio", { name: "Group this folder's videos" }),
      );
      expect(await trigger(true)).toBeDefined();
      expect(writes.map(({ url }) => url)).toEqual(["/api/folders/3/grouping"]);
      await user.click(await trigger(true));
      expect(
        await screen.findByRole("menuitem", { name: "Turn the group into a tag…" }),
      ).toBeDefined();
    });

    it("検索結果と最上位には出さない", async () => {
      respond(() => json({}));
      renderFolders("/folders/3/series?q=ep");
      await screen.findAllByRole("status");
      await waitFor(() =>
        expect(requests.some((url) => url.includes("query=ep"))).toBe(true),
      );
      expect(
        screen.queryByRole("button", { name: /Grouping in the library/ }),
      ).toBeNull();
    });

    it("ゲストの応答には grouping が無いので、引き金を出さない", async () => {
      fetchMock.mockImplementation((input) => {
        const url = String(input);
        requests.push(url);
        if (url === "/api/folders/3?path=series") {
          const { grouping: _, rootPath: __, ...folder } = series.folder;
          return Promise.resolve(json({ folder, folders: [] }));
        }
        if (url === "/api/folders/3") {
          const { grouping: _, rootPath: __, ...folder } = rootWithVideos.folder;
          return Promise.resolve(json({ folder, folders: [] }));
        }
        if (url.startsWith("/api/folders/3/videos?")) {
          return Promise.resolve(json({ items: [video(1, "ep01")], total: 1 }));
        }
        return Promise.resolve(json({ code: "unauthorized", message: "x" }, 401));
      });
      renderFolders("/folders/3/series", "guest");
      await screen.findByRole("link", { name: /ep01/ });
      expect(
        screen.getAllByRole("heading", { level: 2 }).map((h) => h.textContent),
      ).toContain("Videos 1");
      expect(screen.queryByRole("button", { name: /Grouping/ })).toBeNull();
    });
  });
});

describe("FolderPage の英語の画面", () => {
  const fetchMock = vi.fn<typeof fetch>();
  let route: (url: string, method: string) => Promise<Response> | undefined;

  const japanese: FolderListing = {
    folder: summary({
      path: "旅行",
      name: "旅行",
      videoCount: 2,
      folderCount: 1,
      grouping: { mode: "auto", groupId: 7 },
    }),
    folders: [
      summary({
        path: "旅行/京都",
        name: "京都",
        videoCount: 1,
        folderCount: 0,
        previews: previews(1),
      }),
    ],
  };
  const userData = [
    "movies",
    "/a/movies",
    "/b/movies",
    "旅行",
    "京都",
    "京都の寺",
    "奈良",
  ];

  function renderPage(initial: string, audience: Audience = "owner") {
    return render(
      <MemoryRouter initialEntries={[initial]}>
        <TooltipProvider>
          <ToastProvider>
            <AudienceProvider audience={audience}>
              <ScanProvider>
                <Routes>
                  <Route path="/folders/*" element={<FolderPage />} />
                </Routes>
              </ScanProvider>
            </AudienceProvider>
          </ToastProvider>
        </TooltipProvider>
      </MemoryRouter>,
    );
  }

  beforeEach(() => {
    vi.stubGlobal("fetch", fetchMock);
    installFakeEventSource();
    vi.stubGlobal("scrollTo", vi.fn());
    vi.stubGlobal(
      "IntersectionObserver",
      class {
        observe() {}
        disconnect() {}
      },
    );
    route = (url) => {
      if (url === "/api/folders") return Promise.resolve(json(roots));
      if (
        url === "/api/folders/3?path=%E6%97%85%E8%A1%8C" ||
        url === "/api/folders/3?path=旅行"
      )
        return Promise.resolve(json(japanese));
      if (url.startsWith("/api/folders/3/videos?")) {
        const params = new URL(url, "http://localhost").searchParams;
        if (params.has("query")) {
          return Promise.resolve(
            json({
              items: [
                video(1, "京都の寺", { folder: { rootId: 3, path: "旅行/京都" } }),
                video(2, "奈良", { folder: { rootId: 3, path: "旅行" } }),
              ],
              total: 2,
            }),
          );
        }
        return Promise.resolve(
          json({ items: [video(1, "京都の寺"), video(2, "奈良")], total: 2 }),
        );
      }
      if (url.startsWith("/api/videos?")) {
        return Promise.resolve(
          json({
            items: [video(1, "京都の寺", { folder: { rootId: 3, path: "旅行/京都" } })],
            total: 1,
          }),
        );
      }
      return undefined;
    };
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      if (url.startsWith("/api/scans/current")) return Promise.resolve(json({}, 404));
      if (url === "/api/media-folders") return Promise.resolve(json([{}]));
      return (
        route(url, method) ??
        Promise.resolve(json({ code: "not_found", message: "not found" }, 404))
      );
    });
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    localStorage.clear();
    clearListSnapshot();
  });

  it("日本語の名前のフォルダと動画を元の名前のまま出し、件数は単数・複数を分ける", async () => {
    renderPage(`/folders/3/${encodeURIComponent("旅行")}`);
    expect(
      await screen.findByRole("link", { name: "京都, 1 video, 0 folders" }),
    ).toBeDefined();
    expect(await screen.findByRole("link", { name: "京都の寺" })).toBeDefined();
    expect(screen.getByRole("heading", { level: 1 }).textContent).toBe("旅行");
    expect(
      screen.getAllByRole("heading", { level: 2 }).map((h) => h.textContent),
    ).toEqual(["Folders 1", "Videos 2"]);
    expect(screen.getByRole("combobox", { name: "Search in 旅行" })).toBeDefined();
  });

  it("疑似ロケールで、最上位・フォルダ・まとめ方のメニューの文言がカタログから出る", async () => {
    enablePseudoLocale();
    const user = userEvent.setup();
    const top = renderPage("/folders");
    await screen.findAllByRole("link", { name: /movies/ });
    expectCatalogTextOnly(document.body, userData);
    top.unmount();

    renderPage(`/folders/3/${encodeURIComponent("旅行")}`);
    await screen.findByRole("link", { name: /京都の寺/ });
    await screen.findByRole("link", { name: /京都.*folder/ });
    expectCatalogTextOnly(document.body, userData);

    await user.click(screen.getByRole("button", { name: /Grouping in the library/ }));
    await screen.findByRole("menu");
    expectCatalogTextOnly(document.body, userData);
    await user.keyboard("{Escape}");

    await user.click(screen.getByRole("button", { name: /View and sort/ }));
    await screen.findByRole("dialog");
    expectCatalogTextOnly(document.body, userData);
  });

  it("疑似ロケールで、フォルダ内と最上位の検索結果の文言がカタログから出る", async () => {
    enablePseudoLocale();
    const inside = renderPage(`/folders/3/${encodeURIComponent("旅行")}?q=寺`);
    await screen.findByRole("link", { name: /京都の寺/ });
    expectCatalogTextOnly(document.body, [
      ...userData,
      "寺",
      "movies/旅行/京都",
      "/a/movies/旅行/京都",
    ]);
    inside.unmount();

    renderPage("/folders?q=寺");
    await screen.findByRole("link", { name: /京都の寺/ });
    expectCatalogTextOnly(document.body, [
      ...userData,
      "寺",
      "movies/旅行/京都",
      "/a/movies/旅行/京都",
    ]);
  });

  it("疑似ロケールで、空・登録なし・ゲストの空・見つからない・読み込み中・失敗の文言がカタログから出る", async () => {
    enablePseudoLocale();
    const base = route;

    route = (url, method) =>
      url.startsWith("/api/folders/3/videos?")
        ? Promise.resolve(json({ items: [], total: 0 }))
        : url === "/api/folders/3?path=A"
          ? Promise.resolve(
              json({ folder: summary({ path: "A", name: "A" }), folders: [] }),
            )
          : base(url, method);
    let view = renderPage("/folders/3/A");
    await screen.findByRole("heading", { name: /No videos in this folder yet/ });
    expectCatalogTextOnly(document.body, [...userData, "A"]);
    view.unmount();

    route = (url, method) =>
      url === "/api/folders" ? Promise.resolve(json({ folders: [] })) : base(url, method);
    view = renderPage("/folders");
    await screen.findByRole("heading", { name: /No folders to show/ });
    expectCatalogTextOnly(document.body);
    view.unmount();

    view = renderPage("/folders", "guest");
    await screen.findByRole("heading", { name: /No videos are public/ });
    expectCatalogTextOnly(document.body);
    view.unmount();

    route = base;
    view = renderPage("/folders/3/nowhere");
    await screen.findByRole("heading", { name: /This folder wasn't found/ });
    expectCatalogTextOnly(document.body, [...userData, "nowhere"]);
    view.unmount();

    route = (url, method) =>
      url === "/api/folders" ? new Promise<Response>(() => undefined) : base(url, method);
    view = renderPage("/folders");
    await screen.findByRole("heading", { level: 1 });
    expectCatalogTextOnly(document.body);
    view.unmount();

    route = (url, method) =>
      url === "/api/folders"
        ? Promise.resolve(json({ code: "internal", message: "internal error" }, 500))
        : base(url, method);
    renderPage("/folders");
    await screen.findByRole("heading", { name: /Couldn't load the list/ });
    expect(screen.getByText(/Something went wrong on the server/)).toBeDefined();
    expectCatalogTextOnly(document.body);
  });
});
