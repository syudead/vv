import { KeyRound } from "lucide-react";
import { useEffect, useState } from "react";

import { RequestFailed } from "../api/client";
import {
  loginWithPasskey,
  PasskeyCancelled,
  passkeyLoginAvailable,
  passkeysSupported,
} from "../api/passkeys";
import { errorText, t, type UiText } from "../i18n";
import { Button } from "../ui/shadcn/button";
import { Spinner } from "../ui/shadcn/spinner";
import { assignPage } from "./pageNavigation";

function passkeyFailureMessage(error: unknown): UiText {
  if (error instanceof PasskeyCancelled) return t.auth.login.passkeyCancelled;
  if (error instanceof RequestFailed && error.status === 401) {
    return t.auth.login.passkeyRejected;
  }
  return errorText(error);
}

/** Drawn only when this browser can use passkeys and one is registered for this address. */
export default function PasskeyLoginButton({
  next,
  disabled,
  onPendingChange,
  onFailure,
}: {
  next: string | undefined;
  disabled: boolean;
  onPendingChange: (pending: boolean) => void;
  onFailure: (message: UiText | null) => void;
}) {
  const [available, setAvailable] = useState(false);
  const [pending, setPending] = useState(false);

  useEffect(() => {
    if (!passkeysSupported()) return;
    const controller = new AbortController();
    // The password form works without this answer, so a failure only leaves the button out.
    passkeyLoginAvailable(controller.signal).then(setAvailable, () => undefined);
    return () => controller.abort();
  }, []);

  if (!available) return null;

  const change = (value: boolean) => {
    setPending(value);
    onPendingChange(value);
  };
  const signIn = async () => {
    change(true);
    onFailure(null);
    try {
      const { redirectTo } = await loginWithPasskey(next);
      // Stay pending until navigation completes.
      assignPage(redirectTo);
    } catch (error) {
      onFailure(passkeyFailureMessage(error));
      change(false);
    }
  };

  return (
    <Button
      type="button"
      variant="outline"
      disabled={disabled || pending}
      aria-busy={pending}
      onClick={() => void signIn()}
    >
      {pending ? <Spinner aria-hidden="true" /> : <KeyRound aria-hidden="true" />}
      {pending ? t.auth.login.passkeyWaiting : t.auth.login.passkey}
    </Button>
  );
}
