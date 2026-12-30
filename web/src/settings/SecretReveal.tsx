import { Copy, ShieldAlert } from "lucide-react";
import { useEffect, useRef } from "react";

import type { UiText } from "../i18n";
import { copyText } from "../lib/clipboard";
import { Alert, AlertTitle } from "../ui/shadcn/alert";
import { Button } from "../ui/shadcn/button";
import { useToast } from "../ui/Toast";

interface SecretRevealText {
  title: UiText;
  copy: UiText;
  copied: UiText;
  copyFailed: UiText;
  done: UiText;
  revealWarning: UiText;
}

/** Shows a secret the server returns only once. */
export default function SecretReveal({
  text,
  secret,
  onDone,
}: {
  text: SecretRevealText;
  secret: string;
  onDone: () => void;
}) {
  const toast = useToast();
  const copyButton = useRef<HTMLButtonElement>(null);

  // Issuance disables every focus target; move to the result's primary action.
  useEffect(() => copyButton.current?.focus(), []);

  const copy = () =>
    copyText(secret, {
      onCopied: () => toast(text.copied),
      onFailed: () => toast(text.copyFailed),
    });

  return (
    <div className="flex min-w-0 flex-col gap-3">
      <p className="text-xs break-words text-muted-foreground">{text.title}</p>
      <code className="block rounded-md bg-muted p-3 font-mono text-sm break-all select-all">
        {secret}
      </code>
      <div className="flex flex-wrap gap-2">
        <Button ref={copyButton} size="sm" onClick={copy}>
          <Copy />
          {text.copy}
        </Button>
        <Button variant="outline" size="sm" onClick={onDone}>
          {text.done}
        </Button>
      </div>
      <Alert variant="warning" role="note">
        <ShieldAlert aria-hidden="true" />
        <AlertTitle className="font-normal">{text.revealWarning}</AlertTitle>
      </Alert>
    </div>
  );
}
