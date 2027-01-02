import { CircleAlert } from "lucide-react";
import { type FormEvent, useRef, useState } from "react";

import { LoginThrottled } from "../api/auth";
import { RequestFailed } from "../api/client";
import {
  addPasskey,
  PasskeyAlreadyAdded,
  PasskeyCancelled,
  type Passkey,
} from "../api/passkeys";
import { CredentialField, FAILURE_ID } from "../auth/CredentialScreen";
import { errorText, t, type UiText } from "../i18n";
import { FormDialog } from "../ui/patterns/form-dialog";
import { Alert, AlertTitle } from "../ui/shadcn/alert";
import { Spinner } from "../ui/shadcn/spinner";

const NAME_MAX_LENGTH = 100;

function addFailure(error: unknown): UiText {
  if (error instanceof PasskeyCancelled) return t.settings.passkeys.cancelled;
  if (error instanceof PasskeyAlreadyAdded) return t.settings.passkeys.alreadyAdded;
  if (error instanceof LoginThrottled && error.retryAfterSeconds !== null) {
    return t.auth.login.throttledFor(error.retryAfterSeconds);
  }
  return t.settings.passkeys.addFailed(errorText(error));
}

/** Mount only while open so the typed password is discarded on close. */
export default function PasskeyDialog({
  onClose,
  onAdded,
}: {
  onClose: () => void;
  onAdded: (passkey: Passkey) => void;
}) {
  const text = t.settings.passkeys;
  const [name, setName] = useState("");
  const [password, setPassword] = useState("");
  const [wrongPassword, setWrongPassword] = useState(false);
  const [failure, setFailure] = useState<UiText | null>(null);
  const [pending, setPending] = useState(false);
  const nameRef = useRef<HTMLInputElement>(null);
  const passwordRef = useRef<HTMLInputElement>(null);

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (pending) return;
    setPending(true);
    setWrongPassword(false);
    setFailure(null);
    try {
      onAdded(await addPasskey(name, password));
    } catch (error) {
      setPending(false);
      if (error instanceof RequestFailed && error.code === "invalid_credentials") {
        setWrongPassword(true);
        passwordRef.current?.focus();
      } else {
        setFailure(addFailure(error));
      }
    }
  };

  return (
    <FormDialog
      open
      onOpenChange={(open) => {
        if (!open && !pending) onClose();
      }}
      title={text.addTitle}
      description={text.addDescription}
      onSubmit={(event) => void submit(event)}
      cancelLabel={t.common.cancel}
      submitLabel={
        <>
          {pending && <Spinner aria-hidden="true" />}
          {pending ? text.adding : text.add}
        </>
      }
      pending={pending}
      submitDisabled={name.trim() === "" || password === ""}
      initialFocus={nameRef}
    >
      <CredentialField
        ref={nameRef}
        id="passkey-name"
        label={text.name}
        type="text"
        autoComplete="off"
        placeholder={text.namePlaceholder}
        maxLength={NAME_MAX_LENGTH}
        value={name}
        onChange={(event) => setName(event.target.value)}
      />
      <CredentialField
        ref={passwordRef}
        id="passkey-current-password"
        label={t.settings.account.currentPassword}
        type="password"
        autoComplete="current-password"
        value={password}
        onChange={(event) => {
          setPassword(event.target.value);
          setWrongPassword(false);
        }}
        error={wrongPassword ? t.settings.account.currentPasswordWrong : null}
        {...(wrongPassword && { "aria-invalid": true, "aria-describedby": FAILURE_ID })}
      />
      {failure !== null && (
        <Alert variant="destructive">
          <CircleAlert aria-hidden="true" />
          <AlertTitle>{failure}</AlertTitle>
        </Alert>
      )}
    </FormDialog>
  );
}
