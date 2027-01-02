import { CircleAlert, Plus, Trash2 } from "lucide-react";
import { useState } from "react";

import {
  deletePasskey,
  listPasskeys,
  passkeysSupported,
  type Passkey,
} from "../api/passkeys";
import { errorText, formatDateTime, formatRelative, t, type UiText } from "../i18n";
import { ConfirmDialog } from "../ui/patterns/confirm-dialog";
import { ErrorState } from "../ui/patterns/error-state";
import { PageSection } from "../ui/patterns/page-section";
import { Alert, AlertTitle } from "../ui/shadcn/alert";
import { Button } from "../ui/shadcn/button";
import { Skeleton } from "../ui/shadcn/skeleton";
import { useToast } from "../ui/Toast";
import PasskeyDialog from "./PasskeyDialog";
import { useLoad } from "./useLoad";

type Dialog = { kind: "add" } | { kind: "delete"; passkey: Passkey };

export default function PasskeysSection() {
  const text = t.settings.passkeys;
  const toast = useToast();
  const [load, reload, setPasskeys] = useLoad(listPasskeys, false);
  const [dialog, setDialog] = useState<Dialog | null>(null);
  const supported = passkeysSupported();

  return (
    <PageSection title={text.heading} description={text.description}>
      {load.kind === "loading" && (
        <div role="status" aria-label={text.loading}>
          <Skeleton className="h-10" />
        </div>
      )}
      {load.kind === "failed" && (
        <ErrorState
          title={text.loadFailed(load.reason)}
          retryLabel={t.common.retry}
          onRetry={() => void reload()}
        />
      )}
      {load.kind === "loaded" && (
        <>
          {load.value.length === 0 ? (
            <p className="text-sm text-muted-foreground">{text.empty}</p>
          ) : (
            <ul aria-label={text.list} className="flex flex-col divide-y divide-border">
              {load.value.map((passkey) => (
                <PasskeyRow
                  key={passkey.id}
                  passkey={passkey}
                  onDelete={() => setDialog({ kind: "delete", passkey })}
                />
              ))}
            </ul>
          )}
          {supported ? (
            <div>
              <Button
                variant="outline"
                size="sm"
                onClick={() => setDialog({ kind: "add" })}
              >
                <Plus />
                {text.add}
              </Button>
            </div>
          ) : (
            <p className="text-sm text-muted-foreground">{text.unsupported}</p>
          )}
        </>
      )}
      {dialog?.kind === "add" && (
        <PasskeyDialog
          onClose={() => setDialog(null)}
          onAdded={(passkey) => {
            setPasskeys((current) => [passkey, ...current]);
            setDialog(null);
            toast(text.added);
          }}
        />
      )}
      {dialog?.kind === "delete" && (
        <DeletePasskeyDialog
          passkey={dialog.passkey}
          onClose={() => setDialog(null)}
          onDeleted={() => {
            const { id } = dialog.passkey;
            setPasskeys((current) => current.filter((item) => item.id !== id));
            setDialog(null);
            toast(text.deleted);
          }}
        />
      )}
    </PageSection>
  );
}

function PasskeyRow({ passkey, onDelete }: { passkey: Passkey; onDelete: () => void }) {
  const text = t.settings.passkeys;
  return (
    <li className="flex min-w-0 items-start gap-3 py-3 first:pt-0 last:pb-0">
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <p className="font-medium break-words">{passkey.name}</p>
        <p className="flex flex-wrap gap-x-3 text-xs text-muted-foreground tabular-nums">
          <span className="break-all">{passkey.domain}</span>
          <span>{text.created(formatDateTime(passkey.createdAt))}</span>
          {passkey.lastUsedAt === null ? (
            <span>{text.neverUsed}</span>
          ) : (
            <span title={formatDateTime(passkey.lastUsedAt)}>
              {text.lastUsed(formatRelative(passkey.lastUsedAt))}
            </span>
          )}
        </p>
      </div>
      <Button
        variant="ghost"
        size="icon-sm"
        aria-label={text.deleteNamed(passkey.name)}
        title={text.delete}
        onClick={onDelete}
        className="text-destructive"
      >
        <Trash2 />
      </Button>
    </li>
  );
}

function DeletePasskeyDialog({
  passkey,
  onClose,
  onDeleted,
}: {
  passkey: Passkey;
  onClose: () => void;
  onDeleted: () => void;
}) {
  const text = t.settings.passkeys;
  const [pending, setPending] = useState(false);
  const [failure, setFailure] = useState<UiText | null>(null);

  const confirm = async () => {
    setPending(true);
    setFailure(null);
    try {
      await deletePasskey(passkey.id);
      onDeleted();
    } catch (error) {
      setFailure(errorText(error));
      setPending(false);
    }
  };

  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open && !pending) onClose();
      }}
      title={text.deleteTitle(passkey.name)}
      description={text.deleteWarning}
      actionLabel={text.delete}
      cancelLabel={t.common.cancel}
      pending={pending}
      onConfirm={() => void confirm()}
    >
      {failure !== null && (
        <Alert variant="destructive">
          <CircleAlert aria-hidden="true" />
          <AlertTitle>{failure}</AlertTitle>
        </Alert>
      )}
    </ConfirmDialog>
  );
}
