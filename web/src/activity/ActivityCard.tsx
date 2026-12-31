import {
  Building2,
  CircleAlert,
  CircleCheck,
  Clock,
  ExternalLink,
  FileText,
  LoaderCircle,
  RotateCw,
  Settings,
  Tag,
  Undo2,
  User,
  UserRound,
  type LucideIcon,
} from "lucide-react";
import { type ComponentProps, Fragment, useState } from "react";
import { Link } from "react-router";

import type { ActivityEntry, ActivityProgress } from "../api/activity";
import { t } from "../i18n";
import { cn } from "../lib/cn";
import { useBackgroundPaused } from "../shell/BackgroundProvider";
import { CardListItem } from "../ui/patterns/card-list";
import { Badge } from "../ui/shadcn/badge";
import { Button } from "../ui/shadcn/button";
import { Progress } from "../ui/shadcn/progress";
import { Spinner } from "../ui/shadcn/spinner";
import { Tooltip, TooltipContent, TooltipTrigger } from "../ui/shadcn/tooltip";
import {
  cardTone,
  type EntryFields,
  type EntryResult,
  entryOperations,
  entryResult,
  markName,
  entryTime,
  type OpenAction,
  type ResultTone,
  statusMark,
  type StatusMark,
  subjectParts,
  subjectText,
} from "./activityEntry";
import type { OperationTarget } from "./useActivityOperations";

const markIcon: Record<StatusMark, { icon: LucideIcon; className: string }> = {
  running: { icon: LoaderCircle, className: "animate-spin text-primary" },
  waiting: { icon: Clock, className: "text-muted-foreground" },
  attention: { icon: CircleAlert, className: "text-destructive" },
  done: { icon: CircleCheck, className: "text-success" },
  doneByYou: { icon: User, className: "text-muted-foreground" },
};

const resultClass: Record<ResultTone, string> = {
  muted: "text-muted-foreground",
  destructive: "text-destructive",
  warning: "text-warning",
};

const actionIcon: Record<OpenAction["id"], LucideIcon> = {
  open: ExternalLink,
  duplicates: ExternalLink,
  workInfo: FileText,
  settings: Settings,
  person: UserRound,
  organization: Building2,
  tag: Tag,
};

export interface MarkIconProps {
  mark: StatusMark;
  warning?: boolean;
  /** `size-4` for a row inside a section; `size-5` on a card. */
  small?: boolean;
}

export function MarkIcon({ mark, warning = false, small = false }: MarkIconProps) {
  const { icon: Icon, className } = markIcon[mark];
  const paused = useBackgroundPaused();
  return (
    <Icon
      role="img"
      aria-label={markName(mark, paused)}
      className={cn(
        "shrink-0",
        small ? "size-4" : "size-5",
        warning ? "text-warning" : className,
      )}
    />
  );
}

/** The status icon's name as text, beside the icon on the detail page. */
export function MarkName({ mark }: { mark: StatusMark }) {
  return markName(mark, useBackgroundPaused());
}

export function StatusIcon({ entry, small }: { entry: EntryFields; small?: boolean }) {
  return (
    <MarkIcon
      mark={statusMark(entry)}
      warning={cardTone(entry) === "warning"}
      small={small}
    />
  );
}

/** The card's title opens the entry's detail; the video opens from `Open` only. */
export function Subject({ entry, from }: { entry: ActivityEntry; from: string }) {
  const parts = subjectParts(entry);
  return (
    <Link
      to={`/activity/${String(entry.id)}`}
      state={{ from }}
      aria-label={t.activity.detailLink(t.activity.kind[entry.kind], subjectText(entry))}
      className="hover:underline"
    >
      {parts.map((part, index) => (
        <Fragment key={index}>
          {index > 0 && <span aria-hidden="true"> ↔ </span>}
          <span>{part.label}</span>
        </Fragment>
      ))}
    </Link>
  );
}

/** Truncated on a card; `wrap` shows the phrase in full, as the detail page does. */
export function ResultText({
  result,
  wrap = false,
}: {
  result: EntryResult;
  wrap?: boolean;
}) {
  return (
    <span
      className={cn(
        "min-w-0",
        wrap ? "wrap-anywhere" : "truncate",
        resultClass[result.tone],
      )}
    >
      {result.parts.map((part, index) => (
        <Fragment key={index}>
          {index > 0 && " "}
          {part.strong === true ? (
            <span className="text-foreground">{part.text}</span>
          ) : (
            part.text
          )}
        </Fragment>
      ))}
    </span>
  );
}

/** The result phrase, then a running import's bar and count; the bar hides below `lg`. */
export function ResultWithProgress({
  result,
  progress,
}: {
  result: EntryResult;
  progress: ActivityProgress | undefined;
}) {
  return (
    <>
      <ResultText result={result} />
      {progress !== undefined && (
        <>
          <span className="w-activity-bar shrink-0 max-lg:hidden">
            <Progress
              value={progress.done}
              max={progress.total}
              aria-label={t.activity.stage[progress.stage]}
            />
          </span>
          <span className="shrink-0 text-primary tabular-nums">
            {t.activity.result.progress(progress.done, progress.total)}
          </span>
        </>
      )}
    </>
  );
}

function Result({ entry, now }: { entry: ActivityEntry; now: Date }) {
  const paused = useBackgroundPaused();
  return (
    <ResultWithProgress
      result={entryResult(entry, now, paused)}
      progress={entry.status === "running" ? entry.progress : undefined}
    />
  );
}

/** Disable all card actions while an operation is pending. */
type Pending = "retry" | "undo" | null;

function OpenLinks({
  actions,
  busy,
  from,
}: {
  actions: OpenAction[];
  busy: boolean;
  from: string;
}) {
  return (
    <>
      {actions.map((action) => {
        const Icon = actionIcon[action.id];
        return (
          <Tooltip key={action.id}>
            <TooltipTrigger asChild>
              <Button
                variant="ghost"
                size="icon-sm"
                className={cn(busy && "pointer-events-none opacity-50")}
                asChild
              >
                <Link
                  to={action.to}
                  state={{ from }}
                  aria-label={action.label}
                  aria-disabled={busy || undefined}
                  tabIndex={busy ? -1 : undefined}
                >
                  <Icon aria-hidden="true" />
                </Link>
              </Button>
            </TooltipTrigger>
            <TooltipContent>{action.label}</TooltipContent>
          </Tooltip>
        );
      })}
    </>
  );
}

type OperationButtonProps = Omit<ComponentProps<"button">, "children"> & {
  label: string;
  icon: LucideIcon;
  pending: boolean;
};

/** Forward trigger attributes and refs to the button for Tooltip. */
export function OperationButton({
  label,
  icon: Icon,
  pending,
  ...props
}: OperationButtonProps) {
  return (
    <Button
      variant="ghost"
      size="icon-sm"
      aria-label={label}
      aria-busy={pending || undefined}
      {...props}
    >
      {pending ? <Spinner aria-hidden="true" /> : <Icon aria-hidden="true" />}
    </Button>
  );
}

export interface ActionsProps {
  entry: EntryFields;
  actions: OpenAction[];
  from: string;
  onRetry: (entry: OperationTarget) => Promise<void>;
  onUndo: (entry: OperationTarget) => Promise<void>;
}

/** Keep actions disabled until the refreshed card arrives to prevent duplicate requests. */
export function Actions({ entry, actions, from, onRetry, onUndo }: ActionsProps) {
  const [pending, setPending] = useState<Pending>(null);
  const operations = entryOperations(entry);
  const busy = pending !== null;
  const run = (which: Exclude<Pending, null>, send: () => Promise<void>) => {
    setPending(which);
    void send().finally(() => setPending(null));
  };
  const simple = (
    which: Exclude<Pending, null>,
    label: string,
    icon: LucideIcon,
    send: () => Promise<void>,
  ) => (
    <Tooltip>
      <TooltipTrigger asChild>
        <OperationButton
          label={label}
          icon={icon}
          pending={pending === which}
          disabled={busy}
          onClick={() => run(which, send)}
        />
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  );
  return (
    <>
      {operations.retry &&
        simple("retry", t.activity.action.retry, RotateCw, () => onRetry(entry))}
      {operations.undo &&
        simple("undo", t.activity.action.undo, Undo2, () => onUndo(entry))}
      <OpenLinks actions={actions} busy={busy} from={from} />
    </>
  );
}

export interface ActivityCardProps {
  entry: ActivityEntry;
  now: Date;
  /** Return URL for the detail and the pages opened from this card. */
  from: string;
  actions: OpenAction[];
  /** The caller reports failures; this promise never rejects. */
  onRetry: (entry: OperationTarget) => Promise<void>;
  /** The caller reports failures; this promise never rejects. */
  onUndo: (entry: OperationTarget) => Promise<void>;
}

export function ActivityCard({
  entry,
  now,
  from,
  actions,
  onRetry,
  onUndo,
}: ActivityCardProps) {
  const time = entryTime(entry.createdAt, now);
  return (
    <CardListItem
      tone={cardTone(entry)}
      icon={<StatusIcon entry={entry} />}
      title={<Subject entry={entry} from={from} />}
      badge={<Badge variant="secondary">{t.activity.kind[entry.kind]}</Badge>}
      detail={<Result entry={entry} now={now} />}
      time={<span title={time.full}>{time.long}</span>}
      timeShort={<span title={time.full}>{time.short}</span>}
      actions={
        <Actions
          entry={entry}
          actions={actions}
          from={from}
          onRetry={onRetry}
          onUndo={onUndo}
        />
      }
    />
  );
}
