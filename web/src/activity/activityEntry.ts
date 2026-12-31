import type { ActivityEntry, ActivitySubjectKind } from "../api/activity";
import { formatDateTime, formatMonthDay, formatTime, t, type UiText } from "../i18n";
import { operationSentence } from "../assistant/proposal";
import { videoEditPath } from "../lib/videoEditPath";

/** What the card helpers read: a list entry, or a pipeline member's summary, which has no `detail`. */
export type EntryFields = Omit<ActivityEntry, "candidate" | "createdAt" | "updatedAt">;

export type CardTone = "default" | "primary" | "destructive" | "warning";

export type StatusMark = "running" | "waiting" | "attention" | "done" | "doneByYou";

/** The status icon's name; a waiting entry waits for the resume while background work is paused. */
export function markName(mark: StatusMark, paused: boolean): UiText {
  return mark === "waiting" && paused
    ? t.shell.background.waitingForResume
    : t.activity.statusIcon[mark];
}

export function cardTone(entry: EntryFields): CardTone {
  if (entry.status === "running")
    return entry.reason === "processing" ? "primary" : "default";
  if (entry.status !== "attention") return "default";
  return entry.reason === "no_connection" || entry.reason === "undecided"
    ? "warning"
    : "destructive";
}

export function statusMark(entry: EntryFields): StatusMark {
  switch (entry.status) {
    case "running":
      return entry.reason === "processing" ? "running" : "waiting";
    case "attention":
      return "attention";
    case "done":
      return entry.decider === "owner" ? "doneByYou" : "done";
  }
}

/** Subjects with a video link to playback, or the person of a person subject. */
export interface SubjectPart {
  label: string;
  videoId?: number;
  personId?: number;
}

export function subjectParts(entry: Pick<ActivityEntry, "subject">): SubjectPart[] {
  const { kind, items } = entry.subject;
  if (kind === "scan") {
    const label =
      items[0]?.label === "watch"
        ? t.activity.subject.watchScan
        : t.activity.subject.manualScan;
    return [{ label }];
  }
  if (kind === "person")
    // A provisional person's label is empty.
    return items.map((item) => ({
      label:
        item.label !== ""
          ? item.label
          : item.personId === undefined
            ? t.credits.unnamedPerson
            : t.credits.personNumber(item.personId),
      ...(item.personId === undefined ? {} : { personId: item.personId }),
    }));
  return items.map((item) =>
    item.videoId === undefined
      ? { label: item.label }
      : { label: item.label, videoId: item.videoId },
  );
}

export function subjectText(entry: Pick<ActivityEntry, "subject">): string {
  const parts = subjectParts(entry);
  const [first, second] = parts;
  if (first === undefined) return "";
  return second === undefined
    ? first.label
    : t.activity.subject.pair(first.label, second.label);
}

/** Render model percentages with foreground emphasis. */
export interface ResultPart {
  text: UiText;
  strong?: boolean;
}

export type ResultTone = "muted" | "destructive" | "warning";

export interface EntryResult {
  parts: ResultPart[];
  tone: ResultTone;
}

function text(value: UiText): ResultPart {
  return { text: value };
}

function percent(probability: number | undefined): ResultPart[] {
  return probability === undefined
    ? []
    : [{ text: t.activity.percent(probability), strong: true }];
}

function retryTime(iso: string, now: Date): UiText {
  const at = new Date(iso);
  const sameDay = at.toDateString() === now.toDateString();
  const time = formatTime(at);
  return sameDay ? time : t.activity.time.retryAtDay(formatMonthDay(at, now), time);
}

function attentionResult(entry: EntryFields, now: Date): ResultPart[] {
  const detail = entry.detail ?? "";
  switch (entry.reason) {
    case "interrupted":
      return [text(t.activity.result.interrupted)];
    case "no_connection":
      return [text(t.activity.result.noConnection)];
    case "undecided":
      return entry.probability === undefined
        ? [text(t.activity.result.undecided)]
        : [
            text(t.activity.result.undecided),
            text(t.activity.separator),
            text(t.activity.result.undecidedAi),
            ...percent(entry.probability),
          ];
    default:
      if (entry.kind === "import" && entry.stage !== undefined)
        return [
          text(t.activity.result.importFailed(t.activity.stage[entry.stage], detail)),
        ];
      if (entry.kind === "version_judgement" && entry.retryAt !== undefined)
        return [text(t.activity.result.retryAt(retryTime(entry.retryAt, now)))];
      return [text(t.activity.result.failed(detail))];
  }
}

function runningResult(entry: EntryFields, paused: boolean): ResultPart[] {
  if (entry.reason !== "processing")
    return [
      text(paused ? t.shell.background.waitingForResume : t.activity.result.waiting),
    ];
  if (entry.progress !== undefined) return [text(t.activity.stage[entry.progress.stage])];
  return [text(t.activity.result.running)];
}

function faceMergeResult(entry: EntryFields): ResultPart[] {
  const [target] = subjectParts(entry);
  return [
    text(t.activity.result.mergedInto(t.credits.unnamedPerson, target?.label ?? "")),
  ];
}

function undoResult(entry: EntryFields): ResultPart[] {
  const undoes = entry.undoes;
  if (entry.outcome === "already_reverted")
    return [text(t.activity.result.alreadyReverted)];
  if (undoes === undefined) return [text(t.activity.result.byYouAlone)];
  const undid = text(t.activity.result.undid(t.activity.kind[undoes.kind]));
  if (undoes.outcome === "same")
    return [undid, text(t.activity.separator), text(t.activity.result.undoneSame)];
  if (undoes.outcome === "different")
    return [undid, text(t.activity.separator), text(t.activity.result.undoneDifferent)];
  return [undid];
}

function ownerTagResult(entry: EntryFields, added: boolean): ResultPart[] {
  const name = entry.detail ?? "";
  return [
    text(added ? t.activity.result.tagAdded(name) : t.activity.result.tagRemoved(name)),
    text(t.activity.separator),
    text(t.activity.result.byYou),
  ];
}

/** The subject's noun; a video needs one only where the kind does not name what changed. */
function recordNoun(entry: EntryFields): UiText | undefined {
  const { kind } = entry.subject;
  if (kind === "video")
    return entry.kind === "record_edit" ? t.activity.featureValue.work_info : undefined;
  const nouns: Partial<Record<ActivitySubjectKind, UiText>> = t.activity.recordNoun;
  return nouns[kind];
}

function recordDetail(entry: EntryFields): UiText | undefined {
  const detail = entry.detail ?? "";
  if (detail === "") return undefined;
  if (entry.kind === "record_rename") return t.activity.result.renamedFrom(detail);
  if (entry.kind === "record_merge") return t.activity.result.mergedFrom(detail);
  return undefined;
}

function recordResult(entry: EntryFields): ResultPart[] {
  const phrases = [recordNoun(entry), recordDetail(entry)].filter(
    (phrase) => phrase !== undefined,
  );
  if (phrases.length === 0) return [text(t.activity.result.byYouAlone)];
  return [
    ...phrases.flatMap((phrase) => [text(phrase), text(t.activity.separator)]),
    text(t.activity.result.byYou),
  ];
}

function completedResult(entry: EntryFields): ResultPart[] {
  switch (entry.kind) {
    case "record_create":
    case "record_edit":
    case "record_rename":
    case "record_image":
    case "record_merge":
    case "record_delete":
      return recordResult(entry);
    case "face_merge":
      return faceMergeResult(entry);
    case "undo":
      return undoResult(entry);
    case "tag_attach":
    case "tag_keep":
      return ownerTagResult(entry, true);
    case "tag_detach":
    case "tag_reject":
      return ownerTagResult(entry, false);
    case "media_folder_remove":
      return [text(t.activity.result.folderRemoved(Number(entry.detail ?? "0") || 0))];
    default:
      return entry.decider === "owner"
        ? [text(t.activity.result.byYouAlone)]
        : [text(t.activity.result.done)];
  }
}

/** The operations a run's detail names: each step's, or the one operation of an older entry. */
function runOperations(detail: { operation?: unknown; steps?: unknown }): string[] {
  if (Array.isArray(detail.steps)) {
    const steps = detail.steps as { operation?: unknown }[];
    return steps.map((step) =>
      typeof step.operation === "string" ? step.operation : "",
    );
  }
  return [typeof detail.operation === "string" ? detail.operation : ""];
}

/**
 * A run's detail is JSON with the summed counts and each step's operation and counts, as the
 * panel's card showed them.
 */
function assistantRunResult(entry: EntryFields): ResultPart[] {
  let detail: {
    operation?: unknown;
    steps?: unknown;
    applied?: unknown;
    failed?: unknown;
  } = {};
  try {
    detail = (JSON.parse(entry.detail ?? "") ?? {}) as typeof detail;
  } catch {
    // A detail that is not JSON reads as an unknown operation with no counts.
  }
  const count = (value: unknown) => (typeof value === "number" ? value : 0);
  const parts = runOperations(detail).flatMap((operation) => [
    text(operationSentence(operation)),
    text(t.activity.separator),
  ]);
  if (entry.outcome === "stale") return [...parts, text(t.assistant.card.steps.stale)];
  return [
    ...parts,
    text(t.assistant.runCounts(count(detail.applied), count(detail.failed))),
  ];
}

function doneResult(entry: EntryFields): ResultPart[] {
  if (entry.kind === "assistant_run") return assistantRunResult(entry);
  const ai = entry.decider === "ai";
  switch (entry.outcome) {
    case "same":
      return ai
        ? [text(t.activity.result.sameByAi), ...percent(entry.probability)]
        : [text(t.activity.result.sameByRule)];
    case "different":
      return ai
        ? [text(t.activity.result.differentByAi), ...percent(entry.probability)]
        : [text(t.activity.result.differentByRule)];
    case "failed":
      return [text(t.activity.result.failed(entry.detail ?? ""))];
    case "superseded":
      return [text(t.activity.result.superseded)];
    case "decided_by_owner":
      return [text(t.activity.result.decidedByOwner)];
    case "gone":
      return [text(t.activity.result.gone)];
    default:
      return completedResult(entry);
  }
}

function missingVideo(entry: EntryFields): boolean {
  return (
    entry.subject.kind === "video" &&
    entry.subject.items.every((item) => item.videoId === undefined) &&
    entry.outcome !== "gone"
  );
}

/** `paused` words a waiting entry as waiting for the resume of background work. */
export function entryResult(entry: EntryFields, now: Date, paused = false): EntryResult {
  if (entry.status === "running")
    return { parts: runningResult(entry, paused), tone: "muted" };
  if (entry.status === "attention") {
    const tone = cardTone(entry) === "warning" ? "warning" : "destructive";
    return { parts: attentionResult(entry, now), tone };
  }
  const parts = doneResult(entry);
  if (entry.source === "api")
    parts.push(text(t.activity.separator), text(t.activity.result.viaApi));
  if (entry.undone)
    parts.push(text(t.activity.separator), text(t.activity.result.undone));
  if (missingVideo(entry))
    parts.push(text(t.activity.separator), text(t.activity.result.notInLibrary));
  return { parts, tone: "muted" };
}

export interface OpenAction {
  id: "settings" | "workInfo" | "duplicates" | "open" | "person" | "organization" | "tag";
  label: UiText;
  to: string;
}

function firstVideo(entry: ActivityEntry): number | undefined {
  return entry.subject.items.find((item) => item.videoId !== undefined)?.videoId;
}

/** The page of a person, organization or tag subject; none once the entry says it was deleted. */
export function subjectPage(
  entry: Pick<ActivityEntry, "kind" | "subject">,
): OpenAction | undefined {
  if (entry.kind === "record_delete") return undefined;
  const { personId, organizationId, tagId } = entry.subject.items[0] ?? {};
  const label = t.activity.action;
  if (personId !== undefined)
    return { id: "person", label: label.openPerson, to: `/people/${String(personId)}` };
  if (organizationId !== undefined)
    return {
      id: "organization",
      label: label.openOrganization,
      to: `/organizations/${String(organizationId)}`,
    };
  if (tagId !== undefined)
    return { id: "tag", label: label.openTag, to: `/tags/${String(tagId)}` };
  return undefined;
}

/** Hide Open and Work info when the subject has no video. */
export function openActions(entry: ActivityEntry): OpenAction[] {
  const actions: OpenAction[] = [];
  const page = subjectPage(entry);
  if (page !== undefined) actions.push(page);
  const videoId = firstVideo(entry);
  if (entry.reason === "no_connection")
    actions.push({ id: "settings", label: t.activity.action.settings, to: "/settings" });
  if (entry.kind === "work_info_fetch" && videoId !== undefined)
    actions.push({
      id: "workInfo",
      label: t.activity.action.workInfo,
      to: videoEditPath(videoId),
    });
  if (entry.subject.kind === "pair" && entry.candidate)
    actions.push({
      id: "duplicates",
      label: t.activity.action.openDuplicates,
      to: "/duplicates",
    });
  else if (videoId !== undefined)
    actions.push({
      id: "open",
      label: t.activity.action.open,
      to: `/videos/${String(videoId)}`,
    });
  return actions;
}

export interface EntryOperations {
  retry: boolean;
  undo: boolean;
}

export function entryOperations(entry: EntryFields): EntryOperations {
  return { retry: entry.retryRun, undo: entry.undoable };
}

export interface EntryTime {
  long: UiText;
  short: UiText;
  full: UiText;
}

const minuteMs = 60 * 1000;
const hourMs = 60 * minuteMs;

function startOfDay(date: Date, daysBack = 0): number {
  // Subtract calendar days before finding midnight: DST days may have 23 or 25 hours.
  return new Date(
    date.getFullYear(),
    date.getMonth(),
    date.getDate() - daysBack,
  ).getTime();
}

export function entryTime(iso: string, now: Date): EntryTime {
  const at = new Date(iso);
  const full = formatDateTime(at);
  const elapsed = now.getTime() - at.getTime();
  if (elapsed < minuteMs)
    return { long: t.activity.time.justNow, short: t.activity.time.shortNow, full };
  if (elapsed < hourMs) {
    const minutes = Math.floor(elapsed / minuteMs);
    return {
      long: t.activity.time.minutes(minutes),
      short: t.activity.time.shortMinutes(minutes),
      full,
    };
  }
  const today = startOfDay(now);
  if (at.getTime() >= today) {
    const hours = Math.floor(elapsed / hourMs);
    return {
      long: t.activity.time.hours(hours),
      short: t.activity.time.shortHours(hours),
      full,
    };
  }
  const time = formatTime(at);
  if (at.getTime() >= startOfDay(now, 1))
    return {
      long: t.activity.time.yesterday(time),
      short: t.activity.time.shortYesterday,
      full,
    };
  const date = formatMonthDay(at, now);
  return { long: t.activity.time.at(date, time), short: date, full };
}
