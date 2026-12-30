import { CircleAlert } from "lucide-react";
import { useId, useState } from "react";

import {
  createWebhook,
  updateWebhook,
  type CreatedWebhook,
  type Webhook,
  type WebhookEvent,
} from "../api/client";
import { errorText, t, type UiText } from "../i18n";
import { FormDialog } from "../ui/patterns/form-dialog";
import { Alert, AlertTitle } from "../ui/shadcn/alert";
import { Checkbox } from "../ui/shadcn/checkbox";
import {
  Field,
  FieldDescription,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from "../ui/shadcn/field";
import { Input } from "../ui/shadcn/input";

const webhookEvents: readonly WebhookEvent[] = [
  "video.added",
  "video.updated",
  "video.removed",
];

/** Without a webhook the dialog adds one. */
export default function WebhookDialog({
  webhook,
  onClose,
  onAdded,
  onChanged,
}: {
  webhook: Webhook | null;
  onClose: () => void;
  onAdded: (created: CreatedWebhook) => void;
  onChanged: (changed: Webhook) => void;
}) {
  const text = t.settings.webhookDialog;
  const id = useId();
  const [url, setUrl] = useState(webhook?.url ?? "");
  const [events, setEvents] = useState<readonly WebhookEvent[]>(
    webhook?.events ?? webhookEvents,
  );
  const [secret, setSecret] = useState("");
  const [pending, setPending] = useState(false);
  const [failure, setFailure] = useState<UiText | null>(null);

  const submit = async () => {
    setPending(true);
    setFailure(null);
    const chosen = webhookEvents.filter((event) => events.includes(event));
    try {
      if (webhook === null) {
        onAdded(await createWebhook({ url, events: chosen, secret: secret.trim() }));
      } else {
        const change = { url, events: chosen, enabled: webhook.enabled };
        onChanged(await updateWebhook(webhook.id, change));
      }
    } catch (error) {
      setFailure(errorText(error));
      setPending(false);
    }
  };

  const labels =
    webhook === null
      ? { title: text.addTitle, submit: text.add, pending: text.adding }
      : { title: text.editTitle, submit: text.save, pending: text.saving };

  return (
    <FormDialog
      open
      onOpenChange={(open) => {
        if (!open && !pending) onClose();
      }}
      title={labels.title}
      description={text.description}
      submitLabel={pending ? labels.pending : labels.submit}
      cancelLabel={t.common.cancel}
      pending={pending}
      submitDisabled={url.trim() === "" || events.length === 0}
      onSubmit={(event) => {
        event.preventDefault();
        void submit();
      }}
    >
      <Field>
        <FieldLabel htmlFor={`${id}-url`}>{text.url}</FieldLabel>
        <Input
          id={`${id}-url`}
          type="url"
          autoComplete="off"
          value={url}
          onChange={(event) => setUrl(event.target.value)}
        />
      </Field>
      <FieldSet className="gap-2">
        <FieldLegend variant="label">{text.events}</FieldLegend>
        {webhookEvents.map((name) => (
          <Field key={name} orientation="horizontal">
            <Checkbox
              id={`${id}-${name}`}
              checked={events.includes(name)}
              onCheckedChange={(checked) =>
                setEvents((current) =>
                  checked === true
                    ? [...current, name]
                    : current.filter((other) => other !== name),
                )
              }
            />
            <FieldLabel htmlFor={`${id}-${name}`} className="font-normal">
              {t.settings.webhooks.event[name]}
            </FieldLabel>
          </Field>
        ))}
      </FieldSet>
      {webhook === null && (
        <Field>
          <FieldLabel htmlFor={`${id}-secret`}>{text.secret}</FieldLabel>
          <Input
            id={`${id}-secret`}
            type="text"
            autoComplete="off"
            value={secret}
            onChange={(event) => setSecret(event.target.value)}
            aria-describedby={`${id}-secret-hint`}
          />
          <FieldDescription id={`${id}-secret-hint`}>{text.secretHint}</FieldDescription>
        </Field>
      )}
      {failure !== null && (
        <Alert variant="destructive">
          <CircleAlert aria-hidden="true" />
          <AlertTitle>{failure}</AlertTitle>
        </Alert>
      )}
    </FormDialog>
  );
}
