import { Plus } from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";

import { isAborted } from "../../api/client";
import { type Credit, type CreditKind, listCredits } from "../../api/credits";
import { creditFace } from "../../credits/creditFace";
import { matchedOtherName } from "../../credits/creditRows";
import { errorText, t, type UiText } from "../../i18n";
import { foldForMatch } from "../../lib/foldForMatch";
import CreditCommand, { type CreditChoice } from "../../ui/CreditCommand";
import { type Chip, isNewChip, newRowKey } from "./draft";

const candidateLimit = 8;

interface Candidates {
  /** Trimmed spelling associated with this response. */
  q: string;
  items: Credit[];
  more: boolean;
}

export interface UnsavedName {
  newKey: string;
  name: string;
}

function matchesExactly(credit: Credit, folded: string): boolean {
  return credit.names.some((entry) => foldForMatch(entry.name) === folded);
}

/** Show eight candidates, but resolve exact matches without a limit before creating on Enter. Keep prior rows while loading and abort obsolete requests. */
export default function CreditPicker({
  kind,
  label,
  chips,
  unsaved,
  disabled,
  onAdd,
}: {
  kind: CreditKind;
  label: UiText;
  chips: readonly Chip[];
  unsaved: readonly UnsavedName[];
  disabled: boolean;
  onAdd: (chip: Chip) => void;
}) {
  const failureId = useId();
  const [value, setValue] = useState("");
  const [candidates, setCandidates] = useState<Candidates | null>(null);
  const [searching, setSearching] = useState(false);
  const [resolving, setResolving] = useState(false);
  const [failure, setFailure] = useState<UiText | null>(null);
  const request = useRef<AbortController | null>(null);
  const trimmed = value.trim();
  const folded = foldForMatch(trimmed);

  useEffect(() => {
    // Typing aborts Enter resolution; its aborted finally cannot reset resolving, so reset it here.
    request.current?.abort();
    setResolving(false);
    if (trimmed === "") {
      setSearching(false);
      return;
    }
    const controller = new AbortController();
    request.current = controller;
    setSearching(true);
    listCredits(kind, { q: trimmed, limit: candidateLimit }, controller.signal).then(
      (page) => {
        if (controller.signal.aborted) return;
        setCandidates({
          q: trimmed,
          items: page.items,
          more: page.nextCursor !== undefined,
        });
        setFailure(null);
        setSearching(false);
      },
      (error: unknown) => {
        if (controller.signal.aborted || isAborted(error)) return;
        setFailure(searchFailed(kind, error));
        setSearching(false);
      },
    );
    return () => controller.abort();
  }, [kind, trimmed]);

  const chosenIds = new Set(chips.flatMap((chip) => (isNewChip(chip) ? [] : [chip.id])));
  const chosenNew = new Set(
    chips.flatMap((chip) => (isNewChip(chip) ? [chip.newKey] : [])),
  );
  const available = (candidates?.items ?? []).filter(
    (credit) => !chosenIds.has(credit.id),
  );
  const unsavedMatches =
    folded === ""
      ? []
      : unsaved.filter(
          (entry) =>
            !chosenNew.has(entry.newKey) && foldForMatch(entry.name).includes(folded),
        );
  const exact = available.filter((credit) => matchesExactly(credit, folded));
  const rest = available.filter((credit) => !matchesExactly(credit, folded));

  const choices: CreditChoice[] = [
    ...unsavedMatches.map((entry) => ({
      id: `new:${entry.newKey}`,
      label: entry.name,
      meta: t.player.detailsEditor.newMark,
      ariaLabel: t.player.detailsEditor.newChip(entry.name),
    })),
    ...[...exact, ...rest].map((credit) => {
      const other = matchedOtherName(credit, folded);
      return {
        id: String(credit.id),
        label: credit.name,
        leading: creditFace(kind, credit, "option"),
        hint: other === undefined ? undefined : t.player.detailsEditor.otherName(other),
        meta: t.player.detailsEditor.videoCount(credit.videoCount),
      };
    }),
  ];

  const unsavedSame = unsaved.some((entry) => entry.name === trimmed);
  const createLabel =
    trimmed === "" || unsavedSame ? null : (
      <span className="flex min-w-0 items-center gap-2">
        <Plus className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
        <span className="truncate">{t.player.detailsEditor.create(trimmed)}</span>
      </span>
    );

  function add(chip: Chip) {
    setValue("");
    setFailure(null);
    onAdd(chip);
  }

  function pickCredit(credit: Credit) {
    if (chosenIds.has(credit.id)) {
      setValue("");
      return;
    }
    add({ key: newRowKey("c"), id: credit.id, name: credit.name, ...faceOf(credit) });
  }

  function pick(choice: CreditChoice) {
    if (choice.id.startsWith("new:")) {
      add({ key: newRowKey("c"), newKey: choice.id.slice(4), name: choice.label });
      return;
    }
    const credit = available.find((item) => String(item.id) === choice.id);
    if (credit !== undefined) pickCredit(credit);
  }

  function create(spelling: string) {
    add({ key: newRowKey("c"), newKey: newRowKey("n"), name: spelling });
  }

  function commitSpelling(spelling: string) {
    const spellingFolded = foldForMatch(spelling);
    const local = unsaved.find((entry) => foldForMatch(entry.name) === spellingFolded);
    if (local !== undefined) {
      if (!chosenNew.has(local.newKey)) {
        add({ key: newRowKey("c"), newKey: local.newKey, name: local.name });
      } else setValue("");
      return;
    }
    const fresh = candidates !== null && candidates.q === spelling && !searching;
    if (fresh) {
      const match = candidates.items.find((credit) =>
        matchesExactly(credit, spellingFolded),
      );
      if (match !== undefined) {
        pickCredit(match);
        return;
      }
      if (!candidates.more) {
        create(spelling);
        return;
      }
    }
    // An exact match may lie outside the first eight results; search without a limit.
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setSearching(false);
    setResolving(true);
    listCredits(kind, { q: spelling }, controller.signal)
      .then(
        (page) => {
          if (controller.signal.aborted) return;
          const match = page.items.find((credit) =>
            matchesExactly(credit, spellingFolded),
          );
          if (match !== undefined) pickCredit(match);
          else create(spelling);
        },
        (error: unknown) => {
          if (controller.signal.aborted || isAborted(error)) return;
          setFailure(searchFailed(kind, error));
        },
      )
      .finally(() => {
        if (request.current === controller) setResolving(false);
      });
  }

  return (
    <div className="flex max-w-full min-w-0 flex-col">
      <CreditCommand
        layout="dropdown"
        label={label}
        value={value}
        onValueChange={setValue}
        choices={choices}
        exactChoice={null}
        onSelect={pick}
        createLabel={createLabel}
        onCreate={create}
        onCommitSpelling={commitSpelling}
        icon={
          <Plus className="size-3 shrink-0 text-muted-foreground" aria-hidden="true" />
        }
        busy={resolving}
        searching={searching}
        locked={disabled}
        describedBy={failure === null ? undefined : failureId}
        onEscape={() => setValue("")}
      />
      {failure !== null && (
        <p id={failureId} className="mt-1 text-xs text-destructive">
          {failure}
        </p>
      )}
    </div>
  );
}

/** Carries a chosen person's face revision onto the chip; organizations have none. */
function faceOf(credit: Credit): { imageRevision?: number } {
  return "imageRevision" in credit && credit.imageRevision !== undefined
    ? { imageRevision: credit.imageRevision }
    : {};
}

function searchFailed(kind: CreditKind, error: unknown): UiText {
  const reason = errorText(error);
  return kind === "person"
    ? t.player.detailsEditor.searchPeopleFailed(reason)
    : t.player.detailsEditor.searchOrganizationsFailed(reason);
}
