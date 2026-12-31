import { TriangleAlert } from "lucide-react";

import {
  getNetworkSettings,
  updateNetworkSettings,
  type NetworkSettings,
} from "../api/client";
import { t, type UiText } from "../i18n";
import { ErrorState } from "../ui/patterns/error-state";
import { FormRow } from "../ui/patterns/form-row";
import { PageSection } from "../ui/patterns/page-section";
import { Alert, AlertDescription, AlertTitle } from "../ui/shadcn/alert";
import { Switch } from "../ui/shadcn/switch";

import { SaveStatus } from "./SaveStatus";
import { useLoad } from "./useLoad";
import { useSwitchSave } from "./useSwitchSave";

/** A 404 means a build other than the desktop app. Roll back the optimistic toggle when a save fails. */
export default function NetworkSection() {
  const text = t.settings.network;
  const [network, loadNetwork, setNetwork] = useLoad(getNetworkSettings, true);
  const settings = network.kind === "loaded" ? network.value : null;

  const { saving, saveError, toggle } = useSwitchSave<NetworkSettings>({
    settings,
    current: (saved) => saved.lanAccess,
    save: updateNetworkSettings,
    saved: (saved) => setNetwork(() => saved),
    saveFailed: text.saveFailed,
  });

  if (network.kind === "loading") return null;

  return (
    <PageSection title={text.heading} description={text.description}>
      {network.kind === "failed" && (
        <div>
          <ErrorState
            title={text.loadFailed(network.reason)}
            retryLabel={t.common.retry}
            onRetry={() => void loadNetwork()}
          />
        </div>
      )}
      {network.kind === "absent" && (
        <p className="text-sm text-muted-foreground">{text.notDesktop}</p>
      )}
      {settings !== null && (
        <LANAccess
          settings={settings}
          checked={saving ?? settings.lanAccess}
          saving={saving !== null}
          saveError={saveError}
          toggle={toggle}
        />
      )}
    </PageSection>
  );
}

function LANAccess({
  settings,
  checked,
  saving,
  saveError,
  toggle,
}: {
  settings: NetworkSettings;
  checked: boolean;
  saving: boolean;
  saveError: UiText | null;
  toggle: () => Promise<void>;
}) {
  const text = t.settings.network;
  return (
    <>
      <FormRow
        label={text.lanAccess}
        description={text.lanAccessDescription}
        htmlFor="network-lan-access"
      >
        <Switch
          id="network-lan-access"
          checked={checked}
          aria-disabled={saving || undefined}
          onCheckedChange={() => void toggle()}
        />
      </FormRow>
      <SaveStatus saving={saving} savingText={text.saving} error={saveError} />
      {settings.lanAccess ? (
        settings.addresses.length > 0 ? (
          <div className="flex flex-col gap-2">
            <p className="text-muted-foreground">{text.addresses}</p>
            <ul aria-label={text.addresses} className="flex flex-col gap-1">
              {settings.addresses.map((address) => (
                <li key={address}>
                  <code className="rounded-sm bg-muted px-2 py-1 break-all select-all">
                    {address}
                  </code>
                </li>
              ))}
            </ul>
          </div>
        ) : (
          <p className="text-warning">{text.noAddresses}</p>
        )
      ) : (
        <div>
          <Alert variant="warning" role="note">
            <TriangleAlert aria-hidden="true" />
            <AlertTitle>{text.cautionHeading}</AlertTitle>
            <AlertDescription>
              <ul className="list-disc pl-4">
                <li>{text.caution.lan}</li>
                <li>{text.caution.firewall}</li>
                <li>{text.caution.http}</li>
              </ul>
            </AlertDescription>
          </Alert>
        </div>
      )}
    </>
  );
}
