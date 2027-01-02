import { FolderMinus } from "lucide-react";

import type { Video } from "../api/client";
import { t } from "../i18n";
import { cn } from "../lib/cn";

/** Line under a playlist row's title for a video whose media folder is switched off. */
export function FolderOffMark({
  video,
  className,
}: {
  video: Video | undefined;
  className?: string;
}) {
  if (video?.folderOff !== true) return null;
  return (
    <span
      className={cn("flex items-center gap-1 text-xs text-muted-foreground", className)}
    >
      <FolderMinus aria-hidden="true" className="size-3 shrink-0" />
      {t.list.card.folderOff}
    </span>
  );
}
