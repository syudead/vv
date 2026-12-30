/** A fake server for the person page; each test file sets the state its flow needs. */
import { render } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { afterEach, beforeEach, vi } from "vitest";

import type { Person } from "../api/credits";
import { installFakeEventSource } from "../api/fakeEventSource";
import PersonEditPage from "../credits/person/edit/PersonEditPage";
import PersonPage from "../credits/person/PersonPage";
import { ToastProvider } from "../ui/Toast";
import { TooltipProvider } from "../ui/shadcn/tooltip";
import { video } from "./groupPage";

export function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

export function person(overrides: Partial<Person> = {}): Person {
  return {
    id: 7,
    name: "Aoi",
    provisional: false,
    names: [{ name: "Aoi" }],
    externalIds: [],
    profile: {},
    favorite: false,
    videoCount: 1,
    createdAt: "2026-01-01T00:00:00Z",
    ...overrides,
  };
}

export interface Sent {
  method: string;
  url: URL;
  body: BodyInit | null | undefined;
}

export const server = {
  person: null as Person | null,
  sent: [] as Sent[],
  /** The reason a face upload is refused with, or null to accept it. */
  imageRefusal: null as string | null,
  /** How many videos the person performs in. */
  videoCount: 1,
};

function respond(method: string, url: URL): Response {
  if (url.pathname === "/api/videos") {
    // The person performs in every served video and has no other role.
    const role = url.searchParams.get("personRole");
    const ids = Array.from({ length: server.videoCount }, (_, index) => index + 1);
    return role === null || role === "performer"
      ? jsonResponse({ items: ids.map((id) => video(id)), total: ids.length })
      : jsonResponse({ items: [], total: 0 });
  }
  if (server.person === null) {
    return jsonResponse({ code: "not_found", reason: "person_not_found" }, 404);
  }
  if (url.pathname === "/api/people/7" && method === "GET")
    return jsonResponse(server.person);
  if (url.pathname === "/api/people/7/image" && method === "PUT") {
    if (server.imageRefusal !== null) {
      return jsonResponse(
        { code: "invalid_request", reason: server.imageRefusal, message: "Refused" },
        400,
      );
    }
    server.person = { ...server.person, imageRevision: 3 };
    return jsonResponse(server.person);
  }
  if (url.pathname === "/api/favorites" && method === "PUT") {
    server.person = { ...server.person, favorite: true };
    return jsonResponse({ appliedVideos: 0, appliedGroups: 0, appliedSmartFolders: 0 });
  }
  return jsonResponse({ code: "not_found" }, 404);
}

class IdleIntersectionObserver {
  observe() {}
  disconnect() {}
}

export function installPersonServer() {
  beforeEach(() => {
    server.person = person();
    server.sent = [];
    server.imageRefusal = null;
    server.videoCount = 1;
    vi.stubGlobal(
      "fetch",
      vi.fn<typeof fetch>((input, init) => {
        const url = new URL(String(input), "http://localhost");
        const method = init?.method ?? "GET";
        server.sent.push({ method, url, body: init?.body });
        return Promise.resolve(respond(method, url));
      }),
    );
    vi.stubGlobal("IntersectionObserver", IdleIntersectionObserver);
    installFakeEventSource();
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });
}

function VideoScreen() {
  const location = useLocation();
  const autoplay = (location.state as { autoplay?: boolean } | null)?.autoplay === true;
  return (
    <p data-testid="video-screen">
      {`${location.pathname}${location.search}${autoplay ? " autoplay" : ""}`}
    </p>
  );
}

export function renderPage(path = "/people/7") {
  return render(
    <TooltipProvider>
      <ToastProvider>
        <MemoryRouter initialEntries={[path]}>
          <Routes>
            <Route path="/people/:id" element={<PersonPage />} />
            <Route path="/people/:id/edit" element={<PersonEditPage />} />
            <Route path="/videos/:id" element={<VideoScreen />} />
          </Routes>
        </MemoryRouter>
      </ToastProvider>
    </TooltipProvider>,
  );
}

export function sent(method: string, pathname: string): Sent[] {
  return server.sent.filter(
    (request) => request.method === method && request.url.pathname === pathname,
  );
}
