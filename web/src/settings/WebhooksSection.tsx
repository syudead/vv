import { CircleAlert, ExternalLink, Pencil, Plus, Trash2 } from "lucide-react";
import { useState } from "react";

import {
  deleteWebhook,
  listWebhooks,
  updateWebhook,
  type CreatedWebhook,
  type Webhook,
} from "../api/client";
import { errorText, formatDateTime, formatRelative, t, type UiText } from "../i18n";
import { ConfirmDialog } from "../ui/patterns/confirm-dialog";
import { ErrorState } from "../ui/patterns/error-state";
import { PageSection } from "../ui/patterns/page-section";
import { Alert, AlertTitle } from "../ui/shadcn/alert";
import { Button } from "../ui/shadcn/button";
import { Label } from "../ui/shadcn/label";
import { Skeleton } from "../ui/shadcn/skeleton";
import { Switch } from "../ui/shadcn/switch";
import { useToast } from "../ui/Toast";
import { WEBHOOKS_GUIDE_URL } from "./docsLinks";
import SecretReveal from "./SecretReveal";
import { useLoad } from "./useLoad";
import WebhookDialog from "./WebhookDialog";

type Dialog =
  | { kind: "add" }
  | { kind: "edit"; webhook: Webhook }
  | { kind: "delete"; webhook: Webhook };

export default function WebhooksSection() {
  const text = t.settings.webhooks;
  const [load, reload, setWebhooks] = useLoad(listWebhooks, false);
  const [dialog, setDialog] = useState<Dialog | null>(null);
  const [revealed, setRevealed] = useState<CreatedWebhook | null>(null);
  const webhooks = load.kind === "loaded" ? load.value : [];

  const replace = (changed: Webhook) =>
    setWebhooks((current) =>
      current.map((item) => (item.id === changed.id ? changed : item)),
    );

  return (
    <PageSection
      title={text.heading}
      description={
        <>
          {text.description}{" "}
          <a
            href={WEBHOOKS_GUIDE_URL}
            target="_blank"
            rel="noreferrer"
            className="inline-flex items-center gap-1 text-primary underline underline-offset-4"
          >
            {text.guide}
            <ExternalLink aria-hidden="true" className="size-3" />
            <span className="sr-only">{text.opensInNewTab}</span>
          </a>
        </>
      }
    >
      {revealed !== null && (
        <SecretReveal
          text={{ ...text, title: text.secretTitle(revealed.webhook.url) }}
          secret={revealed.secret}
          onDone={() => setRevealed(null)}
        />
      )}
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
          {webhooks.length === 0 ? (
            <p className="text-sm text-muted-foreground">{text.empty}</p>
          ) : (
            <ul aria-label={text.list} className="flex flex-col divide-y divide-border">
              {webhooks.map((webhook) => (
                <WebhookRow
                  key={webhook.id}
                  webhook={webhook}
                  onChanged={replace}
                  onEdit={() => setDialog({ kind: "edit", webhook })}
                  onDelete={() => setDialog({ kind: "delete", webhook })}
                />
              ))}
            </ul>
          )}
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
        </>
      )}
      {(dialog?.kind === "add" || dialog?.kind === "edit") && (
        <WebhookDialog
          webhook={dialog.kind === "edit" ? dialog.webhook : null}
          onClose={() => setDialog(null)}
          onAdded={(created) => {
            setWebhooks((current) => [...current, created.webhook]);
            setRevealed(created);
            setDialog(null);
          }}
          onChanged={(changed) => {
            replace(changed);
            setDialog(null);
          }}
        />
      )}
      {dialog?.kind === "delete" && (
        <DeleteWebhookDialog
          webhook={dialog.webhook}
          onClose={() => setDialog(null)}
          onDeleted={() => {
            const id = dialog.webhook.id;
            setWebhooks((current) => current.filter((item) => item.id !== id));
            setRevealed((current) => (current?.webhook.id === id ? null : current));
            setDialog(null);
          }}
        />
      )}
    </PageSection>
  );
}

function WebhookRow({
  webhook,
  onChanged,
  onEdit,
  onDelete,
}: {
  webhook: Webhook;
  onChanged: (changed: Webhook) => void;
  onEdit: () => void;
  onDelete: () => void;
}) {
  const text = t.settings.webhooks;
  const toast = useToast();
  const [saving, setSaving] = useState(false);

  const toggle = async () => {
    if (saving) return;
    setSaving(true);
    try {
      const { url, events, enabled } = webhook;
      onChanged(await updateWebhook(webhook.id, { url, events, enabled: !enabled }));
    } catch (failure) {
      toast(text.saveFailed(errorText(failure)));
    } finally {
      setSaving(false);
    }
  };

  return (
    <li className="flex min-w-0 flex-wrap items-start gap-3 py-3 first:pt-0 last:pb-0">
      <div className="flex min-w-0 flex-1 basis-full flex-col sm:basis-auto gap-1">
        <p className="font-medium break-all">{webhook.url}</p>
        <p className="text-xs text-muted-foreground">
          {webhook.events.map((name) => text.event[name]).join(", ")}
        </p>
        <DeliveryLine webhook={webhook} />
      </div>
      <div className="flex shrink-0 items-center gap-1">
        <Label className="h-8 cursor-pointer text-xs font-normal text-muted-foreground">
          {webhook.enabled ? text.on : text.off}
          <Switch
            checked={webhook.enabled}
            aria-label={text.toggle(webhook.url)}
            aria-disabled={saving || undefined}
            onCheckedChange={() => void toggle()}
          />
        </Label>
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label={text.editNamed(webhook.url)}
          title={text.edit}
          onClick={onEdit}
        >
          <Pencil />
        </Button>
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label={text.removeNamed(webhook.url)}
          title={text.remove}
          onClick={onDelete}
          className="text-destructive"
        >
          <Trash2 />
        </Button>
      </div>
    </li>
  );
}

function DeliveryLine({ webhook: { lastDelivery } }: { webhook: Webhook }) {
  const text = t.settings.webhooks;
  if (lastDelivery === null)
    return <p className="text-xs text-muted-foreground">{text.neverSent}</p>;
  const when = formatRelative(lastDelivery.at);
  const title = formatDateTime(lastDelivery.at);
  if (lastDelivery.delivered)
    return (
      <p title={title} className="text-xs text-muted-foreground">
        {text.delivered(when)}
      </p>
    );
  return (
    <p title={title} className="text-xs text-destructive">
      {lastDelivery.status === null
        ? text.failedNoAnswer(when)
        : text.failedStatus(when, lastDelivery.status)}
    </p>
  );
}

function DeleteWebhookDialog({
  webhook,
  onClose,
  onDeleted,
}: {
  webhook: Webhook;
  onClose: () => void;
  onDeleted: () => void;
}) {
  const text = t.settings.deleteWebhookDialog;
  const [pending, setPending] = useState(false);
  const [failure, setFailure] = useState<UiText | null>(null);

  const confirm = async () => {
    setPending(true);
    setFailure(null);
    try {
      await deleteWebhook(webhook.id);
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
      title={text.title}
      description={text.warning}
      actionLabel={pending ? text.deleting : text.submit}
      cancelLabel={t.common.cancel}
      pending={pending}
      onConfirm={() => void confirm()}
    >
      <p className="rounded-md bg-muted p-3 text-sm break-all">{webhook.url}</p>
      {failure !== null && (
        <Alert variant="destructive">
          <CircleAlert aria-hidden="true" />
          <AlertTitle>{failure}</AlertTitle>
        </Alert>
      )}
    </ConfirmDialog>
  );
}
