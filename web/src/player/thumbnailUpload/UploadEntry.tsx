import { useEffect, useRef, useState } from "react";

import {
  isAborted,
  RequestFailed,
  uploadThumbnailImage,
  type Video,
} from "../../api/client";
import { detailMark, type DetailMark } from "../../api/useVideoDetail";
import { errorText, t, type UiText } from "../../i18n";
import { isNarrowVideo } from "../../lib/format";
import { ImageUploadDialog } from "../../ui/ImageUploadDialog";
import { encodeComposition, loadUploadImage, type UploadImage } from "./composeImage";
import { type Fit, frameAspect } from "./framing";
import UploadPreview from "./UploadPreview";
import { UPLOAD_TYPES, uploadRefusal } from "./uploadRules";

export interface UploadPreviewState {
  videoId: number;
  image: UploadImage;
  name: string;
  aspect: number | null;
  /** Apply only to the content version captured when opening the preview. */
  contentVersion: string;
}

/** Validate and preview before uploading with the captured contentVersion. Uploads continue after leaving the page or the video, but their responses must not update what is shown now. */
export function useThumbnailUpload(
  video: Video | undefined,
  report: (failure: UiText | null) => void,
  onChanged: ((video: Video, mark: DetailMark) => void) | undefined,
  onStale: (() => void) | undefined,
): {
  sending: boolean;
  preparing: boolean;
  applying: boolean;
  preview: UploadPreviewState | null;
  choose: (file: File) => void;
  apply: (fit: Fit) => void;
  cancel: () => void;
} {
  const [sending, setSending] = useState(false);
  const [preparing, setPreparing] = useState(false);
  const [applying, setApplying] = useState(false);
  const [preview, setPreview] = useState<UploadPreviewState | null>(null);
  // A ref also blocks two clicks within the same render.
  const busy = useRef(false);
  // Bumped when the page leaves or the video changes, so an earlier read, composition or upload
  // neither blocks nor updates the video shown now; the page keeps this hook across videos.
  const generation = useRef(0);

  useEffect(
    () => () => {
      generation.current += 1;
    },
    [],
  );

  useEffect(() => {
    generation.current += 1;
    busy.current = false;
    setSending(false);
    setPreparing(false);
    setApplying(false);
    setPreview((current) => {
      current?.image.bitmap.close();
      return null;
    });
  }, [video?.id]);

  const text = t.player.thumbnailUpload;

  /** Decode in the background and open the preview unless the page or the video changed meanwhile. */
  const open = (current: Video, file: File) => {
    const started = generation.current;
    const isCurrent = () => generation.current === started;
    busy.current = true;
    report(null);
    setPreparing(true);
    const opened = {
      videoId: current.id,
      aspect: frameAspect(current),
      contentVersion: current.contentVersion ?? "",
    };
    loadUploadImage(file)
      .then((loaded) => {
        if (!isCurrent()) {
          if ("image" in loaded) loaded.image.bitmap.close();
          return;
        }
        if ("refusal" in loaded) {
          report(text.failed(t.errors.reason[loaded.refusal]));
          busy.current = false;
          return;
        }
        setPreview({ image: loaded.image, name: file.name, ...opened });
      })
      .catch(() => {
        if (!isCurrent()) return;
        report(text.failed(t.errors.reason.thumbnail_upload_invalid));
        busy.current = false;
      })
      .finally(() => {
        if (isCurrent()) setPreparing(false);
      });
  };

  const choose = (file: File) => {
    if (busy.current || video === undefined) return;
    const refusal = uploadRefusal(file);
    if (refusal !== null) {
      report(refusal === "type" ? text.refusedType : text.refusedSize);
      return;
    }
    open(video, file);
  };

  const close = (current: UploadPreviewState) => {
    current.image.bitmap.close();
    setPreview(null);
  };

  const cancel = () => {
    if (preview === null || applying) return;
    close(preview);
    busy.current = false;
  };

  const apply = (fit: Fit) => {
    if (preview === null || applying) return;
    const current = preview;
    const started = generation.current;
    setApplying(true);
    encodeComposition(current.image, current.aspect, fit)
      .then((composed) => {
        if (generation.current !== started) return;
        close(current);
        send(new File([composed], "thumbnail.png", { type: "image/png" }), current);
      })
      .catch(() => {
        if (generation.current !== started) return;
        close(current);
        busy.current = false;
        report(text.failed(t.errors.unexpected));
      })
      .finally(() => {
        if (generation.current === started) setApplying(false);
      });
  };

  const send = (image: File, current: UploadPreviewState) => {
    const mark = detailMark();
    const started = generation.current;
    const shown = () => generation.current === started;
    setSending(true);
    uploadThumbnailImage(current.videoId, image, current.contentVersion)
      .then(
        (saved) => {
          if (shown()) onChanged?.(saved, mark);
        },
        (error: unknown) => {
          if (isAborted(error) || !shown()) return;
          report(text.failed(errorText(error)));
          if (staleAfter(error)) onStale?.();
        },
      )
      .finally(() => {
        if (!shown()) return;
        busy.current = false;
        setSending(false);
      });
  };

  return {
    sending,
    preparing,
    applying,
    preview,
    choose,
    apply,
    cancel,
  };
}

function staleAfter(error: unknown): boolean {
  if (!(error instanceof RequestFailed)) return false;
  return error.status === 404 || error.reason === "content_changed";
}

/** The ImageUploadDialog every thumbnail entry opens; it refuses a wrong type or size in place and closes on an accepted file. */
export function ThumbnailUploadDialog({
  open,
  onOpenChange,
  onFile,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onFile: (file: File) => void;
}) {
  const text = t.player.thumbnailUpload;
  const take = (file: File) => {
    const refusal = uploadRefusal(file);
    if (refusal !== null) return refusal === "type" ? text.refusedType : text.refusedSize;
    onOpenChange(false);
    onFile(file);
    return null;
  };
  return (
    <ImageUploadDialog
      open={open}
      onOpenChange={onOpenChange}
      title={text.uploadTitle}
      description={text.uploadHint}
      accept={UPLOAD_TYPES}
      onFile={take}
    />
  );
}

/** The preview for the upload in progress. framingOnly leaves out the AI touch-up, which starts a thumbnail edit. */
export function UploadPreviewDialog({
  video,
  upload,
}: {
  video: Video;
  upload: ReturnType<typeof useThumbnailUpload>;
}) {
  if (upload.preview === null) return null;
  return (
    <UploadPreview
      image={upload.preview.image}
      name={upload.preview.name}
      aspect={upload.preview.aspect}
      narrow={isNarrowVideo(video)}
      applying={upload.applying}
      onApply={upload.apply}
      onCancel={upload.cancel}
    />
  );
}
