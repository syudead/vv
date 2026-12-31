import { type ReactNode, type RefObject, useEffect, useRef, useState } from "react";
import { useLocation, useNavigate } from "react-router";

import type { Video } from "../../api/client";
import type { DetailMark } from "../../api/useVideoDetail";
import { formatNumber, t, type UiText } from "../../i18n";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../../ui/shadcn/tabs";
import type { ThumbnailCapture } from "../playerLayers";
import {
  ThumbnailUploadDialog,
  UploadPreviewDialog,
  useThumbnailUpload,
} from "../thumbnailUpload/UploadEntry";
import type { VirtualThumbnail } from "../virtualVideo/useVirtualThumbnail";
import VirtualThumbnailPanel from "../virtualVideo/VirtualThumbnailPanel";
import WorkInfo from "../WorkInfo";
import FileMediaPanel from "./FileMediaPanel";
import OverviewPanel from "./OverviewPanel";
import PeoplePanel from "./PeoplePanel";
import ThumbnailPanel from "./ThumbnailPanel";
import { useThumbnailPosition } from "./useThumbnailPosition";
import VersionsPanel, { type VersionsNavigation } from "./VersionsPanel";
import {
  availableTabs,
  creditedPeopleCount,
  hasTabParam,
  nextTab,
  searchShowsTab,
  searchWithTab,
  tabFromSearch,
  type VideoTab,
} from "./videoTabs";

export interface VideoPageTabsProps {
  video: Video;
  owner: boolean;
  /** Supplied only for owners while the player is visible. */
  capture: ThumbnailCapture | undefined;
  onChanged: (video: Video, mark: DetailMark) => void;
  onStale: () => void;
  /** Suspend page shortcuts while the thumbnail preview is open. */
  onEditingChange: (open: boolean) => void;
  state: VideoTabState;
  versions: {
    navigation: VersionsNavigation;
    /** Replace the page's video after its own version is removed. */
    onReplace: (video: Video, mark: DetailMark) => void;
  };
  /** A virtual video's upload, shared with its media frame; idle for a file video. */
  thumbnail: VirtualThumbnail;
}

/**
 * The tab memory of the page: the selected tab, kept while each video response has it and otherwise
 * Overview. It lives above the loading state, so it survives the moment between two videos.
 *
 * The address's `tab` mirrors the selection, replaced in place, so leaving the page and coming
 * back reopens the tab. A navigation whose address has a `tab` selects it, or Overview for an
 * unknown name; one without, such as a link to another video, keeps the remembered tab and writes
 * it into the address.
 */
export function useVideoTabState(video: Video | undefined, owner: boolean) {
  const location = useLocation();
  const navigate = useNavigate();
  const addressTab = tabFromSearch(location.search);
  const [selected, setSelected] = useState<VideoTab>(addressTab ?? "overview");
  const [locationKey, setLocationKey] = useState(location.key);
  const [checked, setChecked] = useState<Video | undefined>(undefined);
  let next = selected;
  if (locationKey !== location.key) {
    setLocationKey(location.key);
    if (hasTabParam(location.search)) next = addressTab ?? "overview";
  }
  if (video !== undefined && checked !== video) {
    setChecked(video);
    next = nextTab(next, availableTabs(video, owner));
  }
  if (next !== selected) setSelected(next);

  const { pathname, search, hash, state } = location;
  useEffect(() => {
    if (searchShowsTab(search, selected)) return;
    void navigate(
      { pathname, search: searchWithTab(search, selected), hash },
      { replace: true, state: state as unknown, preventScrollReset: true },
    );
  }, [hash, navigate, pathname, search, selected, state]);

  return { selected, select: setSelected };
}

export type VideoTabState = ReturnType<typeof useVideoTabState>;

/**
 * Operations that outlive a tab switch: the thumbnail sends and the upload preview. The panels that
 * start them receive them as props; the dialog renders here. A virtual video's upload and failure line are the page's, so the media frame shares them.
 */
function useOperations({
  video,
  onChanged,
  onStale,
  onEditingChange,
  thumbnail: virtualThumbnail,
}: Omit<VideoPageTabsProps, "owner" | "state" | "versions">) {
  const [ownFailure, setFailure] = useState<UiText | null>(null);
  const [videoId, setVideoId] = useState(video.id);
  if (videoId !== video.id) {
    setVideoId(video.id);
    setFailure(null);
  }
  const virtual = virtualThumbnail.video !== undefined;
  const report = virtual ? virtualThumbnail.report : setFailure;
  const failure = virtual ? virtualThumbnail.failure : ownFailure;
  const thumbnail = useThumbnailPosition(video.id, report, onChanged, onStale);
  const fileUpload = useThumbnailUpload(
    virtual ? undefined : video,
    setFailure,
    onChanged,
    onStale,
  );
  const upload = virtual ? virtualThumbnail.upload : fileUpload;
  const editing = upload.preview !== null;
  const editingChange = useRef(onEditingChange);
  editingChange.current = onEditingChange;
  // Page shortcuts wait while the preview is open.
  useEffect(() => {
    if (!editing) return;
    editingChange.current(true);
    return () => editingChange.current(false);
  }, [editing]);
  return {
    virtual,
    failure,
    thumbnail,
    upload,
  };
}

/** Keep the selected tab in view inside the strip without scrolling the page. */
function useActiveTabInView(current: VideoTab) {
  const strip = useRef<HTMLDivElement | null>(null);
  useEffect(() => {
    const scroller = strip.current;
    const active = scroller?.querySelector<HTMLElement>('[data-state="active"]');
    if (scroller == null || active == null) return;
    const start = active.offsetLeft - scroller.offsetLeft;
    const end = start + active.offsetWidth;
    if (start < scroller.scrollLeft) scroller.scrollLeft = start;
    else if (end > scroller.scrollLeft + scroller.clientWidth) {
      scroller.scrollLeft = end - scroller.clientWidth;
    }
  }, [current]);
  return strip;
}

/**
 * Focus Overview, the first tab, after the render that removes the focused control; focusing a
 * tab also selects it.
 */
function focusOverview(strip: RefObject<HTMLDivElement | null>) {
  requestAnimationFrame(() => {
    strip.current?.querySelector<HTMLElement>('[role="tab"]')?.focus();
  });
}

function tabCount(tab: VideoTab, video: Video): number | undefined {
  if (tab === "people") return creditedPeopleCount(video.workInfo);
  if (tab === "versions") return video.versions?.count;
  return undefined;
}

interface PanelContext {
  operations: ReturnType<typeof useOperations>;
  strip: RefObject<HTMLDivElement | null>;
}

/** Only the selected panel is mounted, so a panel reads its data when it is opened. */
function panel(
  tab: VideoTab,
  props: VideoPageTabsProps,
  { operations, strip }: PanelContext,
): ReactNode {
  const { video, owner } = props;
  switch (tab) {
    case "overview":
      return <OverviewPanel video={video} owner={owner} />;
    case "work":
      return <WorkInfo info={video.workInfo} />;
    case "people":
      return <PeoplePanel video={video} />;
    case "versions":
      return (
        <VersionsPanel
          video={video}
          owner={owner}
          navigation={props.versions.navigation}
          onReplace={props.versions.onReplace}
          onRefresh={props.onStale}
          onLeave={() => focusOverview(strip)}
        />
      );
    case "thumbnail":
      return operations.virtual ? (
        <VirtualThumbnailPanel
          video={video}
          thumbnail={props.thumbnail}
          position={operations.thumbnail}
          failure={operations.failure}
        />
      ) : (
        <ThumbnailPanel
          video={video}
          capture={props.capture}
          position={operations.thumbnail}
          upload={operations.upload}
          failure={operations.failure}
        />
      );
    case "file":
      return <FileMediaPanel video={video} owner={owner} />;
    default:
      return null;
  }
}

/** The tab strip under the tags and the selected panel. */
export default function VideoPageTabs(props: VideoPageTabsProps) {
  const { video, owner, state } = props;
  const { select } = state;
  const tabs = availableTabs(video, owner);
  const current = nextTab(state.selected, tabs);
  const operations = useOperations(props);
  const strip = useActiveTabInView(current);
  const text = t.player.tabs;
  const { upload, virtual } = operations;

  return (
    <Tabs
      value={current}
      onValueChange={(next) => select(next as VideoTab)}
      className="gap-6"
    >
      <div
        ref={strip}
        className="min-w-0 overflow-x-auto border-b border-border pb-1.5 scrollbar-none"
      >
        <TabsList variant="line" aria-label={text.label} className="gap-1">
          {tabs.map((tab) => (
            <TabTrigger key={tab} tab={tab} count={tabCount(tab, video)} />
          ))}
        </TabsList>
      </div>
      <TabsContent value={current}>
        {panel(current, props, {
          operations,
          strip,
        })}
      </TabsContent>
      <UploadPreviewDialog video={video} upload={upload} />
      {virtual && (
        <ThumbnailUploadDialog
          open={props.thumbnail.picking}
          onOpenChange={props.thumbnail.setPicking}
          onFile={upload.choose}
        />
      )}
    </Tabs>
  );
}

function TabTrigger({ tab, count }: { tab: VideoTab; count: number | undefined }) {
  return (
    <TabsTrigger
      value={tab}
      // The underline spans the padding, as wide as the tab's hit area.
      className="flex-none group-data-[variant=line]/tabs-list:px-3"
    >
      {t.player.tabs[tab]}
      {count !== undefined && (
        <span className="text-2xs font-normal text-muted-foreground tabular-nums">
          {formatNumber(count)}
        </span>
      )}
    </TabsTrigger>
  );
}
